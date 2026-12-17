// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc13: delete an installed CMS app with or without its database
// (the project owner). App files are cleared from the website docroot (the
// website/vhost itself stays), the installed-app record is removed,
// and the database + user are dropped only when delete_database is
// true. Owner-scoped like every other resource endpoint.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (a *app) handleDeleteInstalledAppRC13(w http.ResponseWriter, r *http.Request) {
	actor := userFrom(r.Context())
	res, ok := a.store.Resource("installed_apps", r.PathValue("id"))
	if !ok || !a.canAccessOwner(actor, res.OrganizationID, res.OwnerID) {
		writeError(w, r, http.StatusNotFound, "not_found", "Installed app not found")
		return
	}
	var body struct {
		DeleteDatabase bool `json:"delete_database"`
	}
	// Body optional (keep database by default).
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}

	appName := fieldStr(*res, "app_name")
	if appName == "" {
		appName = fieldStr(*res, "app")
	}
	domain := fieldStr(*res, "domain")
	dbName := fieldStr(*res, "database")

	// Clear app files from the docroot (keep the directory + website).
	filesCleared := false
	if site, ok := a.store.Website(fieldStr(*res, "website_id")); ok && a.canAccessWebsite(actor, *site) {
		docroot := site.DocumentRoot
		if a.prov != nil {
			docroot = a.prov.docRoot(site.Domain)
		}
		if docroot != "" && filepath.IsAbs(docroot) && docroot != "/" {
			if entries, err := os.ReadDir(docroot); err == nil {
				for _, e := range entries {
					_ = os.RemoveAll(filepath.Join(docroot, e.Name()))
				}
				filesCleared = true
			}
		}
		if fieldStr(*res, "app") == "wordpress" {
			a.store.UpdateWebsite(site.ID, map[string]any{"wordpress": false})
		}
	}

	dbDeleted := false
	if body.DeleteDatabase && dbName != "" {
		for _, db := range a.store.Resources("databases") {
			if fieldStr(db, "name") == dbName && a.canAccessOwner(actor, db.OrganizationID, db.OwnerID) {
				if a.prov != nil {
					if err := a.prov.DeleteDatabase(r.Context(), dbName, fieldStr(db, "username")); err != nil {
						writeError(w, r, http.StatusBadGateway, "provision_failed",
							"App files were cleared but dropping database "+dbName+" failed: "+err.Error())
						return
					}
				}
				a.store.DeleteResource("databases", db.ID)
				dbDeleted = true
			}
		}
		if !dbDeleted && a.prov != nil {
			// No panel record, still try to drop by name (validated).
			if validIdent(dbName) {
				if err := a.prov.DeleteDatabase(r.Context(), dbName, ""); err == nil {
					dbDeleted = true
				}
			}
		}
	}

	a.store.DeleteResource("installed_apps", res.ID)
	msg := appName + " deleted from " + domain + "."
	if dbDeleted {
		msg += " Database " + dbName + " and its user were dropped."
	} else if dbName != "" {
		msg += " Database " + dbName + " was kept."
	}
	a.job(res.OrganizationID, "app.delete", strings.TrimSpace(appName+"@"+domain), "succeeded", msg)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg,
		"files_cleared": filesCleared, "database_deleted": dbDeleted, "database": dbName})
}
