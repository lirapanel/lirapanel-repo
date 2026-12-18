// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc19 backend: Docker catalog HTTP apps on a direct public port.
//
// Bug fixed: catalog HTTP apps (n8n, Uptime Kuma, WordPress,
// Nextcloud, Vaultwarden, Ghost, Matomo, phpMyAdmin, Nginx) were
// bound to 127.0.0.1 and exposed only through the panel sub-path
// proxy /apps/<stack>/. Those apps serve absolute asset/API paths
// (n8n: /static/...), which escape the sub-path and 404/blank-page.
// Now HTTP catalog apps publish their port on all interfaces, the
// port is opened in UFW, and access_url is the direct
// http://<server-ip>:<port>/ everywhere; /apps/<stack>/ stays as a
// secondary proxy URL only. TCP apps (MySQL/PostgreSQL/Redis) stay
// localhost-only. Existing localhost-bound HTTP catalog stacks are
// repaired in place (compose bind + public-URL env rewritten,
// `docker compose up -d`, UFW opened, access_url updated) when the
// stack list / access endpoint / install re-click is hit — volumes
// and data are preserved, no reinstall needed.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// catalogPublicURL is the primary HTTP access URL for a catalog app:
// http://<panel-hostname>:<port>/ when a hostname is set/detected
// (rc23), else http://<server-ip>:<port>/. Empty when neither is
// known (the caller then falls back to the secondary proxy URL).
func (a *app) catalogPublicURL(port int) string {
	if port < 1 || port > 65535 {
		return ""
	}
	if host := a.panelHostnameForApps(); host != "" {
		return fmt.Sprintf("http://%s:%d/", host, port)
	}
	ip := a.serverIPRC6()
	if parsed := net.ParseIP(ip); parsed == nil || parsed.To4() == nil {
		return ""
	}
	return fmt.Sprintf("http://%s:%d/", ip, port)
}

// mergeCatalogEnv overlays extra onto base (extra wins), returning a
// fresh map. Either side may be nil.
func mergeCatalogEnv(base, extra map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// catalogPublicEnv is the per-app environment that makes an HTTP
// catalog app generate correct absolute URLs for its direct public
// address. It is the single source used both for new installs
// (handlers_rc6.go catalog definitions) and for repairing existing
// stacks, so the two paths can never drift. Apps not listed need no
// env: they derive URLs from the Host header on the direct port
// (WordPress records it in its setup wizard, Matomo in its wizard,
// Uptime Kuma/phpMyAdmin/Nginx are host-relative).
func catalogPublicEnv(catalogID, publicURL string) map[string]string {
	publicURL = strings.TrimSpace(publicURL)
	scheme := "http"
	if strings.HasPrefix(publicURL, "https://") {
		scheme = "https"
	}
	switch catalogID {
	case "n8n":
		env := map[string]string{"N8N_SECURE_COOKIE": strconv.FormatBool(scheme == "https")}
		if publicURL != "" {
			env["WEBHOOK_URL"] = publicURL
			env["N8N_EDITOR_BASE_URL"] = publicURL
			env["N8N_PROTOCOL"] = scheme
			env["N8N_PORT"] = "5678"
			if u, err := url.Parse(publicURL); err == nil && u.Hostname() != "" {
				env["N8N_HOST"] = u.Hostname()
			}
		}
		return env
	case "ghost":
		if publicURL == "" {
			return nil
		}
		return map[string]string{"url": strings.TrimSuffix(publicURL, "/")}
	case "nextcloud":
		if publicURL == "" {
			return nil
		}
		env := map[string]string{
			"OVERWRITEPROTOCOL": scheme,
			"OVERWRITECLIURL":   strings.TrimSuffix(publicURL, "/"),
		}
		if u, err := url.Parse(publicURL); err == nil && u.Hostname() != "" {
			// Trusted-domain checks see the Host header, which
			// includes the port on a direct-port URL; list both.
			env["NEXTCLOUD_TRUSTED_DOMAINS"] = u.Hostname() + " " + u.Host
			env["OVERWRITEHOST"] = u.Host
		}
		return env
	case "vaultwarden":
		if publicURL == "" {
			return nil
		}
		return map[string]string{"DOMAIN": strings.TrimSuffix(publicURL, "/")}
	}
	return nil
}

// --- UFW --------------------------------------------------------------------

// rc19UfwAllow opens one TCP port in UFW via a typed exec (arg array,
// never a shell). It is a var so tests can stub it; the binary itself
// is also stubbable (LIRA_UFW_BIN / prov.cfg.UfwBin). Callers treat a
// failure as a warning, never fatal: Docker's published port may
// already be reachable (Docker manages its own iptables chains), and
// a missing/inactive UFW must not fail an install or a repair. The
// cloud provider firewall is outside the panel's control either way.
var rc19UfwAllow = func(ctx context.Context, bin string, port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("invalid port %d", port)
	}
	// EL: firewalld (permanent + reload). The bin argument is the ufw
	// stub/bin on Debian/Ubuntu and in tests; on EL with no explicit
	// LIRA_UFW_BIN stub we use firewall-cmd.
	if currentOSInfo().Firewall == "firewalld" && getenv("LIRA_UFW_BIN") == "" {
		fw := currentOSInfo().firewallBin()
		if _, err := rc8RunOutput(ctx, "", fw, "--permanent", "--add-port="+strconv.Itoa(port)+"/tcp"); err != nil {
			return err
		}
		_, err := rc8RunOutput(ctx, "", fw, "--reload")
		return err
	}
	_, err := rc8RunOutput(ctx, "", bin, "allow", strconv.Itoa(port)+"/tcp")
	return err
}

func (a *app) ufwBin() string {
	if v := getenv("LIRA_UFW_BIN"); v != "" {
		return v
	}
	if a.prov != nil && a.prov.cfg.UfwBin != "" {
		return a.prov.cfg.UfwBin
	}
	return "ufw"
}

// ensureCatalogPortOpen opens the app port in UFW once per port
// (recorded as ufw_allowed_port so stack-list calls do not re-exec
// UFW forever) and records a warning field on failure so a later
// list/access call retries. Returns a warning string ("" on success
// or already-open).
func (a *app) ensureCatalogPortOpen(ctx context.Context, recID string, port int) string {
	if a.prov == nil || port < 1 || port > 65535 {
		return ""
	}
	if recID != "" {
		if rec, ok := a.store.Resource("docker_stacks", recID); ok &&
			int(fieldInt(*rec, "ufw_allowed_port")) == port {
			return ""
		}
	}
	if err := rc19UfwAllow(ctx, a.ufwBin(), port); err != nil {
		msg := fmt.Sprintf("could not open port %d/tcp in %s (%v) — if the app URL does not load, allow %d/tcp in %s and in your cloud provider firewall", port, currentOSInfo().Firewall, err, port, currentOSInfo().Firewall)
		if a.log != nil {
			a.log.Warn("catalog app UFW allow failed", "port", port, "error", err.Error())
		}
		if recID != "" {
			a.store.UpdateResource("docker_stacks", recID, map[string]any{"ufw_error": msg})
		}
		return msg
	}
	if recID != "" {
		a.store.UpdateResource("docker_stacks", recID, map[string]any{
			"ufw_allowed_port": int64(port), "ufw_error": ""})
	}
	return ""
}

// --- health probe ------------------------------------------------------------

// rc19HealthProbe is a single readiness probe against the app on
// localhost (the published port answers there too). Any HTTP status
// below 500 counts as up (setup wizards redirect/200; a 404 from a
// bare Nginx still proves the server answers). Stubbable in tests.
var rc19HealthProbe = func(ctx context.Context, port int) bool {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet,
		fmt.Sprintf("http://127.0.0.1:%d/", port), nil)
	if err != nil {
		return false
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode < 500
}

// waitCatalogHealthy polls the probe until the app answers or the
// bounded wait expires. Used after a repair recreates the container,
// so the first stack-list after upgrade returns access_ready=true
// instead of sending the user to a still-starting port. The bound is
// env-tunable; expiry is not an error (health stays "starting" and a
// later list/access probe flips it).
func (a *app) waitCatalogHealthy(ctx context.Context, port int) bool {
	timeout := 60 * time.Second
	if v := getenv("LIRA_RC19_REPAIR_HEALTH_TIMEOUT_MS"); v != "" {
		if ms, err := strconv.Atoi(v); err == nil && ms >= 0 {
			timeout = time.Duration(ms) * time.Millisecond
		}
	}
	interval := 2 * time.Second
	if v := getenv("LIRA_RC19_REPAIR_HEALTH_INTERVAL_MS"); v != "" {
		if ms, err := strconv.Atoi(v); err == nil && ms > 0 {
			interval = time.Duration(ms) * time.Millisecond
		}
	}
	deadline := time.Now().Add(timeout)
	for {
		if rc19HealthProbe(ctx, port) {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(interval):
		}
	}
}

// --- compose rewrite (existing stacks) ---------------------------------------

func composeIndent(line string) int {
	return len(line) - len(strings.TrimLeft(line, " "))
}

func yamlQuote(v string) string {
	// Docker Compose interpolates $VAR/${VAR} in compose values even
	// inside YAML double quotes; $$ is its escape for a literal $.
	// Without this a pasted password like Pa$HOMEword is silently
	// rewritten by Compose and the shown credential does not work.
	v = strings.ReplaceAll(v, "$", "$$")
	return `"` + strings.ReplaceAll(strings.ReplaceAll(v, `\`, `\\`), `"`, `\"`) + `"`
}

// rewriteComposePublicAccess rewrites a catalog stack's compose YAML
// for direct public access: the app service's localhost port bind
// ("127.0.0.1:<port>:<container>") becomes a public bind
// ("<port>:<container>"), and the per-app public-URL env
// (catalogPublicEnv) is inserted/updated in the app service.
// Everything else — images, volumes, database service, credentials
// already in env — is preserved byte-for-byte, so data survives.
// Idempotent: an already-public, already-configured file is returned
// unchanged with changed=false.
func rewriteComposePublicAccess(yaml, catalogID, publicURL string, hostPort int) (string, bool) {
	lines := strings.Split(yaml, "\n")

	// 1. Public bind: first localhost port mapping (matching the
	// recorded host port when known).
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "-") {
			continue
		}
		m := composePortRe.FindStringSubmatch(trimmed)
		if m == nil {
			continue
		}
		p, _ := strconv.Atoi(m[2])
		if hostPort > 0 && p != hostPort {
			continue
		}
		ip := strings.TrimSuffix(m[1], ":")
		if ip == "127.0.0.1" || ip == "localhost" {
			lines[i] = strings.Replace(line, ip+":", "", 1)
		}
		break // only the app service publishes a port in catalog stacks
	}

	// 2. Public-URL env in the app service.
	env := catalogPublicEnv(catalogID, publicURL)
	if len(env) > 0 {
		lines = upsertComposeAppEnv(lines, env)
	}

	out := strings.Join(lines, "\n")
	return out, out != yaml
}

// upsertComposeAppEnv inserts/updates env keys in the `app:` service
// of a compose file, handling both map style (KEY: "value") and list
// style (- KEY=value) environment blocks, and creating the block
// after the ports mapping when the service has none. A service not
// named "app" (hand-renamed) is left alone — bind repair still
// applies, env is skipped rather than guessed.
func upsertComposeAppEnv(lines []string, env map[string]string) []string {
	appStart := -1
	for i, line := range lines {
		if composeIndent(line) == 2 && strings.TrimSpace(line) == "app:" {
			appStart = i
			break
		}
	}
	if appStart < 0 {
		return lines
	}
	appEnd := len(lines)
	for i := appStart + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != "" && composeIndent(lines[i]) <= 2 {
			appEnd = i
			break
		}
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	envStart := -1
	for i := appStart + 1; i < appEnd; i++ {
		if composeIndent(lines[i]) == 4 && strings.TrimSpace(lines[i]) == "environment:" {
			envStart = i
			break
		}
	}
	if envStart < 0 {
		// No environment block: insert one after the ports mapping
		// (or right under the service name when there is none).
		insertAt := appStart + 1
		for i := appStart + 1; i < appEnd; i++ {
			if composeIndent(lines[i]) == 4 && strings.TrimSpace(lines[i]) == "ports:" {
				insertAt = i + 1
				for insertAt < appEnd && composeIndent(lines[insertAt]) >= 6 &&
					strings.HasPrefix(strings.TrimSpace(lines[insertAt]), "-") {
					insertAt++
				}
				break
			}
		}
		block := []string{"    environment:"}
		for _, k := range keys {
			block = append(block, "      "+k+": "+yamlQuote(env[k]))
		}
		out := append([]string{}, lines[:insertAt]...)
		out = append(out, block...)
		return append(out, lines[insertAt:]...)
	}

	envEnd := appEnd
	for i := envStart + 1; i < appEnd; i++ {
		if strings.TrimSpace(lines[i]) != "" && composeIndent(lines[i]) <= 4 {
			envEnd = i
			break
		}
	}
	// List style (- KEY=value) must stay list style; mixing map and
	// list entries under environment: is invalid YAML.
	listStyle := false
	for i := envStart + 1; i < envEnd; i++ {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, "- ") && strings.Contains(t, "=") {
			listStyle = true
			break
		}
	}
	var inserts []string
	for _, k := range keys {
		found := -1
		for i := envStart + 1; i < envEnd; i++ {
			t := strings.TrimSpace(lines[i])
			if listStyle {
				if strings.HasPrefix(t, "- "+k+"=") || t == "- "+k {
					found = i
					break
				}
			} else if strings.HasPrefix(t, k+":") {
				found = i
				break
			}
		}
		var rendered string
		if listStyle {
			rendered = "      - " + k + "=" + env[k]
		} else {
			rendered = "      " + k + ": " + yamlQuote(env[k])
		}
		if found >= 0 {
			lines[found] = rendered
		} else {
			inserts = append(inserts, rendered)
		}
	}
	if len(inserts) == 0 {
		return lines
	}
	out := append([]string{}, lines[:envStart+1]...)
	out = append(out, inserts...)
	return append(out, lines[envStart+1:]...)
}

// composeBindIsPublic reports whether the compose YAML publishes
// hostPort on all interfaces (no bind IP, or 0.0.0.0).
func composeBindIsPublic(yaml string, hostPort int) bool {
	for _, line := range strings.Split(yaml, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "-") {
			continue
		}
		m := composePortRe.FindStringSubmatch(trimmed)
		if m == nil {
			continue
		}
		p, _ := strconv.Atoi(m[2])
		if hostPort > 0 && p != hostPort {
			continue
		}
		ip := strings.TrimSuffix(m[1], ":")
		return ip == "" || ip == "0.0.0.0"
	}
	return false
}

// --- existing-stack repair ----------------------------------------------------

var catalogRepairMu sync.Mutex

func stackComposeFile(name string) (string, bool) {
	dir := filepath.Join(dockerStackRoot(), name)
	for _, cand := range []string{"docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml"} {
		p := filepath.Join(dir, cand)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, true
		}
	}
	return "", false
}

// repairCatalogStackAccess migrates one existing HTTP catalog stack
// to direct public access, in place, and returns the refreshed
// record. Safe by construction:
//   - demo mode (prov nil), TCP apps, unknown/custom stacks, and
//     installing/failed stacks are skipped untouched;
//   - a deleted record is never resurrected (re-read under lock,
//     checked again before writing);
//   - volumes/data are preserved (only the bind line + public-URL
//     env change; `docker compose up -d` without -v);
//   - if compose up fails, the previous compose file is restored
//     and brought back up, and the error is recorded for the UI;
//   - UFW failure is a recorded warning, never fatal;
//   - idempotent: an already-public, already-configured stack does
//     no file write and no compose up (only a one-time UFW ensure
//     and a health probe flip when health was "starting").
func (a *app) repairCatalogStackAccess(ctx context.Context, rec Resource) Resource {
	if a.prov == nil || rec.ID == "" {
		return rec
	}
	catalogID := fieldStr(rec, "catalog_id")
	if catalogID == "" || catalogAccessType(catalogID) != "http" {
		return rec
	}
	switch fieldStr(rec, "status") {
	case "installing", "failed":
		return rec
	}
	// rc23: HTTPS / pasted-basic-auth stacks sit behind a dedicated
	// proxy port with a localhost bind on purpose — never "repair"
	// them back to a public HTTP port. Just make sure the dedicated
	// vhost still exists (e.g. after a fresh nginx config).
	if fieldStr(rec, "scheme") == "https" || int(fieldInt(rec, "proxy_port")) > 0 {
		if _, err := os.Stat(a.appVhostPath(fieldStr(rec, "name"))); err != nil {
			scheme := fieldStr(rec, "scheme")
			if scheme != "https" {
				scheme = "http"
			}
			if _, werr := a.writeAppDedicatedProxy(ctx, fieldStr(rec, "name"),
				int(fieldInt(rec, "port")), int(fieldInt(rec, "proxy_port")),
				scheme, fieldBool(rec, "basic_auth")); werr != nil {
				a.recordRepairError(rec.ID, "dedicated "+scheme+" proxy could not be restored: "+werr.Error())
				return a.refreshedStack(rec)
			}
		}
		return rec
	}
	name := fieldStr(rec, "name")
	if !stackNameRe.MatchString(name) {
		return rec
	}

	catalogRepairMu.Lock()
	defer catalogRepairMu.Unlock()

	// Re-read: the stack may have been removed since the caller
	// listed it — never resurrect a deleted stack.
	fresh, ok := a.store.Resource("docker_stacks", rec.ID)
	if !ok {
		return rec
	}
	rec = *fresh
	if fieldStr(rec, "catalog_id") != catalogID {
		return rec
	}
	switch fieldStr(rec, "status") {
	case "installing", "failed":
		return rec
	}
	composeFile, found := stackComposeFile(name)
	if !found {
		return rec
	}
	data, err := os.ReadFile(composeFile)
	if err != nil {
		return rec
	}
	bindPort, _, bindFound := stackComposeBind(name)
	port := int(fieldInt(rec, "port"))
	if bindFound && bindPort > 0 {
		port = bindPort
	}
	if port < 1 || port > 65535 {
		return rec
	}
	publicURL := a.catalogPublicURL(port)
	accessURL := publicURL
	if accessURL == "" {
		accessURL = appProxyURL(name)
	}

	newYAML, changed := rewriteComposePublicAccess(string(data), catalogID, publicURL, port)
	if !composeBindIsPublic(newYAML, port) {
		// Bound to a specific non-localhost address (or a port
		// format we cannot prove): a deliberate manual setup we
		// must not silently rebind or claim as public.
		return rec
	}
	if changed {
		if err := validateComposeYAML(newYAML); err != nil {
			a.recordRepairError(rec.ID, "compose rewrite failed safety validation: "+err.Error())
			return a.refreshedStack(rec)
		}
		compose := a.prov.composeArgv(ctx)
		if compose == nil {
			a.recordRepairError(rec.ID, "Docker Compose is not available, so the stack could not be moved to its public port yet")
			return a.refreshedStack(rec)
		}
		if _, ok := a.store.Resource("docker_stacks", rec.ID); !ok {
			return rec // removed while we worked; do not resurrect
		}
		// Was the stack actually running? A deliberately stopped
		// stack gets the compose/UFW/access_url migration but is
		// NOT started again by a list/access request.
		dir := filepath.Join(dockerStackRoot(), name)
		psArgs := append(append([]string{}, compose[1:]...),
			"-p", name, "-f", composeFile, "--project-directory", dir, "ps", "-q")
		psOut, psErr := rc8RunOutput(ctx, "", compose[0], psArgs...)
		if psErr != nil {
			a.recordRepairError(rec.ID, "could not check whether "+name+" is running, so it was left as-is: "+psErr.Error())
			return a.refreshedStack(rec)
		}
		wasRunning := strings.TrimSpace(psOut) != ""
		if err := writeFileAtomic(composeFile, []byte(newYAML), 0o600); err != nil {
			a.recordRepairError(rec.ID, "could not rewrite compose file: "+err.Error())
			return a.refreshedStack(rec)
		}
		upArgs := append(append([]string{}, compose[1:]...),
			"-p", name, "-f", composeFile, "--project-directory", dir, "up", "-d")
		if !wasRunning {
			a.store.UpdateResource("docker_stacks", rec.ID, map[string]any{
				"port": int64(port), "access_url": accessURL, "url": accessURL,
				"proxy_url": appProxyURL(name), "public_bind": true,
				"health": "stopped", "access_ready": false, "repair_error": "",
			})
			_ = a.ensureCatalogPortOpen(ctx, rec.ID, port)
			return a.refreshedStack(rec)
		}
		upCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		upErr := rc8RunStreaming(upCtx, nil, compose[0], upArgs, func(string) {})
		cancel()
		if upErr != nil {
			// Restore the previous (working, localhost-bound)
			// compose and bring it back up; report honestly.
			_ = writeFileAtomic(composeFile, data, 0o600)
			restoreCtx, rcancel := context.WithTimeout(context.Background(), 5*time.Minute)
			_ = rc8RunStreaming(restoreCtx, nil, compose[0], upArgs, func(string) {})
			rcancel()
			a.recordRepairError(rec.ID, "moving "+name+" to its public port failed (previous setup restored): "+upErr.Error())
			return a.refreshedStack(rec)
		}
		if a.log != nil {
			a.log.Info("catalog stack moved to public port", "stack", name,
				"catalog_id", catalogID, "port", port)
		}
		a.store.UpdateResource("docker_stacks", rec.ID, map[string]any{
			"port": int64(port), "access_url": accessURL, "url": accessURL,
			"proxy_url": appProxyURL(name), "public_bind": true,
			"health": "starting", "access_ready": false, "repair_error": "",
		})
		// Container was recreated: wait (bounded) for the app so
		// this very list/access response can say access_ready.
		if a.waitCatalogHealthy(ctx, port) {
			a.store.UpdateResource("docker_stacks", rec.ID, map[string]any{
				"health": "ok", "access_ready": true})
		}
	} else {
		// Already public/configured: keep recorded access fields in
		// sync (legacy records may still carry the proxy URL), and
		// flip a "starting" health once the app answers.
		updates := map[string]any{}
		if fieldStr(rec, "access_url") != accessURL {
			updates["access_url"] = accessURL
			updates["url"] = accessURL
		}
		if fieldStr(rec, "proxy_url") != appProxyURL(name) {
			updates["proxy_url"] = appProxyURL(name)
		}
		if !fieldBool(rec, "public_bind") {
			updates["public_bind"] = true
		}
		if int(fieldInt(rec, "port")) != port {
			updates["port"] = int64(port)
		}
		if fieldStr(rec, "health") == "starting" && rc19HealthProbe(ctx, port) {
			updates["health"] = "ok"
			updates["access_ready"] = true
		}
		if len(updates) > 0 {
			a.store.UpdateResource("docker_stacks", rec.ID, updates)
		}
	}

	// Open the firewall port (once per port; warning-only).
	_ = a.ensureCatalogPortOpen(ctx, rec.ID, port)

	// Secondary proxy snippet: keep it present for basic-auth users.
	if _, err := os.Stat(a.appSnippetPath(name)); err != nil {
		_ = a.writeAppProxy(ctx, name, port, fieldBool(rec, "basic_auth"))
	}
	return a.refreshedStack(rec)
}

func (a *app) recordRepairError(recID, msg string) {
	if a.log != nil {
		a.log.Warn("catalog stack public-access repair failed", "error", msg)
	}
	a.store.UpdateResource("docker_stacks", recID, map[string]any{"repair_error": msg})
}

func (a *app) refreshedStack(rec Resource) Resource {
	if fresh, ok := a.store.Resource("docker_stacks", rec.ID); ok {
		return *fresh
	}
	return rec
}

// stackHealth derives the health/access_ready pair for stack info:
// recorded health wins; legacy running stacks (pre-health records)
// count as ok; installing is starting.
func stackHealth(rec Resource) (health string, ready bool) {
	health = fieldStr(rec, "health")
	status := fieldStr(rec, "status")
	if health == "" {
		switch status {
		case "installing":
			health = "starting"
		case "failed":
			health = "failed"
		default:
			health = "ok"
		}
	}
	ready = health == "ok" && status != "installing" && status != "failed"
	return health, ready
}
