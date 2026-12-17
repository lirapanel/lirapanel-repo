// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc7 file-manager ops: trash/restore/permanent/empty, recursive
// search (trash skipped, bounded), properties, batch paste
// copy/cut/conflict-rename, plus traversal / symlink-escape /
// trash-root rejection. All through HTTP on the seeded docroot.

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func rc7Items(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := rc3Data(t, out)["items"].([]any)
	if !ok {
		t.Fatalf("no items array: %v", out)
	}
	items := make([]map[string]any, 0, len(raw))
	for _, it := range raw {
		items = append(items, it.(map[string]any))
	}
	return items
}

func rc7TrashList(t *testing.T, h http.Handler, token string) []map[string]any {
	t.Helper()
	code, out := do(t, h, "GET", rc3FilesBase+"/trash", token, "")
	if code != http.StatusOK {
		t.Fatalf("list trash: %d %v", code, out)
	}
	return rc7Items(t, out)
}

func TestRC7TrashRestoreLifecycle(t *testing.T) {
	h, token, doc := setupRC3Files(t)

	// Trash a file and a folder in one batch.
	code, out := rc3Post(t, h, token, "trash", `{"paths":["sub/a.txt","other"]}`)
	if code != http.StatusOK || rc3Data(t, out)["trashed"] != float64(2) {
		t.Fatalf("trash: %d %v", code, out)
	}
	items := rc7Items(t, out)
	ids := map[string]string{} // original_path -> id
	for _, it := range items {
		ids[it["original_path"].(string)] = it["id"].(string)
		if it["deleted_at"] == nil || it["name"] == "" {
			t.Fatalf("trash item metadata incomplete: %v", it)
		}
	}
	if ids["sub/a.txt"] == "" || ids["other"] == "" {
		t.Fatalf("trash ids missing: %v", items)
	}
	for _, gone := range []string{"sub/a.txt", "other"} {
		if _, err := os.Lstat(filepath.Join(doc, gone)); !os.IsNotExist(err) {
			t.Fatalf("%s still in docroot after trash", gone)
		}
	}
	// Rel path preserved inside the batch dir + metadata sidecar.
	stored := filepath.Join(doc, ".lira-trash", ids["sub/a.txt"], "sub", "a.txt")
	if b, err := os.ReadFile(stored); err != nil || string(b) != "alpha" {
		t.Fatalf("stored trash file: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(doc, ".lira-trash", ids["sub/a.txt"]+".json")); err != nil {
		t.Fatalf("metadata sidecar missing: %v", err)
	}
	// Listing hides .lira-trash and carries owner fields.
	code, out = do(t, h, "GET", rc3FilesBase, token, "")
	if code != http.StatusOK {
		t.Fatalf("list root: %d %v", code, out)
	}
	for _, e := range rc3Data(t, out)["entries"].([]any) {
		entry := e.(map[string]any)
		if entry["name"] == ".lira-trash" {
			t.Fatal(".lira-trash visible in normal listing")
		}
		if _, ok := entry["owner_uid"]; !ok {
			t.Fatalf("list entry missing owner_uid: %v", entry)
		}
		if entry["mode"] == "" || entry["permissions"] == "" {
			t.Fatalf("list entry missing mode/permissions: %v", entry)
		}
	}
	// Trash list shows both with original paths.
	listed := rc7TrashList(t, h, token)
	if len(listed) != 2 {
		t.Fatalf("trash list = %v, want 2 items", listed)
	}
	// Restore both; content and folder come back, trash empties.
	body := fmt.Sprintf(`{"ids":[%q,%q]}`, ids["sub/a.txt"], ids["other"])
	code, out = rc3Post(t, h, token, "trash/restore", body)
	if code != http.StatusOK || rc3Data(t, out)["restored"] != float64(2) {
		t.Fatalf("restore: %d %v", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(doc, "sub/a.txt")); string(b) != "alpha" {
		t.Fatalf("restored content = %q", b)
	}
	if st, err := os.Stat(filepath.Join(doc, "other")); err != nil || !st.IsDir() {
		t.Fatalf("restored folder missing: %v", err)
	}
	if got := rc7TrashList(t, h, token); len(got) != 0 {
		t.Fatalf("trash not empty after restore: %v", got)
	}

	// Restore recreates deleted parent folders safely.
	code, out = rc3Post(t, h, token, "trash", `{"paths":["sub/nested/b.txt"]}`)
	if code != http.StatusOK {
		t.Fatalf("trash nested: %d %v", code, out)
	}
	id := rc7Items(t, out)[0]["id"].(string)
	if err := os.RemoveAll(filepath.Join(doc, "sub")); err != nil {
		t.Fatal(err)
	}
	code, out = rc3Post(t, h, token, "trash/restore", fmt.Sprintf(`{"ids":[%q]}`, id))
	if code != http.StatusOK {
		t.Fatalf("restore with missing parents: %d %v", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(doc, "sub/nested/b.txt")); string(b) != "beta" {
		t.Fatalf("restored nested content = %q", b)
	}
}

func TestRC7TrashConflictPermanentAndEmpty(t *testing.T) {
	h, token, doc := setupRC3Files(t)

	// Trash, recreate the same path, restore must 409 (no overwrite).
	code, out := rc3Post(t, h, token, "trash", `{"paths":["sub/a.txt"]}`)
	if code != http.StatusOK {
		t.Fatalf("trash: %d %v", code, out)
	}
	id1 := rc7Items(t, out)[0]["id"].(string)
	if err := os.WriteFile(filepath.Join(doc, "sub/a.txt"), []byte("newer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := rc3Post(t, h, token, "trash/restore", fmt.Sprintf(`{"ids":[%q]}`, id1)); code != http.StatusConflict {
		t.Fatalf("restore onto existing: got %d (%v), want 409", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(doc, "sub/a.txt")); string(b) != "newer" {
		t.Fatalf("restore overwrote existing file: %q", b)
	}
	// Trashing the same path again makes a second, distinct item.
	code, out = rc3Post(t, h, token, "trash", `{"paths":["sub/a.txt"]}`)
	if code != http.StatusOK {
		t.Fatalf("trash again: %d %v", code, out)
	}
	id2 := rc7Items(t, out)[0]["id"].(string)
	if id2 == id1 || len(rc7TrashList(t, h, token)) != 2 {
		t.Fatalf("second trash collided: %s vs %s", id1, id2)
	}
	// Permanent delete removes just that item.
	code, out = rc3Post(t, h, token, "trash/delete", fmt.Sprintf(`{"ids":[%q]}`, id1))
	if code != http.StatusOK || rc3Data(t, out)["deleted"] != float64(1) {
		t.Fatalf("permanent delete: %d %v", code, out)
	}
	if got := rc7TrashList(t, h, token); len(got) != 1 || got[0]["id"] != id2 {
		t.Fatalf("after permanent delete: %v", got)
	}
	if code, _ := rc3Post(t, h, token, "trash/delete", fmt.Sprintf(`{"ids":[%q]}`, id1)); code != http.StatusNotFound {
		t.Fatalf("delete already-deleted: got %d, want 404", code)
	}
	if code, _ := rc3Post(t, h, token, "trash/restore", `{"ids":["../etc"]}`); code != http.StatusBadRequest {
		t.Fatalf("restore traversal id: got %d, want 400", code)
	}
	// Empty clears the rest; emptying again is a no-op success.
	code, out = rc3Post(t, h, token, "trash/empty", `{}`)
	if code != http.StatusOK || rc3Data(t, out)["deleted"] != float64(1) {
		t.Fatalf("empty trash: %d %v", code, out)
	}
	if got := rc7TrashList(t, h, token); len(got) != 0 {
		t.Fatalf("trash not empty: %v", got)
	}
	if code, _ := rc3Post(t, h, token, "trash/empty", ""); code != http.StatusOK {
		t.Fatalf("empty with no body: got %d, want 200", code)
	}
}

func TestRC7SearchAndProperties(t *testing.T) {
	h, token, doc := setupRC3Files(t)
	if err := os.WriteFile(filepath.Join(doc, "sub/nested/report-final.txt"), []byte("r"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(doc, "REPORT.txt"), []byte("R"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Recursive, case-insensitive name search.
	code, out := do(t, h, "GET", rc3FilesBase+"/search?q=report", token, "")
	if code != http.StatusOK {
		t.Fatalf("search: %d %v", code, out)
	}
	data := rc3Data(t, out)
	paths := map[string]bool{}
	for _, e := range data["entries"].([]any) {
		entry := e.(map[string]any)
		paths[entry["path"].(string)] = true
		if entry["name"] == "" || entry["mode"] == "" || entry["modified"] == nil {
			t.Fatalf("search entry incomplete: %v", entry)
		}
	}
	if !paths["REPORT.txt"] || !paths["sub/nested/report-final.txt"] || data["count"] != float64(2) {
		t.Fatalf("search results = %v", paths)
	}
	// Scoped search under sub/ only.
	code, out = do(t, h, "GET", rc3FilesBase+"/search?q=report&path=sub", token, "")
	if code != http.StatusOK || rc3Data(t, out)["count"] != float64(1) {
		t.Fatalf("scoped search: %d %v", code, out)
	}
	// Trashed matches are not found.
	if code, out := rc3Post(t, h, token, "trash", `{"paths":["REPORT.txt"]}`); code != http.StatusOK {
		t.Fatalf("trash REPORT: %d %v", code, out)
	}
	code, out = do(t, h, "GET", rc3FilesBase+"/search?q=report", token, "")
	if code != http.StatusOK || rc3Data(t, out)["count"] != float64(1) {
		t.Fatalf("search must skip trash: %d %v", code, out)
	}
	if code, _ := do(t, h, "GET", rc3FilesBase+"/search", token, ""); code != http.StatusBadRequest {
		t.Fatalf("search without q: got %d, want 400", code)
	}

	// Properties: file.
	code, out = do(t, h, "GET", rc3FilesBase+"/properties?path=sub/a.txt", token, "")
	if code != http.StatusOK {
		t.Fatalf("properties file: %d %v", code, out)
	}
	p := rc3Data(t, out)
	if p["name"] != "a.txt" || p["path"] != "sub/a.txt" || p["is_dir"] != false ||
		p["size"] != float64(5) || p["mode"] == "" || p["permissions"] == "" ||
		p["modified"] == nil || p["mime_type"] != "text/plain; charset=utf-8" {
		t.Fatalf("file properties = %v", p)
	}
	if _, ok := p["owner_uid"]; !ok {
		t.Fatalf("properties missing owner_uid: %v", p)
	}
	// Properties: folder size is recursive (a.txt 5 + b.txt 4 + report 1).
	code, out = do(t, h, "GET", rc3FilesBase+"/properties?path=sub", token, "")
	if code != http.StatusOK {
		t.Fatalf("properties dir: %d %v", code, out)
	}
	p = rc3Data(t, out)
	if p["is_dir"] != true || p["size"] != float64(10) ||
		p["children_count"] != float64(2) || p["file_count"] != float64(3) ||
		p["mime_type"] != "inode/directory" {
		t.Fatalf("dir properties = %v", p)
	}
	if code, _ := do(t, h, "GET", rc3FilesBase+"/properties?path=nope.txt", token, ""); code != http.StatusNotFound {
		t.Fatalf("properties missing: got %d, want 404", code)
	}
}

func TestRC7SearchBounded(t *testing.T) {
	h, token, doc := setupRC3Files(t)
	dir := filepath.Join(doc, "many")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 505; i++ {
		name := filepath.Join(dir, fmt.Sprintf("match-%03d.txt", i))
		if err := os.WriteFile(name, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	code, out := do(t, h, "GET", rc3FilesBase+"/search?q=match-&path=many", token, "")
	if code != http.StatusOK {
		t.Fatalf("bounded search: %d %v", code, out)
	}
	data := rc3Data(t, out)
	if data["count"] != float64(500) || data["truncated"] != true {
		t.Fatalf("search bound: count=%v truncated=%v", data["count"], data["truncated"])
	}
}

func TestRC7PasteCopyCutAndConflictRename(t *testing.T) {
	h, token, doc := setupRC3Files(t)
	results := func(out map[string]any) []map[string]any {
		raw := rc3Data(t, out)["results"].([]any)
		res := make([]map[string]any, 0, len(raw))
		for _, r := range raw {
			res = append(res, r.(map[string]any))
		}
		return res
	}

	// Batch copy into other/.
	code, out := rc3Post(t, h, token, "paste",
		`{"paths":["sub/a.txt","index.html"],"dest_dir":"other","mode":"copy"}`)
	if code != http.StatusOK || rc3Data(t, out)["copied"] != float64(2) {
		t.Fatalf("paste copy: %d %v", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(doc, "other/a.txt")); string(b) != "alpha" {
		t.Fatalf("pasted copy content = %q", b)
	}
	// Conflict with default skip: per-item skipped, nothing overwritten.
	code, out = rc3Post(t, h, token, "paste",
		`{"paths":["sub/a.txt"],"dest_dir":"other","mode":"copy"}`)
	if code != http.StatusOK || rc3Data(t, out)["skipped"] != float64(1) ||
		results(out)[0]["status"] != "skipped" {
		t.Fatalf("paste conflict skip: %d %v", code, out)
	}
	// Conflict rename: "a (copy).txt", then "a (copy 2).txt".
	code, out = rc3Post(t, h, token, "paste",
		`{"paths":["sub/a.txt"],"dest_dir":"other","mode":"copy","conflict":"rename"}`)
	if code != http.StatusOK || results(out)[0]["dest_path"] != "other/a (copy).txt" {
		t.Fatalf("paste rename 1: %d %v", code, out)
	}
	code, out = rc3Post(t, h, token, "paste",
		`{"paths":["sub/a.txt"],"dest_dir":"other","mode":"copy","conflict":"rename"}`)
	if code != http.StatusOK || results(out)[0]["dest_path"] != "other/a (copy 2).txt" {
		t.Fatalf("paste rename 2: %d %v", code, out)
	}
	// Cut moves and removes the source; folder cut works too.
	code, out = rc3Post(t, h, token, "paste",
		`{"paths":["other/index.html"],"dest_dir":"extract","mode":"cut"}`)
	if code != http.StatusOK || rc3Data(t, out)["moved"] != float64(1) {
		t.Fatalf("paste cut: %d %v", code, out)
	}
	if _, err := os.Lstat(filepath.Join(doc, "other/index.html")); !os.IsNotExist(err) {
		t.Fatal("cut left source behind")
	}
	if _, err := os.Stat(filepath.Join(doc, "extract/index.html")); err != nil {
		t.Fatalf("cut destination missing: %v", err)
	}
	// Cut into the same folder is a skipped no-op, even with rename.
	code, out = rc3Post(t, h, token, "paste",
		`{"paths":["sub/a.txt"],"dest_dir":"sub","mode":"cut","conflict":"rename"}`)
	if code != http.StatusOK || results(out)[0]["status"] != "skipped" {
		t.Fatalf("paste cut same place: %d %v", code, out)
	}
	// Copy a folder into itself: per-item error, no partial tree.
	code, out = rc3Post(t, h, token, "paste",
		`{"paths":["sub"],"dest_dir":"sub/nested","mode":"copy"}`)
	if code != http.StatusOK || results(out)[0]["status"] != "error" {
		t.Fatalf("paste folder into itself: %d %v", code, out)
	}
	if _, err := os.Lstat(filepath.Join(doc, "sub/nested/sub")); !os.IsNotExist(err) {
		t.Fatal("paste into itself created a partial copy")
	}
	// Bad mode / conflict are request errors.
	if code, _ := rc3Post(t, h, token, "paste",
		`{"paths":["sub/a.txt"],"dest_dir":"other","mode":"link"}`); code != http.StatusBadRequest {
		t.Fatalf("paste bad mode: got %d, want 400", code)
	}
	if code, _ := rc3Post(t, h, token, "paste",
		`{"paths":["sub/a.txt"],"dest_dir":"other","mode":"copy","conflict":"overwrite"}`); code != http.StatusBadRequest {
		t.Fatalf("paste conflict overwrite must be rejected: got %d, want 400", code)
	}
}

func TestRC7TraversalSymlinkAndTrashRootRejected(t *testing.T) {
	h, token, doc := setupRC3Files(t)
	outside := filepath.Join(filepath.Dir(doc), "outside-secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(doc, "escape.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(doc), filepath.Join(doc, "escape-dir")); err != nil {
		t.Fatal(err)
	}

	// Trash: root, trash itself, traversal, symlink escape.
	for _, body := range []string{
		`{"paths":[""]}`, `{"paths":["/"]}`, `{"paths":["."]}`,
		`{"paths":[".lira-trash"]}`, `{"paths":[".lira-trash/anything"]}`,
		`{"paths":["../outside-secret.txt"]}`, `{"paths":["sub/../../outside-secret.txt"]}`,
		`{"paths":["escape.txt"]}`, `{"paths":["escape-dir/outside-secret.txt"]}`,
	} {
		if code, out := rc3Post(t, h, token, "trash", body); code != http.StatusBadRequest {
			t.Fatalf("trash %s: got %d (%v), want 400", body, code, out)
		}
	}
	if b, _ := os.ReadFile(outside); string(b) != "secret" {
		t.Fatal("outside file was touched")
	}
	// Search / properties traversal and symlink escape.
	for _, url := range []string{
		"/search?q=secret&path=..",
		"/search?q=secret&path=escape-dir",
		"/properties?path=../outside-secret.txt",
		"/properties?path=escape.txt",
		"/properties?path=escape-dir/outside-secret.txt",
	} {
		if code, out := do(t, h, "GET", rc3FilesBase+url, token, ""); code != http.StatusBadRequest {
			t.Fatalf("GET %s: got %d (%v), want 400", url, code, out)
		}
	}
	// Search must not follow the symlinked dir into outside content.
	code, out := do(t, h, "GET", rc3FilesBase+"/search?q=outside-secret", token, "")
	if code != http.StatusOK {
		t.Fatalf("search symlink: %d %v", code, out)
	}
	for _, e := range rc3Data(t, out)["entries"].([]any) {
		p := e.(map[string]any)["path"].(string)
		if strings.HasPrefix(p, "escape-dir/") {
			t.Fatalf("search followed symlink dir: %v", p)
		}
	}
	// Paste: traversal / symlink source is a per-item error; paste
	// into the trash or from the trash is rejected.
	code, out = rc3Post(t, h, token, "paste",
		`{"paths":["../outside-secret.txt","escape.txt"],"dest_dir":"other","mode":"copy"}`)
	if code != http.StatusOK || rc3Data(t, out)["errors"] != float64(2) ||
		rc3Data(t, out)["copied"] != float64(0) {
		t.Fatalf("paste traversal/symlink: %d %v", code, out)
	}
	if _, err := os.Lstat(filepath.Join(doc, "other/outside-secret.txt")); !os.IsNotExist(err) {
		t.Fatal("paste copied the outside file in")
	}
	if code, _ := rc3Post(t, h, token, "paste",
		`{"paths":["sub/a.txt"],"dest_dir":".lira-trash","mode":"copy"}`); code != http.StatusBadRequest {
		t.Fatalf("paste into trash: got %d, want 400", code)
	}
	if code, _ := rc3Post(t, h, token, "paste",
		`{"paths":["sub/a.txt"],"dest_dir":"../other","mode":"cut"}`); code != http.StatusBadRequest {
		t.Fatalf("paste dest traversal: got %d, want 400", code)
	}
}
