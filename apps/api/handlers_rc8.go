// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc8 backend: Docker catalog install with live progress + public
// access, BIND9 status/control, and a PHP version/extension manager
// with async apt jobs. Since rc19 the primary access for HTTP
// catalog apps is the direct public port http://<server-ip>:<port>/
// (sub-path proxying broke absolute asset paths, e.g. n8n /static/);
// /apps/<stack>/ on the panel vhost (optional basic auth) is kept as
// a secondary URL only. See handlers_rc19.go.
//
// Safety rules kept from earlier releases: typed allowlists only,
// external programs via exec arg arrays (never a shell string),
// owner isolation on tenant resources, generated secrets returned
// once to the owner and never persisted in state (job credentials
// live in memory only and are served only to the job owner).
//
// Existing stacks are preserved and migrated: an HTTP catalog stack
// still bound to 127.0.0.1 is rewritten to a public bind in place
// (volumes/data kept) by repairCatalogStackAccess; a stack that
// already publishes a public port keeps that bind/port. Either way
// access_url is http://<server-ip>:<port>/ and proxy_url is the
// secondary /apps/<stack>/ URL. TCP apps stay localhost-only.

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// --- command runners (stubbable in tests; env-overridable binaries) -----------

// rc8RunStreaming runs name+args (arg array, never a shell) and calls
// onLine for every output line as it arrives.
var rc8RunStreaming = func(ctx context.Context, extraEnv []string, name string, args []string, onLine func(string)) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), extraEnv...)
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw
	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		return err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			if onLine != nil {
				onLine(sc.Text())
			}
		}
	}()
	err := cmd.Wait()
	_ = pw.Close()
	<-done
	_ = pr.Close()
	if err != nil {
		return fmt.Errorf("%s %s failed: %v", filepath.Base(name), strings.Join(args, " "), err)
	}
	return nil
}

// rc8RunOutput runs name+args with optional stdin and returns output.
var rc8RunOutput = func(ctx context.Context, stdin string, name string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s failed: %v: %s", filepath.Base(name),
			strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func aptBin() string        { return envOr("LIRA_APT_BIN", "apt-get") }
func addAptRepoBin() string { return envOr("LIRA_ADD_APT_REPOSITORY_BIN", "add-apt-repository") }
func phpenmodBin() string   { return envOr("LIRA_PHPENMOD_BIN", "phpenmod") }
func phpdismodBin() string  { return envOr("LIRA_PHPDISMOD_BIN", "phpdismod") }
func opensslBin() string    { return envOr("LIRA_OPENSSL_BIN", "openssl") }
func namedBin() string      { return envOr("LIRA_NAMED_BIN", "named") }
func dpkgQueryBin() string  { return envOr("LIRA_DPKG_QUERY_BIN", "dpkg-query") }

// --- async job registry (in-memory + rc8_jobs resource mirror) ----------------

type rc8Job struct {
	ID          string
	Kind        string // docker_install | php_install | php_extension | php_rebuild
	OwnerID     string
	OrgID       string
	Status      string // docker: pulling|creating|starting|health|done|failed; php: running|done|failed
	Stage       string
	Percent     int
	Log         []string
	Stack       string
	CatalogID   string
	AccessURL   string
	ProxyURL    string
	Port        int
	Health      string // starting|ok|timeout|failed (docker installs)
	AccessReady bool
	LoginHint   string
	Scheme      string         // rc23: http | https (docker installs)
	CertType    string         // rc23: letsencrypt | self-signed | ""
	ProxyPort   int            // rc23: dedicated proxy port (0 = direct)
	Creds       map[string]any // memory only, owner only, never persisted
	Error       string
	ResourceID  string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	cancel      context.CancelFunc
}

var rc8Jobs = struct {
	sync.Mutex
	byID map[string]*rc8Job
}{byID: map[string]*rc8Job{}}

func (a *app) newRC8Job(kind string, actor *User, stack, catalogID string) *rc8Job {
	j := &rc8Job{
		ID: newID("job8"), Kind: kind, OwnerID: actor.ID, OrgID: actor.OrganizationID,
		Status: "running", Percent: 1, Stack: stack, CatalogID: catalogID,
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	rec := a.store.CreateResource("rc8_jobs", Resource{
		OrganizationID: actor.OrganizationID, OwnerID: actor.ID,
		Fields: map[string]any{"job_id": j.ID, "kind": kind, "status": j.Status,
			"percent": int64(j.Percent), "stack": stack, "catalog_id": catalogID},
	})
	j.ResourceID = rec.ID
	rc8Jobs.Lock()
	// Prune old finished jobs so the registry stays bounded.
	if len(rc8Jobs.byID) > 200 {
		var old []*rc8Job
		for _, o := range rc8Jobs.byID {
			if o.Status == "done" || o.Status == "failed" {
				old = append(old, o)
			}
		}
		sort.Slice(old, func(i, k int) bool { return old[i].CreatedAt.Before(old[k].CreatedAt) })
		for _, o := range old[:max(0, len(rc8Jobs.byID)-200)] {
			delete(rc8Jobs.byID, o.ID)
		}
	}
	rc8Jobs.byID[j.ID] = j
	rc8Jobs.Unlock()
	return j
}

func getRC8Job(id string) *rc8Job {
	rc8Jobs.Lock()
	defer rc8Jobs.Unlock()
	return rc8Jobs.byID[id]
}

func cancelRC8JobsForStack(stack string) {
	rc8Jobs.Lock()
	defer rc8Jobs.Unlock()
	for _, j := range rc8Jobs.byID {
		if j.Stack == stack && j.cancel != nil &&
			j.Status != "done" && j.Status != "failed" {
			j.cancel()
		}
	}
}

// update mutates the job under lock and mirrors public fields into the
// rc8_jobs resource (never credentials, never log bodies).
func (a *app) updateRC8Job(j *rc8Job, fn func(*rc8Job)) {
	rc8Jobs.Lock()
	fn(j)
	j.UpdatedAt = time.Now().UTC()
	if j.Percent < 0 {
		j.Percent = 0
	}
	if j.Percent > 100 {
		j.Percent = 100
	}
	fields := map[string]any{"status": j.Status, "stage": j.Stage,
		"percent": int64(j.Percent), "access_url": j.AccessURL,
		"proxy_url": j.ProxyURL, "port": int64(j.Port), "error": j.Error,
		"health": j.Health, "access_ready": j.AccessReady}
	rc8Jobs.Unlock()
	if j.ResourceID != "" {
		a.store.UpdateResource("rc8_jobs", j.ResourceID, fields)
	}
}

func (a *app) logRC8Job(j *rc8Job, line string) {
	line = strings.TrimRight(line, "\r\n")
	if strings.TrimSpace(line) == "" {
		return
	}
	if len(line) > 500 {
		line = line[:500]
	}
	// In-memory only: mirroring every apt/pull log line into the
	// state store would rewrite the whole state file per line.
	rc8Jobs.Lock()
	j.Log = append(j.Log, line)
	if len(j.Log) > 400 {
		j.Log = j.Log[len(j.Log)-400:]
	}
	j.UpdatedAt = time.Now().UTC()
	rc8Jobs.Unlock()
}

func (a *app) failRC8Job(j *rc8Job, err error) {
	a.logRC8Job(j, "ERROR: "+err.Error())
	a.updateRC8Job(j, func(j *rc8Job) {
		j.Status = "failed"
		j.Error = err.Error()
		j.AccessReady = false
		if j.Kind == "docker_install" && j.Health != "timeout" {
			j.Health = "failed"
		}
	})
}

func (j *rc8Job) public(actor *User) map[string]any {
	rc8Jobs.Lock()
	defer rc8Jobs.Unlock()
	logLines := append([]string{}, j.Log...)
	if logLines == nil {
		logLines = []string{}
	}
	out := map[string]any{
		"id": j.ID, "job_id": j.ID, "kind": j.Kind, "status": j.Status,
		"stage": j.Stage, "percent": j.Percent, "log": logLines,
		"stack": j.Stack, "catalog_id": j.CatalogID,
		"access_url": j.AccessURL, "proxy_url": j.ProxyURL, "port": j.Port,
		"health": j.Health, "access_ready": j.AccessReady,
		"scheme": j.Scheme, "cert_type": j.CertType, "proxy_port": j.ProxyPort,
		"login_hint": j.LoginHint, "error": j.Error,
		"created_at": j.CreatedAt, "updated_at": j.UpdatedAt,
	}
	// Credentials are served to the exact owner only (not admins,
	// not resellers) and only from memory.
	if actor != nil && actor.ID == j.OwnerID && len(j.Creds) > 0 {
		out["credentials"] = j.Creds
	}
	return out
}

// jobForActor resolves a job by id (memory first, resource fallback
// after an API restart) with owner isolation.
func (a *app) jobForActor(w http.ResponseWriter, r *http.Request, kindPrefix string) (*rc8Job, bool) {
	actor := userFrom(r.Context())
	id := strings.TrimSpace(r.PathValue("id"))
	if j := getRC8Job(id); j != nil {
		if kindPrefix != "" && !strings.HasPrefix(j.Kind, kindPrefix) {
			writeError(w, r, http.StatusNotFound, "not_found", "Job not found")
			return nil, false
		}
		if !a.canAccessOwner(actor, j.OrgID, j.OwnerID) {
			writeError(w, r, http.StatusNotFound, "not_found", "Job not found")
			return nil, false
		}
		return j, true
	}
	// Restart fallback: the mirrored resource (no log/credentials).
	for _, rec := range a.store.Resources("rc8_jobs") {
		if fieldStr(rec, "job_id") == id &&
			(kindPrefix == "" || strings.HasPrefix(fieldStr(rec, "kind"), kindPrefix)) &&
			a.canAccessOwner(actor, rec.OrganizationID, rec.OwnerID) {
			return &rc8Job{
				ID: id, Kind: fieldStr(rec, "kind"), OwnerID: rec.OwnerID,
				OrgID: rec.OrganizationID, Status: fieldStr(rec, "status"),
				Stage: fieldStr(rec, "stage"), Percent: int(fieldInt(rec, "percent")),
				Stack: fieldStr(rec, "stack"), CatalogID: fieldStr(rec, "catalog_id"),
				AccessURL: fieldStr(rec, "access_url"), ProxyURL: fieldStr(rec, "proxy_url"),
				Port: int(fieldInt(rec, "port")), Error: fieldStr(rec, "error"),
				Health: fieldStr(rec, "health"), AccessReady: fieldBool(rec, "access_ready"),
				CreatedAt: rec.CreatedAt, UpdatedAt: rec.UpdatedAt,
			}, true
		}
	}
	writeError(w, r, http.StatusNotFound, "not_found", "Job not found")
	return nil, false
}

// --- catalog login hints / access type -----------------------------------------

// firstAdminRace is appended to hints for apps whose first visitor
// creates the admin/owner account: the port is public, so that
// first visit must be the owner's, immediately.
const firstAdminRace = " Create the admin/owner account immediately on first visit — until you do, anyone who reaches the access URL could claim the app."

func catalogLoginHint(id string) string {
	switch id {
	case "wordpress":
		return "Open the access URL and finish the WordPress setup wizard right away: choose a site title, then create the admin account with the username/password shown once." + firstAdminRace + " WordPress records this address as its Site URL; if you later put a domain in front, update Settings > General (WordPress Address / Site Address) to the domain."
	case "uptime-kuma":
		return "Open the access URL — on first visit Uptime Kuma asks you to create the admin account. Use the username/password shown once (or your own strong password) and save it." + firstAdminRace
	case "nextcloud":
		return "Open the access URL and sign in immediately with the admin username/password shown once, then change the password. The server IP/port is pre-trusted (trusted_domains/overwrite); if Nextcloud still warns about an untrusted domain, add this host:port under Settings > Administration > Overview / config trusted_domains."
	case "ghost":
		return "Open the access URL, then go to /ghost on that same address to create the owner account with the password shown once." + firstAdminRace
	case "matomo":
		return "Open the access URL and run the Matomo setup wizard right away. Database host is \"db\", database/user \"matomo\"; create the admin with the password shown once." + firstAdminRace
	case "phpmyadmin":
		return "Open the access URL and sign in with a MariaDB/MySQL username + password. For databases on this host set the Server field to host.docker.internal. The port is public — only strong database passwords protect it."
	case "n8n":
		return "Open the access URL — on first visit n8n asks you to create the owner account. Use the password shown once (or your own) and save it." + firstAdminRace
	case "vaultwarden":
		return "Open the access URL to create your vault account (sign-ups are disabled by default — enable them in /admin with the ADMIN_TOKEN password shown once, then disable them again). Put HTTPS in front (a domain + reverse proxy) before storing real passwords; the direct port is plain HTTP."
	case "nginx":
		return "Open the access URL — it serves the default Nginx page until you add your own content/config to the stack."
	case "mysql":
		return "No web UI: MySQL is bound to 127.0.0.1 on this server only. Connect from apps on this server or via an SSH tunnel with the username/password shown once (database \"app\")."
	case "postgresql":
		return "No web UI: PostgreSQL is bound to 127.0.0.1 on this server only. Connect from apps on this server or via an SSH tunnel with the username/password shown once (database \"app\")."
	case "redis":
		return "No web UI: Redis is bound to 127.0.0.1 on this server only. Connect with redis-cli -h 127.0.0.1 -p <port> and AUTH with the password shown once, or via an SSH tunnel."
	}
	return "Open the access URL and follow the app's first-run setup with the credentials shown once."
}

// catalogAccessType: http apps publish a direct public port
// (access_url http://<server-ip>:<port>/, /apps/<stack>/ secondary);
// tcp apps (databases/cache) stay localhost-only by design.
func catalogAccessType(id string) string {
	switch id {
	case "mysql", "postgresql", "redis":
		return "tcp"
	}
	return "http"
}

func (a *app) handleDockerCatalogRC8(w http.ResponseWriter, r *http.Request) {
	cw, out := runCaptured(a.handleDockerCatalog, w, r)
	if out == nil {
		flushCaptured(w, cw, out)
		return
	}
	for _, key := range []string{"data", "catalog"} {
		items, _ := out[key].([]any)
		for _, item := range items {
			m, _ := item.(map[string]any)
			if m == nil {
				continue
			}
			id, _ := m["id"].(string)
			m["login_hint"] = catalogLoginHint(id)
			m["access_type"] = catalogAccessType(id)
			if catalogAccessType(id) == "http" {
				m["access_note"] = "Choose HTTP (direct public port http://<panel-hostname-or-IP>:<port>/) or HTTPS (dedicated https://<panel-hostname-or-IP>:<port>/ proxy with a Let's Encrypt certificate for the hostname, or a clearly labelled self-signed certificate for an IP). Paste your own username/password and exactly that pair is used — app admin where the app supports it, otherwise a basic-auth prompt in front of the app; leave both blank and the panel generates one. Ports are opened in UFW; also allow them in your cloud provider firewall if you have one."
			} else {
				m["access_note"] = "Localhost-only service (no public web access). Connect from this server or via SSH tunnel."
			}
		}
	}
	flushCaptured(w, cw, out)
}

// --- nginx app proxy snippets ---------------------------------------------------

func (a *app) nginxAppsSnippetDir() string {
	if v := getenv("LIRA_NGINX_APPS_SNIPPET_DIR"); v != "" {
		return v
	}
	if a.prov != nil && a.prov.cfg.NginxAvailable != "" {
		return filepath.Join(filepath.Dir(a.prov.cfg.NginxAvailable), "snippets", "lirapanel-apps")
	}
	return "/etc/nginx/snippets/lirapanel-apps"
}

func (a *app) nginxAppsAuthDir() string {
	if v := getenv("LIRA_NGINX_APPS_AUTH_DIR"); v != "" {
		return v
	}
	if a.prov != nil && a.prov.cfg.NginxAvailable != "" {
		return filepath.Join(filepath.Dir(a.prov.cfg.NginxAvailable), "lirapanel-apps-auth")
	}
	return "/etc/nginx/lirapanel-apps-auth"
}

func appProxyURL(stack string) string { return "/apps/" + stack + "/" }

func (a *app) appSnippetPath(stack string) string {
	return filepath.Join(a.nginxAppsSnippetDir(), stack+".conf")
}
func (a *app) appHtpasswdPath(stack string) string {
	return filepath.Join(a.nginxAppsAuthDir(), stack+".htpasswd")
}

// appSnippet renders the secondary reverse-proxy location for one
// stack under /apps/<stack>/ on the panel vhosts (2087/2083 and
// panel domain). The primary access is the direct public port; the proxy
// remains for basic-auth users, but apps with absolute asset paths
// may not work fully under the sub-path.
func (a *app) appSnippet(stack string, port int, basicAuth bool) string {
	auth := ""
	if basicAuth {
		auth = fmt.Sprintf("        auth_basic \"LiraPanel app %s\";\n        auth_basic_user_file %s;\n",
			stack, a.appHtpasswdPath(stack))
	}
	return fmt.Sprintf(`# Managed by LiraPanel rc8 — Docker app %s. Do not edit manually.
location = /apps/%s {
    return 301 /apps/%s/;
}
location ^~ /apps/%s/ {
%s        proxy_pass http://127.0.0.1:%d/;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-Prefix /apps/%s;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 300s;
        client_max_body_size 100m;
}
`, stack, stack, stack, stack, auth, port, stack)
}

// ensurePanelVhostAppInclude inserts the snippets include into the
// panel vhosts that exist (2087/2083 installer vhosts +
// panel-domain vhost), inside the last server block (the HTTPS block when both
// HTTP redirect + HTTPS exist). Idempotent; never creates a vhost.
func (a *app) ensurePanelVhostAppInclude() (bool, error) {
	if a.prov == nil {
		return false, nil
	}
	include := "    include " + filepath.Join(a.nginxAppsSnippetDir(), "*.conf") + ";\n"
	changed := false
	for _, name := range []string{"lirapanel-panel", "lirapanel-panel-hostname.conf"} {
		path := filepath.Join(a.prov.cfg.NginxAvailable, name)
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		content := string(data)
		if strings.Contains(content, "snippets/lirapanel-apps") {
			continue
		}
		idx := strings.LastIndex(content, "\n    location / {")
		if idx < 0 {
			continue
		}
		content = content[:idx+1] + "    # LiraPanel rc8: Docker app reverse proxies (/apps/<stack>/)\n" +
			include + content[idx+1:]
		if err := writeFileAtomic(path, []byte(content), 0o644); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

// writeAppProxy writes/refreshes the snippet for a stack, ensures the
// panel vhost includes it, and reloads nginx (nginx -t first via
// reloadNginx). On reload failure the previous snippet is restored.
func (a *app) writeAppProxy(ctx context.Context, stack string, port int, basicAuth bool) error {
	if !stackNameRe.MatchString(stack) {
		return fmt.Errorf("invalid stack name %q", stack)
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("invalid app port %d", port)
	}
	if err := os.MkdirAll(a.nginxAppsSnippetDir(), 0o755); err != nil {
		return err
	}
	path := a.appSnippetPath(stack)
	prev, prevErr := os.ReadFile(path)
	if err := writeFileAtomic(path, []byte(a.appSnippet(stack, port, basicAuth)), 0o644); err != nil {
		return err
	}
	if _, err := a.ensurePanelVhostAppInclude(); err != nil {
		return err
	}
	if a.prov != nil {
		if err := a.prov.reloadNginx(ctx); err != nil {
			if prevErr == nil {
				_ = writeFileAtomic(path, prev, 0o644)
			} else {
				_ = os.Remove(path)
			}
			_ = a.prov.reloadNginx(ctx)
			return fmt.Errorf("nginx rejected the app proxy for %s (previous config restored): %w", stack, err)
		}
	}
	return nil
}

func (a *app) removeAppProxy(ctx context.Context, stack string) {
	if !stackNameRe.MatchString(stack) {
		return
	}
	_ = os.Remove(a.appSnippetPath(stack))
	_ = os.Remove(a.appHtpasswdPath(stack))
	a.removeAppDedicatedProxy(stack)
	if a.prov != nil {
		_ = a.prov.reloadNginx(ctx)
	}
}

// --- existing stack access detection (preserve public binds) -------------------

var composePortRe = regexp.MustCompile(`"?((?:\d{1,3}\.){3}\d{1,3}:)?(\d{2,5}):(\d{2,5})(?:/(?:tcp|udp))?"?`)

// stackComposeBind reads the panel compose file for a stack and
// reports the first published host port and whether it is bound
// publicly (no IP or 0.0.0.0) instead of localhost-only.
func stackComposeBind(stack string) (port int, public bool, found bool) {
	dir := filepath.Join(dockerStackRoot(), stack)
	for _, cand := range []string{"docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml"} {
		data, err := os.ReadFile(filepath.Join(dir, cand))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if !strings.HasPrefix(trimmed, "-") {
				continue
			}
			m := composePortRe.FindStringSubmatch(trimmed)
			if m == nil {
				continue
			}
			p, _ := strconv.Atoi(m[2])
			if p < 1 || p > 65535 {
				continue
			}
			ip := strings.TrimSuffix(m[1], ":")
			return p, ip == "" || ip == "0.0.0.0", true
		}
	}
	return 0, false, false
}

// stackAccessInfo computes access fields for a recorded stack
// without changing anything on disk (repairCatalogStackAccess does
// the migration before this is called on list/access/install paths).
// HTTP catalog apps: access_url is the direct public port
// http://<server-ip>:<port>/, proxy_url the secondary
// /apps/<stack>/ URL. health/access_ready say whether the app is
// actually answering yet ("starting" while it boots).
func (a *app) stackAccessInfo(rec Resource) map[string]any {
	name := fieldStr(rec, "name")
	catalogID := fieldStr(rec, "catalog_id")
	port := int(fieldInt(rec, "port"))
	bindPort, public, found := stackComposeBind(name)
	if found && bindPort > 0 {
		port = bindPort
	}
	health, ready := stackHealth(rec)
	info := map[string]any{
		"name": name, "catalog_id": catalogID, "port": port,
		// Not "status": stack-list merging must keep the
		// container-derived status (running/partial/stopped).
		"install_status": fieldStr(rec, "status"),
		"access_type":    catalogAccessType(catalogID),
		"login_hint":     catalogLoginHint(catalogID),
		"basic_auth":     fieldBool(rec, "basic_auth"),
		"public_bind":    public,
		"health":         health,
	}
	if u := fieldStr(rec, "basic_auth_user"); u != "" {
		info["basic_auth_user"] = u
	}
	if e := fieldStr(rec, "repair_error"); e != "" {
		info["repair_error"] = e
	}
	if e := fieldStr(rec, "ufw_error"); e != "" {
		info["ufw_error"] = e
	}
	scheme := fieldStr(rec, "scheme")
	if scheme != "https" {
		scheme = "http"
	}
	proxyPort := int(fieldInt(rec, "proxy_port"))
	info["scheme"] = scheme
	info["proxy_port"] = proxyPort
	if ct := fieldStr(rec, "cert_type"); ct != "" {
		info["cert_type"] = ct
	}
	if ck := fieldStr(rec, "credential_kind"); ck != "" {
		info["credential_kind"] = ck
	}
	if cs := fieldStr(rec, "credential_source"); cs != "" {
		info["credential_source"] = cs
	}
	if catalogAccessType(catalogID) == "http" && port > 0 && proxyPort > 0 {
		// rc23 dedicated proxy port (HTTPS, or HTTP gated by pasted
		// basic auth): the app itself stays on 127.0.0.1 and the
		// access URL is the proxy — root path preserved.
		accessURL := a.catalogAccessURL(scheme, proxyPort)
		if accessURL == "" {
			accessURL = fieldStr(rec, "access_url")
		}
		info["proxy_url"] = appProxyURL(name)
		info["local_url"] = fmt.Sprintf("http://127.0.0.1:%d/", port)
		info["access_url"] = accessURL
		info["url"] = accessURL
		info["dedicated_proxy"] = true
		note := "Opens at the " + strings.ToUpper(scheme) + " URL above (dedicated proxy port " + strconv.Itoa(proxyPort) + ", opened in UFW; also allow it in your cloud provider firewall if you have one). The app port itself is localhost-only."
		if scheme == "https" && fieldStr(rec, "cert_type") == "self-signed" {
			note += " Certificate is self-signed (no Let's Encrypt certificate for this hostname/IP), so the browser will warn once — that is expected; point the panel hostname DNS here and issue panel SSL for a trusted certificate."
		}
		if fieldBool(rec, "basic_auth") {
			note += " Your browser will ask for the pasted username/password before the app opens."
		}
		info["access_note"] = note
		info["access_ready"] = ready
	} else if catalogAccessType(catalogID) == "http" && port > 0 {
		info["proxy_url"] = appProxyURL(name)
		info["local_url"] = fmt.Sprintf("http://127.0.0.1:%d/", port)
		if public {
			if u := a.catalogPublicURL(port); u != "" {
				info["access_url"] = u
			} else {
				info["access_url"] = appProxyURL(name)
			}
			info["access_note"] = "Opens at the direct public port URL above — panel hostname when set, otherwise the server IP (opened in UFW; also allow it in your cloud provider firewall if you have one). Create the admin/owner account immediately if you have not yet. To switch this app to HTTPS or gate it with your own username/password, use its Access settings."
		} else {
			// Not yet migrated (demo mode, repair failed, or a
			// deliberate specific-address bind): report the proxy
			// honestly instead of a public URL that cannot work.
			info["access_url"] = appProxyURL(name)
			info["access_note"] = "This stack is still bound to localhost and reachable only via the secondary proxy URL, which breaks apps that use absolute asset paths (blank page). On the real server, opening the stack list migrates it to a direct public port automatically."
			ready = false
		}
		info["url"] = info["access_url"]
		info["access_ready"] = ready && public
	} else {
		info["access_url"] = ""
		info["proxy_url"] = ""
		if port > 0 {
			info["url"] = fmt.Sprintf("http://127.0.0.1:%d/", port)
			info["local_url"] = info["url"]
		} else {
			info["url"] = ""
		}
		info["access_ready"] = ready
		info["access_note"] = "Localhost-only service. Connect from this server or via SSH tunnel."
	}
	return info
}

func (a *app) stackRecord(name string) (Resource, bool) {
	for _, rec := range a.store.Resources("docker_stacks") {
		if fieldStr(rec, "name") == name {
			return rec, true
		}
	}
	return Resource{}, false
}

// handleDockerStacksRC8 enriches the rc6 stack list with access
// fields and lazily migrates recorded HTTP catalog stacks to direct
// public-port access (rc19 repair: localhost bind rewritten, compose
// up, UFW opened, access_url updated — data preserved). A stack
// already on a public bind (e.g. uptime-kuma fixed by hand) keeps
// its bind/port. Demo mode (prov nil) skips repair entirely.
func (a *app) handleDockerStacksRC8(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	cw, out := runCaptured(a.handleDockerStacksRC6, w, r)
	if out == nil {
		flushCaptured(w, cw, out)
		return
	}
	access := map[string]map[string]any{}
	for _, rec := range a.store.Resources("docker_stacks") {
		if !a.canAccessOwner(actor, rec.OrganizationID, rec.OwnerID) {
			continue
		}
		rec = a.repairCatalogStackAccess(r.Context(), rec)
		info := a.stackAccessInfo(rec)
		access[fieldStr(rec, "name")] = info
	}
	if data, ok := out["data"].(map[string]any); ok {
		if stacks, ok := data["stacks"].([]any); ok {
			for _, s := range stacks {
				m, _ := s.(map[string]any)
				if m == nil {
					continue
				}
				name, _ := m["name"].(string)
				if info, ok := access[name]; ok {
					for k, v := range info {
						m[k] = v
					}
				}
			}
		}
		data["access"] = access
	}
	flushCaptured(w, cw, out)
}

// --- Docker catalog install (async, live progress) ------------------------------

var rc8HealthCheck = func(ctx context.Context, port int, httpApp bool) error {
	timeout := 180 * time.Second
	if v := getenv("LIRA_RC8_HEALTH_TIMEOUT_MS"); v != "" {
		if ms, err := strconv.Atoi(v); err == nil && ms > 0 {
			timeout = time.Duration(ms) * time.Millisecond
		}
	}
	interval := 2 * time.Second
	if v := getenv("LIRA_RC8_HEALTH_INTERVAL_MS"); v != "" {
		if ms, err := strconv.Atoi(v); err == nil && ms > 0 {
			interval = time.Duration(ms) * time.Millisecond
		}
	}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		if httpApp {
			cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			req, _ := http.NewRequestWithContext(cctx, http.MethodGet,
				fmt.Sprintf("http://127.0.0.1:%d/", port), nil)
			client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			}}
			resp, err := client.Do(req)
			cancel()
			if err == nil {
				_ = resp.Body.Close()
				if resp.StatusCode < 500 {
					return nil
				}
				lastErr = fmt.Errorf("app answered HTTP %d", resp.StatusCode)
			} else {
				lastErr = err
			}
		} else {
			conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 3*time.Second)
			if err == nil {
				_ = conn.Close()
				return nil
			}
			lastErr = err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("health check on 127.0.0.1:%d did not pass within %s (last: %v) — the stack is kept; it may still be starting, check the stack logs",
				port, timeout.Round(time.Second), lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
}

func (a *app) handleDockerCatalogInstallRC8(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	var cat *catalogApp
	for _, c := range dockerCatalog() {
		if c.ID == id {
			cc := c
			cat = &cc
			break
		}
	}
	if cat == nil {
		writeError(w, r, http.StatusNotFound, "not_found", "Unknown catalog app "+id)
		return
	}
	body := readJSONBody(r)
	name := strings.ToLower(strings.TrimSpace(bodyStr(body, "name", "instance_name")))
	if name == "" {
		name = cat.ID + "-" + randomTokenHex(3)
	}
	if !stackNameRe.MatchString(name) {
		writeError(w, r, http.StatusBadRequest, "validation",
			"Instance name must be lowercase letters/numbers/-/_ (max 64 chars), e.g. my-"+cat.ID)
		return
	}
	// rc23: HTTP/HTTPS selection + optional pasted username/password.
	// Pasted credentials are used exactly; blank = generated.
	choice, cerr := parseDockerAccessChoice(body, cat.ID)
	if cerr != nil {
		writeError(w, r, http.StatusBadRequest, "validation", cerr.Error())
		return
	}
	a.rememberRequestHostname(r)
	// Existing stack of the same app owned by the caller (upgrade /
	// re-click): preserve its data/port and migrate it to direct
	// public-port access if it is still localhost-bound (rc19).
	if rec, ok := a.stackRecord(name); ok {
		if fieldStr(rec, "catalog_id") == cat.ID &&
			a.canAccessOwner(actor, rec.OrganizationID, rec.OwnerID) &&
			fieldStr(rec, "status") == "installing" && fieldStr(rec, "job_id") != "" {
			info := a.stackAccessInfo(rec)
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true, "job_id": fieldStr(rec, "job_id"), "status": "installing",
				"existing": true,
				"data": map[string]any{"name": name, "project": name, "catalog_id": cat.ID,
					"stack": publicResource(rec), "access": info, "job_id": fieldStr(rec, "job_id")},
				"access": info, "access_url": info["access_url"],
				"message": cat.Name + " stack " + name + " is already installing - watch its progress job.",
			})
			return
		}
		if fieldStr(rec, "catalog_id") == cat.ID &&
			a.canAccessOwner(actor, rec.OrganizationID, rec.OwnerID) &&
			fieldStr(rec, "status") == "failed" {
			writeError(w, r, http.StatusConflict, "conflict",
				"Stack "+name+" exists but its install failed - remove it first, then install again (its files were kept for inspection)")
			return
		}
		if fieldStr(rec, "catalog_id") == cat.ID &&
			a.canAccessOwner(actor, rec.OrganizationID, rec.OwnerID) {
			// rc23: re-clicking Install with HTTPS selected and/or
			// pasted credentials applies that access to the existing
			// stack (data preserved) instead of silently keeping the
			// old HTTP URL / system password.
			if (choice.Scheme == "https" || choice.Pasted) && a.prov != nil {
				info, aerr := a.applyDockerAccessChoice(r.Context(), rec, choice)
				if aerr != nil {
					writeError(w, r, http.StatusBadGateway, "provision_failed", aerr.Error())
					return
				}
				job := a.newRC8Job("docker_install", actor, name, cat.ID)
				accessURL, _ := info["access_url"].(string)
				proxyURL, _ := info["proxy_url"].(string)
				port, _ := info["port"].(int)
				health, _ := info["health"].(string)
				ready, _ := info["access_ready"].(bool)
				creds := map[string]any{}
				if choice.Pasted {
					creds = map[string]any{"username": choice.Username,
						"password_once": choice.Password, "port": port,
						"credential_source": "pasted", "credential_kind": "basic_auth"}
					info["username"] = choice.Username
					info["password_once"] = choice.Password
				}
				a.updateRC8Job(job, func(j *rc8Job) {
					j.Status, j.Stage, j.Percent = "done", "done", 100
					j.AccessURL, j.ProxyURL, j.Port = accessURL, proxyURL, port
					j.Health, j.AccessReady = health, ready
					j.LoginHint = catalogLoginHintFor(cat.ID, choice)
					j.Scheme = choice.Scheme
					j.ProxyPort, _ = info["proxy_port"].(int)
					j.Creds = creds
				})
				a.logRC8Job(job, "Stack "+name+" already exists — access updated to "+accessURL)
				writeJSON(w, http.StatusOK, map[string]any{
					"ok": true, "job_id": job.ID, "status": "done", "existing": true,
					"data": map[string]any{"name": name, "project": name, "catalog_id": cat.ID,
						"stack": publicResource(rec), "access": info, "job_id": job.ID},
					"access": info, "access_url": accessURL,
					"message": cat.Name + " stack " + name + " already exists; its data was kept and access is now " + accessURL,
				})
				return
			}
			rec = a.repairCatalogStackAccess(r.Context(), rec)
			info := a.stackAccessInfo(rec)
			job := a.newRC8Job("docker_install", actor, name, cat.ID)
			accessURL, _ := info["access_url"].(string)
			proxyURL, _ := info["proxy_url"].(string)
			port, _ := info["port"].(int)
			health, _ := info["health"].(string)
			ready, _ := info["access_ready"].(bool)
			a.updateRC8Job(job, func(j *rc8Job) {
				j.Status, j.Stage, j.Percent = "done", "done", 100
				j.AccessURL, j.ProxyURL, j.Port = accessURL, proxyURL, port
				j.Health, j.AccessReady = health, ready
				j.LoginHint = catalogLoginHint(cat.ID)
			})
			a.logRC8Job(job, "Stack "+name+" already exists — data/port preserved, access at "+accessURL)
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true, "job_id": job.ID, "status": "done", "existing": true,
				"data": map[string]any{"name": name, "project": name, "catalog_id": cat.ID,
					"stack": publicResource(rec), "access": info, "job_id": job.ID},
				"access": info, "access_url": accessURL,
				"message": cat.Name + " stack " + name + " already exists; its data was kept and access is at " + accessURL,
			})
			return
		}
		writeError(w, r, http.StatusConflict, "conflict",
			"A stack named "+name+" already exists — choose another instance name")
		return
	}
	if a.prov == nil {
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode",
			"Docker catalog installs need the real server install (demo mode)")
		return
	}
	if err := dockerAvailable(r.Context()); err != nil {
		writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
		return
	}
	compose := a.prov.composeArgv(r.Context())
	if compose == nil {
		writeError(w, r, http.StatusBadGateway, "provision_failed",
			"Docker Compose is not available (no `docker compose` plugin or docker-compose binary). Install docker-compose-plugin, then retry")
		return
	}
	port := a.freeCatalogPort()
	if port == 0 {
		writeError(w, r, http.StatusServiceUnavailable, "no_port", "Could not allocate a free port; try again")
		return
	}
	user := cat.Username
	pass := randomPassword()
	if choice.Pasted {
		// Exactly the pasted pair — no second system password.
		user, pass = choice.Username, choice.Password
	}
	dbPass := randomPassword()
	accessType := catalogAccessType(cat.ID)
	proxyPort := 0
	publicURL := ""
	if accessType == "http" {
		if choice.needsDedicatedProxy() {
			proxyPort = a.freeProxyPort(port)
			if proxyPort == 0 {
				writeError(w, r, http.StatusServiceUnavailable, "no_port", "Could not allocate a free proxy port; try again")
				return
			}
			publicURL = a.catalogAccessURL(choice.Scheme, proxyPort)
		} else {
			publicURL = a.catalogPublicURL(port)
		}
	}
	yaml := cat.compose(name, port, user, pass, dbPass, publicURL)
	if choice.needsDedicatedProxy() {
		// Behind the dedicated proxy the app itself is localhost-only,
		// so neither HTTPS nor pasted basic auth can be bypassed.
		yaml = localizeComposeBind(yaml, port, false)
	}
	if err := validateComposeYAML(yaml); err != nil {
		writeError(w, r, http.StatusInternalServerError, "catalog_invalid",
			"Generated compose file failed panel safety validation: "+err.Error())
		return
	}
	dir := filepath.Join(dockerStackRoot(), name)
	if _, err := os.Stat(dir); err == nil {
		writeError(w, r, http.StatusConflict, "conflict",
			"Stack directory "+name+" already exists — remove it first or choose another name")
		return
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		writeError(w, r, http.StatusInternalServerError, "provision_failed", err.Error())
		return
	}
	composeFile := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(composeFile, []byte(yaml), 0o600); err != nil {
		writeError(w, r, http.StatusInternalServerError, "provision_failed", err.Error())
		return
	}
	accessURL := ""
	proxyURL := ""
	if accessType == "http" {
		accessURL = publicURL
		if accessURL == "" {
			accessURL = appProxyURL(name)
		}
		proxyURL = appProxyURL(name)
	}
	rec := a.store.CreateResource("docker_stacks", Resource{
		OrganizationID: actor.OrganizationID, OwnerID: actor.ID,
		Fields: map[string]any{"name": name, "catalog_id": cat.ID,
			"port": int64(port), "status": "installing", "source": "catalog",
			"url": accessURL, "local_url": fmt.Sprintf("http://127.0.0.1:%d/", port),
			"access_url": accessURL, "proxy_url": proxyURL,
			"access_type": accessType, "login_hint": catalogLoginHintFor(cat.ID, choice),
			"public_bind": accessType == "http" && !choice.needsDedicatedProxy(),
			"scheme":      choice.Scheme, "proxy_port": int64(proxyPort),
			"credential_kind":   choice.Kind,
			"credential_source": map[bool]string{true: "pasted", false: "generated"}[choice.Pasted],
			"health":            "starting", "access_ready": false,
			"basic_auth": choice.BasicAuth, "basic_auth_user": map[bool]string{true: choice.Username, false: ""}[choice.BasicAuth],
			"job_id": ""},
	})
	job := a.newRC8Job("docker_install", actor, name, cat.ID)
	a.store.UpdateResource("docker_stacks", rec.ID, map[string]any{"job_id": job.ID})
	creds := map[string]any{"username": user, "password_once": pass, "port": port,
		"credential_kind":   choice.Kind,
		"credential_source": map[bool]string{true: "pasted", false: "generated"}[choice.Pasted]}
	if user == "" && !choice.Pasted {
		creds["password_once"] = ""
	}
	a.updateRC8Job(job, func(j *rc8Job) {
		j.Status, j.Stage, j.Percent = "pulling", "pulling", 5
		j.AccessURL, j.ProxyURL, j.Port = accessURL, proxyURL, port
		j.Health, j.AccessReady = "starting", false
		j.LoginHint = catalogLoginHintFor(cat.ID, choice)
		j.Scheme = choice.Scheme
		j.ProxyPort = proxyPort
		j.Creds = creds
	})
	accessURLField := accessURL
	if accessType != "http" {
		accessURLField = fmt.Sprintf("http://127.0.0.1:%d/", port)
	}
	access := map[string]any{
		"url": accessURLField, "access_url": accessURL,
		"local_url": fmt.Sprintf("http://127.0.0.1:%d/", port),
		"proxy_url": proxyURL, "username": user, "password_once": creds["password_once"],
		"port": port, "proxy_port": proxyPort, "scheme": choice.Scheme,
		"access_type": accessType, "login_hint": catalogLoginHintFor(cat.ID, choice),
		"credential_kind":   choice.Kind,
		"credential_source": creds["credential_source"],
		"basic_auth":        choice.BasicAuth,
		"public_bind":       accessType == "http" && !choice.needsDedicatedProxy(),
		"health":            "starting", "access_ready": false,
	}
	if accessType == "http" {
		access["note"] = "Installing in the background — watch the progress, then open " + accessURL +
			". " + catalogLoginHintFor(cat.ID, choice)
	} else {
		access["note"] = "Installing in the background. " + catalogLoginHintFor(cat.ID, choice)
	}
	go a.runDockerCatalogInstall(job, actor, cat, name, port, compose, composeFile, dir, rec.ID, choice, proxyPort)
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok": true, "job_id": job.ID, "status": "pulling", "percent": 5,
		"data": map[string]any{"name": name, "project": name, "catalog_id": cat.ID,
			"stack": publicResource(rec), "access": access, "job_id": job.ID,
			"status": "pulling", "percent": 5},
		"access": access, "access_url": accessURL,
		"message": "Installing " + cat.Name + " as stack " + name +
			" — live progress is available from the install job." +
			map[bool]string{true: " Your pasted username/password will be the access shown on the card.",
				false: " Save the generated password now; it is shown only to you."}[choice.Pasted],
	})
}

func (a *app) runDockerCatalogInstall(job *rc8Job, actor *User, cat *catalogApp,
	name string, port int, compose []string, composeFile, dir, recID string,
	choice dockerAccessChoice, proxyPort int) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	a.updateRC8Job(job, func(j *rc8Job) { j.cancel = cancel })
	defer cancel()
	base := append(append([]string{}, compose[1:]...),
		"-p", name, "-f", composeFile, "--project-directory", dir)
	classify := func(line string) {
		a.logRC8Job(job, line)
		lower := strings.ToLower(line)
		a.updateRC8Job(job, func(j *rc8Job) {
			switch {
			case strings.Contains(lower, "pull") || strings.Contains(lower, "download") ||
				strings.Contains(lower, "extract") || strings.Contains(lower, "waiting"):
				if j.Percent < 55 {
					j.Percent += 3
				}
				j.Status, j.Stage = "pulling", "pulling"
			case strings.Contains(lower, "creating") || strings.Contains(lower, "created") ||
				strings.Contains(lower, "network") || strings.Contains(lower, "volume"):
				if j.Percent < 70 {
					j.Percent = 70
				}
				j.Status, j.Stage = "creating", "creating"
			case strings.Contains(lower, "starting") || strings.Contains(lower, "started") ||
				strings.Contains(lower, "running") || strings.Contains(lower, "healthy"):
				if j.Percent < 85 {
					j.Percent = 85
				}
				j.Status, j.Stage = "starting", "starting"
			}
		})
	}
	a.logRC8Job(job, "Pulling images for "+cat.Name+" ("+cat.Image+")…")
	if err := rc8RunStreaming(ctx, nil, compose[0], append(append([]string{}, base...), "pull"), classify); err != nil {
		a.store.UpdateResource("docker_stacks", recID, map[string]any{"status": "failed"})
		a.job(actor.OrganizationID, "docker.catalog.install", name, "failed", err.Error())
		a.failRC8Job(job, fmt.Errorf("docker compose pull failed (files kept in %s for inspection): %w", dir, err))
		return
	}
	a.updateRC8Job(job, func(j *rc8Job) {
		j.Status, j.Stage = "creating", "creating"
		if j.Percent < 65 {
			j.Percent = 65
		}
	})
	a.logRC8Job(job, "Creating and starting containers…")
	if err := rc8RunStreaming(ctx, nil, compose[0], append(append([]string{}, base...), "up", "-d"), classify); err != nil {
		a.store.UpdateResource("docker_stacks", recID, map[string]any{"status": "failed"})
		a.job(actor.OrganizationID, "docker.catalog.install", name, "failed", err.Error())
		a.failRC8Job(job, fmt.Errorf("docker compose up failed (files kept in %s for inspection): %w", dir, err))
		return
	}
	// Public access (HTTP apps only): the compose file already
	// publishes the port on all interfaces; open it in UFW and keep
	// the /apps/<stack>/ proxy as a secondary URL. The stack may
	// have been removed while installing — do not resurrect it.
	if _, ok := a.store.Resource("docker_stacks", recID); !ok {
		a.failRC8Job(job, fmt.Errorf("stack %s was removed during install", name))
		return
	}
	if catalogAccessType(cat.ID) == "http" {
		// rc23: HTTPS / pasted-basic-auth installs publish through a
		// dedicated proxy port (app stays on 127.0.0.1); plain HTTP
		// keeps the direct public port. Hostname first, IP fallback.
		openPort := port
		accessURL := a.catalogPublicURL(port)
		if choice.needsDedicatedProxy() {
			openPort = proxyPort
			accessURL = a.catalogAccessURL(choice.Scheme, proxyPort)
			if choice.BasicAuth {
				if err := a.writeBasicAuthFile(name, choice.Username, choice.Password); err != nil {
					a.store.UpdateResource("docker_stacks", recID, map[string]any{"status": "failed"})
					a.failRC8Job(job, fmt.Errorf("could not set your pasted access credentials: %w", err))
					return
				}
				a.logRC8Job(job, "Your pasted username/password now gate the app (basic auth). No system password was created.")
			}
			certType, err := a.writeAppDedicatedProxy(ctx, name, port, proxyPort, choice.Scheme, choice.BasicAuth)
			if err != nil {
				// The chosen access URL would not work — fail
				// honestly instead of showing a dead link.
				a.store.UpdateResource("docker_stacks", recID, map[string]any{"status": "failed"})
				a.failRC8Job(job, fmt.Errorf("could not publish %s access at %s: %w", strings.ToUpper(choice.Scheme), accessURL, err))
				return
			}
			if certType != "" {
				a.store.UpdateResource("docker_stacks", recID, map[string]any{"cert_type": certType})
				if certType == "self-signed" {
					a.logRC8Job(job, "HTTPS certificate: self-signed (no Let's Encrypt certificate for this hostname/IP yet) — the browser will warn once; that is expected.")
				} else {
					a.logRC8Job(job, "HTTPS certificate: Let's Encrypt for "+a.appAccessHost()+".")
				}
			}
			a.updateRC8Job(job, func(j *rc8Job) { j.AccessURL = accessURL; j.CertType = certType })
		}
		if accessURL == "" {
			accessURL = appProxyURL(name)
		}
		a.logRC8Job(job, "Publishing access at "+accessURL+" ("+strings.ToUpper(choice.Scheme)+", port "+strconv.Itoa(openPort)+")…")
		if warn := a.ensureCatalogPortOpen(ctx, recID, openPort); warn != "" {
			a.logRC8Job(job, "WARNING: "+warn)
		} else {
			a.logRC8Job(job, "Firewall: port "+strconv.Itoa(openPort)+"/tcp opened in UFW.")
		}
		if err := a.writeAppProxy(ctx, name, port, choice.BasicAuth); err != nil {
			a.logRC8Job(job, "WARNING: secondary proxy "+appProxyURL(name)+" could not be written: "+err.Error()+
				" — the access URL "+accessURL+" still works")
		} else {
			a.logRC8Job(job, "Access ready: "+accessURL+" (secondary proxy "+appProxyURL(name)+")")
		}
	}
	a.updateRC8Job(job, func(j *rc8Job) {
		j.Status, j.Stage, j.Percent = "health", "health", 90
		j.Health, j.AccessReady = "starting", false
	})
	a.logRC8Job(job, fmt.Sprintf("Waiting for the app to answer on 127.0.0.1:%d…", port))
	if err := rc8HealthCheck(ctx, port, catalogAccessType(cat.ID) == "http"); err != nil {
		a.store.UpdateResource("docker_stacks", recID, map[string]any{
			"status": "running", "health": "timeout", "access_ready": false})
		a.job(actor.OrganizationID, "docker.catalog.install", name, "failed", err.Error())
		a.updateRC8Job(job, func(j *rc8Job) { j.Health = "timeout" })
		a.failRC8Job(job, err)
		return
	}
	if _, ok := a.store.Resource("docker_stacks", recID); !ok {
		a.removeAppProxy(context.Background(), name)
		a.failRC8Job(job, fmt.Errorf("stack %s was removed during install", name))
		return
	}
	a.store.UpdateResource("docker_stacks", recID, map[string]any{
		"status": "running", "health": "ok", "access_ready": true})
	a.job(actor.OrganizationID, "docker.catalog.install", name, "succeeded",
		cat.Name+" installed as stack "+name)
	a.logRC8Job(job, cat.Name+" is up. "+catalogLoginHintFor(cat.ID, choice))
	// Done only after the health check passed: access_ready is the
	// signal the UI uses to enable the Open button.
	a.updateRC8Job(job, func(j *rc8Job) {
		j.Status, j.Stage, j.Percent = "done", "done", 100
		j.Health, j.AccessReady = "ok", true
	})
}

func (a *app) handleDockerInstallJob(w http.ResponseWriter, r *http.Request) {
	job, ok := a.jobForActor(w, r, "docker_")
	if !ok {
		return
	}
	data := job.public(userFrom(r.Context()))
	writeJSON(w, http.StatusOK, map[string]any{"data": data, "job": data,
		"status": data["status"], "percent": data["percent"], "log": data["log"],
		"stack": data["stack"], "access_url": data["access_url"],
		"proxy_url": data["proxy_url"], "health": data["health"],
		"access_ready": data["access_ready"], "error": data["error"]})
}

// handleDockerStackRemoveRC8 wraps the rc6 remove action and also
// drops the public proxy + basic-auth files and cancels install jobs.
func (a *app) handleDockerStackRemoveRC8(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	cw, out := runCaptured(a.handleDockerStackActionRC6("remove"), w, r)
	if out != nil && cw.status == http.StatusOK {
		cancelRC8JobsForStack(name)
		a.removeAppProxy(r.Context(), name)
	}
	flushCaptured(w, cw, out)
}

// --- per-stack public access / basic auth ---------------------------------------

var basicAuthUserRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// stackForAccess resolves a stack record with owner isolation.
// Admins may also manage a panel stack that has no record yet
// (port parsed from its compose file).
func (a *app) stackForAccess(w http.ResponseWriter, r *http.Request) (Resource, bool) {
	actor := userFrom(r.Context())
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if !stackNameRe.MatchString(name) {
		writeError(w, r, http.StatusBadRequest, "validation", "Invalid stack name")
		return Resource{}, false
	}
	if rec, ok := a.stackRecord(name); ok {
		if !a.canAccessOwner(actor, rec.OrganizationID, rec.OwnerID) {
			writeError(w, r, http.StatusNotFound, "not_found", "Stack not found")
			return Resource{}, false
		}
		return rec, true
	}
	if actor.Role == RoleSuperAdmin {
		if port, _, found := stackComposeBind(name); found {
			return Resource{OrganizationID: actor.OrganizationID, OwnerID: actor.ID,
				Fields: map[string]any{"name": name, "port": int64(port),
					"catalog_id": "", "access_type": "http"}}, true
		}
	}
	writeError(w, r, http.StatusNotFound, "not_found", "Stack not found")
	return Resource{}, false
}

func (a *app) handleDockerStackAccessGet(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.stackForAccess(w, r)
	if !ok {
		return
	}
	// Access requested: migrate a localhost-bound HTTP catalog
	// stack to its direct public port first (rc19, data preserved).
	rec = a.repairCatalogStackAccess(r.Context(), rec)
	info := a.stackAccessInfo(rec)
	writeJSON(w, http.StatusOK, map[string]any{"data": info, "access": info})
}

func (a *app) handleDockerStackAccessSet(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.stackForAccess(w, r)
	if !ok {
		return
	}
	name := fieldStr(rec, "name")
	body := readJSONBody(r)
	// rc23: a scheme (and/or pasted credentials) switches the whole
	// access — HTTPS dedicated proxy and/or basic-auth gate — in
	// place, data preserved. Legacy basic-auth-only bodies (no
	// scheme) keep the old secondary-proxy behaviour below.
	if bodyStr(body, "scheme", "protocol", "access_scheme") != "" || bodyBool(body, "https", "use_https", "ssl") {
		if a.prov == nil {
			writeError(w, r, http.StatusServiceUnavailable, "demo_mode",
				"Changing app access needs the real server install (demo mode)")
			return
		}
		a.rememberRequestHostname(r)
		choice, cerr := parseDockerAccessChoice(body, fieldStr(rec, "catalog_id"))
		if cerr != nil {
			writeError(w, r, http.StatusBadRequest, "validation", cerr.Error())
			return
		}
		// Keep existing basic auth when switching scheme without
		// new credentials: htpasswd file stays, gate stays.
		if !choice.Pasted && fieldBool(rec, "basic_auth") {
			if _, err := os.Stat(a.appHtpasswdPath(name)); err == nil {
				choice.Pasted = true
				choice.BasicAuth = true
				choice.Username = fieldStr(rec, "basic_auth_user")
				choice.Password = "" // unknown; file already holds the hash
			}
		}
		info, aerr := a.applyDockerAccessChoice(r.Context(), rec, choice)
		if aerr != nil {
			writeError(w, r, http.StatusBadGateway, "provision_failed", aerr.Error())
			return
		}
		note, _ := info["note"].(string)
		if note == "" {
			note = "Access updated: " + info["access_url"].(string)
			info["note"] = note
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": info,
			"access": info, "message": note})
		return
	}
	rec = a.repairCatalogStackAccess(r.Context(), rec)
	info := a.stackAccessInfo(rec)
	if info["access_type"] != "http" {
		writeError(w, r, http.StatusBadRequest, "validation",
			"Basic auth applies to web (HTTP) apps only; this stack is a localhost-only service")
		return
	}
	port, _ := info["port"].(int)
	if port <= 0 {
		writeError(w, r, http.StatusConflict, "no_port", "Stack port is unknown — reinstall or check the stack compose file")
		return
	}
	user := bodyStr(body, "basic_auth_user", "username", "user")
	if user == "" {
		user = "admin"
	}
	if !basicAuthUserRe.MatchString(user) {
		writeError(w, r, http.StatusBadRequest, "validation",
			"basic_auth_user must be letters/numbers/._- (max 64 chars)")
		return
	}
	password := bodyStr(body, "password", "basic_auth_password")
	generated := ""
	if password == "" {
		password = randomPassword()
		generated = password
	}
	if len(password) < 8 || len(password) > 256 || strings.ContainsAny(password, "\r\n") {
		writeError(w, r, http.StatusBadRequest, "validation", "Password must be 8–256 characters")
		return
	}
	// openssl passwd -apr1 via stdin so the password never appears in argv/ps.
	out, err := rc8RunOutput(r.Context(), password+"\n", opensslBin(), "passwd", "-apr1", "-stdin")
	hash := strings.TrimSpace(out)
	if err != nil || !strings.HasPrefix(hash, "$apr1$") {
		writeError(w, r, http.StatusBadGateway, "provision_failed",
			"Could not hash the basic-auth password with openssl: "+strings.TrimSpace(out))
		return
	}
	if err := os.MkdirAll(a.nginxAppsAuthDir(), 0o755); err != nil {
		writeError(w, r, http.StatusInternalServerError, "provision_failed", err.Error())
		return
	}
	// 0644: nginx workers (www-data) must read it; it holds only an
	// apr1 hash, never the password.
	if err := writeFileAtomic(a.appHtpasswdPath(name), []byte(user+":"+hash+"\n"), 0o644); err != nil {
		writeError(w, r, http.StatusInternalServerError, "provision_failed", err.Error())
		return
	}
	if err := a.writeAppProxy(r.Context(), name, port, true); err != nil {
		_ = os.Remove(a.appHtpasswdPath(name))
		writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
		return
	}
	if rec.ID != "" {
		a.store.UpdateResource("docker_stacks", rec.ID, map[string]any{
			"basic_auth": true, "basic_auth_user": user})
	}
	access := a.stackAccessInfo(rec)
	access["basic_auth"] = true
	access["basic_auth_user"] = user
	access["password_once"] = generated
	note := "Basic auth is now required at the secondary proxy URL " + appProxyURL(name) + " (user " + user + ")."
	if generated != "" {
		note += " Save the generated password now — it is shown only once."
	}
	// Honest scope: basic auth lives in the nginx proxy only.
	if accessURL, _ := access["access_url"].(string); accessURL != "" && accessURL != appProxyURL(name) {
		note += " Important: basic auth protects only that proxy URL — the direct public port " + accessURL + " bypasses it. To gate the real access URL, switch this app to HTTPS (or HTTP + your own username/password) in its Access settings."
	}
	access["note"] = note
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": access,
		"access": access, "message": note})
}

func (a *app) handleDockerStackAccessDelete(w http.ResponseWriter, r *http.Request) {
	rec, ok := a.stackForAccess(w, r)
	if !ok {
		return
	}
	name := fieldStr(rec, "name")
	rec = a.repairCatalogStackAccess(r.Context(), rec)
	info := a.stackAccessInfo(rec)
	port, _ := info["port"].(int)
	_ = os.Remove(a.appHtpasswdPath(name))
	if info["access_type"] == "http" && port > 0 {
		if err := a.writeAppProxy(r.Context(), name, port, false); err != nil {
			writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
			return
		}
		// rc23: a dedicated proxy (HTTPS or gated HTTP) stays, just
		// without the basic-auth gate.
		if proxyPort := int(fieldInt(rec, "proxy_port")); proxyPort > 0 {
			scheme := fieldStr(rec, "scheme")
			if scheme != "https" {
				scheme = "http"
			}
			if _, err := a.writeAppDedicatedProxy(r.Context(), name, port, proxyPort, scheme, false); err != nil {
				writeError(w, r, http.StatusBadGateway, "provision_failed", err.Error())
				return
			}
		}
	}
	if rec.ID != "" {
		a.store.UpdateResource("docker_stacks", rec.ID, map[string]any{
			"basic_auth": false, "basic_auth_user": ""})
	}
	access := a.stackAccessInfo(rec)
	access["basic_auth"] = false
	access["basic_auth_user"] = ""
	access["note"] = "Basic auth removed. The app's own login (if any) still applies at its access URL."
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": access,
		"access": access, "message": "Basic auth removed for " + name + "."})
}

// --- BIND9 ----------------------------------------------------------------------

func bindConfDir() string { return envOr("LIRA_BIND_CONF_DIR", currentOSInfo().BindConfDir) }

// bindLocalConfPath is the file that includes LiraPanel zones:
// /etc/bind/named.conf.local on Debian/Ubuntu, /etc/named.conf on EL.
func bindLocalConfPath() string {
	if currentOSInfo().isEL() {
		return filepath.Join(bindConfDir(), "named.conf")
	}
	return filepath.Join(bindConfDir(), "named.conf.local")
}

func (a *app) bindDir() string {
	if a.prov != nil {
		return a.prov.v4().BindDir
	}
	return envOr("LIRA_BIND_DIR", defaultBindDir())
}

func (a *app) systemctlBin() string {
	if a.prov != nil && a.prov.cfg.SystemctlBin != "" {
		return a.prov.cfg.SystemctlBin
	}
	return envOr("LIRA_SYSTEMCTL_BIN", "systemctl")
}

// bindUnit resolves the systemd unit name (bind9 on Ubuntu, named on
// some distros) by asking systemctl; defaults to bind9.
func (a *app) bindUnit(ctx context.Context) string {
	if v := getenv("LIRA_BIND_UNIT"); v != "" {
		return v
	}
	for _, unit := range []string{currentOSInfo().BindUnit, "bind9", "named"} {
		out, err := rc8RunOutput(ctx, "", a.systemctlBin(), "cat", unit)
		if err == nil && strings.TrimSpace(out) != "" {
			return unit
		}
	}
	return currentOSInfo().BindUnit
}

func (a *app) bindInstalled() bool {
	if _, err := exec.LookPath(namedBin()); err == nil {
		return true
	}
	for _, p := range []string{"/usr/sbin/named", filepath.Join(bindConfDir(), "named.conf")} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

func (a *app) serviceState(ctx context.Context, unit string) (active, enabled bool) {
	out, err := rc8RunOutput(ctx, "", a.systemctlBin(), "is-active", unit)
	active = err == nil && strings.TrimSpace(out) == "active"
	out, err = rc8RunOutput(ctx, "", a.systemctlBin(), "is-enabled", unit)
	enabled = err == nil && strings.TrimSpace(out) == "enabled"
	return active, enabled
}

// ensureBindWiring makes sure the provisioner zone include
// (named.conf.lirapanel, written by SyncZone) and the installer
// placeholder (zones.conf) are both included from named.conf.local,
// creating placeholders so BIND never fails on a missing include.
// Existing zone files are never touched.
func (a *app) ensureBindWiring() error {
	dir := a.bindDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, name := range []string{"named.conf.lirapanel", "zones.conf"} {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); os.IsNotExist(err) {
			if err := writeFileAtomic(p, []byte("// Managed by LiraPanel — BIND zone includes.\n"), 0o644); err != nil {
				return err
			}
		}
	}
	local := bindLocalConfPath()
	data, err := os.ReadFile(local)
	if err != nil {
		if os.IsNotExist(err) {
			// Debian/Ubuntu named.conf includes named.conf.local;
			// creating it is safe when the conf dir exists. On EL
			// named.conf itself must exist (BIND installed).
			if _, derr := os.Stat(bindConfDir()); derr != nil {
				return nil // BIND not installed; nothing to wire
			}
			data = []byte("// Managed by LiraPanel (rc8) — local zones.\n")
		} else {
			return err
		}
	}
	content := string(data)
	changed := false
	for _, name := range []string{"named.conf.lirapanel", "zones.conf"} {
		inc := "include \"" + filepath.Join(dir, name) + "\";"
		if !strings.Contains(content, inc) {
			content += "\n// LiraPanel zones (rc8)\n" + inc + "\n"
			changed = true
		}
	}
	if changed {
		return writeFileAtomic(local, []byte(content), 0o644)
	}
	return nil
}

func (a *app) bindInfo(ctx context.Context, actor *User) map[string]any {
	installed := a.bindInstalled()
	unit := a.bindUnit(ctx)
	active, enabled := false, false
	version := ""
	if installed {
		active, enabled = a.serviceState(ctx, unit)
		if out, err := rc8RunOutput(ctx, "", namedBin(), "-v"); err == nil {
			version = strings.TrimSpace(strings.Split(out, "\n")[0])
		}
	}
	zoneCount := 0
	if actor.Role == RoleSuperAdmin {
		zoneCount = len(a.store.Resources("dns_zones"))
	} else {
		zoneCount = len(a.visibleResources(actor, "dns_zones"))
	}
	ip := a.serverIPRC6()
	host := a.store.Setting("panel_hostname")
	nsBase := host
	if nsBase == "" {
		nsBase = "your-domain.com"
	}
	ns1, ns2 := "ns1."+nsBase, "ns2."+nsBase
	includePresent := false
	if data, err := os.ReadFile(bindLocalConfPath()); err == nil {
		includePresent = strings.Contains(string(data), "named.conf.lirapanel")
	}
	note := "BIND answers authoritatively for zones created in this panel once your registrar delegates the domain: set the domain's nameservers to " +
		ns1 + " and " + ns2 + ", and add glue (host) records for both pointing to " + ip +
		". Until delegation propagates, public resolvers will not query this server. Port 53 tcp+udp must be open in the provider firewall too."
	if !installed {
		note = "BIND is not installed yet. Re-run the installer (BIND is installed by default; --without-dns opts out), then delegate NS/glue at your registrar. " + note
	} else if !active {
		note = "BIND is installed but not running — start it above (check for a port-53 conflict with systemd-resolved: ss -lunp | grep :53). " + note
	}
	return map[string]any{
		"installed": installed, "active": active, "enabled": enabled,
		"unit": unit, "version": version, "zone_count": zoneCount,
		"server_ip": ip, "nameservers": []string{ns1, ns2},
		"include_present": includePresent,
		"instructions": []string{
			"At your registrar, create glue/host records: " + ns1 + " -> " + ip + " and " + ns2 + " -> " + ip + ".",
			"Set the domain's nameservers to " + ns1 + " and " + ns2 + ".",
			"Create the DNS zone + records in this panel (default records are added with each website).",
			"Wait for delegation/propagation, then verify: dig @" + ip + " your-domain.com A",
			"Open 53/tcp + 53/udp in the cloud provider firewall as well as the server firewall ("+currentOSInfo().Firewall+").",
		},
		"note": note,
	}
}

func (a *app) handleBindStatus(w http.ResponseWriter, r *http.Request) {
	info := a.bindInfo(r.Context(), userFrom(r.Context()))
	writeJSON(w, http.StatusOK, map[string]any{"data": info,
		"installed": info["installed"], "active": info["active"],
		"enabled": info["enabled"], "version": info["version"],
		"zone_count": info["zone_count"], "note": info["note"]})
}

func (a *app) handleBindAction(w http.ResponseWriter, r *http.Request) {
	action := strings.ToLower(strings.TrimSpace(r.PathValue("action")))
	switch action {
	case "start", "stop", "restart", "enable":
	default:
		writeError(w, r, http.StatusBadRequest, "validation",
			"action must be one of: start, stop, restart, enable")
		return
	}
	if a.prov == nil {
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode",
			"BIND9 control needs the real server install (demo mode)")
		return
	}
	if !a.bindInstalled() {
		writeError(w, r, http.StatusConflict, "not_installed",
			"BIND9 is not installed on this server. Re-run: curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- (BIND9 is default in rc8; --without-dns opts out)")
		return
	}
	if action != "stop" {
		if err := a.ensureBindWiring(); err != nil {
			writeError(w, r, http.StatusInternalServerError, "provision_failed",
				"Could not wire BIND zone includes: "+err.Error())
			return
		}
	}
	unit := a.bindUnit(r.Context())
	args := []string{action, unit}
	if action == "enable" {
		args = []string{"enable", "--now", unit}
	}
	out, err := rc8RunOutput(r.Context(), "", a.systemctlBin(), args...)
	if err != nil {
		hint := ""
		if action == "start" || action == "restart" || action == "enable" {
			hint = " Check for a port-53 conflict (systemd-resolved stub listener): ss -lunp | grep :53 ; journalctl -u " + unit + " -n 50"
		}
		writeError(w, r, http.StatusBadGateway, "provision_failed",
			"systemctl "+strings.Join(args, " ")+" failed: "+strings.TrimSpace(out)+hint)
		return
	}
	a.job(userFrom(r.Context()).OrganizationID, "dns.bind."+action, unit, "succeeded",
		"BIND9 "+action+" done")
	info := a.bindInfo(r.Context(), userFrom(r.Context()))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": info,
		"message": "BIND9 (" + unit + ") " + action + " done."})
}

// handleDNSZoneMutationRC8 wraps zone/record mutations: after a
// successful change it repairs the BIND include wiring and reloads
// BIND when it is running, so zones created in the panel are served
// without a manual named.conf edit.
func (a *app) handleDNSZoneMutationRC8(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cw, out := runCaptured(next, w, r)
		if out != nil && cw.status >= 200 && cw.status < 300 && a.prov != nil && a.bindInstalled() {
			if err := a.ensureBindWiring(); err == nil {
				unit := a.bindUnit(r.Context())
				if active, _ := a.serviceState(r.Context(), unit); active {
					// rndc reload when available, else systemctl reload.
					if bin, err := exec.LookPath(a.prov.v4().RndcBin); err == nil {
						_, _ = rc8RunOutput(r.Context(), "", bin, "reload")
					} else {
						_, _ = rc8RunOutput(r.Context(), "", a.systemctlBin(), "reload", unit)
					}
				}
			}
		}
		flushCaptured(w, cw, out)
	}
}

// --- PHP manager ------------------------------------------------------------------

var phpManagerVersions = []string{"8.1", "8.2", "8.3", "8.4", "8.5"}

// phpManagerExtensions is the full selectable catalogue (rc20):
// every common apt/PECL extension the ondrej/php + Ubuntu repos ship
// as phpX.Y-<ext>. Users pick enable/disable; admins install/rebuild.
var phpManagerExtensions = []string{
	"apcu", "bcmath", "bz2", "curl", "exif", "fileinfo", "gd",
	"gettext", "gmp", "igbinary", "imagick", "imap", "intl", "ldap",
	"mbstring", "memcached", "mongodb", "msgpack", "mysql", "opcache",
	"pgsql", "redis", "soap", "sqlite3", "ssh2", "sysvmsg", "sysvsem",
	"sysvshm", "tidy", "uuid", "xml", "xsl", "yaml", "zip",
	"amqp", "ds", "event", "gnupg", "http", "mailparse", "maxminddb",
	"protobuf", "rdkafka", "swoole", "xdebug", "zmq",
}

// phpExtMeta: description + category shown in the PHP manager.
var phpExtMeta = map[string][2]string{
	"apcu":      {"In-memory user cache (APC user cache) for opcode-cache-backed key/value storage.", "Cache"},
	"bcmath":    {"Arbitrary-precision mathematics for exact decimal calculations.", "Math"},
	"bz2":       {"Read and write bzip2-compressed files.", "Compression"},
	"curl":      {"HTTP/HTTPS client for API calls and remote requests (libcurl).", "Network"},
	"exif":      {"Read EXIF metadata from JPEG/TIFF images.", "Images"},
	"fileinfo":  {"Detect file MIME types from file contents.", "Files"},
	"gd":        {"Image creation and manipulation (resize, crop, thumbnails).", "Images"},
	"gettext":   {"Native-language translation support via GNU gettext.", "International"},
	"gmp":       {"GNU Multiple Precision arithmetic for very large numbers.", "Math"},
	"igbinary":  {"Fast binary serializer, often used with Redis/Memcached.", "Serialization"},
	"imagick":   {"ImageMagick bindings for advanced image processing.", "Images"},
	"imap":      {"Access mailboxes over IMAP/POP3/NNTP.", "Mail"},
	"intl":      {"Internationalization: locale-aware formatting, collation and transliteration (ICU).", "International"},
	"ldap":      {"LDAP directory access for authentication and address books.", "Directory"},
	"mbstring":  {"Multibyte-safe string functions for UTF-8 and other encodings.", "Text"},
	"memcached": {"Memcached client for distributed in-memory caching.", "Cache"},
	"mongodb":   {"MongoDB database driver.", "Database"},
	"msgpack":   {"MessagePack binary serialization format.", "Serialization"},
	"mysql":     {"MySQL/MariaDB support: mysqli + PDO MySQL (mysqlnd).", "Database"},
	"opcache":   {"Zend OPcache bytecode cache — strongly recommended for performance.", "Performance"},
	"pgsql":     {"PostgreSQL support: pgsql + PDO PostgreSQL.", "Database"},
	"redis":     {"Redis client for cache, queues and sessions.", "Cache"},
	"soap":      {"SOAP web-services client and server.", "Network"},
	"sqlite3":   {"SQLite3 embedded database + PDO SQLite.", "Database"},
	"ssh2":      {"SSH2 client: remote shell, SCP and SFTP.", "Network"},
	"sysvmsg":   {"System V message queues for inter-process communication.", "System"},
	"sysvsem":   {"System V semaphores for process synchronization.", "System"},
	"sysvshm":   {"System V shared memory segments.", "System"},
	"tidy":      {"Clean up and repair HTML/XML documents (HTML Tidy).", "Text"},
	"uuid":      {"Generate and parse UUIDs (libuuid).", "Utility"},
	"xml":       {"XML parsing: DOM, SimpleXML, XMLReader/Writer.", "Text"},
	"xsl":       {"XSLT transformations of XML documents.", "Text"},
	"yaml":      {"Parse and emit YAML data.", "Serialization"},
	"zip":       {"Read and write ZIP archives.", "Compression"},
	"amqp":      {"AMQP messaging client (RabbitMQ).", "Messaging"},
	"ds":        {"Efficient data structures: Vector, Map, Set, Stack, Queue.", "Utility"},
	"event":     {"Event-driven I/O with libevent (async sockets/timers).", "Network"},
	"gnupg":     {"GnuPG encryption, decryption and signing.", "Security"},
	"http":      {"Extended HTTP client/server helpers (PECL http, needs raphf/propro).", "Network"},
	"mailparse": {"Parse email messages and MIME parts.", "Mail"},
	"maxminddb": {"Read MaxMind DB files (GeoIP2 lookups).", "Utility"},
	"protobuf":  {"Protocol Buffers serialization (Google).", "Serialization"},
	"rdkafka":   {"Apache Kafka producer/consumer client (librdkafka).", "Messaging"},
	"swoole":    {"Async/coroutine networking engine for high-performance servers.", "Performance"},
	"xdebug":    {"Debugger and profiler — development only, slows production sites.", "Development"},
	"zmq":       {"ZeroMQ messaging library bindings.", "Messaging"},
}

func phpExtDescription(ext string) string {
	if m, ok := phpExtMeta[ext]; ok {
		return m[0]
	}
	return "PHP extension " + ext + "."
}

func phpExtCategory(ext string) string {
	if m, ok := phpExtMeta[ext]; ok {
		return m[1]
	}
	return "Other"
}

// phpExtPackage maps an extension to its apt package suffix.
func phpExtPackage(ext string) string {
	switch ext {
	case "exif", "fileinfo", "gettext", "sysvmsg", "sysvsem", "sysvshm":
		return "common" // shipped in phpX.Y-common, no separate package
	}
	return ext
}

// phpExtIniNames maps an extension to its phpenmod module names.
func phpExtIniNames(ext string) []string {
	switch ext {
	case "mysql":
		return []string{"mysqlnd", "mysqli", "pdo_mysql"}
	case "pgsql":
		return []string{"pgsql", "pdo_pgsql"}
	case "sqlite3":
		return []string{"sqlite3", "pdo_sqlite"}
	case "xml":
		return []string{"xml", "dom", "simplexml", "xmlreader", "xmlwriter"}
	case "opcache":
		return []string{"opcache"}
	case "http":
		return []string{"raphf", "propro", "http"}
	}
	return []string{ext}
}

func validPHPManagerVersion(v string) bool {
	for _, x := range phpManagerVersions {
		if x == v {
			return true
		}
	}
	return false
}
func validPHPManagerExt(ext string) bool {
	for _, x := range phpManagerExtensions {
		if x == ext {
			return true
		}
	}
	return false
}

func (a *app) phpEtcRootRC8() string {
	if a.prov != nil {
		return a.prov.phpEtcRoot()
	}
	return envOr("LIRA_PHP_ETC_ROOT", "/etc/php")
}

func (a *app) phpVersionInstalledRC8(v string) bool {
	if _, err := os.Stat(filepath.Join(a.phpEtcRootRC8(), v, "fpm")); err == nil {
		return true
	}
	if _, err := exec.LookPath("php-fpm" + v); err == nil {
		return true
	}
	return false
}

// phpExtState reports installed/enabled from the on-disk ini layout
// (mods-available = installed, fpm/conf.d = enabled for FPM), with a
// dpkg fallback for the package.
func (a *app) phpExtState(v, ext string) (installed, enabled bool) {
	root := filepath.Join(a.phpEtcRootRC8(), v)
	names := phpExtIniNames(ext)
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(root, "mods-available", name+".ini")); err == nil {
			installed = true
		}
		for _, sub := range []string{"fpm/conf.d", "cli/conf.d"} {
			entries, err := os.ReadDir(filepath.Join(root, sub))
			if err != nil {
				continue
			}
			for _, e := range entries {
				base := strings.TrimSuffix(e.Name(), ".ini")
				if i := strings.Index(base, "-"); i > 0 && i <= 3 {
					base = base[i+1:]
				}
				if base == name {
					enabled = true
					installed = true
				}
			}
		}
	}
	if !installed {
		pkg := currentOSInfo().phpPackageName(v, ext)
		if currentOSInfo().isEL() {
			if _, err := rc8RunOutput(context.Background(), "", envOr("LIRA_RPM_BIN", "rpm"), "-q", pkg); err == nil {
				installed = true
			}
		} else {
			out, err := rc8RunOutput(context.Background(), "", dpkgQueryBin(),
				"-W", "-f=${Status}", pkg)
			if err == nil && strings.TrimSpace(out) == "install ok installed" {
				installed = true
			}
		}
	}
	return installed, enabled
}

func (a *app) handlePHPManager(w http.ResponseWriter, r *http.Request) {
	versions := []map[string]any{}
	for _, v := range phpManagerVersions {
		installed := a.phpVersionInstalledRC8(v)
		fpmActive := false
		if installed {
			fpmActive, _ = a.serviceState(r.Context(), currentOSInfo().phpServiceName(v))
		}
		exts := []map[string]any{}
		for _, ext := range phpManagerExtensions {
			ei, ee := false, false
			if installed {
				ei, ee = a.phpExtState(v, ext)
			}
			exts = append(exts, map[string]any{"name": ext, "installed": ei, "enabled": ee,
				"description": phpExtDescription(ext), "category": phpExtCategory(ext),
				"package": currentOSInfo().phpPackageName(v, ext)})
		}
		versions = append(versions, map[string]any{
			"version": v, "installed": installed, "fpm_active": fpmActive,
			"fpm_service": currentOSInfo().phpServiceName(v),
			"socket":      currentOSInfo().phpSocketPath(v),
			"extensions":  exts, "installable": true,
			"default": a.prov != nil && v == a.prov.defaultPHPVersion(),
		})
	}
	note := phpManagerNote()
	if a.prov == nil {
		note = "Demo mode: detection ran on the panel host; installing needs the real server install. " + note
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data":     map[string]any{"versions": versions, "note": note},
		"versions": versions, "note": note})
}

// ondrejPPAPresent checks apt sources for the ondrej/php PPA.
func ondrejPPAPresent() bool {
	dir := envOr("LIRA_APT_SOURCES_DIR", "/etc/apt/sources.list.d")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if strings.Contains(strings.ToLower(e.Name()), "ondrej") {
			return true
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err == nil && strings.Contains(string(data), "ondrej") {
			return true
		}
	}
	return false
}

func dnfBin() string { return envOr("LIRA_DNF_BIN", "dnf") }

// phpManagerNote explains the OS-correct PHP repo honestly.
func phpManagerNote() string {
	info := currentOSInfo()
	switch {
	case info.isEL():
		return "Install adds PHP-FPM + CLI + common extensions from Remi (php82/php83/php84) via dnf. Extension install uses dnf; enable/disable edits the Remi php.d ini files and restarts that version's FPM (php83-php-fpm style units). Rebuild restarts FPM and reloads nginx."
	case info.ID == "debian":
		return "Install adds PHP-FPM + CLI + common extensions from apt. Versions Debian does not ship come from packages.sury.org (never the Ubuntu PPA), added only when you install such a version. Extension enable/disable uses phpenmod/phpdismod and restarts that version's FPM. Rebuild restarts FPM and reloads nginx."
	default:
		return "Install adds PHP-FPM + CLI + common extensions from apt. Versions other than the Ubuntu default come from the ondrej/php PPA, added only when you install such a version. Extension enable/disable uses phpenmod/phpdismod and restarts that version's FPM. Rebuild restarts FPM and reloads nginx."
	}
}

var aptEnv = []string{"DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_MODE=a"}

// runPHPJobStep streams one command into the job log.
func (a *app) runPHPJobStep(ctx context.Context, job *rc8Job, name string, args ...string) error {
	a.logRC8Job(job, "$ "+filepath.Base(name)+" "+strings.Join(args, " "))
	return rc8RunStreaming(ctx, aptEnv, name, args, func(line string) {
		a.logRC8Job(job, line)
	})
}

func (a *app) startPHPJob(w http.ResponseWriter, r *http.Request, kind, stage string,
	work func(ctx context.Context, job *rc8Job) error) {
	actor := userFrom(r.Context())
	if a.prov == nil {
		writeError(w, r, http.StatusServiceUnavailable, "demo_mode",
			"PHP manager actions need the real server install (demo mode)")
		return
	}
	job := a.newRC8Job(kind, actor, "", "")
	a.updateRC8Job(job, func(j *rc8Job) {
		j.Status, j.Stage, j.Percent = "running", stage, 5
	})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		a.updateRC8Job(job, func(j *rc8Job) { j.cancel = cancel })
		defer cancel()
		if err := work(ctx, job); err != nil {
			a.job(actor.OrganizationID, kind, stage, "failed", err.Error())
			a.failRC8Job(job, err)
			return
		}
		a.job(actor.OrganizationID, kind, stage, "succeeded", stage+" done")
		a.updateRC8Job(job, func(j *rc8Job) {
			j.Status, j.Stage, j.Percent = "done", "done", 100
		})
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "job_id": job.ID,
		"status": "running", "data": map[string]any{"job_id": job.ID, "status": "running"},
		"message": stage + " started — live progress is available from the PHP job."})
}

func (a *app) handlePHPVersionInstall(w http.ResponseWriter, r *http.Request) {
	v := strings.TrimSpace(r.PathValue("v"))
	if !validPHPManagerVersion(v) {
		writeError(w, r, http.StatusBadRequest, "validation",
			"version must be one of: "+strings.Join(phpManagerVersions, ", "))
		return
	}
	a.startPHPJob(w, r, "php_install", "install-php-"+v, func(ctx context.Context, job *rc8Job) error {
		info := currentOSInfo()
		svc := info.phpServiceName(v)
		if info.isEL() {
			// EL: Remi SCL packages via dnf. EPEL+Remi are enabled by
			// the installer; re-assert Remi here so a panel-only PHP
			// install still works, warn-only if already present.
			a.logRC8Job(job, "Installing PHP "+v+" from Remi via dnf ("+svc+").")
			a.updateRC8Job(job, func(j *rc8Job) { j.Percent = 15 })
			major := majorVersion(info.VersionID)
			if major == "" {
				major = "9"
			}
			if err := a.runPHPJobStep(ctx, job, dnfBin(), "install", "-y", "epel-release",
				"https://rpms.remirepo.net/enterprise/remi-release-"+major+".rpm"); err != nil {
				a.logRC8Job(job, "EPEL/Remi enable step reported: "+err.Error()+" — continuing (repos may already be enabled).")
			}
			pkgs := []string{"install", "-y"}
			for _, ext := range []string{"fpm", "cli", "common", "mysql", "curl", "gd", "mbstring", "xml", "zip", "intl", "bcmath", "sqlite3", "opcache"} {
				pkgs = append(pkgs, info.phpPackageName(v, ext))
			}
			a.updateRC8Job(job, func(j *rc8Job) { j.Percent = 40 })
			if err := a.runPHPJobStep(ctx, job, dnfBin(), pkgs...); err != nil {
				return err
			}
			for _, ext := range []string{"imagick", "redis"} {
				pkg := info.phpPackageName(v, ext)
				a.logRC8Job(job, "Trying optional extension "+pkg+"…")
				if err := a.runPHPJobStep(ctx, job, dnfBin(), "install", "-y", pkg); err != nil {
					a.logRC8Job(job, "Optional "+pkg+" not installed ("+err.Error()+") — install it later from the extension list.")
				}
			}
			a.updateRC8Job(job, func(j *rc8Job) { j.Percent = 85 })
			if err := a.runPHPJobStep(ctx, job, a.systemctlBin(), "enable", "--now", svc); err != nil {
				return err
			}
			a.logRC8Job(job, "PHP "+v+" installed and "+svc+" enabled. Re-run install.sh --with-php"+strings.ReplaceAll(v, ".", "")+" once to create the /etc/php/"+v+" compatibility layout if this version was not in the original install.")
			return nil
		}
		// Debian/Ubuntu: apt, with the OS-correct third-party repo only
		// when the distro does not ship this version. ondrej is
		// Ubuntu-only; sury is Debian-only. Never cross them.
		switch info.phpRepoPlan(v) {
		case "ondrej":
			if !ondrejPPAPresent() {
				a.logRC8Job(job, "PHP "+v+" is not in the Ubuntu repos — adding the ondrej/php PPA (trust decision, see panel note).")
				a.updateRC8Job(job, func(j *rc8Job) { j.Percent = 10 })
				if err := a.runPHPJobStep(ctx, job, aptBin(), "update"); err != nil {
					return err
				}
				if err := a.runPHPJobStep(ctx, job, aptBin(), "install", "-y",
					"software-properties-common", "ca-certificates"); err != nil {
					return err
				}
				if err := a.runPHPJobStep(ctx, job, addAptRepoBin(), "-y", "ppa:ondrej/php"); err != nil {
					return err
				}
			}
		case "sury":
			a.logRC8Job(job, "PHP "+v+" is not in the Debian repos — adding packages.sury.org (trust decision, see panel note).")
			a.updateRC8Job(job, func(j *rc8Job) { j.Percent = 10 })
			codename := envOr("LIRA_OS_CODENAME", map[string]string{"11": "bullseye", "12": "bookworm", "13": "trixie"}[majorVersion(info.VersionID)])
			steps := [][]string{
				{aptBin(), "update"},
				{aptBin(), "install", "-y", "ca-certificates", "curl", "gnupg"},
				{"curl", "-fsSL", "https://packages.sury.org/php/apt.gpg", "-o", "/usr/share/keyrings/deb.sury.org-php.gpg"},
			}
			for _, step := range steps {
				if err := a.runPHPJobStep(ctx, job, step[0], step[1:]...); err != nil {
					return err
				}
			}
			list := "deb [signed-by=/usr/share/keyrings/deb.sury.org-php.gpg] https://packages.sury.org/php/ " + codename + " main\n"
			if err := os.WriteFile("/etc/apt/sources.list.d/php.list", []byte(list), 0o644); err != nil {
				return err
			}
			a.logRC8Job(job, "sury PHP repo written for Debian "+codename+".")
		}
		a.updateRC8Job(job, func(j *rc8Job) { j.Percent = 25 })
		if err := a.runPHPJobStep(ctx, job, aptBin(), "update"); err != nil {
			return err
		}
		pkgs := []string{"install", "-y",
			"php" + v + "-fpm", "php" + v + "-cli", "php" + v + "-common",
			"php" + v + "-mysql", "php" + v + "-curl", "php" + v + "-gd",
			"php" + v + "-mbstring", "php" + v + "-xml", "php" + v + "-zip",
			"php" + v + "-intl", "php" + v + "-bcmath", "php" + v + "-sqlite3",
			"php" + v + "-opcache"}
		a.updateRC8Job(job, func(j *rc8Job) { j.Percent = 40 })
		if err := a.runPHPJobStep(ctx, job, aptBin(), pkgs...); err != nil {
			return err
		}
		for _, ext := range []string{"imagick", "redis"} {
			a.logRC8Job(job, "Trying optional extension php"+v+"-"+ext+"…")
			if err := a.runPHPJobStep(ctx, job, aptBin(), "install", "-y", "php"+v+"-"+ext); err != nil {
				a.logRC8Job(job, "Optional php"+v+"-"+ext+" not installed ("+err.Error()+") — install it later from the extension list.")
			}
		}
		a.updateRC8Job(job, func(j *rc8Job) { j.Percent = 85 })
		if err := a.runPHPJobStep(ctx, job, a.systemctlBin(), "enable", "--now", svc); err != nil {
			return err
		}
		if !a.phpVersionInstalledRC8(v) {
			a.logRC8Job(job, "WARNING: "+svc+" not detected on disk yet — check: systemctl status "+svc)
		}
		a.logRC8Job(job, "PHP "+v+" installed and "+svc+" enabled.")
		return nil
	})
}

func (a *app) handlePHPExtensionAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v := strings.TrimSpace(r.PathValue("v"))
		ext := strings.ToLower(strings.TrimSpace(r.PathValue("ext")))
		if !validPHPManagerVersion(v) {
			writeError(w, r, http.StatusBadRequest, "validation",
				"version must be one of: "+strings.Join(phpManagerVersions, ", "))
			return
		}
		if !validPHPManagerExt(ext) {
			writeError(w, r, http.StatusBadRequest, "validation",
				"extension must be one of: "+strings.Join(phpManagerExtensions, ", "))
			return
		}
		if a.prov != nil && !a.phpVersionInstalledRC8(v) {
			writeError(w, r, http.StatusConflict, "not_installed",
				"PHP "+v+" is not installed yet — install the version first")
			return
		}
		stage := action + "-php" + v + "-" + ext
		a.startPHPJob(w, r, "php_extension", stage, func(ctx context.Context, job *rc8Job) error {
			info := currentOSInfo()
			svc := info.phpServiceName(v)
			if info.isEL() {
				// Remi: dnf packages; enable/disable renames the ini in
				// /etc/opt/remi/phpXX/php.d (no phpenmod on EL).
				iniDir := "/etc/opt/remi/php" + strings.ReplaceAll(v, ".", "") + "/php.d"
				switch action {
				case "install":
					a.updateRC8Job(job, func(j *rc8Job) { j.Percent = 20 })
					if err := a.runPHPJobStep(ctx, job, dnfBin(), "install", "-y", info.phpPackageName(v, ext)); err != nil {
						return err
					}
				case "enable", "disable":
					changed := 0
					for _, name := range phpExtIniNames(ext) {
						entries, _ := os.ReadDir(iniDir)
						for _, e := range entries {
							base := e.Name()
							if action == "disable" && strings.HasSuffix(base, name+".ini") {
								if err := os.Rename(filepath.Join(iniDir, base), filepath.Join(iniDir, base+".disabled")); err == nil {
									changed++
								}
							}
							if action == "enable" && strings.HasSuffix(base, name+".ini.disabled") {
								if err := os.Rename(filepath.Join(iniDir, base), filepath.Join(iniDir, strings.TrimSuffix(base, ".disabled"))); err == nil {
									changed++
								}
							}
						}
					}
					a.logRC8Job(job, "EL php.d ini "+action+": "+strconv.Itoa(changed)+" file(s) in "+iniDir)
				}
			} else {
				switch action {
				case "install":
					a.updateRC8Job(job, func(j *rc8Job) { j.Percent = 20 })
					if err := a.runPHPJobStep(ctx, job, aptBin(), "install", "-y",
						"php"+v+"-"+phpExtPackage(ext)); err != nil {
						return err
					}
					a.updateRC8Job(job, func(j *rc8Job) { j.Percent = 70 })
					args := append([]string{"-v", v}, phpExtIniNames(ext)...)
					if err := a.runPHPJobStep(ctx, job, phpenmodBin(), args...); err != nil {
						return err
					}
				case "enable":
					args := append([]string{"-v", v}, phpExtIniNames(ext)...)
					if err := a.runPHPJobStep(ctx, job, phpenmodBin(), args...); err != nil {
						return err
					}
				case "disable":
					args := append([]string{"-v", v}, phpExtIniNames(ext)...)
					if err := a.runPHPJobStep(ctx, job, phpdismodBin(), args...); err != nil {
						return err
					}
				}
			}
			a.updateRC8Job(job, func(j *rc8Job) { j.Percent = 85 })
			if err := a.runPHPJobStep(ctx, job, a.systemctlBin(), "restart", svc); err != nil {
				return err
			}
			a.logRC8Job(job, "PHP "+v+" extension "+ext+" "+action+" done; "+svc+" restarted.")
			return nil
		})
	}
}

func (a *app) handlePHPRebuild(w http.ResponseWriter, r *http.Request) {
	v := strings.TrimSpace(r.PathValue("v"))
	if !validPHPManagerVersion(v) {
		writeError(w, r, http.StatusBadRequest, "validation",
			"version must be one of: "+strings.Join(phpManagerVersions, ", "))
		return
	}
	if a.prov != nil && !a.phpVersionInstalledRC8(v) {
		writeError(w, r, http.StatusConflict, "not_installed",
			"PHP "+v+" is not installed yet — install the version first")
		return
	}
	a.startPHPJob(w, r, "php_rebuild", "rebuild-php-"+v, func(ctx context.Context, job *rc8Job) error {
		a.updateRC8Job(job, func(j *rc8Job) { j.Percent = 30 })
		if err := a.runPHPJobStep(ctx, job, a.systemctlBin(), "restart", currentOSInfo().phpServiceName(v)); err != nil {
			return err
		}
		a.updateRC8Job(job, func(j *rc8Job) { j.Percent = 60 })
		nginxBin := "nginx"
		if a.prov != nil && a.prov.cfg.NginxBin != "" {
			nginxBin = a.prov.cfg.NginxBin
		}
		if err := a.runPHPJobStep(ctx, job, nginxBin, "-t"); err != nil {
			return fmt.Errorf("nginx config test failed, nginx NOT reloaded: %w", err)
		}
		a.updateRC8Job(job, func(j *rc8Job) { j.Percent = 85 })
		if err := a.runPHPJobStep(ctx, job, a.systemctlBin(), "reload", "nginx"); err != nil {
			return err
		}
		a.logRC8Job(job, "PHP "+v+" rebuilt: "+currentOSInfo().phpServiceName(v)+" restarted, nginx tested + reloaded.")
		return nil
	})
}

func (a *app) handlePHPJob(w http.ResponseWriter, r *http.Request) {
	job, ok := a.jobForActor(w, r, "php_")
	if !ok {
		return
	}
	data := job.public(userFrom(r.Context()))
	writeJSON(w, http.StatusOK, map[string]any{"data": data, "job": data,
		"status": data["status"], "percent": data["percent"], "log": data["log"],
		"error": data["error"]})
}
