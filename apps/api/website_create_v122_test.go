// SPDX-License-Identifier: AGPL-3.0-only
package main

// v1.2.4 regression tests: POST /api/v1/websites returned 502 on a
// fresh manual install. Root causes covered here:
//  1. nginx not yet active (fresh install / failed first start):
//     `systemctl reload-or-restart nginx` fails on an inactive unit, so every
//     website create failed. Provisioning must reload-or-restart.
//  2. PHP-FPM pool dir configured but missing (PHP not installed /
//     placeholder env from --without-php): creation must fall back
//     to the shared PHP socket instead of failing.
//  3. A genuine provisioning failure (nginx -t) must return a clear
//     non-502 error and roll back vhost + enabled link + PHP pool,
//     leaving no orphan pool behind.

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// failingSystemctl returns a systemctl stub whose behaviour is driven
// by the shell snippet (it receives "$@" as arguments).
func failingSystemctl(t *testing.T, root, snippet string) string {
	t.Helper()
	dir := filepath.Join(root, "bin")
	_ = os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, "systemctl-v122")
	script := "#!/bin/sh\ncat >/dev/null\necho \"$@\" >> " +
		filepath.Join(dir, "systemctl-v122.args") + "\n" + snippet + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestV122CreateWebsiteWhenNginxNotActive(t *testing.T) {
	h, a, root := rc6App(t)
	a.prov.cfg.SkipServiceOps = false
	// Simulate a fresh install where nginx is not running yet:
	// plain `reload` fails, `reload-or-restart` (and php restart) work.
	a.prov.cfg.SystemctlBin = failingSystemctl(t, root, `
case "$1 $2" in
  "reload nginx") echo "nginx.service is not active, cannot reload." >&2; exit 1 ;;
esac
exit 0`)
	admin := a.sessions.create("usr_admin")
	code, out := do(t, h, "POST", "/api/v1/websites", admin,
		`{"domain":"fresh.example.com","php_version":"8.3"}`)
	if code != http.StatusCreated {
		t.Fatalf("create with inactive nginx: got %d, want 201: %v", code, out)
	}
	args, _ := os.ReadFile(filepath.Join(root, "bin/systemctl-v122.args"))
	if !strings.Contains(string(args), "reload-or-restart nginx") {
		t.Fatalf("expected reload-or-restart nginx, systemctl calls:\n%s", args)
	}
}

func TestV122CreateWebsiteWhenPHPPoolDirMissing(t *testing.T) {
	h, a, root := rc6App(t)
	a.prov.cfg.SkipServiceOps = false
	// PHP not installed: configured pool dir does not exist and the
	// php-fpm unit is unknown. Creation should still succeed using
	// the shared socket instead of 502ing.
	a.prov.cfg.PHPPoolDir = filepath.Join(root, "no-such-php", "pool.d")
	a.prov.cfg.SystemctlBin = failingSystemctl(t, root, `
case "$2" in
  php*) echo "Unit $2.service not found." >&2; exit 1 ;;
esac
exit 0`)
	admin := a.sessions.create("usr_admin")
	code, out := do(t, h, "POST", "/api/v1/websites", admin,
		`{"domain":"nophp.example.com","php_version":"8.3"}`)
	if code != http.StatusCreated {
		t.Fatalf("create with missing PHP pool dir: got %d, want 201: %v", code, out)
	}
	vhost, err := os.ReadFile(filepath.Join(root,
		"sites-available/lirapanel-nophp.example.com.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(vhost), "fastcgi_pass unix:"+a.prov.cfg.PHPSock) {
		t.Fatalf("vhost should use shared PHP socket %s:\n%s", a.prov.cfg.PHPSock, vhost)
	}
	if _, err := os.Stat(a.prov.cfg.PHPPoolDir); !os.IsNotExist(err) {
		t.Fatalf("missing pool dir must not be fake-created (stat err=%v)", err)
	}
}

func TestV122CreateWebsiteNginxTestFailureRollsBackNon502(t *testing.T) {
	h, a, root := rc6App(t)
	a.prov.cfg.SkipServiceOps = false
	// nginx -t fails (e.g. pre-existing broken config on the box).
	bin := filepath.Join(root, "bin")
	_ = os.MkdirAll(bin, 0o755)
	nginxStub := filepath.Join(bin, "nginx-v122")
	if err := os.WriteFile(nginxStub, []byte(
		"#!/bin/sh\ncat >/dev/null\necho 'nginx: [emerg] unknown directive' >&2\nexit 1\n"),
		0o755); err != nil {
		t.Fatal(err)
	}
	a.prov.cfg.NginxBin = nginxStub
	a.prov.cfg.SystemctlBin = failingSystemctl(t, root, "exit 0")
	admin := a.sessions.create("usr_admin")
	code, out := do(t, h, "POST", "/api/v1/websites", admin,
		`{"domain":"broken.example.com","php_version":"8.3"}`)
	if code == http.StatusBadGateway {
		t.Fatalf("provisioning failure must not be 502: %v", out)
	}
	if code != http.StatusInternalServerError {
		t.Fatalf("create with broken nginx config: got %d, want 500: %v", code, out)
	}
	msg, _ := out["error"].(map[string]any)["message"].(string)
	if !strings.Contains(msg, "rolled back") || !strings.Contains(msg, "nginx") {
		t.Fatalf("error should name cause + rollback, got %q (%v)", msg, out)
	}
	// Full rollback: no vhost, no enabled link, no orphan PHP pool,
	// and no website record (retry after fixing nginx must work).
	for _, f := range []string{
		filepath.Join(root, "sites-available/lirapanel-broken.example.com.conf"),
		filepath.Join(root, "sites-enabled/lirapanel-broken.example.com.conf"),
		filepath.Join(root, "pool.d/lirapanel-broken.example.com.conf"),
	} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Fatalf("rollback left %s behind (stat err=%v)", f, err)
		}
	}
	for _, s := range a.store.Websites() {
		if s.Domain == "broken.example.com" {
			t.Fatal("website record created despite provisioning failure")
		}
	}
}
