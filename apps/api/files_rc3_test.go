// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"archive/zip"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// rc3 file-manager ops: happy paths plus traversal / symlink /
// zip-slip / chmod / no-overwrite rejection, all through HTTP with
// the seeded web_1 (demo-shop.example.com) docroot in a temp dir.

const rc3FilesBase = "/api/v1/websites/web_1/files"

func setupRC3Files(t *testing.T) (http.Handler, string, string) {
	t.Helper()
	h, a, _ := testAppV5(t)
	doc := a.prov.docRoot("demo-shop.example.com")
	for _, d := range []string{"sub/nested", "other", "extract"} {
		if err := os.MkdirAll(filepath.Join(doc, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		"index.html":       "<h1>hi</h1>",
		"sub/a.txt":        "alpha",
		"sub/nested/b.txt": "beta",
	} {
		if err := os.WriteFile(filepath.Join(doc, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return h, login(t, h, "admin@lirapanel.local"), doc
}

func rc3Data(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	data, ok := out["data"].(map[string]any)
	if !ok {
		t.Fatalf("response has no data object: %v", out)
	}
	return data
}

func rc3Post(t *testing.T, h http.Handler, token, op, body string) (int, map[string]any) {
	t.Helper()
	return do(t, h, "POST", rc3FilesBase+"/"+op, token, body)
}

func TestRC3FileOpsHappyPath(t *testing.T) {
	h, token, doc := setupRC3Files(t)

	// create
	code, out := rc3Post(t, h, token, "create", `{"path":"sub/new.txt","content":"hello"}`)
	if code != http.StatusCreated || rc3Data(t, out)["path"] != "sub/new.txt" {
		t.Fatalf("create: %d %v", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(doc, "sub/new.txt")); string(b) != "hello" {
		t.Fatalf("created content = %q", b)
	}
	// rename
	code, out = rc3Post(t, h, token, "rename", `{"path":"sub/new.txt","new_name":"renamed.txt"}`)
	if code != http.StatusOK || rc3Data(t, out)["path"] != "sub/renamed.txt" {
		t.Fatalf("rename: %d %v", code, out)
	}
	// chmod + list entry fields (mode/permissions/modified additive)
	code, out = rc3Post(t, h, token, "chmod", `{"path":"sub/renamed.txt","mode":"0600"}`)
	if code != http.StatusOK || rc3Data(t, out)["mode"] != "0600" ||
		rc3Data(t, out)["permissions"] != "rw-------" {
		t.Fatalf("chmod: %d %v", code, out)
	}
	if st, _ := os.Stat(filepath.Join(doc, "sub/renamed.txt")); st.Mode().Perm() != 0o600 {
		t.Fatalf("chmod on disk = %o", st.Mode().Perm())
	}
	code, out = do(t, h, "GET", rc3FilesBase+"?path=sub", token, "")
	if code != http.StatusOK {
		t.Fatalf("list: %d %v", code, out)
	}
	entries := rc3Data(t, out)["entries"].([]any)
	var found map[string]any
	for _, e := range entries {
		if e.(map[string]any)["name"] == "renamed.txt" {
			found = e.(map[string]any)
		}
	}
	if found == nil || found["path"] != "sub/renamed.txt" || found["is_dir"] != false ||
		found["size"] != float64(5) || found["mode"] != "0600" ||
		found["permissions"] != "rw-------" || found["modified"] == nil ||
		found["modified_at"] == nil {
		t.Fatalf("list entry fields incomplete: %v", found)
	}
	// copy file, then copy whole folder recursively
	code, out = rc3Post(t, h, token, "copy", `{"path":"sub/a.txt","dest_dir":"other"}`)
	if code != http.StatusCreated || rc3Data(t, out)["path"] != "other/a.txt" {
		t.Fatalf("copy file: %d %v", code, out)
	}
	code, out = rc3Post(t, h, token, "copy", `{"path":"sub","dest_dir":"other"}`)
	if code != http.StatusCreated || rc3Data(t, out)["path"] != "other/sub" {
		t.Fatalf("copy dir: %d %v", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(doc, "other/sub/nested/b.txt")); string(b) != "beta" {
		t.Fatalf("recursive copy missing nested file: %q", b)
	}
	// move
	code, out = rc3Post(t, h, token, "move", `{"path":"other/a.txt","dest_dir":"extract"}`)
	if code != http.StatusOK || rc3Data(t, out)["path"] != "extract/a.txt" {
		t.Fatalf("move: %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(doc, "other/a.txt")); !os.IsNotExist(err) {
		t.Fatal("move left source behind")
	}
	// zip two items from one folder: archive lands in that folder,
	// entries are relative to it.
	code, out = rc3Post(t, h, token, "zip", `{"paths":["sub/a.txt","sub/nested"],"name":"bundle"}`)
	if code != http.StatusCreated || rc3Data(t, out)["path"] != "sub/bundle.zip" {
		t.Fatalf("zip: %d %v", code, out)
	}
	zr, err := zip.OpenReader(filepath.Join(doc, "sub/bundle.zip"))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	zr.Close()
	if !names["a.txt"] || !names["nested/"] || !names["nested/b.txt"] {
		t.Fatalf("zip entries = %v", names)
	}
	// zip across folders: archive in common (root) dir.
	code, out = rc3Post(t, h, token, "zip", `{"paths":["index.html","sub/a.txt"],"name":"rootpack.zip"}`)
	if code != http.StatusCreated || rc3Data(t, out)["path"] != "rootpack.zip" {
		t.Fatalf("zip root: %d %v", code, out)
	}
	// unzip into an explicit folder
	if err := os.MkdirAll(filepath.Join(doc, "unzipped"), 0o755); err != nil {
		t.Fatal(err)
	}
	code, out = rc3Post(t, h, token, "unzip", `{"path":"sub/bundle.zip","dest_dir":"unzipped"}`)
	if code != http.StatusOK || rc3Data(t, out)["path"] != "unzipped" {
		t.Fatalf("unzip: %d %v", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(doc, "unzipped/nested/b.txt")); string(b) != "beta" {
		t.Fatalf("unzipped nested content = %q", b)
	}
	// unzip with no dest_dir extracts beside the archive (here: root,
	// where index.html already exists -> conflict, nothing written).
	code, _ = rc3Post(t, h, token, "unzip", `{"path":"rootpack.zip"}`)
	if code != http.StatusConflict {
		t.Fatalf("unzip beside archive onto existing file: got %d, want 409", code)
	}
}

func TestRC3FileOpsNoOverwrite(t *testing.T) {
	h, token, doc := setupRC3Files(t)
	cases := []struct{ op, body string }{
		{"create", `{"path":"index.html","content":"overwrite"}`},
		{"rename", `{"path":"sub/a.txt","new_name":"nested"}`},
		{"copy", `{"path":"sub/a.txt","dest_dir":"sub"}`},
	}
	for _, tc := range cases {
		if code, out := rc3Post(t, h, token, tc.op, tc.body); code != http.StatusConflict {
			t.Fatalf("%s overwrite: got %d (%v), want 409", tc.op, code, out)
		}
	}
	// move/rename to the same place succeeds as a no-op.
	if code, out := rc3Post(t, h, token, "move", `{"path":"sub/a.txt","dest_dir":"sub"}`); code != http.StatusOK {
		t.Fatalf("move same place: %d %v", code, out)
	}
	if code, out := rc3Post(t, h, token, "rename", `{"path":"sub/a.txt","new_name":"a.txt"}`); code != http.StatusOK {
		t.Fatalf("rename same name: %d %v", code, out)
	}
	// zip onto an existing archive conflicts.
	if code, out := rc3Post(t, h, token, "zip", `{"paths":["sub/a.txt"],"name":"pack.zip"}`); code != http.StatusCreated {
		t.Fatalf("zip first: %d %v", code, out)
	}
	if code, _ := rc3Post(t, h, token, "zip", `{"paths":["sub/a.txt"],"name":"pack.zip"}`); code != http.StatusConflict {
		t.Fatalf("zip overwrite: got %d, want 409", code)
	}
	if b, _ := os.ReadFile(filepath.Join(doc, "index.html")); string(b) != "<h1>hi</h1>" {
		t.Fatalf("existing file was overwritten: %q", b)
	}
}

func TestRC3FileOpsTraversalRejected(t *testing.T) {
	h, token, doc := setupRC3Files(t)
	outside := filepath.Join(filepath.Dir(doc), "outside-secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ op, body string }{
		{"rename", `{"path":"../outside-secret.txt","new_name":"x.txt"}`},
		{"rename", `{"path":"sub/a.txt","new_name":"../evil.txt"}`},
		{"rename", `{"path":"sub/a.txt","new_name":"a/b.txt"}`},
		{"move", `{"path":"sub/a.txt","dest_dir":"../"}`},
		{"move", `{"path":"../../etc/passwd","dest_dir":"other"}`},
		{"copy", `{"path":"sub","dest_dir":"../../"}`},
		{"copy", `{"path":"../outside-secret.txt","dest_dir":"other"}`},
		{"zip", `{"paths":["../outside-secret.txt"],"name":"evil.zip"}`},
		{"zip", `{"paths":["sub/a.txt"],"name":"../evil.zip"}`},
		{"unzip", `{"path":"../outside-secret.txt","dest_dir":"extract"}`},
		{"unzip", `{"path":"sub/a.txt","dest_dir":"../"}`},
		{"chmod", `{"path":"../outside-secret.txt","mode":"0777"}`},
		{"create", `{"path":"../evil.txt","content":"x"}`},
		{"create", `{"path":"sub/../../evil.txt","content":"x"}`},
		{"rename", `{"path":"","new_name":"root2"}`},
		{"move", `{"path":".","dest_dir":"other"}`},
		{"copy", `{"path":"/","dest_dir":"other"}`},
		{"chmod", `{"path":"","mode":"0777"}`},
		{"move", `{"path":"sub","dest_dir":"sub/nested"}`},
		{"copy", `{"path":"sub","dest_dir":"sub"}`},
	}
	for _, tc := range cases {
		code, out := rc3Post(t, h, token, tc.op, tc.body)
		if code == http.StatusOK || code == http.StatusCreated {
			t.Fatalf("%s %s: unexpectedly succeeded (%d %v)", tc.op, tc.body, code, out)
		}
	}
	if b, _ := os.ReadFile(outside); string(b) != "secret" {
		t.Fatalf("outside file touched: %q", b)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(doc), "evil.txt")); !os.IsNotExist(err) {
		t.Fatal("traversal created a file outside the docroot")
	}
	// Absolute paths are normalised inside the docroot, never the
	// real filesystem path: /etc/passwd is simply not found here.
	if code, _ := rc3Post(t, h, token, "chmod", `{"path":"/etc/passwd","mode":"0777"}`); code != http.StatusNotFound {
		t.Fatalf("absolute path: got %d, want 404", code)
	}
}

func TestRC3FileOpsSymlinkEscapeRejected(t *testing.T) {
	h, token, doc := setupRC3Files(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		"escape":      outside,
		"link.txt":    filepath.Join(outside, "secret.txt"),
		"sub/badlink": outside,
	} {
		if err := os.Symlink(target, filepath.Join(doc, link)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	cases := []struct{ op, body string }{
		{"create", `{"path":"escape/new.txt","content":"x"}`},
		{"copy", `{"path":"escape","dest_dir":"other"}`},
		{"copy", `{"path":"link.txt","dest_dir":"other"}`},
		{"copy", `{"path":"sub","dest_dir":"other"}`}, // symlink inside tree
		{"zip", `{"paths":["sub"],"name":"pack.zip"}`},
		{"zip", `{"paths":["link.txt"],"name":"pack.zip"}`},
		{"chmod", `{"path":"link.txt","mode":"0777"}`},
		{"move", `{"path":"index.html","dest_dir":"escape"}`},
		{"copy", `{"path":"index.html","dest_dir":"escape"}`},
		{"rename", `{"path":"escape/secret.txt","new_name":"x.txt"}`},
		{"unzip", `{"path":"index.html","dest_dir":"escape"}`},
	}
	for _, tc := range cases {
		code, out := rc3Post(t, h, token, tc.op, tc.body)
		if code == http.StatusOK || code == http.StatusCreated {
			t.Fatalf("%s %s: unexpectedly succeeded (%d %v)", tc.op, tc.body, code, out)
		}
	}
	if _, err := os.Stat(filepath.Join(doc, "other/sub")); !os.IsNotExist(err) {
		t.Fatal("partial copy left behind after symlink rejection")
	}
	if _, err := os.Stat(filepath.Join(outside, "new.txt")); !os.IsNotExist(err) {
		t.Fatal("write escaped through symlink")
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "secret.txt")); string(b) != "secret" {
		t.Fatalf("outside file touched: %q", b)
	}
}

type rc3ZipEntry struct {
	name string
	body string
	mode os.FileMode
}

func writeRC3Zip(t *testing.T, path string, entries []rc3ZipEntry) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			hdr.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRC3UnzipZipSlipRejected(t *testing.T) {
	h, token, doc := setupRC3Files(t)
	bad := map[string][]rc3ZipEntry{
		"slip1.zip": {{"../evil.txt", "x", 0o644}},
		"slip2.zip": {{"/abs-evil.txt", "x", 0o644}},
		"slip3.zip": {{"a/../../evil.txt", "x", 0o644}},
		"slip4.zip": {{"link", "/etc", os.ModeSymlink | 0o777}},
		"slip5.zip": {{"dup.txt", "1", 0o644}, {"dup.txt", "2", 0o644}},
		"slip6.zip": {{"C:/evil.txt", "x", 0o644}},
	}
	for name, entries := range bad {
		writeRC3Zip(t, filepath.Join(doc, name), entries)
		code, out := rc3Post(t, h, token, "unzip", `{"path":"`+name+`","dest_dir":"extract"}`)
		if code == http.StatusOK {
			t.Fatalf("%s: zip-slip accepted (%v)", name, out)
		}
	}
	for _, p := range []string{
		filepath.Join(filepath.Dir(doc), "evil.txt"),
		filepath.Join(doc, "evil.txt"),
		filepath.Join(doc, "extract/evil.txt"),
		filepath.Join(doc, "extract/link"),
		filepath.Join(doc, "extract/dup.txt"),
	} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("zip-slip wrote %s", p)
		}
	}
	// Overwrite conflict is preflighted: no entry is extracted.
	if err := os.WriteFile(filepath.Join(doc, "extract/existing.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeRC3Zip(t, filepath.Join(doc, "conflict.zip"), []rc3ZipEntry{
		{"fresh.txt", "new", 0o644},
		{"existing.txt", "overwrite", 0o644},
	})
	if code, _ := rc3Post(t, h, token, "unzip", `{"path":"conflict.zip","dest_dir":"extract"}`); code != http.StatusConflict {
		t.Fatalf("unzip overwrite: got %d, want 409", code)
	}
	if _, err := os.Stat(filepath.Join(doc, "extract/fresh.txt")); !os.IsNotExist(err) {
		t.Fatal("partial extraction left behind after conflict")
	}
	if b, _ := os.ReadFile(filepath.Join(doc, "extract/existing.txt")); string(b) != "keep" {
		t.Fatalf("existing file overwritten: %q", b)
	}
	// Setuid bits in an archive are stripped, not honoured.
	writeRC3Zip(t, filepath.Join(doc, "suid.zip"), []rc3ZipEntry{
		{"tool.sh", "#!/bin/sh\n", os.ModeSetuid | 0o755},
	})
	if code, out := rc3Post(t, h, token, "unzip", `{"path":"suid.zip","dest_dir":"extract"}`); code != http.StatusOK {
		t.Fatalf("unzip suid entry: %d %v", code, out)
	}
	if st, _ := os.Stat(filepath.Join(doc, "extract/tool.sh")); st.Mode()&os.ModeSetuid != 0 ||
		st.Mode().Perm() != 0o755 {
		t.Fatalf("setuid not stripped: %v", st.Mode())
	}
	// Entry-count limit.
	many := make([]rc3ZipEntry, 0, fileOpMaxEntries+1)
	for i := 0; i <= fileOpMaxEntries; i++ {
		many = append(many, rc3ZipEntry{name: "f" + strconv.Itoa(i) + ".txt", body: "", mode: 0o644})
	}
	writeRC3Zip(t, filepath.Join(doc, "many.zip"), many)
	if code, _ := rc3Post(t, h, token, "unzip", `{"path":"many.zip","dest_dir":"extract"}`); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("unzip entry limit: got %d, want 413", code)
	}
}

func TestRC3ChmodValidation(t *testing.T) {
	h, token, doc := setupRC3Files(t)
	if err := os.Chmod(filepath.Join(doc, "index.html"), 0o644); err != nil {
		t.Fatal(err)
	}
	invalid := []string{
		`"4755"`, `"2755"`, `"1755"`, `"7777"`, `"888"`, `"rwxr--r--"`,
		`"64"`, `"06444"`, `""`, `" 644x"`, `999`, `-644`, `null`,
	}
	for _, mode := range invalid {
		code, out := rc3Post(t, h, token, "chmod", `{"path":"index.html","mode":`+mode+`}`)
		if code != http.StatusBadRequest {
			t.Fatalf("chmod mode %s: got %d (%v), want 400", mode, code, out)
		}
	}
	if st, _ := os.Stat(filepath.Join(doc, "index.html")); st.Mode().Perm() != 0o644 {
		t.Fatalf("invalid chmod changed mode to %o", st.Mode().Perm())
	}
	for mode, want := range map[string]os.FileMode{
		`"755"`: 0o755, `640`: 0o640, `"0o600"`: 0o600, `"0777"`: 0o777, `"000"`: 0o000,
	} {
		code, out := rc3Post(t, h, token, "chmod", `{"path":"index.html","mode":`+mode+`}`)
		if code != http.StatusOK {
			t.Fatalf("chmod mode %s: %d %v", mode, code, out)
		}
		if st, _ := os.Stat(filepath.Join(doc, "index.html")); st.Mode().Perm() != want {
			t.Fatalf("chmod mode %s: on disk %o, want %o", mode, st.Mode().Perm(), want)
		}
	}
}

func TestRC3FileOpsOwnershipAndValidation(t *testing.T) {
	h, token, doc := setupRC3Files(t)
	// Another tenant's customer cannot see or touch web_1.
	customer := login(t, h, "customer@lirapanel.local")
	for _, tc := range []struct{ op, body string }{
		{"create", `{"path":"pwned.txt","content":"x"}`},
		{"rename", `{"path":"index.html","new_name":"pwned.html"}`},
		{"chmod", `{"path":"index.html","mode":"0777"}`},
		{"zip", `{"paths":["index.html"],"name":"pwned.zip"}`},
	} {
		if code, _ := rc3Post(t, h, customer, tc.op, tc.body); code != http.StatusNotFound {
			t.Fatalf("cross-tenant %s: got %d, want 404", tc.op, code)
		}
	}
	if code, _ := do(t, h, "POST", rc3FilesBase+"/create", "", `{"path":"x.txt"}`); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated create: got %d, want 401", code)
	}
	// Validation / not-found shapes.
	if code, _ := rc3Post(t, h, token, "create", `{"path":"missing-dir/x.txt"}`); code != http.StatusNotFound {
		t.Fatalf("create in missing folder: got %d, want 404", code)
	}
	if code, _ := rc3Post(t, h, token, "copy", `{"path":"nope.txt","dest_dir":"other"}`); code != http.StatusNotFound {
		t.Fatalf("copy missing source: got %d, want 404", code)
	}
	if code, _ := rc3Post(t, h, token, "zip", `{"paths":[],"name":"x.zip"}`); code != http.StatusBadRequest {
		t.Fatalf("zip no paths: got %d, want 400", code)
	}
	if code, _ := rc3Post(t, h, token, "zip", `{"paths":["sub","sub/a.txt"],"name":"x.zip"}`); code != http.StatusBadRequest {
		t.Fatalf("zip overlapping paths: got %d, want 400", code)
	}
	if _, err := os.Stat(filepath.Join(doc, "pwned.txt")); !os.IsNotExist(err) {
		t.Fatal("cross-tenant write succeeded")
	}
}

func TestRC3FileOpHelpers(t *testing.T) {
	for paths, want := range map[string]string{
		"a/x.txt,a/y.txt":   "a",
		"a/x.txt,b/y.txt":   "",
		"a/b/c.txt,a/d.txt": "a",
		"x.txt":             "",
		"a/b/c.txt":         "a/b",
	} {
		if got := commonParentRel(strings.Split(paths, ",")); got != want {
			t.Fatalf("commonParentRel(%s) = %q, want %q", paths, got, want)
		}
	}
	for _, bad := range []string{"../x", "/x", "a/../x", "C:/x", "", ".."} {
		if _, err := validateZipEntryName(bad); err == nil {
			t.Fatalf("validateZipEntryName(%q) accepted", bad)
		}
	}
	if got, err := validateZipEntryName("a/b.txt"); err != nil || got != "a/b.txt" {
		t.Fatalf("validateZipEntryName ok case: %q %v", got, err)
	}
}
