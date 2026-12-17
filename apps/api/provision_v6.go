// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.6.0 provisioning (part A): Node/Python apps behind nginx reverse
// proxy + systemd units, git deployments with releases/rollback, per-site
// cache toggles (Redis object cache constants + nginx fastcgi_cache) and
// backups v2 helpers (S3 upload via rclone/aws, openssl encryption).
//
// Same rules as provision.go: typed functions only, strict validation,
// external programs run via exec arg arrays (never a shell string), and
// every path/binary is env-configurable so tests run in temp dirs with
// stub binaries. Secrets (app env vars, S3 keys, backup passphrase) are
// never placed in argv: env vars go into the 0640 systemd unit, S3 keys
// and the openssl passphrase go into the child process environment.

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// --- v6 env configuration ---------------------------------------------------

type v6Config struct {
	AppRoot         string // LIRA_APP_ROOT
	SystemdDir      string // LIRA_SYSTEMD_DIR
	AppLogDir       string // LIRA_APP_LOG_DIR
	NginxSnippets   string // LIRA_NGINX_SNIPPETS (per-site cache snippets)
	NginxConfD      string // LIRA_NGINX_CONF_D (http-level fastcgi_cache_path)
	FastcgiCacheDir string // LIRA_FASTCGI_CACHE_DIR
	WebUser         string // LIRA_WEB_USER
	NodeBin         string // LIRA_NODE_BIN
	NpmBin          string // LIRA_NPM_BIN
	PythonBin       string // LIRA_PYTHON_BIN
	RubyBin         string // LIRA_RUBY_BIN
	BundleBin       string // LIRA_BUNDLE_BIN
	GoBin           string // LIRA_GO_BIN
	BunBin          string // LIRA_BUN_BIN
	PHPBin          string // LIRA_PHP_BIN (queue workers)
	ComposerBin     string // LIRA_COMPOSER_BIN
	GitBin          string // LIRA_GIT_BIN
	RedisCliBin     string // LIRA_REDIS_CLI_BIN
	OpensslBin      string // LIRA_OPENSSL_BIN
	RcloneBin       string // LIRA_RCLONE_BIN
	AwsBin          string // LIRA_AWS_BIN
}

func (p *Provisioner) v6() v6Config {
	return v6Config{
		AppRoot:         envOr("LIRA_APP_ROOT", "/var/lib/lirapanel/apps"),
		SystemdDir:      envOr("LIRA_SYSTEMD_DIR", "/etc/systemd/system"),
		AppLogDir:       envOr("LIRA_APP_LOG_DIR", "/var/log/lirapanel/apps"),
		NginxSnippets:   envOr("LIRA_NGINX_SNIPPETS", "/etc/nginx/snippets/lirapanel"),
		NginxConfD:      envOr("LIRA_NGINX_CONF_D", "/etc/nginx/conf.d"),
		FastcgiCacheDir: envOr("LIRA_FASTCGI_CACHE_DIR", "/var/cache/nginx/lirapanel"),
		WebUser:         currentOSInfo().WebUser,
		NodeBin:         envOr("LIRA_NODE_BIN", "node"),
		NpmBin:          envOr("LIRA_NPM_BIN", "npm"),
		PythonBin:       envOr("LIRA_PYTHON_BIN", "python3"),
		RubyBin:         envOr("LIRA_RUBY_BIN", "ruby"),
		BundleBin:       envOr("LIRA_BUNDLE_BIN", "bundle"),
		GoBin:           envOr("LIRA_GO_BIN", "go"),
		BunBin:          envOr("LIRA_BUN_BIN", "bun"),
		PHPBin:          envOr("LIRA_PHP_BIN", "php"),
		ComposerBin:     envOr("LIRA_COMPOSER_BIN", "composer"),
		GitBin:          envOr("LIRA_GIT_BIN", "git"),
		RedisCliBin:     envOr("LIRA_REDIS_CLI_BIN", "redis-cli"),
		OpensslBin:      envOr("LIRA_OPENSSL_BIN", "openssl"),
		RcloneBin:       envOr("LIRA_RCLONE_BIN", "rclone"),
		AwsBin:          envOr("LIRA_AWS_BIN", "aws"),
	}
}

// runV6 is p.run plus working directory and extra environment, with a
// longer timeout for clone/build/upload. Args must never contain secrets
// (they are echoed in errors, like p.run).
func (p *Provisioner) runV6(ctx context.Context, dir string, extraEnv []string, stdin, name string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s failed: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(tailText(string(out), 2000)))
	}
	return string(out), nil
}

func tailText(s string, max int) string {
	if len(s) > max {
		return s[len(s)-max:]
	}
	return s
}

func tailLinesText(s string, lines int) string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return ""
	}
	ls := strings.Split(s, "\n")
	if len(ls) > lines {
		ls = ls[len(ls)-lines:]
	}
	return strings.Join(ls, "\n")
}

// binAvailable reports whether a configured binary can be executed.
func binAvailable(bin string) bool {
	_, err := exec.LookPath(bin)
	return err == nil
}

// absBin resolves a binary to an absolute path for systemd ExecStart
// (systemd requires absolute paths). Falls back to /usr/bin/<name> when
// the runtime is not installed yet, so the unit can still be written and
// the error surfaces honestly at service start.
func absBin(bin string) string {
	if filepath.IsAbs(bin) {
		return bin
	}
	if path, err := exec.LookPath(bin); err == nil {
		if abs, err := filepath.Abs(path); err == nil {
			return abs
		}
		return path
	}
	return filepath.Join("/usr/bin", bin)
}

// --- Node/Python apps --------------------------------------------------------

var (
	appSlugRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,62}$`)
	// envKeyRe is defined in provision_v5.go (same pattern).
	releaseRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	branchRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,127}$`)
	bucketRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	regionRe   = regexp.MustCompile(`^([a-z]{2}(-[a-z]+)+-[0-9]|auto)$`)
	repoPathRe = regexp.MustCompile(`^/[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)+\.git$`)
)

// appSlugFromName derives a systemd/filesystem-safe slug from a display name.
func appSlugFromName(name string) string {
	var b strings.Builder
	lastDash := true // also trims leading dashes/digits handling below
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug != "" && slug[0] >= '0' && slug[0] <= '9' {
		slug = "app-" + slug
	}
	if len(slug) > 63 {
		slug = strings.Trim(slug[:63], "-")
	}
	return slug
}

func validAppSlug(s string) bool { return appSlugRe.MatchString(s) }

// startPreset is one allowlisted start command. Users pick a preset id
// (or the exact label); a free-form shell command is never accepted.
type startPreset struct {
	ID      string
	Runtime string // node | python | ruby | go | bun
	Label   string
}

var startPresets = []startPreset{
	{"node-server", "node", "node server.js"},
	{"node-index", "node", "node index.js"},
	{"node-app", "node", "node app.js"},
	{"npm-start", "node", "npm start"},
	{"gunicorn-app", "python", "gunicorn app:app"},
	{"uvicorn-main", "python", "uvicorn main:app"},
	{"python-app", "python", "python app.py"},
	{"ruby-puma", "ruby", "bundle exec puma -b tcp://127.0.0.1:PORT"},
	{"ruby-app", "ruby", "ruby app.rb"},
	{"go-app", "go", "./app"},
	{"go-run", "go", "go run ."},
	{"bun-start", "bun", "bun run start"},
	{"bun-index", "bun", "bun index.ts"},
}

// appRuntimes is the allowlist of app runtimes (start presets above).
var appRuntimes = []string{"node", "python", "ruby", "go", "bun"}

func validAppRuntime(runtime string) bool {
	for _, r := range appRuntimes {
		if r == runtime {
			return true
		}
	}
	return false
}

// resolveStartPreset accepts a preset id or its exact label and returns
// the preset. Anything else (including shell syntax) is rejected.
func resolveStartPreset(runtime, preset string) (startPreset, error) {
	preset = strings.TrimSpace(preset)
	for _, sp := range startPresets {
		if sp.Runtime == runtime && (sp.ID == preset || sp.Label == preset) {
			return sp, nil
		}
	}
	var allowed []string
	for _, sp := range startPresets {
		if sp.Runtime == runtime {
			allowed = append(allowed, sp.ID+" ("+sp.Label+")")
		}
	}
	return startPreset{}, fmt.Errorf("start_preset must be one of the allowlisted presets for %s: %s — free-form shell commands are not allowed", runtime, strings.Join(allowed, ", "))
}

func startPresetLabel(id string) string {
	for _, sp := range startPresets {
		if sp.ID == id {
			return sp.Label
		}
	}
	return id
}

// validateAppEnv checks env var names/values. PORT is reserved: the panel
// sets it from the app's port so the proxy and the app always agree.
func validateAppEnv(env map[string]string) error {
	if len(env) > 100 {
		return fmt.Errorf("too many environment variables (max 100)")
	}
	for k, v := range env {
		if !envKeyRe.MatchString(k) {
			return fmt.Errorf("invalid environment variable name %q (letters, numbers and underscore, not starting with a number)", k)
		}
		if k == "PORT" {
			return fmt.Errorf("PORT is set automatically from the app port — remove it from env")
		}
		if len(v) > 4096 || strings.ContainsAny(v, "\n\r\x00") {
			return fmt.Errorf("environment variable %s has an invalid value (max 4096 chars, no newlines)", k)
		}
	}
	return nil
}

// AppSpec is everything needed to (re)write an app's unit + vhost.
type AppSpec struct {
	Slug        string
	Name        string
	Domain      string
	Runtime     string // node | python | ruby | go | bun
	Port        int
	StartPreset string // preset id
	Env         map[string]string
	// v0.7.0 resource limits (0 = default)
	CPUPercent int // systemd CPUQuota %
	MemoryMB   int // systemd MemoryMax
	TasksMax   int // systemd TasksMax (process limit)
}

func (p *Provisioner) appDir(slug string) string {
	return filepath.Join(p.v6().AppRoot, slug)
}
func (p *Provisioner) appUnitName(slug string) string { return "lirapanel-app-" + slug + ".service" }
func (p *Provisioner) appUnitPath(slug string) string {
	return filepath.Join(p.v6().SystemdDir, p.appUnitName(slug))
}
func (p *Provisioner) appVhostName(slug string) string { return "lirapanel-app-" + slug + ".conf" }
func (p *Provisioner) appLogPath(slug string) string {
	return filepath.Join(p.v6().AppLogDir, slug+".log")
}

// execStart resolves a preset to an absolute binary + fixed args.
func (p *Provisioner) execStart(spec AppSpec) (string, error) {
	cfg := p.v6()
	dir := p.appDir(spec.Slug)
	switch spec.StartPreset {
	case "node-server":
		return absBin(cfg.NodeBin) + " server.js", nil
	case "node-index":
		return absBin(cfg.NodeBin) + " index.js", nil
	case "node-app":
		return absBin(cfg.NodeBin) + " app.js", nil
	case "npm-start":
		return absBin(cfg.NpmBin) + " start", nil
	case "gunicorn-app":
		return filepath.Join(dir, "venv", "bin", "gunicorn") +
			" --bind 127.0.0.1:" + strconv.Itoa(spec.Port) + " --workers 2 app:app", nil
	case "uvicorn-main":
		return filepath.Join(dir, "venv", "bin", "uvicorn") +
			" main:app --host 127.0.0.1 --port " + strconv.Itoa(spec.Port), nil
	case "python-app":
		return filepath.Join(dir, "venv", "bin", "python") + " app.py", nil
	case "ruby-puma":
		// PORT placeholder in the label is substituted with the app port.
		return absBin(cfg.BundleBin) + " exec puma -b tcp://127.0.0.1:" +
			strconv.Itoa(spec.Port), nil
	case "ruby-app":
		return absBin(cfg.RubyBin) + " app.rb", nil
	case "go-app":
		// Prebuilt binary named "app" in the release (current/) dir.
		return filepath.Join(dir, "current", "app"), nil
	case "go-run":
		return absBin(cfg.GoBin) + " run .", nil
	case "bun-start":
		return absBin(cfg.BunBin) + " run start", nil
	case "bun-index":
		return absBin(cfg.BunBin) + " index.ts", nil
	}
	return "", fmt.Errorf("unknown start preset %q", spec.StartPreset)
}

// systemdEnvLine renders one Environment= line. systemd specifier (%) and
// quoting rules: wrap in double quotes, escape backslash, quote and %.
func systemdEnvLine(key, value string) string {
	v := strings.ReplaceAll(value, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	v = strings.ReplaceAll(v, "%", "%%")
	return `Environment="` + key + "=" + v + `"`
}

func (p *Provisioner) appUnit(spec AppSpec) (string, error) {
	cfg := p.v6()
	execStart, err := p.execStart(spec)
	if err != nil {
		return "", err
	}
	dir := p.appDir(spec.Slug)
	var b strings.Builder
	fmt.Fprintf(&b, "# Managed by LiraPanel — do not edit manually (regenerated from the panel).\n")
	fmt.Fprintf(&b, "[Unit]\nDescription=LiraPanel app %s (%s)\nAfter=network.target\n\n", spec.Slug, spec.Domain)
	b.WriteString("[Service]\nType=simple\n")
	fmt.Fprintf(&b, "User=%s\n", cfg.WebUser)
	fmt.Fprintf(&b, "WorkingDirectory=%s\n", filepath.Join(dir, "current"))
	fmt.Fprintf(&b, "ExecStart=%s\n", execStart)
	b.WriteString("Restart=on-failure\nRestartSec=5\n")
	fmt.Fprintf(&b, "StandardOutput=append:%s\nStandardError=append:%s\n", p.appLogPath(spec.Slug), p.appLogPath(spec.Slug))
	b.WriteString(systemdEnvLine("PORT", strconv.Itoa(spec.Port)) + "\n")
	if spec.Runtime == "node" || spec.Runtime == "bun" {
		b.WriteString(systemdEnvLine("NODE_ENV", "production") + "\n")
	}
	if spec.Runtime == "ruby" {
		b.WriteString(systemdEnvLine("RACK_ENV", "production") + "\n")
	}
	for _, k := range sortedKeys(spec.Env) {
		b.WriteString(systemdEnvLine(k, spec.Env[k]) + "\n")
	}
	// Hardening: the app can write only its own dir and log dir.
	b.WriteString("NoNewPrivileges=true\nPrivateTmp=true\nProtectSystem=strict\nProtectHome=true\n")
	fmt.Fprintf(&b, "ReadWritePaths=%s %s\n", dir, cfg.AppLogDir)
	b.WriteString("CapabilityBoundingSet=\nLockPersonality=true\nRestrictSUIDSGID=true\n")
	// v0.7.0 resource limits so one app cannot starve the server.
	cpu, mem, tasks := spec.CPUPercent, spec.MemoryMB, spec.TasksMax
	if cpu <= 0 {
		cpu = 100
	}
	if mem <= 0 {
		mem = 512
	}
	if tasks <= 0 {
		tasks = 128
	}
	fmt.Fprintf(&b, "CPUQuota=%d%%\nMemoryMax=%dM\nTasksMax=%d\n", cpu, mem, tasks)
	b.WriteString("\n[Install]\nWantedBy=multi-user.target\n")
	return b.String(), nil
}

func (p *Provisioner) appVhost(spec AppSpec) string {
	logs := filepath.Join(p.appDir(spec.Slug), "logs")
	return fmt.Sprintf(`# Managed by LiraPanel — do not edit manually. Reverse proxy to the %s app.
server {
    listen 80;
    listen [::]:80;
    server_name %s www.%s;
    access_log %s/access.log;
    error_log %s/error.log;
    client_max_body_size 100m;

    location / {
        proxy_pass http://127.0.0.1:%d;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 120s;
    }
}
`, spec.Runtime, spec.Domain, spec.Domain, logs, logs, spec.Port)
}

// ProvisionApp creates the app directory layout, systemd unit and nginx
// reverse-proxy vhost, tests nginx and (unless SkipServiceOps) reloads
// nginx + enables/starts the unit. On nginx test failure the new vhost
// is rolled back. Python apps get a venv at <app>/venv when service ops
// are enabled and python3 is present.
func (p *Provisioner) ProvisionApp(ctx context.Context, spec AppSpec) error {
	if !validAppSlug(spec.Slug) {
		return fmt.Errorf("invalid app slug %q", spec.Slug)
	}
	if !validDomain(spec.Domain) {
		return fmt.Errorf("invalid domain %q", spec.Domain)
	}
	if spec.Port < 1024 || spec.Port > 65535 {
		return fmt.Errorf("port must be between 1024 and 65535")
	}
	if _, err := resolveStartPreset(spec.Runtime, spec.StartPreset); err != nil {
		return err
	}
	if err := validateAppEnv(spec.Env); err != nil {
		return err
	}
	cfg := p.v6()
	dir := p.appDir(spec.Slug)
	for _, d := range []string{dir, filepath.Join(dir, "releases", "initial"), filepath.Join(dir, "logs"), cfg.AppLogDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	// current -> releases/initial until the first git deployment.
	current := filepath.Join(dir, "current")
	if _, err := os.Lstat(current); os.IsNotExist(err) {
		_ = os.Symlink(filepath.Join("releases", "initial"), current)
		readme := filepath.Join(dir, "releases", "initial", "README-lirapanel.txt")
		if _, err := os.Stat(readme); os.IsNotExist(err) {
			_ = os.WriteFile(readme, []byte("Created by LiraPanel. Deploy from Git in the panel, or upload your app files here.\nYour app must listen on the PORT environment variable.\n"), 0o644)
		}
	}
	if spec.Runtime == "python" && !p.cfg.SkipServiceOps {
		venvPython := filepath.Join(dir, "venv", "bin", "python")
		if _, err := os.Stat(venvPython); os.IsNotExist(err) && binAvailable(cfg.PythonBin) {
			if _, err := p.runV6(ctx, dir, nil, "", cfg.PythonBin, "-m", "venv", filepath.Join(dir, "venv")); err != nil {
				return fmt.Errorf("creating python venv failed (install python3-venv): %w", err)
			}
		}
	}
	unit, err := p.appUnit(spec)
	if err != nil {
		return err
	}
	// Unit is 0640: it contains the app's env values.
	if err := writeFileAtomic(p.appUnitPath(spec.Slug), []byte(unit), 0o640); err != nil {
		return err
	}
	avail := filepath.Join(p.cfg.NginxAvailable, p.appVhostName(spec.Slug))
	enabled := filepath.Join(p.cfg.NginxEnabled, p.appVhostName(spec.Slug))
	vhost := p.appVhost(spec)
	if err := writeFileAtomic(avail, []byte(vhost), 0o644); err != nil {
		return err
	}
	if err := os.MkdirAll(p.cfg.NginxEnabled, 0o755); err != nil {
		return err
	}
	_ = os.Remove(enabled)
	if err := os.Symlink(avail, enabled); err != nil {
		if err2 := writeFileAtomic(enabled, []byte(vhost), 0o644); err2 != nil {
			return err
		}
	}
	if err := p.reloadNginx(ctx); err != nil {
		_ = os.Remove(enabled)
		_ = os.Remove(avail)
		return fmt.Errorf("nginx config test failed, app vhost rolled back: %w", err)
	}
	p.chownWeb(dir)
	if !p.cfg.SkipServiceOps {
		if _, err := p.run(ctx, "", p.cfg.SystemctlBin, "daemon-reload"); err != nil {
			return err
		}
		if _, err := p.run(ctx, "", p.cfg.SystemctlBin, "enable", "--now", p.appUnitName(spec.Slug)); err != nil {
			return fmt.Errorf("starting app service failed (check the app logs): %w", err)
		}
	}
	return nil
}

// RestartApp restarts the app's systemd unit. This is an explicit user
// action, so it runs even when SkipServiceOps is set (tests stub systemctl).
func (p *Provisioner) RestartApp(ctx context.Context, slug string) error {
	if !validAppSlug(slug) {
		return fmt.Errorf("invalid app slug %q", slug)
	}
	if !p.cfg.SkipServiceOps {
		_, _ = p.run(ctx, "", p.cfg.SystemctlBin, "daemon-reload")
	}
	_, err := p.run(ctx, "", p.cfg.SystemctlBin, "restart", p.appUnitName(slug))
	return err
}

// AppLogTail reads the last lines of the app log file.
func (p *Provisioner) AppLogTail(slug string, lines int) (string, error) {
	if !validAppSlug(slug) {
		return "", fmt.Errorf("invalid app slug %q", slug)
	}
	if lines < 1 || lines > 1000 {
		lines = 200
	}
	data, err := os.ReadFile(p.appLogPath(slug))
	if os.IsNotExist(err) {
		return "(no log file yet — the app has not written any output)", nil
	}
	if err != nil {
		return "", err
	}
	return tailLinesText(tailText(string(data), 512*1024), lines), nil
}

// DeleteAppFiles removes the unit + vhost and reloads nginx. The app
// directory and log are kept unless deleteFiles is true.
func (p *Provisioner) DeleteAppFiles(ctx context.Context, slug string, deleteFiles bool) error {
	if !validAppSlug(slug) {
		return fmt.Errorf("invalid app slug %q", slug)
	}
	if !p.cfg.SkipServiceOps {
		_, _ = p.run(ctx, "", p.cfg.SystemctlBin, "disable", "--now", p.appUnitName(slug))
	}
	_ = os.Remove(filepath.Join(p.cfg.NginxEnabled, p.appVhostName(slug)))
	_ = os.Remove(filepath.Join(p.cfg.NginxAvailable, p.appVhostName(slug)))
	_ = os.Remove(p.appUnitPath(slug))
	if !p.cfg.SkipServiceOps {
		_, _ = p.run(ctx, "", p.cfg.SystemctlBin, "daemon-reload")
	}
	if err := p.reloadNginx(ctx); err != nil {
		return err
	}
	if deleteFiles {
		dir := p.appDir(slug)
		root := filepath.Clean(p.v6().AppRoot)
		if !strings.HasPrefix(dir, root+string(os.PathSeparator)) {
			return fmt.Errorf("refusing to delete outside the app root")
		}
		_ = os.Remove(p.appLogPath(slug))
		return os.RemoveAll(dir)
	}
	return nil
}

// RemoveAppVhost drops only the vhost (used when an app's domain changes
// and the vhost is about to be rewritten under the same slug name).
func (p *Provisioner) removeAppVhost(slug string) {
	_ = os.Remove(filepath.Join(p.cfg.NginxEnabled, p.appVhostName(slug)))
	_ = os.Remove(filepath.Join(p.cfg.NginxAvailable, p.appVhostName(slug)))
}

// --- Git deployments ----------------------------------------------------------

const deployKeyNote = "Private repositories: this release clones over HTTPS without credentials, so the repository must be public (or mirrored to a public repo). SSH deploy-key support is not in this release — never put a token in the repo URL; URLs with credentials are rejected."

var buildPresets = map[string]bool{
	"none": true, "npm-ci": true, "npm-install": true,
	"pip-requirements": true, "composer-install": true,
}

func validBuildPreset(s string) bool { return buildPresets[s] }

// validateRepoURL allows only https URLs on github.com, gitlab.com or
// bitbucket.org ending in .git, with no embedded credentials.
func validateRepoURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" {
		return fmt.Errorf("repo_url must be an https:// URL ending in .git (example: https://github.com/owner/repo.git)")
	}
	switch u.Host {
	case "github.com", "gitlab.com", "bitbucket.org":
	default:
		return fmt.Errorf("repo_url host must be github.com, gitlab.com or bitbucket.org")
	}
	if u.User != nil {
		return fmt.Errorf("repo_url must not contain credentials or tokens")
	}
	if u.RawQuery != "" || u.Fragment != "" || !repoPathRe.MatchString(u.Path) || strings.Contains(u.Path, "..") {
		return fmt.Errorf("repo_url must look like https://github.com/owner/repo.git")
	}
	return nil
}

func validateBranch(b string) error {
	if !branchRe.MatchString(b) || strings.Contains(b, "..") || strings.Contains(b, "//") ||
		strings.HasSuffix(b, "/") || strings.HasSuffix(b, ".lock") || strings.HasSuffix(b, ".") {
		return fmt.Errorf("invalid branch name %q", b)
	}
	return nil
}

// buildPresetArgv resolves a build preset to arg arrays run inside the
// release directory. pip-requirements uses (and first creates) the app venv.
func (p *Provisioner) buildPresetCommands(preset, baseDir, releaseDir string) [][]string {
	cfg := p.v6()
	switch preset {
	case "npm-ci":
		return [][]string{{cfg.NpmBin, "ci"}}
	case "npm-install":
		return [][]string{{cfg.NpmBin, "install", "--omit=dev"}}
	case "pip-requirements":
		venv := filepath.Join(baseDir, "venv")
		pip := filepath.Join(venv, "bin", "pip")
		cmds := [][]string{}
		if _, err := os.Stat(pip); os.IsNotExist(err) {
			cmds = append(cmds, []string{cfg.PythonBin, "-m", "venv", venv})
		}
		return append(cmds, []string{pip, "install", "-r", "requirements.txt"})
	case "composer-install":
		return [][]string{{cfg.ComposerBin, "install", "--no-dev", "--optimize-autoloader", "--no-interaction"}}
	}
	return nil
}

// currentRelease returns the release name `current` points at ("" if none).
func currentRelease(baseDir string) string {
	target, err := os.Readlink(filepath.Join(baseDir, "current"))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

// pointCurrent atomically repoints baseDir/current at releases/<release>.
func pointCurrent(baseDir, release string) error {
	if !releaseRe.MatchString(release) || strings.Contains(release, "..") {
		return fmt.Errorf("invalid release name %q", release)
	}
	if st, err := os.Stat(filepath.Join(baseDir, "releases", release)); err != nil || !st.IsDir() {
		return fmt.Errorf("release %q does not exist", release)
	}
	current := filepath.Join(baseDir, "current")
	if st, err := os.Lstat(current); err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
		// A real directory (pre-deployment layout): move it aside first.
		legacy := filepath.Join(baseDir, "releases", "legacy-"+time.Now().UTC().Format("20060102-150405"))
		if err := os.Rename(current, legacy); err != nil {
			return err
		}
	}
	tmp := filepath.Join(baseDir, "current.tmp-"+newID("r"))
	_ = os.Remove(tmp)
	if err := os.Symlink(filepath.Join("releases", release), tmp); err != nil {
		return err
	}
	return os.Rename(tmp, current)
}

// DeployGit clones repo@branch into baseDir/releases/<timestamp>, runs the
// build preset there and repoints `current`. Returns the new release name,
// the previous release and a log tail. On build failure the release is
// kept for inspection but `current` is not moved.
func (p *Provisioner) DeployGit(ctx context.Context, baseDir, repoURL, branch, buildPreset string) (release, previous, logTail string, err error) {
	if err := validateRepoURL(repoURL); err != nil {
		return "", "", "", err
	}
	if err := validateBranch(branch); err != nil {
		return "", "", "", err
	}
	if !validBuildPreset(buildPreset) {
		return "", "", "", fmt.Errorf("build_preset must be one of: none, npm-ci, npm-install, pip-requirements, composer-install")
	}
	cfg := p.v6()
	if !binAvailable(cfg.GitBin) {
		return "", "", "", fmt.Errorf("git is not installed on this server (LIRA_GIT_BIN=%s) — install git to use deployments", cfg.GitBin)
	}
	releasesDir := filepath.Join(baseDir, "releases")
	if err := os.MkdirAll(releasesDir, 0o755); err != nil {
		return "", "", "", err
	}
	release = time.Now().UTC().Format("20060102-150405") + "-" + strings.TrimPrefix(newID("r"), "r_")[:8]
	releaseDir := filepath.Join(releasesDir, release)
	var log strings.Builder
	fmt.Fprintf(&log, "$ git clone --depth 1 --branch %s %s\n", branch, repoURL)
	out, cloneErr := p.runV6(ctx, baseDir, []string{"GIT_TERMINAL_PROMPT=0"}, "",
		cfg.GitBin, "clone", "--depth", "1", "--branch", branch, repoURL, releaseDir)
	log.WriteString(out)
	if cloneErr != nil {
		_ = os.RemoveAll(releaseDir)
		return "", currentRelease(baseDir), tailLinesText(log.String(), 100),
			fmt.Errorf("git clone failed (is the repository public and the branch correct?): %w", cloneErr)
	}
	for _, argv := range p.buildPresetCommands(buildPreset, baseDir, releaseDir) {
		fmt.Fprintf(&log, "$ %s\n", strings.Join(argv, " "))
		out, buildErr := p.runV6(ctx, releaseDir, []string{"CI=true"}, "", argv[0], argv[1:]...)
		log.WriteString(out)
		if buildErr != nil {
			return release, currentRelease(baseDir), tailLinesText(log.String(), 100),
				fmt.Errorf("build preset %s failed, current release unchanged: %w", buildPreset, buildErr)
		}
	}
	previous = currentRelease(baseDir)
	if err := pointCurrent(baseDir, release); err != nil {
		return release, previous, tailLinesText(log.String(), 100), err
	}
	p.chownWeb(baseDir)
	fmt.Fprintf(&log, "Deployed release %s (previous: %s)\n", release, previous)
	return release, previous, tailLinesText(log.String(), 100), nil
}

// ListReleases returns release directory names, oldest first.
func listReleases(baseDir string) []string {
	entries, err := os.ReadDir(filepath.Join(baseDir, "releases"))
	if err != nil {
		return nil
	}
	type rel struct {
		name string
		mod  time.Time
	}
	var rels []rel
	for _, e := range entries {
		if e.IsDir() {
			info, _ := e.Info()
			var mod time.Time
			if info != nil {
				mod = info.ModTime()
			}
			rels = append(rels, rel{e.Name(), mod})
		}
	}
	sort.Slice(rels, func(i, j int) bool {
		if !rels[i].mod.Equal(rels[j].mod) {
			return rels[i].mod.Before(rels[j].mod)
		}
		return rels[i].name < rels[j].name
	})
	out := make([]string, len(rels))
	for i, r := range rels {
		out[i] = r.name
	}
	return out
}

// RollbackRelease repoints `current` at target (or the release before the
// current one when target is empty) and returns the release now live.
func (p *Provisioner) RollbackRelease(baseDir, target string) (string, error) {
	current := currentRelease(baseDir)
	if target == "" {
		releases := listReleases(baseDir) // oldest first (by mtime)
		for i, name := range releases {
			if name == current && i > 0 {
				target = releases[i-1]
			}
		}
		if target == "" {
			// Fall back to the newest release that is not current.
			for i := len(releases) - 1; i >= 0; i-- {
				if releases[i] != current {
					target = releases[i]
					break
				}
			}
		}
		if target == "" {
			return "", fmt.Errorf("no previous release to roll back to")
		}
	}
	if target == current {
		return "", fmt.Errorf("release %s is already live", target)
	}
	if err := pointCurrent(baseDir, target); err != nil {
		return "", err
	}
	return target, nil
}

// --- Cache (Redis object cache + nginx fastcgi_cache) -------------------------

const (
	wpRedisBegin = "// BEGIN LiraPanel Redis object cache"
	wpRedisEnd   = "// END LiraPanel Redis object cache"
)

func wpRedisBlock(domain string) string {
	prefix := strings.NewReplacer(".", "_", "-", "_").Replace(domain) + "_"
	return wpRedisBegin + " — managed by LiraPanel, do not edit\n" +
		"if ( ! defined( 'WP_REDIS_HOST' ) ) { define( 'WP_REDIS_HOST', '127.0.0.1' ); }\n" +
		"if ( ! defined( 'WP_REDIS_PORT' ) ) { define( 'WP_REDIS_PORT', 6379 ); }\n" +
		"if ( ! defined( 'WP_REDIS_DATABASE' ) ) { define( 'WP_REDIS_DATABASE', 0 ); }\n" +
		"if ( ! defined( 'WP_REDIS_PREFIX' ) ) { define( 'WP_REDIS_PREFIX', '" + prefix + "' ); }\n" +
		"if ( ! defined( 'WP_CACHE' ) ) { define( 'WP_CACHE', true ); }\n" +
		wpRedisEnd + "\n"
}

const redisPluginNote = "Redis object cache also needs the free \"Redis Object Cache\" WordPress plugin installed and enabled (Plugins → Add New), and Redis running on this server. LiraPanel only manages the wp-config.php constants."

// SetWPConfigRedis inserts or removes the marked constants block in
// docRoot/wp-config.php. Returns applied=false with a note when there is
// no wp-config.php (not a WordPress install).
func (p *Provisioner) SetWPConfigRedis(domain string, on bool) (applied bool, note string, err error) {
	path := filepath.Join(p.docRoot(domain), "wp-config.php")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return false, "No wp-config.php found for " + domain + " — Redis object cache applies to WordPress sites only. Toggle saved; install WordPress first, then toggle again.", nil
	}
	if err != nil {
		return false, "", err
	}
	content := string(data)
	// Strip any existing managed block first (idempotent).
	if start := strings.Index(content, wpRedisBegin); start >= 0 {
		if end := strings.Index(content[start:], wpRedisEnd); end >= 0 {
			endAbs := start + end + len(wpRedisEnd)
			if endAbs < len(content) && content[endAbs] == '\n' {
				endAbs++
			}
			content = content[:start] + content[endAbs:]
		}
	}
	if on {
		block := wpRedisBlock(domain)
		insertAt := -1
		for _, marker := range []string{"/* That's all, stop editing!", "require_once ABSPATH", "require_once(ABSPATH"} {
			if i := strings.Index(content, marker); i >= 0 {
				insertAt = i
				break
			}
		}
		if insertAt >= 0 {
			content = content[:insertAt] + block + content[insertAt:]
		} else {
			content = strings.TrimRight(content, "\n") + "\n" + block
		}
	}
	if err := writeFileAtomic(path, []byte(content), 0o644); err != nil {
		return false, "", err
	}
	if on {
		return true, redisPluginNote, nil
	}
	return true, "Redis constants removed from wp-config.php. You can also disable the Redis Object Cache plugin in WordPress.", nil
}

func cacheZoneName(domain string) string {
	return "lirapanel_" + strings.NewReplacer(".", "_", "-", "_").Replace(domain)
}

func (p *Provisioner) fastcgiSnippetPath(domain string) string {
	return filepath.Join(p.v6().NginxSnippets, domain+".cache.conf")
}
func (p *Provisioner) fastcgiZonePath(domain string) string {
	return filepath.Join(p.v6().NginxConfD, "lirapanel-cache-"+domain+".conf")
}

const fastcgiIncludeBegin = "# BEGIN LiraPanel fastcgi cache"
const fastcgiIncludeEnd = "# END LiraPanel fastcgi cache"

// stripFastcgiInclude removes the marked include block from a vhost.
func stripFastcgiInclude(content string) string {
	start := strings.Index(content, fastcgiIncludeBegin)
	if start < 0 {
		return content
	}
	end := strings.Index(content[start:], fastcgiIncludeEnd)
	if end < 0 {
		return content
	}
	endAbs := start + end + len(fastcgiIncludeEnd)
	if endAbs < len(content) && content[endAbs] == '\n' {
		endAbs++
	}
	// Also drop the indentation before the begin marker.
	lineStart := strings.LastIndex(content[:start], "\n") + 1
	return content[:lineStart] + content[endAbs:]
}

// fastcgiCacheEnabled reports whether the snippet + zone files for the
// domain both exist (the on-disk source of truth for "cache on").
func (p *Provisioner) fastcgiCacheEnabled(domain string) bool {
	if _, err := os.Stat(p.fastcgiSnippetPath(domain)); err != nil {
		return false
	}
	_, err := os.Stat(p.fastcgiZonePath(domain))
	return err == nil
}

// withFastcgiCacheInclude returns vhost content with the FastCGI cache
// include correctly applied: any existing marked block is stripped
// first (no duplicates, no stale include pointing at a deleted
// snippet), then the include is re-added when the snippet+zone files
// exist AND the vhost actually serves PHP (suspended/redirect/proxy
// vhosts have no fastcgi_pass and must not gain a cache include).
// Every website vhost regeneration path (create, ApplySite for
// PHP-settings/suspend/activate/subdomains, SetWebsiteSuspended) runs
// its content through here, so the include survives regeneration.
func (p *Provisioner) withFastcgiCacheInclude(domain, content string) string {
	content = stripFastcgiInclude(content)
	if !p.fastcgiCacheEnabled(domain) || !strings.Contains(content, "fastcgi_pass") {
		return content
	}
	include := "    " + fastcgiIncludeBegin + "\n    include " +
		p.fastcgiSnippetPath(domain) + ";\n    " + fastcgiIncludeEnd + "\n"
	// Insert before the closing brace of the (last) server block.
	if i := strings.LastIndex(content, "}"); i >= 0 {
		return content[:i] + include + content[i:]
	}
	return content + include
}

// reapplyFastcgiCacheInclude re-applies the include to the vhost file
// on disk (used after certbot rewrites the vhost for SSL). No-op when
// there is no vhost file yet.
func (p *Provisioner) reapplyFastcgiCacheInclude(domain string) error {
	avail := filepath.Join(p.cfg.NginxAvailable, p.vhostName(domain))
	data, err := os.ReadFile(avail)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	updated := p.withFastcgiCacheInclude(domain, string(data))
	if updated == string(data) {
		return nil
	}
	return writeFileAtomic(avail, []byte(updated), 0o644)
}

// SetFastcgiCache writes/removes the http-level cache zone file
// (conf.d, included by the stock nginx.conf http block) and the per-site
// snippet, and inserts/removes a marked include line in the site vhost.
// Vhost regeneration (create, PHP settings, suspend/activate, SSL)
// re-applies the include automatically while snippet+zone exist — see
// withFastcgiCacheInclude / reapplyFastcgiCacheInclude.
func (p *Provisioner) SetFastcgiCache(ctx context.Context, domain string, on bool) (applied bool, note string, err error) {
	if !validDomain(domain) {
		return false, "", fmt.Errorf("invalid domain")
	}
	cfg := p.v6()
	snippet := p.fastcgiSnippetPath(domain)
	zone := p.fastcgiZonePath(domain)
	avail := filepath.Join(p.cfg.NginxAvailable, p.vhostName(domain))
	vhostData, vhostErr := os.ReadFile(avail)

	if !on {
		_ = os.Remove(snippet)
		_ = os.Remove(zone)
		if vhostErr == nil {
			_ = writeFileAtomic(avail, []byte(stripFastcgiInclude(string(vhostData))), 0o644)
		}
		if err := p.reloadNginx(ctx); err != nil {
			return false, "", err
		}
		return true, "FastCGI cache disabled and snippet removed. Cached files are kept until you purge.", nil
	}

	cacheDir := filepath.Join(cfg.FastcgiCacheDir, domain)
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return false, "", err
	}
	zoneContent := "# Managed by LiraPanel — nginx http-level FastCGI cache zone for " + domain + ".\n" +
		"fastcgi_cache_path " + cacheDir + " levels=1:2 keys_zone=" + cacheZoneName(domain) +
		":10m max_size=512m inactive=60m use_temp_path=off;\n"
	if err := writeFileAtomic(zone, []byte(zoneContent), 0o644); err != nil {
		return false, "", err
	}
	snippetContent := "# Managed by LiraPanel — FastCGI page cache for " + domain + ".\n" +
		"fastcgi_cache " + cacheZoneName(domain) + ";\n" +
		"fastcgi_cache_valid 200 301 302 10m;\n" +
		"fastcgi_cache_valid 404 1m;\n" +
		"fastcgi_cache_bypass $http_pragma;\n" +
		"fastcgi_no_cache $http_pragma;\n" +
		"add_header X-LiraPanel-Cache $upstream_cache_status always;\n"
	if err := writeFileAtomic(snippet, []byte(snippetContent), 0o644); err != nil {
		return false, "", err
	}
	if vhostErr != nil {
		return true, "Cache snippet written, but no nginx vhost exists for " + domain + " yet, so nothing includes it. Create/apply the website first, then toggle FastCGI cache again.", nil
	}
	content := stripFastcgiInclude(string(vhostData))
	include := "    " + fastcgiIncludeBegin + "\n    include " + snippet + ";\n    " + fastcgiIncludeEnd + "\n"
	// Insert before the closing brace of the (last) server block.
	if i := strings.LastIndex(content, "}"); i >= 0 {
		content = content[:i] + include + content[i:]
	} else {
		content += include
	}
	if err := writeFileAtomic(avail, []byte(content), 0o644); err != nil {
		return false, "", err
	}
	if err := p.reloadNginx(ctx); err != nil {
		// Roll back so a bad cache config never takes the site down.
		_ = writeFileAtomic(avail, vhostData, 0o644)
		_ = os.Remove(snippet)
		_ = os.Remove(zone)
		_ = p.reloadNginx(ctx)
		return false, "", fmt.Errorf("nginx rejected the FastCGI cache config, rolled back: %w", err)
	}
	return true, "FastCGI page cache enabled. The cache include is re-applied automatically when the vhost is regenerated (PHP settings, suspend/activate, SSL), so it stays on until you toggle it off. Logged-in/admin pages should also bypass cache in your app; purge after content changes.", nil
}

// PurgeFastcgiCache deletes cached files for one domain.
func (p *Provisioner) PurgeFastcgiCache(domain string) (removed int, err error) {
	if !validDomain(domain) {
		return 0, fmt.Errorf("invalid domain")
	}
	dir := filepath.Join(p.v6().FastcgiCacheDir, domain)
	root := filepath.Clean(p.v6().FastcgiCacheDir)
	if !strings.HasPrefix(dir, root+string(os.PathSeparator)) {
		return 0, fmt.Errorf("refusing to purge outside the cache directory")
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err == nil {
			removed++
		}
	}
	return removed, nil
}

// RedisStatus pings Redis via redis-cli when present.
func (p *Provisioner) RedisStatus(ctx context.Context) map[string]any {
	bin := p.v6().RedisCliBin
	if !binAvailable(bin) {
		return map[string]any{"installed": false, "running": false,
			"error": "redis-cli not found (LIRA_REDIS_CLI_BIN=" + bin + ") — install Redis (install.sh --with-redis) to use object cache"}
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := p.run(cctx, "", bin, "ping")
	if err != nil || !strings.Contains(out, "PONG") {
		return map[string]any{"installed": true, "running": false,
			"error": "redis-cli ping did not return PONG: " + strings.TrimSpace(out)}
	}
	return map[string]any{"installed": true, "running": true, "ping": "PONG"}
}

// RedisFlush runs FLUSHDB. Note: this flushes the whole Redis database 0,
// which is shared by sites using the panel constants (per-site key
// prefixes keep data separate, but a purge clears everyone). The handler
// surfaces this honestly.
func (p *Provisioner) RedisFlush(ctx context.Context) error {
	bin := p.v6().RedisCliBin
	if !binAvailable(bin) {
		return fmt.Errorf("redis-cli not found (LIRA_REDIS_CLI_BIN=%s) — Redis object cache purge needs Redis installed", bin)
	}
	_, err := p.run(ctx, "", bin, "FLUSHDB")
	return err
}

// --- Backups v2: S3 upload + openssl encryption --------------------------------

func validateBucket(bucket string) error {
	if !bucketRe.MatchString(bucket) || strings.Contains(bucket, "..") {
		return fmt.Errorf("invalid bucket name %q (lowercase letters, numbers, dots and hyphens)", bucket)
	}
	return nil
}

func validateS3Endpoint(endpoint string) error {
	if endpoint == "" {
		return nil // provider default (AWS)
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return fmt.Errorf("endpoint must be an https:// URL without credentials (example: https://s3.eu-central-1.amazonaws.com) or empty for AWS")
	}
	return nil
}

// S3Destination carries decrypted credentials for one upload. Never log it.
type S3Destination struct {
	Endpoint  string
	Bucket    string
	Region    string
	AccessKey string
	SecretKey string
}

var errNoUploader = fmt.Errorf("neither rclone nor the aws CLI is installed on this server — install rclone with your OS package manager or re-run install.sh --with-rclone, to upload backups to S3")

// UploadBackupToS3 uploads one backup file with rclone (preferred) or the
// aws CLI, credentials via environment only. Returns the tool used.
func (p *Provisioner) UploadBackupToS3(ctx context.Context, dest S3Destination, localPath string) (string, error) {
	if err := validateBucket(dest.Bucket); err != nil {
		return "", err
	}
	if err := validateS3Endpoint(dest.Endpoint); err != nil {
		return "", err
	}
	clean := filepath.Clean(localPath)
	if !strings.HasPrefix(clean, filepath.Clean(p.cfg.BackupDir)+string(os.PathSeparator)) {
		return "", fmt.Errorf("backup path outside backup directory")
	}
	if _, err := os.Stat(clean); err != nil {
		return "", fmt.Errorf("backup file not found on disk: %w", err)
	}
	cfg := p.v6()
	filename := filepath.Base(clean)
	region := dest.Region
	if region == "" {
		region = "us-east-1"
	}
	if binAvailable(cfg.RcloneBin) {
		env := []string{
			"RCLONE_CONFIG_LIRA_TYPE=s3",
			"RCLONE_CONFIG_LIRA_PROVIDER=Other",
			"RCLONE_CONFIG_LIRA_ACCESS_KEY_ID=" + dest.AccessKey,
			"RCLONE_CONFIG_LIRA_SECRET_ACCESS_KEY=" + dest.SecretKey,
			"RCLONE_CONFIG_LIRA_REGION=" + region,
		}
		if dest.Endpoint != "" {
			env = append(env, "RCLONE_CONFIG_LIRA_ENDPOINT="+dest.Endpoint)
		}
		if _, err := p.runV6(ctx, "", env, "", cfg.RcloneBin, "copyto", clean, "lira:"+dest.Bucket+"/"+filename); err != nil {
			return "", err
		}
		return "rclone", nil
	}
	if binAvailable(cfg.AwsBin) {
		env := []string{
			"AWS_ACCESS_KEY_ID=" + dest.AccessKey,
			"AWS_SECRET_ACCESS_KEY=" + dest.SecretKey,
			"AWS_DEFAULT_REGION=" + region,
		}
		args := []string{"s3", "cp", clean, "s3://" + dest.Bucket + "/" + filename}
		if dest.Endpoint != "" {
			args = append(args, "--endpoint-url", dest.Endpoint)
		}
		if _, err := p.runV6(ctx, "", env, "", cfg.AwsBin, args...); err != nil {
			return "", err
		}
		return "aws", nil
	}
	return "", errNoUploader
}

// EncryptBackupFile runs openssl enc -aes-256-cbc -pbkdf2 producing
// <path>.enc. The passphrase travels via the environment
// (-pass env:...), never argv.
func (p *Provisioner) EncryptBackupFile(ctx context.Context, localPath, passphrase string) (string, int64, error) {
	clean := filepath.Clean(localPath)
	if !strings.HasPrefix(clean, filepath.Clean(p.cfg.BackupDir)+string(os.PathSeparator)) {
		return "", 0, fmt.Errorf("backup path outside backup directory")
	}
	if _, err := os.Stat(clean); err != nil {
		return "", 0, fmt.Errorf("backup file not found on disk: %w", err)
	}
	bin := p.v6().OpensslBin
	if !binAvailable(bin) {
		return "", 0, fmt.Errorf("openssl is not installed on this server (LIRA_OPENSSL_BIN=%s) — install openssl to encrypt backups", bin)
	}
	out := clean + ".enc"
	if _, err := p.runV6(ctx, "", []string{"LIRA_BACKUP_PASSPHRASE=" + passphrase}, "", bin,
		"enc", "-aes-256-cbc", "-pbkdf2", "-salt", "-in", clean, "-out", out,
		"-pass", "env:LIRA_BACKUP_PASSPHRASE"); err != nil {
		_ = os.Remove(out)
		return "", 0, err
	}
	st, err := os.Stat(out)
	if err != nil {
		return "", 0, err
	}
	return out, st.Size(), nil
}
