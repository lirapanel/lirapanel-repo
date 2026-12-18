// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc23 backend: Docker catalog access the way the user asked for it,
// Fail2ban unban + ClamAV status/scan/update, and the install-command
// builder catalog.
//
// Docker fixes (Salman):
//  1. Pasted username/password are used exactly — the panel never
//     creates a second system password next to them. Where the app
//     supports an env-created admin/database user (Nextcloud, MySQL,
//     PostgreSQL, Redis ACL, Vaultwarden ADMIN_TOKEN) the pasted pair
//     IS that login. First-run-wizard apps (Uptime Kuma, n8n,
//     WordPress, Ghost, Matomo) and no-login apps (phpMyAdmin, Nginx)
//     get the pasted pair as nginx basic auth in front of a dedicated
//     proxy port, with the app bound to 127.0.0.1 so the direct port
//     cannot bypass it; the hint tells the user to create the app
//     admin with the same pair. Blank fields keep the old behaviour:
//     a generated password, shown once.
//  2. HTTPS selection creates a real HTTPS URL: a dedicated nginx
//     reverse-proxy port that preserves the root path (apps with
//     absolute asset paths break under /apps/<stack>/), using the
//     panel hostname's Let's Encrypt certificate when present or
//     issuable, otherwise a clearly labelled self-signed certificate.
//     HTTP selection keeps the direct public port (or a dedicated
//     HTTP proxy port when pasted basic auth must gate it).
//  3. Access URLs use the panel hostname when one is set/detected
//     (https://lirapanel.example.com:<port>/), IP only as fallback.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// --- Docker access choice (scheme + pasted credentials) ----------------------

type dockerAccessChoice struct {
	Scheme   string // http | https
	Username string // pasted username ("" when generated)
	Password string // pasted password (memory only, never persisted)
	Pasted   bool
	Kind     string // app_admin | database | admin_token | basic_auth
	// BasicAuth means nginx must gate the dedicated proxy port with
	// the pasted pair (wizard / no-login apps).
	BasicAuth bool
}

// catalogCredentialKind says how a pasted username/password pair is
// honoured for one catalog app — honestly, per app.
func catalogCredentialKind(catalogID string) string {
	switch catalogID {
	case "nextcloud":
		return "app_admin"
	case "mysql", "postgresql", "redis":
		return "database"
	case "vaultwarden":
		return "admin_token"
	default: // wordpress, uptime-kuma, n8n, ghost, matomo, phpmyadmin, nginx
		return "basic_auth"
	}
}

// parseDockerAccessChoice reads scheme + optional pasted credentials
// from an install/access request body. Accepted shapes:
// {scheme|protocol|access_scheme: "http"|"https", https: bool,
// username|admin_username|access_username, password|admin_password|
// access_password, basic_auth:{username,password}}.
func parseDockerAccessChoice(body map[string]any, catalogID string) (dockerAccessChoice, error) {
	choice := dockerAccessChoice{Scheme: "http", Kind: catalogCredentialKind(catalogID)}
	scheme := strings.ToLower(bodyStr(body, "scheme", "protocol", "access_scheme"))
	if scheme == "" && bodyBool(body, "https", "use_https", "ssl") {
		scheme = "https"
	}
	switch scheme {
	case "", "http":
		choice.Scheme = "http"
	case "https":
		choice.Scheme = "https"
	default:
		return choice, fmt.Errorf("scheme must be \"http\" or \"https\"")
	}
	if choice.Scheme == "https" && catalogAccessType(catalogID) != "http" {
		return choice, fmt.Errorf("HTTPS access applies to web apps only; %s is a localhost-only service (connect from this server or via SSH tunnel)", catalogID)
	}
	user := bodyStr(body, "username", "admin_username", "access_username", "basic_auth_user")
	pass := ""
	if v, ok := body["password"].(string); ok {
		pass = v
	}
	if pass == "" {
		if v, ok := body["admin_password"].(string); ok {
			pass = v
		}
	}
	if pass == "" {
		if v, ok := body["access_password"].(string); ok {
			pass = v
		}
	}
	if nested, ok := body["basic_auth"].(map[string]any); ok {
		if user == "" {
			user = bodyStr(nested, "username", "user", "basic_auth_user")
		}
		if pass == "" {
			if v, ok := nested["password"].(string); ok {
				pass = v
			}
		}
	}
	// Passwords are taken verbatim (no trimming — a pasted password
	// with spaces must stay exactly what the user pasted); only a
	// fully-blank password counts as "not pasted".
	if strings.TrimSpace(pass) == "" {
		pass = ""
	}
	if (user == "") != (pass == "") {
		return choice, fmt.Errorf("enter both an access username and password, or leave both blank and the panel generates one")
	}
	if user == "" {
		return choice, nil // generated credentials, as before
	}
	if !basicAuthUserRe.MatchString(user) {
		return choice, fmt.Errorf("access username must be letters/numbers/._- (max 64 chars)")
	}
	if len(pass) < 8 || len(pass) > 128 || strings.ContainsAny(pass, "\r\n") {
		return choice, fmt.Errorf("access password must be 8-128 characters (no line breaks)")
	}
	choice.Username, choice.Password, choice.Pasted = user, pass, true
	choice.BasicAuth = choice.Kind == "basic_auth"
	return choice, nil
}

// needsDedicatedProxy: HTTPS always (TLS termination + root path),
// and pasted basic auth always (the app port must not bypass it).
func (c dockerAccessChoice) needsDedicatedProxy() bool {
	return c.Scheme == "https" || c.BasicAuth
}

// catalogLoginHintFor tailors the first-login hint to the exact
// access the user chose — pasted credentials are named as THE login,
// never a second system password.
func catalogLoginHintFor(catalogID string, choice dockerAccessChoice) string {
	if !choice.Pasted {
		return catalogLoginHint(catalogID)
	}
	switch choice.Kind {
	case "app_admin":
		return "Sign in with the username/password you pasted — that pair was created as the app admin account. No other password was generated."
	case "database":
		return "Connect with the username/password you pasted — that pair was created as the database login. No other password was generated."
	case "admin_token":
		return "The password you pasted is the ADMIN_TOKEN for the /admin page (the username is not used by this app). No other password was generated."
	default: // basic_auth
		if catalogID == "phpmyadmin" || catalogID == "nginx" {
			return "Your browser will ask for the username/password you pasted before the app opens (basic auth in front of the app). No other password was generated."
		}
		return "Your browser will first ask for the username/password you pasted (basic auth in front of the app). Then create the app admin/owner account with the same username/password on first visit. No other password was generated."
	}
}

// --- panel hostname / access host ---------------------------------------------

// panelHostnameForApps resolves the hostname Docker access URLs
// should use: the saved panel hostname, then LIRA_PANEL_HOSTNAME,
// then the machine hostname when it is a real FQDN.
func (a *app) panelHostnameForApps() string {
	for _, cand := range []string{a.store.Setting("panel_hostname"), getenv("LIRA_PANEL_HOSTNAME")} {
		host := strings.ToLower(strings.TrimSpace(cand))
		if validDomain(host) {
			return host
		}
	}
	if hn, err := os.Hostname(); err == nil {
		host := strings.ToLower(strings.TrimSpace(hn))
		if strings.Contains(host, ".") && validDomain(host) {
			return host
		}
	}
	return ""
}

// rememberRequestHostname persists the hostname the admin is
// browsing the panel on (e.g. panel.example.com) as the panel
// hostname when none is saved yet, so Docker access URLs use it
// instead of the bare IP. IP hosts and localhost are ignored.
func (a *app) rememberRequestHostname(r *http.Request) {
	if a.store.Setting("panel_hostname") != "" || r == nil {
		return
	}
	host := strings.ToLower(strings.TrimSpace(r.Host))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if !validDomain(host) || net.ParseIP(host) != nil {
		return
	}
	// Only persist a hostname whose DNS actually points at this
	// server — a bare Host header is spoofable and must not become
	// the panel hostname (and Docker access host) by itself.
	ip := a.serverIPRC6()
	if ip == "" {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	ips, err := panelLookupHost(ctx, host)
	if err == nil && containsStr(ips, ip) {
		a.store.SetSetting("panel_hostname", host)
	}
}

// appAccessHost is the host part of Docker access URLs: panel
// hostname first, server IP as the honest fallback.
func (a *app) appAccessHost() string {
	if host := a.panelHostnameForApps(); host != "" {
		return host
	}
	return a.serverIPRC6()
}

// catalogAccessURL builds scheme://<host>:<port>/ for a Docker app.
func (a *app) catalogAccessURL(scheme string, port int) string {
	host := a.appAccessHost()
	if host == "" || port < 1 || port > 65535 {
		return ""
	}
	if scheme != "https" {
		scheme = "http"
	}
	return fmt.Sprintf("%s://%s:%d/", scheme, host, port)
}

// --- dedicated proxy vhost (HTTPS / basic-auth HTTP) ---------------------------

func (a *app) nginxAppVhostDir() (avail, enabled string) {
	if v := getenv("LIRA_NGINX_APP_VHOST_DIR"); v != "" {
		return v, v
	}
	if a.prov != nil && a.prov.cfg.NginxAvailable != "" {
		return a.prov.cfg.NginxAvailable, a.prov.cfg.NginxEnabled
	}
	return defaultNginxAvailable(), defaultNginxEnabled()
}

func (a *app) appVhostPath(stack string) string {
	avail, _ := a.nginxAppVhostDir()
	return filepath.Join(avail, "lirapanel-app-"+stack+".conf")
}

func (a *app) appCertDir() string {
	if v := getenv("LIRA_APP_CERT_DIR"); v != "" {
		return v
	}
	return "/etc/lirapanel/app-certs"
}

// rc23Certbot issues a Let's Encrypt certificate for the panel
// hostname via webroot. A var so tests can stub it. Failure is not
// fatal: the caller falls back to a labelled self-signed cert.
var rc23Certbot = func(ctx context.Context, a *app, host string) error {
	if a.prov == nil {
		return fmt.Errorf("demo mode")
	}
	if err := func() error {
		e := os.MkdirAll(filepath.Join(acmeWebroot(), ".well-known", "acme-challenge"), 0o755)
		chmodDirs127(filepath.Join(acmeWebroot(), ".well-known", "acme-challenge"))
		return e
	}(); err != nil {
		return err
	}
	email := a.store.Setting("panel_ssl_email")
	args := append([]string{"certonly", "--webroot", "-w", acmeWebroot(), "-d", host,
		"--non-interactive", "--agree-tos", "--keep-until-expiring", "--cert-name", host}, certbotHookArgs()...)
	if email != "" {
		args = append(args, "-m", email)
	} else {
		args = append(args, "--register-unsafely-without-email")
	}
	cctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	_, err := runCertbotWithHookRetry(func(aa []string) (string, error) {
		return rc8RunOutput(cctx, "", a.prov.cfg.CertbotBin, aa...)
	}, args)
	return err
}

// appTLSCert resolves the certificate for an HTTPS app proxy:
// the panel hostname's Let's Encrypt cert when present (issuing one
// first when the hostname is set and DNS presumably points here),
// otherwise a per-stack self-signed cert with SANs for the hostname
// and server IP. Returns cert/key paths and the honest cert type:
// "letsencrypt" or "self-signed".
func (a *app) appTLSCert(ctx context.Context, stack, host string) (certFile, keyFile, certType string, err error) {
	if host != "" && net.ParseIP(host) == nil && validDomain(host) {
		dir := letsEncryptLiveDir(host)
		cert, key := filepath.Join(dir, "fullchain.pem"), filepath.Join(dir, "privkey.pem")
		if _, e1 := os.Stat(cert); e1 == nil {
			if _, e2 := os.Stat(key); e2 == nil {
				return cert, key, "letsencrypt", nil
			}
		}
		// No cert yet: try Let's Encrypt once (bounded). LE needs
		// the hostname's DNS A record pointing at this server and
		// port 80 reachable; on any failure we fall through to
		// self-signed and label it as such — HTTPS still works.
		if getenv("LIRA_SKIP_APP_CERTBOT") != "1" {
			if cerr := rc23Certbot(ctx, a, host); cerr == nil {
				if _, e1 := os.Stat(cert); e1 == nil {
					if _, e2 := os.Stat(key); e2 == nil {
						return cert, key, "letsencrypt", nil
					}
				}
			} else if a.log != nil {
				a.log.Warn("app HTTPS: Let's Encrypt failed, using self-signed", "host", host, "error", cerr.Error())
			}
		}
	}
	// Self-signed (IP access, or LE unavailable). Reuse per stack.
	dir := a.appCertDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", "", err
	}
	certFile = filepath.Join(dir, stack+".crt")
	keyFile = filepath.Join(dir, stack+".key")
	if _, e1 := os.Stat(certFile); e1 == nil {
		if _, e2 := os.Stat(keyFile); e2 == nil {
			return certFile, keyFile, "self-signed", nil
		}
	}
	sans := []string{}
	cn := host
	if cn == "" {
		cn = a.serverIPRC6()
	}
	if cn == "" {
		cn = "localhost"
	}
	if net.ParseIP(cn) != nil {
		sans = append(sans, "IP:"+cn)
	} else {
		sans = append(sans, "DNS:"+cn)
	}
	if ip := a.serverIPRC6(); ip != "" && ip != cn {
		sans = append(sans, "IP:"+ip)
	}
	if hn := a.panelHostnameForApps(); hn != "" && hn != cn {
		sans = append(sans, "DNS:"+hn)
	}
	out, oerr := rc8RunOutput(ctx, "", opensslBin(), "req", "-x509", "-newkey", "rsa:2048",
		"-nodes", "-days", "825", "-subj", "/CN="+cn,
		"-addext", "subjectAltName="+strings.Join(sans, ","),
		"-keyout", keyFile, "-out", certFile)
	if oerr != nil {
		return "", "", "", fmt.Errorf("could not create self-signed certificate with openssl: %s", strings.TrimSpace(out))
	}
	_ = os.Chmod(keyFile, 0o600)
	_ = os.Chmod(certFile, 0o644)
	return certFile, keyFile, "self-signed", nil
}

// appDedicatedVhost renders the per-stack nginx server block on its
// own port, proxying the ROOT path to the app (absolute asset paths
// keep working, unlike the /apps/<stack>/ sub-path).
func (a *app) appDedicatedVhost(stack string, appPort, proxyPort int, scheme, host string, basicAuth bool, certFile, keyFile string) string {
	serverName := host
	if serverName == "" || net.ParseIP(serverName) != nil {
		serverName = "_"
	}
	auth := ""
	if basicAuth {
		auth = fmt.Sprintf("        auth_basic \"LiraPanel app %s\";\n        auth_basic_user_file %s;\n",
			stack, a.appHtpasswdPath(stack))
	}
	listen := fmt.Sprintf("    listen %d;\n    listen [::]:%d;\n", proxyPort, proxyPort)
	sslLines := ""
	if scheme == "https" {
		listen = fmt.Sprintf("    listen %d ssl;\n    listen [::]:%d ssl;\n", proxyPort, proxyPort)
		sslLines = fmt.Sprintf("    ssl_certificate %s;\n    ssl_certificate_key %s;\n    ssl_protocols TLSv1.2 TLSv1.3;\n", certFile, keyFile)
	}
	return fmt.Sprintf(`# Managed by LiraPanel rc23 — Docker app %s (%s dedicated proxy port). Do not edit manually.
server {
%s    server_name %s;
    client_max_body_size 100m;
%s    location / {
%s        proxy_pass http://127.0.0.1:%d;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto %s;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 300s;
        proxy_send_timeout 300s;
    }
}
`, stack, scheme, listen, serverName, sslLines, auth, appPort, scheme)
}

// writeAppDedicatedProxy writes + enables the dedicated proxy vhost
// (creating the TLS cert for HTTPS) and reloads nginx, restoring the
// previous vhost on failure. Returns the cert type for HTTPS.
func (a *app) writeAppDedicatedProxy(ctx context.Context, stack string, appPort, proxyPort int, scheme string, basicAuth bool) (string, error) {
	if !stackNameRe.MatchString(stack) {
		return "", fmt.Errorf("invalid stack name %q", stack)
	}
	if appPort < 1 || appPort > 65535 || proxyPort < 1 || proxyPort > 65535 || appPort == proxyPort {
		return "", fmt.Errorf("invalid app/proxy port %d/%d", appPort, proxyPort)
	}
	host := a.appAccessHost()
	certFile, keyFile, certType := "", "", ""
	if scheme == "https" {
		var err error
		certFile, keyFile, certType, err = a.appTLSCert(ctx, stack, host)
		if err != nil {
			return "", err
		}
	}
	avail, enabled := a.nginxAppVhostDir()
	if err := os.MkdirAll(avail, 0o755); err != nil {
		return "", err
	}
	if err := os.MkdirAll(enabled, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(avail, "lirapanel-app-"+stack+".conf")
	link := filepath.Join(enabled, "lirapanel-app-"+stack+".conf")
	prev, prevErr := os.ReadFile(path)
	content := a.appDedicatedVhost(stack, appPort, proxyPort, scheme, host, basicAuth, certFile, keyFile)
	if err := writeFileAtomic(path, []byte(content), 0o644); err != nil {
		return "", err
	}
	if enabled != avail {
		_ = os.Remove(link)
		if err := os.Symlink(path, link); err != nil {
			_ = writeFileAtomic(link, []byte(content), 0o644)
		}
	}
	if a.prov != nil {
		if err := a.prov.reloadNginx(ctx); err != nil {
			if prevErr == nil {
				_ = writeFileAtomic(path, prev, 0o644)
			} else {
				_ = os.Remove(path)
				if enabled != avail {
					_ = os.Remove(link)
				}
			}
			_ = a.prov.reloadNginx(ctx)
			return "", fmt.Errorf("nginx rejected the %s proxy for %s (previous config restored): %w", scheme, stack, err)
		}
	}
	return certType, nil
}

// removeAppDedicatedProxy drops the dedicated vhost + self-signed
// cert for a stack (Let's Encrypt certs are shared — never deleted).
func (a *app) removeAppDedicatedProxy(stack string) {
	avail, enabled := a.nginxAppVhostDir()
	_ = os.Remove(filepath.Join(avail, "lirapanel-app-"+stack+".conf"))
	if enabled != avail {
		_ = os.Remove(filepath.Join(enabled, "lirapanel-app-"+stack+".conf"))
	}
	_ = os.Remove(filepath.Join(a.appCertDir(), stack+".crt"))
	_ = os.Remove(filepath.Join(a.appCertDir(), stack+".key"))
}

// writeBasicAuthFile hashes user/password into the stack htpasswd
// file (apr1 via openssl stdin; the password never touches argv,
// disk, or state).
func (a *app) writeBasicAuthFile(stack, user, password string) error {
	out, err := rc8RunOutput(context.Background(), password+"\n", opensslBin(), "passwd", "-apr1", "-stdin")
	hash := strings.TrimSpace(out)
	if err != nil || !strings.HasPrefix(hash, "$apr1$") {
		return fmt.Errorf("could not hash the access password with openssl: %s", strings.TrimSpace(out))
	}
	if err := os.MkdirAll(a.nginxAppsAuthDir(), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(a.appHtpasswdPath(stack), []byte(user+":"+hash+"\n"), 0o644)
}

// localizeComposeBind rewrites the app service port bind to
// 127.0.0.1 (public=false) or all interfaces (public=true).
func localizeComposeBind(yaml string, hostPort int, public bool) string {
	lines := strings.Split(yaml, "\n")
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
		if public && (ip == "127.0.0.1" || ip == "localhost") {
			lines[i] = strings.Replace(line, ip+":", "", 1)
		}
		if !public && ip == "" {
			lines[i] = strings.Replace(line, strconv.Itoa(p)+":", "127.0.0.1:"+strconv.Itoa(p)+":", 1)
		}
		break
	}
	return strings.Join(lines, "\n")
}

// freeProxyPort allocates a dedicated proxy port distinct from the
// app port and every recorded stack/proxy port.
func (a *app) freeProxyPort(exclude int) int {
	for i := 0; i < 20; i++ {
		p := a.freeCatalogPort()
		if p != 0 && p != exclude {
			used := false
			for _, rec := range a.store.Resources("docker_stacks") {
				if int(fieldInt(rec, "proxy_port")) == p {
					used = true
				}
			}
			if !used {
				return p
			}
		}
	}
	return 0
}

// applyDockerAccessChoice switches an EXISTING stack to the chosen
// scheme/credentials in place (data preserved): compose bind +
// public-URL env rewritten, containers recreated, dedicated proxy +
// basic auth + UFW updated, record fields saved. Pasted credentials
// on an existing stack gate it with basic auth (the app admin
// already exists inside the app and cannot be re-created from here).
func (a *app) applyDockerAccessChoice(ctx context.Context, rec Resource, choice dockerAccessChoice) (map[string]any, error) {
	name := fieldStr(rec, "name")
	catalogID := fieldStr(rec, "catalog_id")
	if catalogAccessType(catalogID) != "http" {
		return nil, fmt.Errorf("access scheme applies to web apps only")
	}
	port := int(fieldInt(rec, "port"))
	if bindPort, _, found := stackComposeBind(name); found && bindPort > 0 {
		port = bindPort
	}
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("stack port is unknown — reinstall or check the stack compose file")
	}
	composeFile, found := stackComposeFile(name)
	if !found {
		return nil, fmt.Errorf("stack compose file not found for %s", name)
	}
	data, err := os.ReadFile(composeFile)
	if err != nil {
		return nil, err
	}
	basicAuth := choice.Pasted // existing app: pasted pair gates via basic auth
	proxyPort := int(fieldInt(rec, "proxy_port"))
	dedicated := choice.Scheme == "https" || basicAuth
	if dedicated && (proxyPort < 1 || proxyPort == port) {
		proxyPort = a.freeProxyPort(port)
		if proxyPort == 0 {
			return nil, fmt.Errorf("could not allocate a free proxy port; try again")
		}
	}
	accessURL := a.catalogAccessURL(choice.Scheme, port)
	if dedicated {
		accessURL = a.catalogAccessURL(choice.Scheme, proxyPort)
	}
	// Compose: localhost bind behind the proxy, public bind for the
	// plain-HTTP direct port; public-URL env follows the final URL.
	newYAML := localizeComposeBind(string(data), port, !dedicated)
	if env := catalogPublicEnv(catalogID, accessURL); len(env) > 0 {
		newYAML = strings.Join(upsertComposeAppEnv(strings.Split(newYAML, "\n"), env), "\n")
	}
	if err := validateComposeYAML(newYAML); err != nil {
		return nil, fmt.Errorf("compose rewrite failed safety validation: %w", err)
	}
	compose := a.prov.composeArgv(ctx)
	if compose == nil {
		return nil, fmt.Errorf("Docker Compose is not available, so the access change could not be applied")
	}
	dir := filepath.Join(dockerStackRoot(), name)
	psArgs := append(append([]string{}, compose[1:]...),
		"-p", name, "-f", composeFile, "--project-directory", dir, "ps", "-q")
	psOut, psErr := rc8RunOutput(ctx, "", compose[0], psArgs...)
	if psErr != nil {
		return nil, fmt.Errorf("could not check whether %s is running: %w", name, psErr)
	}
	wasRunning := strings.TrimSpace(psOut) != ""
	if newYAML != string(data) {
		if err := writeFileAtomic(composeFile, []byte(newYAML), 0o600); err != nil {
			return nil, err
		}
		if wasRunning {
			upArgs := append(append([]string{}, compose[1:]...),
				"-p", name, "-f", composeFile, "--project-directory", dir, "up", "-d")
			upCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			upErr := rc8RunStreaming(upCtx, nil, compose[0], upArgs, func(string) {})
			cancel()
			if upErr != nil {
				_ = writeFileAtomic(composeFile, data, 0o600)
				restoreCtx, rcancel := context.WithTimeout(context.Background(), 5*time.Minute)
				_ = rc8RunStreaming(restoreCtx, nil, compose[0], upArgs, func(string) {})
				rcancel()
				return nil, fmt.Errorf("applying the access change failed (previous setup restored): %w", upErr)
			}
		}
	}
	certType := ""
	if basicAuth && choice.Password != "" {
		// Empty password = keep the existing htpasswd gate as-is
		// (scheme switch without new credentials).
		if err := a.writeBasicAuthFile(name, choice.Username, choice.Password); err != nil {
			return nil, err
		}
	}
	if dedicated {
		ct, err := a.writeAppDedicatedProxy(ctx, name, port, proxyPort, choice.Scheme, basicAuth)
		if err != nil {
			return nil, err
		}
		certType = ct
		_ = a.ensureCatalogPortOpen(ctx, rec.ID, proxyPort)
	} else {
		a.removeAppDedicatedProxy(name)
		if a.prov != nil {
			_ = a.prov.reloadNginx(ctx)
		}
		proxyPort = 0
		_ = a.ensureCatalogPortOpen(ctx, rec.ID, port)
	}
	// Secondary /apps/<stack>/ snippet follows basic auth too.
	_ = a.writeAppProxy(ctx, name, port, basicAuth)
	if rec.ID != "" {
		fields := map[string]any{
			"scheme": choice.Scheme, "proxy_port": int64(proxyPort),
			"access_url": accessURL, "url": accessURL,
			"public_bind": !dedicated, "cert_type": certType,
			"basic_auth": basicAuth,
		}
		if basicAuth {
			fields["basic_auth_user"] = choice.Username
			fields["credential_kind"] = "basic_auth"
			fields["credential_source"] = "pasted"
		}
		a.store.UpdateResource("docker_stacks", rec.ID, fields)
		if fresh, ok := a.store.Resource("docker_stacks", rec.ID); ok {
			rec = *fresh
		}
	}
	info := a.stackAccessInfo(rec)
	info["access_url"] = accessURL
	info["url"] = accessURL
	if choice.Pasted && choice.Password != "" {
		info["username"] = choice.Username
		info["password_once"] = choice.Password
		info["credential_source"] = "pasted"
		info["credential_kind"] = "basic_auth"
		info["note"] = "Access updated: " + accessURL + " now asks for the username/password you pasted (basic auth in front of the app; the app's own admin login is unchanged). No other password was created."
	}
	return info, nil
}

// --- Fail2ban unban -------------------------------------------------------------

var jailNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func (a *app) handleFail2banUnban(w http.ResponseWriter, r *http.Request) {
	body := readJSONBody(r)
	jail := bodyStr(body, "jail")
	ip := bodyStr(body, "ip")
	if !jailNameRe.MatchString(jail) {
		writeError(w, r, http.StatusBadRequest, "validation", "jail must be a fail2ban jail name (letters/numbers/._-)")
		return
	}
	if net.ParseIP(ip) == nil {
		writeError(w, r, http.StatusBadRequest, "validation", "ip must be a valid IP address")
		return
	}
	if a.prov == nil {
		writeError(w, r, http.StatusNotImplemented, "demo_mode",
			"Demo mode: fail2ban is not running here, so nothing was unbanned. On the real server this runs fail2ban-client set "+jail+" unbanip "+ip+".")
		return
	}
	bin := a.prov.v4().Fail2banBin
	out, err := rc8RunOutput(r.Context(), "", bin, "set", jail, "unbanip", ip)
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "provision_failed",
			"fail2ban could not unban "+ip+" from jail "+jail+": "+strings.TrimSpace(out+" "+err.Error()))
		return
	}
	a.job(userFrom(r.Context()).OrganizationID, "security.fail2ban_unban", jail+" "+ip, "succeeded", "Unbanned "+ip+" from "+jail)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true,
		"data":    map[string]any{"jail": jail, "ip": ip, "unbanned": true, "output": strings.TrimSpace(out)},
		"message": ip + " unbanned from jail " + jail + "."})
}

// parseBannedIPs extracts the "Banned IP list:" line from
// `fail2ban-client status <jail>` output.
func parseBannedIPs(statusOut string) []string {
	for _, line := range strings.Split(statusOut, "\n") {
		if idx := strings.Index(line, "Banned IP list:"); idx >= 0 {
			rest := strings.TrimSpace(line[idx+len("Banned IP list:"):])
			if rest == "" {
				return []string{}
			}
			ips := []string{}
			for _, f := range strings.Fields(rest) {
				if net.ParseIP(f) != nil {
					ips = append(ips, f)
				}
			}
			return ips
		}
	}
	return []string{}
}

// --- ClamAV status / scan / update ----------------------------------------------

func clamavBin() string    { return envOr("LIRA_CLAMSCAN_BIN", "clamscan") }
func freshclamBin() string { return envOr("LIRA_FRESHCLAM_BIN", "freshclam") }
func clamavDBDir() string  { return envOr("LIRA_CLAMAV_DB_DIR", "/var/lib/clamav") }

func (a *app) clamavStatus(ctx context.Context) map[string]any {
	path, lookErr := exec.LookPath(clamavBin())
	installed := lookErr == nil
	st := map[string]any{
		"installed": installed,
		"daemon":    "unknown",
		"version":   "",
		"note":      "ClamAV is installed and enabled by default (install.sh --with-clamav; opt out with --without-clamav). The daemon uses roughly 1 GB RAM for signatures.",
	}
	if !installed {
		st["note"] = "ClamAV is not installed, so no scan can run (nothing faked). Install it with: curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-clamav"
		return st
	}
	if out, err := rc8RunOutput(ctx, "", path, "--version"); err == nil {
		st["version"] = strings.TrimSpace(strings.Split(out, "\n")[0])
	}
	if a.prov != nil {
		active, enabled := a.serviceState(ctx, currentOSInfo().ClamAVUnit)
		switch {
		case active:
			st["daemon"] = "active"
		case enabled:
			st["daemon"] = "enabled (not running)"
		default:
			st["daemon"] = "inactive"
		}
		st["daemon_active"] = active
	}
	// Definitions freshness: newest signature database mtime.
	var newest time.Time
	for _, name := range []string{"daily.cld", "daily.cvd", "main.cld", "main.cvd", "bytecode.cld", "bytecode.cvd"} {
		if fi, err := os.Stat(filepath.Join(clamavDBDir(), name)); err == nil && fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
	}
	if !newest.IsZero() {
		st["definitions_updated_at"] = newest.UTC().Format(time.RFC3339)
	} else {
		st["definitions_updated_at"] = ""
		st["definitions_note"] = "No signature database found in " + clamavDBDir() + " yet — run Update definitions (freshclam)."
	}
	st["last_scan_at"] = a.store.Setting("clamav_last_scan_at")
	st["last_scan_status"] = a.store.Setting("clamav_last_scan_status")
	st["last_scan_target"] = a.store.Setting("clamav_last_scan_target")
	return st
}

func (a *app) handleClamAVStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"data": a.clamavStatus(r.Context())})
}

// handleClamAVScan scans one website, all websites (/var/www), or
// the web home. Infected files are reported, never auto-deleted.
func (a *app) handleClamAVScan(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	body := readJSONBody(r)
	target := strings.ToLower(bodyStr(body, "target"))
	websiteID := bodyStr(body, "website_id")
	path, lookErr := exec.LookPath(clamavBin())
	if lookErr != nil {
		writeError(w, r, http.StatusNotImplemented, "not_installed",
			"ClamAV is not installed, so no scan was run (nothing faked). Install with: curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-clamav")
		return
	}
	if a.prov == nil {
		writeError(w, r, http.StatusNotImplemented, "demo_mode", "Demo mode: no site files to scan.")
		return
	}
	scanPath, label := "", ""
	switch {
	case websiteID != "":
		site, ok := a.store.Website(websiteID)
		if !ok || !a.canAccessWebsite(actor, *site) {
			writeError(w, r, http.StatusNotFound, "not_found", "Website not found")
			return
		}
		scanPath, label = a.prov.docRoot(site.Domain), site.Domain
	case target == "home" || target == "websites" || target == "all":
		if actor.Role == RoleCustomer {
			writeError(w, r, http.StatusForbidden, "forbidden", "Scanning all websites needs an admin/reseller account; scan your own website instead")
			return
		}
		scanPath, label = a.prov.cfg.WebRoot, "all websites ("+a.prov.cfg.WebRoot+")"
	default:
		writeError(w, r, http.StatusBadRequest, "validation", "Send website_id, or target \"websites\" to scan the web home")
		return
	}
	if _, err := os.Stat(scanPath); err != nil {
		writeError(w, r, http.StatusBadRequest, "validation", "Scan path does not exist yet: "+scanPath)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	out, runErr := exec.CommandContext(ctx, path, "-r", "-i", "--no-summary", scanPath).CombinedOutput()
	status := "clean"
	if runErr != nil {
		if ee, ok := runErr.(*exec.ExitError); ok && ee.ExitCode() == 1 {
			status = "infected files found — review output, do not auto-delete"
		} else if ctx.Err() != nil {
			status = "scan timed out after 15 minutes (partial output below)"
		} else {
			status = "scan error: " + runErr.Error()
		}
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) > 200 {
		lines = append(lines[:200], fmt.Sprintf("… (%d more lines truncated)", len(lines)-200))
	}
	a.store.SetSetting("clamav_last_scan_at", time.Now().UTC().Format(time.RFC3339))
	a.store.SetSetting("clamav_last_scan_status", status)
	a.store.SetSetting("clamav_last_scan_target", label)
	a.job(actor.OrganizationID, "security.clamav_scan", label, "succeeded", status)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"target": label, "path": scanPath, "status": status,
		"output": strings.Join(lines, "\n"),
		"note":   "Infected files are reported only — the panel never auto-deletes them. Review, then remove or restore from backup.",
	}})
}

func (a *app) handleClamAVUpdate(w http.ResponseWriter, r *http.Request) {
	path, lookErr := exec.LookPath(freshclamBin())
	if lookErr != nil {
		writeError(w, r, http.StatusNotImplemented, "not_installed",
			"ClamAV is not installed, so definitions cannot update. Install with: curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s -- --with-clamav")
		return
	}
	if a.prov == nil {
		writeError(w, r, http.StatusNotImplemented, "demo_mode", "Demo mode: freshclam is not run here.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, path).CombinedOutput()
	tail := strings.TrimSpace(string(out))
	if lines := strings.Split(tail, "\n"); len(lines) > 30 {
		tail = strings.Join(lines[len(lines)-30:], "\n")
	}
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "provision_failed",
			"freshclam failed (the clamav-freshclam service may already be updating — wait a minute and check status): "+tail)
		return
	}
	a.job(userFrom(r.Context()).OrganizationID, "security.clamav_update", "definitions", "succeeded", "freshclam completed")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"updated": true, "output": tail, "clamav": a.clamavStatus(r.Context()),
	}, "message": "ClamAV definitions updated."})
}

// --- Install-command builder ------------------------------------------------------

type installFeature struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Desc    string `json:"description"`
	Default bool   `json:"default"`
	Group   string `json:"group"`
}

// installFeatures is the single catalog behind the panel Install
// Command builder, the API, and docs/INSTALL-COMMAND-BUILDER.md.
// Every ID maps to installer flags --with-<id> / --without-<id>.
var installFeatures = []installFeature{
	{"nginx", "Nginx web server (required)", "Panel UI + websites; installer refuses --without-nginx", true, "Core"},
	{"mariadb", "MariaDB database", "Website databases (alias --with-mysql)", true, "Core"},
	{"php", "PHP-FPM (base)", "Default PHP for websites/webmail/phpMyAdmin", true, "Core"},
	{"ssl", "SSL (Certbot)", "Let's Encrypt certificates via Certbot", true, "Core"},
	{"phpmyadmin", "phpMyAdmin", "Database manager at /phpmyadmin (Debian/Ubuntu)", true, "Core"},
	{"filemanager", "File Manager", "Built-in panel file manager (API-enforced)", true, "Core"},
	{"backups", "Backups", "Built-in panel backups + schedules (API-enforced)", true, "Core"},
	{"email", "Email server", "Postfix + Dovecot (IMAP/POP3) + OpenDKIM", true, "Core"},
	{"dns", "DNS server (BIND9)", "Authoritative DNS, 53/tcp+udp", true, "Core"},
	{"ftp", "FTP server", "vsftpd FTP accounts", true, "Core"},
	{"webmail", "WebMail", "Browser webmail at /webmail", false, "Core"},
	{"docker", "Docker", "Docker + Compose for one-click apps and stacks", false, "Apps"},
	{"node", "Node.js", "Node.js + npm for Node apps", false, "Apps"},
	{"python", "Python", "python3-venv + pip for Python apps", true, "Apps"},
	{"redis", "Redis", "Redis cache/queue server (127.0.0.1 only)", false, "Apps"},
	{"rclone", "rclone", "S3 backup uploads", false, "Apps"},
	{"ruby", "Ruby", "Ruby + bundler for Ruby apps", false, "Apps"},
	{"golang", "Go", "Go toolchain for Go apps", false, "Apps"},
	{"bun", "Bun (manual)", "Records the choice + prints manual install steps", false, "Apps"},
	{"fail2ban", "Fail2ban", "Bans IPs after repeated failed logins (SSH + panel)", true, "Security"},
	{"clamav", "ClamAV antivirus", "Malware scans; daemon uses ~1 GB RAM for signatures", true, "Security"},
	{"rspamd", "Rspamd", "Spam filtering (milter wiring is a manual tested step)", false, "Security"},
	{"modsecurity", "ModSecurity WAF", "Nginx ModSecurity + OWASP CRS (DetectionOnly first)", false, "Security"},
	{"php84", "PHP 8.4", "Extra PHP version (OS repo: ondrej PPA Ubuntu / sury Debian / Remi EL)", false, "PHP & web"},
	{"php83", "PHP 8.3", "Extra PHP version (distro or OS repo above)", false, "PHP & web"},
	{"php82", "PHP 8.2", "Extra PHP version (OS repo: ondrej PPA Ubuntu / sury Debian / Remi EL)", false, "PHP & web"},
	{"apache", "Apache (stopped)", "Installed stopped with a template; nginx stays on 80", false, "PHP & web"},
	{"openlitespeed", "OpenLiteSpeed (manual)", "Records the choice + prints manual install steps", false, "PHP & web"},
	{"postgres", "PostgreSQL store", "PostgreSQL JSONB state store instead of the JSON file", false, "Platform"},
	{"mtls", "mTLS agents", "Mutual-TLS listener for remote agents (:8443)", false, "Platform"},
}

// buildInstallCommand renders the copy-paste installer command for a
// feature selection. Every feature is emitted explicitly
// (--with-x / --without-x) so the command means exactly what the
// checkboxes show, on fresh install and upgrade alike.
func buildInstallCommand(selected map[string]bool) string {
	parts := []string{"curl -fsSL https://lirapanel.com/release/install.sh | sudo bash -s --"}
	for _, f := range installFeatures {
		on, ok := selected[f.ID]
		if !ok {
			on = f.Default
		}
		if on {
			parts = append(parts, "--with-"+f.ID)
		} else {
			parts = append(parts, "--without-"+f.ID)
		}
	}
	return strings.Join(parts, " ")
}

func (a *app) handleInstallCommand(w http.ResponseWriter, r *http.Request) {
	selected := map[string]bool{}
	if r.Method == http.MethodPost {
		body := readJSONBody(r)
		if feats, ok := body["features"].(map[string]any); ok {
			for k, v := range feats {
				if b, ok := v.(bool); ok {
					selected[k] = b
				}
			}
		}
		if list, ok := body["selected"].([]any); ok {
			for _, f := range installFeatures {
				selected[f.ID] = false
			}
			for _, v := range list {
				if s, ok := v.(string); ok {
					selected[s] = true
				}
			}
		}
	} else if q := r.URL.Query().Get("features"); q != "" {
		for _, f := range installFeatures {
			selected[f.ID] = false
		}
		for _, id := range strings.Split(q, ",") {
			selected[strings.TrimSpace(id)] = true
		}
	}
	known := map[string]bool{}
	for _, f := range installFeatures {
		known[f.ID] = true
	}
	for id := range selected {
		if !known[id] {
			writeError(w, r, http.StatusBadRequest, "validation", "unknown install feature: "+id)
			return
		}
	}
	effective := map[string]bool{}
	for _, f := range installFeatures {
		if v, ok := selected[f.ID]; ok {
			effective[f.ID] = v
		} else {
			effective[f.ID] = f.Default
		}
	}
	ids := make([]string, 0, len(effective))
	for id, on := range effective {
		if on {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"command":  buildInstallCommand(selected),
		"features": installFeatures,
		"selected": effective,
		"enabled":  ids,
		"note":     "Run inside the extracted release folder on the VPS. Add --dry-run first to preview. Fail2ban and ClamAV are ON by default; unchecking them emits --without-fail2ban / --without-clamav.",
	}})
}
