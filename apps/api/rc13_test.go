// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc13: delete installed app with / without database.

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

func TestRC13DeleteInstalledKeepDatabase(t *testing.T) {
	store := seedStore()
	docroot := t.TempDir()
	_ = os.WriteFile(filepath.Join(docroot, "index.php"), []byte("app"), 0o644)
	site := store.CreateWebsite(Website{OrganizationID: "org_demo", OwnerID: "usr_admin",
		Domain: "keep.example.com", DocumentRoot: docroot, Status: "active", WordPress: true})
	db := store.CreateResource("databases", Resource{OrganizationID: "org_demo", OwnerID: "usr_admin",
		Fields: map[string]any{"name": "keep_wp", "username": "keep_wp_u", "status": "active"}})
	inst := store.CreateResource("installed_apps", Resource{OrganizationID: "org_demo", OwnerID: "usr_admin",
		Fields: map[string]any{"app": "wordpress", "app_name": "WordPress", "website_id": site.ID,
			"domain": "keep.example.com", "database": "keep_wp", "status": "installed"}})
	a := &app{store: store, sessions: newSessionStore(), log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	h := a.routes()
	token := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "DELETE", "/api/v1/marketplace/installed/"+inst.ID, token, `{"delete_database":false}`)
	if code != 200 || out["database_deleted"] != false {
		t.Fatalf("delete keep db: %d %v", code, out)
	}
	if _, ok := store.Resource("databases", db.ID); !ok {
		t.Fatal("database record must be kept")
	}
	if _, ok := store.Resource("installed_apps", inst.ID); ok {
		t.Fatal("installed app record must be gone")
	}
	if _, err := os.Stat(filepath.Join(docroot, "index.php")); !os.IsNotExist(err) {
		t.Fatal("app files must be cleared")
	}
}

func TestRC13DeleteInstalledWithDatabase(t *testing.T) {
	store := seedStore()
	docroot := t.TempDir()
	_ = os.WriteFile(filepath.Join(docroot, "index.php"), []byte("app"), 0o644)
	site := store.CreateWebsite(Website{OrganizationID: "org_demo", OwnerID: "usr_admin",
		Domain: "drop.example.com", DocumentRoot: docroot, Status: "active"})
	db := store.CreateResource("databases", Resource{OrganizationID: "org_demo", OwnerID: "usr_admin",
		Fields: map[string]any{"name": "drop_wp", "username": "drop_wp_u", "status": "active"}})
	inst := store.CreateResource("installed_apps", Resource{OrganizationID: "org_demo", OwnerID: "usr_admin",
		Fields: map[string]any{"app": "drupal", "app_name": "Drupal", "website_id": site.ID,
			"domain": "drop.example.com", "database": "drop_wp", "status": "installed"}})
	a := &app{store: store, sessions: newSessionStore(), log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	h := a.routes()
	token := login(t, h, "admin@lirapanel.local")
	code, out := do(t, h, "DELETE", "/api/v1/marketplace/installed/"+inst.ID, token, `{"delete_database":true}`)
	if code != 200 || out["database_deleted"] != true {
		t.Fatalf("delete with db: %d %v", code, out)
	}
	if _, ok := store.Resource("databases", db.ID); ok {
		t.Fatal("database record must be deleted")
	}
	// Unknown id -> 404, no panic.
	code, _ = do(t, h, "DELETE", "/api/v1/marketplace/installed/nope", token, `{}`)
	if code != 404 {
		t.Fatalf("unknown installed app: %d", code)
	}
}
