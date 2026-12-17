// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// v1.1.1: --without-filemanager / --without-backups must really
// disable the built-in features (env LIRA_FEATURE_*=0), and unset
// must keep them enabled for older installs.
func TestFeatureFlagsV111(t *testing.T) {
	t.Setenv("LIRA_FEATURE_FILEMANAGER", "")
	t.Setenv("LIRA_FEATURE_BACKUPS", "")
	if !fileManagerEnabled() || !backupsEnabled() {
		t.Fatal("unset feature env must mean enabled (upgrade compat)")
	}
	t.Setenv("LIRA_FEATURE_FILEMANAGER", "0")
	t.Setenv("LIRA_FEATURE_BACKUPS", "1")
	if fileManagerEnabled() {
		t.Fatal("LIRA_FEATURE_FILEMANAGER=0 must disable File Manager")
	}
	if !backupsEnabled() {
		t.Fatal("LIRA_FEATURE_BACKUPS=1 must keep Backups enabled")
	}

	called := false
	next := func(w http.ResponseWriter, r *http.Request) { called = true }
	h := requireFeature("LIRA_FEATURE_FILEMANAGER", "File Manager", "--without-filemanager")(next)
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/api/v1/websites/x/files", nil))
	if called {
		t.Fatal("disabled feature handler must not run")
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "--without-filemanager") {
		t.Fatalf("error must name the installer flag, got: %s", rec.Body.String())
	}

	t.Setenv("LIRA_FEATURE_FILEMANAGER", "1")
	rec = httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/api/v1/websites/x/files", nil))
	if !called {
		t.Fatal("enabled feature handler must run")
	}
}

// The install-command catalog must carry the v1.1.1 core features,
// all default-on, so unticking emits --without-<id>.
func TestInstallCatalogCoreV111(t *testing.T) {
	byID := map[string]installFeature{}
	for _, f := range installFeatures {
		byID[f.ID] = f
	}
	for _, id := range []string{"nginx", "mariadb", "php", "ssl", "phpmyadmin", "filemanager", "backups"} {
		f, ok := byID[id]
		if !ok {
			t.Fatalf("install catalog missing core feature %q", id)
		}
		if !f.Default {
			t.Fatalf("core feature %q must default ON", id)
		}
	}
	cmd := buildInstallCommand(map[string]bool{"mariadb": false, "filemanager": false})
	for _, want := range []string{"--with-nginx", "--without-mariadb", "--with-php", "--with-ssl",
		"--with-phpmyadmin", "--without-filemanager", "--with-backups"} {
		if !strings.Contains(cmd, want) {
			t.Fatalf("command missing %s: %s", want, cmd)
		}
	}
}
