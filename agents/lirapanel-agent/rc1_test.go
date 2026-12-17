// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc1 tests: website.create enables the site (symlink), writes a
// per-site PHP-FPM pool, tests + reloads nginx, rolls back on
// nginx -t failure, and is idempotent.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func rc1AgentEnv(t *testing.T, nginxScript string) (dir, webRoot, avail, enabled, poolDir string) {
	t.Helper()
	dir = t.TempDir()
	webRoot = filepath.Join(dir, "www")
	avail = filepath.Join(dir, "sites-available")
	enabled = filepath.Join(dir, "sites-enabled")
	poolDir = filepath.Join(dir, "pool.d")
	t.Setenv("LIRA_WEB_ROOT", webRoot)
	t.Setenv("LIRA_NGINX_SITES_AVAILABLE", avail)
	t.Setenv("LIRA_NGINX_SITES_ENABLED", enabled)
	t.Setenv("LIRA_PHP_POOL_DIR", poolDir)
	nginxStub := filepath.Join(dir, "nginx")
	script := "#!/bin/sh\necho \"$@\" >> " + filepath.Join(dir, "nginx.args") + "\n" + nginxScript + "\n"
	if err := os.WriteFile(nginxStub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LIRA_NGINX_BIN", nginxStub)
	return dir, webRoot, avail, enabled, poolDir
}

func TestRC1WebsiteCreateEnablesPoolAndReloads(t *testing.T) {
	dir, _, avail, enabled, poolDir := rc1AgentEnv(t, "exit 0")
	// systemctl stub: reload must go through it when LIRA_SYSTEMCTL_BIN set.
	systemctlStub := filepath.Join(dir, "systemctl")
	script := "#!/bin/sh\necho \"$@\" >> " + filepath.Join(dir, "systemctl.args") + "\nexit 0\n"
	if err := os.WriteFile(systemctlStub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LIRA_SYSTEMCTL_BIN", systemctlStub)
	t.Setenv("LIRA_PHP_FPM_SERVICE", "php8.3-fpm")

	result := Execute("website.create", map[string]string{"domain": "shop.example.com"})
	if result.Status != "succeeded" {
		t.Fatalf("website.create: %+v", result)
	}
	// Symlink enabled -> available.
	target, err := os.Readlink(filepath.Join(enabled, "shop.example.com"))
	if err != nil || target != filepath.Join(avail, "shop.example.com") {
		t.Fatalf("enabled symlink: %q %v", target, err)
	}
	// Per-site pool with domain name + per-site socket, vhost uses it.
	pool, err := os.ReadFile(filepath.Join(poolDir, "shop.example.com.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[shop.example.com]",
		"listen = /run/php/lirapanel-shop.example.com.sock",
		"user = www-data", "group = www-data"} {
		if !strings.Contains(string(pool), want) {
			t.Fatalf("pool missing %q:\n%s", want, pool)
		}
	}
	vhost, _ := os.ReadFile(filepath.Join(avail, "shop.example.com"))
	if !strings.Contains(string(vhost), "fastcgi_pass unix:/run/php/lirapanel-shop.example.com.sock;") {
		t.Fatalf("vhost does not use per-site socket:\n%s", vhost)
	}
	// nginx -t ran; reloads went through systemctl (php-fpm + nginx).
	nginxArgs, _ := os.ReadFile(filepath.Join(dir, "nginx.args"))
	if !strings.Contains(string(nginxArgs), "-t") {
		t.Fatalf("nginx args: %s", nginxArgs)
	}
	systemctlArgs, _ := os.ReadFile(filepath.Join(dir, "systemctl.args"))
	for _, want := range []string{"reload-or-restart php8.3-fpm", "reload-or-restart nginx"} {
		if !strings.Contains(string(systemctlArgs), want) {
			t.Fatalf("systemctl args missing %q: %s", want, systemctlArgs)
		}
	}
	if result.Data.(map[string]string)["nginx_reload"] != "systemctl reload-or-restart nginx" ||
		result.Data.(map[string]string)["php_pool_path"] == "" || result.Data.(map[string]string)["enabled_path"] == "" {
		t.Fatalf("result data: %+v", result.Data)
	}

	// Idempotent re-run: same files, still succeeded, symlink intact.
	result = Execute("website.create", map[string]string{"domain": "shop.example.com"})
	if result.Status != "succeeded" {
		t.Fatalf("idempotent re-run: %+v", result)
	}
	if target, err := os.Readlink(filepath.Join(enabled, "shop.example.com")); err != nil ||
		target != filepath.Join(avail, "shop.example.com") {
		t.Fatalf("symlink after re-run: %q %v", target, err)
	}
}

func TestRC1WebsiteCreateRollbackOnNginxTestFailure(t *testing.T) {
	// nginx -t fails (exit 1 for -t), would succeed otherwise.
	_, _, avail, enabled, poolDir := rc1AgentEnv(t,
		"if [ \"$1\" = \"-t\" ]; then echo 'nginx: [emerg] bad config' >&2; exit 1; fi\nexit 0")
	result := Execute("website.create", map[string]string{"domain": "bad.example.com"})
	if result.Status != "failed" || !strings.Contains(result.Message, "rolled back") {
		t.Fatalf("expected rollback failure: %+v", result)
	}
	for _, f := range []string{
		filepath.Join(enabled, "bad.example.com"),
		filepath.Join(avail, "bad.example.com"),
		filepath.Join(poolDir, "bad.example.com.conf"),
	} {
		if _, err := os.Lstat(f); !os.IsNotExist(err) {
			t.Fatalf("rollback left %s behind", f)
		}
	}
}

func TestRC1WebsiteCreateNoReloadAndNginxReload(t *testing.T) {
	// LIRA_AGENT_NO_RELOAD=1: tested + enabled, no reload attempted.
	dir, _, _, enabled, _ := rc1AgentEnv(t, "exit 0")
	t.Setenv("LIRA_AGENT_NO_RELOAD", "1")
	result := Execute("website.create", map[string]string{"domain": "quiet.example.com"})
	if result.Status != "succeeded" || !strings.Contains(result.Data.(map[string]string)["nginx_reload"], "skipped") {
		t.Fatalf("no-reload: %+v", result)
	}
	if _, err := os.Lstat(filepath.Join(enabled, "quiet.example.com")); err != nil {
		t.Fatalf("site not enabled: %v", err)
	}
	nginxArgs, _ := os.ReadFile(filepath.Join(dir, "nginx.args"))
	if strings.Contains(string(nginxArgs), "reload") {
		t.Fatalf("reload attempted despite LIRA_AGENT_NO_RELOAD: %s", nginxArgs)
	}

	// Without systemctl env: reload via nginx -s reload.
	dir2, _, _, _, _ := rc1AgentEnv(t, "exit 0")
	t.Setenv("LIRA_AGENT_NO_RELOAD", "")
	t.Setenv("LIRA_SYSTEMCTL_BIN", "")
	t.Setenv("LIRA_PHP_POOL_DIR", "") // generic socket path
	result = Execute("website.create", map[string]string{"domain": "plain.example.com"})
	if result.Status != "succeeded" || result.Data.(map[string]string)["nginx_reload"] != "nginx -s reload" {
		t.Fatalf("nginx reload: %+v", result)
	}
	nginxArgs, _ = os.ReadFile(filepath.Join(dir2, "nginx.args"))
	if !strings.Contains(string(nginxArgs), "-s reload") {
		t.Fatalf("nginx args missing -s reload: %s", nginxArgs)
	}
	if result.Data.(map[string]string)["php_sock"] != "/run/php/php-fpm.sock" {
		t.Fatalf("generic php sock: %+v", result.Data)
	}
}
