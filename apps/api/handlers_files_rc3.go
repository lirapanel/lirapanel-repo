// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc3 file-manager operations: rename / move / copy / zip / unzip /
// chmod / create. Every path goes through the existing sandbox
// (fileWebsite for tenant/website ownership + prov.resolveInDocRoot
// for traversal and symlink-escape rejection); nothing here resolves
// a user-supplied path any other way.
//
// Safety rules shared by all operations:
//   - the docroot itself can never be renamed/moved/copied/chmodded;
//   - destinations are never overwritten (409 conflict) — including
//     unzip entries and the zip archive being created;
//   - symlinks are never followed by copy/zip/unzip/chmod, and a
//     symlink anywhere inside a copied/zipped tree rejects the op;
//   - copy/zip/unzip are bounded by entry-count and total-size caps;
//   - chmod accepts plain octal permission bits only (000–777), so
//     setuid/setgid/sticky can never be set through the panel.

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	fileOpMaxEntries    = 10000     // files+dirs per copy/zip/unzip
	fileOpMaxTotalBytes = 512 << 20 // 512 MiB uncompressed per op
	fileOpMaxZipPaths   = 1000      // paths[] per zip request
	fileOpMaxNameLen    = 255       // single path component
)

var (
	errFileValidation = errors.New("validation")
	errFileNotFound   = errors.New("not found")
	errFileConflict   = errors.New("already exists")
	errFileTooLarge   = errors.New("too large")
)

func writeFileOpError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errFileNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, errFileConflict):
		writeError(w, r, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, errFileTooLarge):
		writeError(w, r, http.StatusRequestEntityTooLarge, "too_large", err.Error())
	case errors.Is(err, errFileValidation):
		writeError(w, r, http.StatusBadRequest, "validation", err.Error())
	default:
		// Sandbox rejections (traversal / symlink escape) and other
		// filesystem errors keep the existing file_error shape.
		writeError(w, r, http.StatusBadRequest, "file_error", err.Error())
	}
}

// cleanRel normalises a client path the same way resolveInDocRoot
// does: leading "/" is docroot-relative, "" / "." / "/" mean root.
func cleanRel(rel string) string {
	c := strings.TrimPrefix(filepath.Clean("/"+rel), "/")
	if c == "." {
		return ""
	}
	return filepath.ToSlash(c)
}

func parentRel(rel string) string {
	c := cleanRel(rel)
	if i := strings.LastIndex(c, "/"); i >= 0 {
		return c[:i]
	}
	return ""
}

func joinRel(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

// relFromDocRoot converts an absolute path produced by
// resolveInDocRoot back to the client-facing relative path.
func (a *app) relFromDocRoot(domain, abs string) string {
	root := filepath.Clean(a.prov.docRoot(domain))
	rel, err := filepath.Rel(root, filepath.Clean(abs))
	if err != nil || rel == "." {
		return ""
	}
	return filepath.ToSlash(rel)
}

func validateBaseName(name string) error {
	if name == "" || name == "." || name == ".." || len(name) > fileOpMaxNameLen ||
		strings.ContainsAny(name, "/\\\x00") {
		return fmt.Errorf("%w: invalid file name %q", errFileValidation, name)
	}
	return nil
}

// resolveExisting resolves rel inside the docroot and Lstats it.
// Root is rejected unless allowRoot. The returned info describes a
// symlink itself, never its target.
func (a *app) resolveExisting(domain, rel string, allowRoot bool) (string, os.FileInfo, error) {
	if cleanRel(rel) == "" && !allowRoot {
		return "", nil, fmt.Errorf("%w: refusing to operate on the website root", errFileValidation)
	}
	abs, err := a.prov.resolveInDocRoot(domain, rel)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil, fmt.Errorf("%w: %s", errFileNotFound, cleanRel(rel))
		}
		return "", nil, err
	}
	return abs, info, nil
}

// resolveDestDir resolves an existing destination directory ("" is
// the docroot). A symlinked destination folder is rejected outright,
// even if it points back inside the docroot.
func (a *app) resolveDestDir(domain, rel string) (string, string, error) {
	abs, info, err := a.resolveExisting(domain, rel, true)
	if err != nil {
		return "", "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", "", fmt.Errorf("%w: destination folder is a symlink", errFileValidation)
	}
	if !info.IsDir() {
		return "", "", fmt.Errorf("%w: destination is not a folder: %s", errFileValidation, cleanRel(rel))
	}
	return abs, cleanRel(rel), nil
}

func destExists(abs string) bool {
	_, err := os.Lstat(abs)
	return err == nil
}

// isInsideAbs reports whether child is parent itself or beneath it
// (both already resolved absolute paths inside the docroot).
func isInsideAbs(parent, child string) bool {
	parent, child = filepath.Clean(parent), filepath.Clean(child)
	return child == parent || strings.HasPrefix(child, parent+string(os.PathSeparator))
}

func permissionsString(perm os.FileMode) string {
	const rwx = "rwxrwxrwx"
	out := []byte("---------")
	for i := 0; i < 9; i++ {
		if perm&(1<<uint(8-i)) != 0 {
			out[i] = rwx[i]
		}
	}
	return string(out)
}

func modeString(perm os.FileMode) string {
	return fmt.Sprintf("%04o", perm.Perm())
}

// --- rename / move ---

func (a *app) handleRenameFile(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	var body struct {
		Path    string `json:"path"`
		NewName string `json:"new_name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := validateBaseName(body.NewName); err != nil {
		writeFileOpError(w, r, err)
		return
	}
	srcAbs, info, err := a.resolveExisting(web.Domain, body.Path, false)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	destRel := joinRel(parentRel(body.Path), body.NewName)
	destAbs, err := a.prov.resolveInDocRoot(web.Domain, destRel)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	if destAbs != srcAbs {
		if destExists(destAbs) {
			writeFileOpError(w, r, fmt.Errorf("%w: %s", errFileConflict, destRel))
			return
		}
		if err := os.Rename(srcAbs, destAbs); err != nil {
			writeFileOpError(w, r, err)
			return
		}
		a.prov.chownWeb(destAbs)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"path": destRel, "name": body.NewName, "is_dir": info.IsDir()}})
}

func (a *app) handleMoveFile(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	var body struct {
		Path    string `json:"path"`
		DestDir string `json:"dest_dir"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	srcAbs, info, err := a.resolveExisting(web.Domain, body.Path, false)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	destDirAbs, destDirRel, err := a.resolveDestDir(web.Domain, body.DestDir)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	name := path.Base(cleanRel(body.Path))
	destAbs := filepath.Join(destDirAbs, name)
	destRel := joinRel(destDirRel, name)
	if destAbs == srcAbs {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
			"path": destRel, "name": name, "is_dir": info.IsDir()}})
		return
	}
	if info.IsDir() && isInsideAbs(srcAbs, destDirAbs) {
		writeFileOpError(w, r, fmt.Errorf("%w: cannot move a folder into itself", errFileValidation))
		return
	}
	if destExists(destAbs) {
		writeFileOpError(w, r, fmt.Errorf("%w: %s", errFileConflict, destRel))
		return
	}
	// Re-check the destination through the sandbox (the dest dir may
	// sit under a symlinked ancestor).
	if _, err := a.prov.resolveInDocRoot(web.Domain, destRel); err != nil {
		writeFileOpError(w, r, err)
		return
	}
	if err := os.Rename(srcAbs, destAbs); err != nil {
		writeFileOpError(w, r, err)
		return
	}
	a.prov.chownWeb(destAbs)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"path": destRel, "name": name, "is_dir": info.IsDir()}})
}

// --- copy (recursive, bounded, no symlink following) ---

// scanTree counts entries/bytes under srcAbs without following
// symlinks; any symlink or special file rejects the whole op.
func scanTree(srcAbs string) (entries int, total int64, err error) {
	err = filepath.WalkDir(srcAbs, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		entries++
		if entries > fileOpMaxEntries {
			return fmt.Errorf("%w: more than %d files/folders", errFileTooLarge, fileOpMaxEntries)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlinks cannot be copied or archived: %s", errFileValidation, d.Name())
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%w: unsupported file type: %s", errFileValidation, d.Name())
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		if total > fileOpMaxTotalBytes {
			return fmt.Errorf("%w: more than %d bytes total", errFileTooLarge, fileOpMaxTotalBytes)
		}
		return nil
	})
	return entries, total, err
}

func copyTree(srcAbs, dstAbs string, budget *int64, count *int) error {
	info, err := os.Lstat(srcAbs)
	if err != nil {
		return err
	}
	*count++
	if *count > fileOpMaxEntries {
		return fmt.Errorf("%w: more than %d files/folders", errFileTooLarge, fileOpMaxEntries)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: symlinks cannot be copied: %s", errFileValidation, info.Name())
	}
	if info.IsDir() {
		if err := os.Mkdir(dstAbs, 0o755); err != nil {
			return err
		}
		items, err := os.ReadDir(srcAbs)
		if err != nil {
			return err
		}
		for _, it := range items {
			if err := copyTree(filepath.Join(srcAbs, it.Name()), filepath.Join(dstAbs, it.Name()), budget, count); err != nil {
				return err
			}
		}
		_ = os.Chtimes(dstAbs, info.ModTime(), info.ModTime())
		return os.Chmod(dstAbs, info.Mode().Perm())
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: unsupported file type: %s", errFileValidation, info.Name())
	}
	in, err := os.Open(srcAbs)
	if err != nil {
		return err
	}
	defer in.Close()
	if st, err := in.Stat(); err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("%w: unsupported file type: %s", errFileValidation, info.Name())
	}
	out, err := os.OpenFile(dstAbs, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(out, io.LimitReader(in, *budget+1))
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	*budget -= written
	if *budget < 0 {
		return fmt.Errorf("%w: more than %d bytes total", errFileTooLarge, fileOpMaxTotalBytes)
	}
	_ = os.Chtimes(dstAbs, info.ModTime(), info.ModTime())
	return os.Chmod(dstAbs, info.Mode().Perm())
}

func (a *app) handleCopyFile(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	var body struct {
		Path    string `json:"path"`
		DestDir string `json:"dest_dir"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	srcAbs, info, err := a.resolveExisting(web.Domain, body.Path, false)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	if info.Mode()&os.ModeSymlink != 0 {
		writeFileOpError(w, r, fmt.Errorf("%w: symlinks cannot be copied", errFileValidation))
		return
	}
	destDirAbs, destDirRel, err := a.resolveDestDir(web.Domain, body.DestDir)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	name := path.Base(cleanRel(body.Path))
	destAbs := filepath.Join(destDirAbs, name)
	destRel := joinRel(destDirRel, name)
	if info.IsDir() && isInsideAbs(srcAbs, destDirAbs) {
		writeFileOpError(w, r, fmt.Errorf("%w: cannot copy a folder into itself", errFileValidation))
		return
	}
	if destExists(destAbs) {
		writeFileOpError(w, r, fmt.Errorf("%w: %s", errFileConflict, destRel))
		return
	}
	if _, err := a.prov.resolveInDocRoot(web.Domain, destRel); err != nil {
		writeFileOpError(w, r, err)
		return
	}
	entries, total, err := scanTree(srcAbs)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	budget, count := int64(fileOpMaxTotalBytes), 0
	if err := copyTree(srcAbs, destAbs, &budget, &count); err != nil {
		_ = os.RemoveAll(destAbs) // never leave a partial copy
		writeFileOpError(w, r, err)
		return
	}
	a.prov.chownWeb(destAbs)
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "data": map[string]any{
		"path": destRel, "name": name, "is_dir": info.IsDir(),
		"size": total, "entries": entries}})
}

// --- zip ---

// commonParentRel is the deepest folder containing every path's
// parent: the archive is created there and entry names are relative
// to it (so zipping a/x + a/y yields entries x, y in a/<name>.zip;
// zipping a/x + b/y yields entries a/x, b/y in <name>.zip).
func commonParentRel(paths []string) string {
	parents := make([][]string, len(paths))
	for i, p := range paths {
		par := parentRel(p)
		if par == "" {
			parents[i] = nil
		} else {
			parents[i] = strings.Split(par, "/")
		}
	}
	common := parents[0]
	for _, par := range parents[1:] {
		n := 0
		for n < len(common) && n < len(par) && common[n] == par[n] {
			n++
		}
		common = common[:n]
	}
	return strings.Join(common, "/")
}

func addToZip(zw *zip.Writer, srcAbs, entryName string, budget *int64, count *int) error {
	info, err := os.Lstat(srcAbs)
	if err != nil {
		return err
	}
	*count++
	if *count > fileOpMaxEntries {
		return fmt.Errorf("%w: more than %d files/folders", errFileTooLarge, fileOpMaxEntries)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: symlinks cannot be archived: %s", errFileValidation, info.Name())
	}
	if info.IsDir() {
		hdr := &zip.FileHeader{Name: entryName + "/", Method: zip.Store, Modified: info.ModTime()}
		hdr.SetMode(os.ModeDir | info.Mode().Perm())
		if _, err := zw.CreateHeader(hdr); err != nil {
			return err
		}
		items, err := os.ReadDir(srcAbs)
		if err != nil {
			return err
		}
		for _, it := range items {
			if err := addToZip(zw, filepath.Join(srcAbs, it.Name()), entryName+"/"+it.Name(), budget, count); err != nil {
				return err
			}
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: unsupported file type: %s", errFileValidation, info.Name())
	}
	in, err := os.Open(srcAbs)
	if err != nil {
		return err
	}
	defer in.Close()
	if st, err := in.Stat(); err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("%w: unsupported file type: %s", errFileValidation, info.Name())
	}
	hdr := &zip.FileHeader{Name: entryName, Method: zip.Deflate, Modified: info.ModTime()}
	hdr.SetMode(info.Mode().Perm()) // strips setuid/setgid/sticky
	out, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	written, err := io.Copy(out, io.LimitReader(in, *budget+1))
	if err != nil {
		return err
	}
	*budget -= written
	if *budget < 0 {
		return fmt.Errorf("%w: more than %d bytes total", errFileTooLarge, fileOpMaxTotalBytes)
	}
	return nil
}

func (a *app) handleZipFiles(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	var body struct {
		Paths []string `json:"paths"`
		Name  string   `json:"name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if len(body.Paths) == 0 || len(body.Paths) > fileOpMaxZipPaths {
		writeFileOpError(w, r, fmt.Errorf("%w: paths must list 1–%d items", errFileValidation, fileOpMaxZipPaths))
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = "archive.zip"
	}
	if !strings.HasSuffix(strings.ToLower(name), ".zip") {
		name += ".zip"
	}
	if err := validateBaseName(name); err != nil {
		writeFileOpError(w, r, err)
		return
	}
	type item struct{ rel, abs string }
	items := make([]item, 0, len(body.Paths))
	seen := map[string]bool{}
	for _, p := range body.Paths {
		rel := cleanRel(p)
		if rel == "" {
			writeFileOpError(w, r, fmt.Errorf("%w: refusing to archive the website root", errFileValidation))
			return
		}
		if seen[rel] {
			writeFileOpError(w, r, fmt.Errorf("%w: duplicate path %s", errFileValidation, rel))
			return
		}
		seen[rel] = true
		abs, info, err := a.resolveExisting(web.Domain, p, false)
		if err != nil {
			writeFileOpError(w, r, err)
			return
		}
		if info.Mode()&os.ModeSymlink != 0 {
			writeFileOpError(w, r, fmt.Errorf("%w: symlinks cannot be archived: %s", errFileValidation, rel))
			return
		}
		items = append(items, item{rel, abs})
	}
	for i := range items {
		for j := range items {
			if i != j && strings.HasPrefix(items[j].rel, items[i].rel+"/") {
				writeFileOpError(w, r, fmt.Errorf("%w: %s already contains %s", errFileValidation, items[i].rel, items[j].rel))
				return
			}
		}
	}
	rels := make([]string, len(items))
	for i, it := range items {
		rels[i] = it.rel
	}
	common := commonParentRel(rels)
	destRel := joinRel(common, name)
	destAbs, err := a.prov.resolveInDocRoot(web.Domain, destRel)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	if destExists(destAbs) {
		writeFileOpError(w, r, fmt.Errorf("%w: %s", errFileConflict, destRel))
		return
	}
	var totalEntries int
	for _, it := range items {
		n, _, err := scanTree(it.abs)
		if err != nil {
			writeFileOpError(w, r, err)
			return
		}
		totalEntries += n
		if totalEntries > fileOpMaxEntries {
			writeFileOpError(w, r, fmt.Errorf("%w: more than %d files/folders", errFileTooLarge, fileOpMaxEntries))
			return
		}
	}
	destDirAbs := filepath.Dir(destAbs)
	tmp, err := os.CreateTemp(destDirAbs, ".lira-zip-*")
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	_ = tmp.Chmod(0o644)
	zw := zip.NewWriter(tmp)
	budget, count := int64(fileOpMaxTotalBytes), 0
	for _, it := range items {
		entry := strings.TrimPrefix(it.rel, common)
		entry = strings.TrimPrefix(entry, "/")
		if err := addToZip(zw, it.abs, entry, &budget, &count); err != nil {
			_ = zw.Close()
			_ = tmp.Close()
			writeFileOpError(w, r, err)
			return
		}
	}
	if err := zw.Close(); err != nil {
		_ = tmp.Close()
		writeFileOpError(w, r, err)
		return
	}
	if err := tmp.Close(); err != nil {
		writeFileOpError(w, r, err)
		return
	}
	// Link (not rename) so an archive created meanwhile is never
	// silently overwritten.
	if err := os.Link(tmpName, destAbs); err != nil {
		if os.IsExist(err) {
			writeFileOpError(w, r, fmt.Errorf("%w: %s", errFileConflict, destRel))
			return
		}
		writeFileOpError(w, r, err)
		return
	}
	a.prov.chownWeb(destAbs)
	var size int64
	if st, err := os.Stat(destAbs); err == nil {
		size = st.Size()
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "data": map[string]any{
		"path": destRel, "name": name, "size": size, "entries": count}})
}

// --- unzip (zip-slip safe, preflighted, no overwrite) ---

type zipEntryPlan struct {
	entry   *zip.File
	clean   string // slash path relative to dest dir
	isDir   bool
	perm    os.FileMode
	destAbs string
}

// validateZipEntryName rejects absolute paths, drive prefixes and
// any ".." component (zip-slip), returning the cleaned slash path.
func validateZipEntryName(name string) (string, error) {
	if name == "" || strings.ContainsRune(name, '\x00') ||
		strings.HasPrefix(name, "/") || strings.HasPrefix(name, "\\") ||
		(len(name) >= 2 && name[1] == ':' &&
			((name[0] >= 'a' && name[0] <= 'z') || (name[0] >= 'A' && name[0] <= 'Z'))) {
		return "", fmt.Errorf("%w: unsafe zip entry %q", errFileValidation, name)
	}
	trimmed := strings.TrimSuffix(name, "/")
	for _, part := range strings.Split(trimmed, "/") {
		if part == ".." {
			return "", fmt.Errorf("%w: unsafe zip entry %q", errFileValidation, name)
		}
	}
	clean := path.Clean(trimmed)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("%w: unsafe zip entry %q", errFileValidation, name)
	}
	return clean, nil
}

// ensureDirUnder creates relDir (slash path) under destAbs component
// by component, rejecting any existing symlink component. Created
// dirs are appended to created for rollback/chown bookkeeping.
func ensureDirUnder(destAbs, relDir string, created *[]string) error {
	if relDir == "" || relDir == "." {
		return nil
	}
	cur := destAbs
	for _, part := range strings.Split(relDir, "/") {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return fmt.Errorf("%w: %s is not a folder", errFileConflict, part)
			}
			continue
		}
		if !os.IsNotExist(err) {
			return err
		}
		if err := os.Mkdir(cur, 0o755); err != nil {
			return err
		}
		*created = append(*created, cur)
	}
	return nil
}

func (a *app) handleUnzipFile(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	var body struct {
		Path    string  `json:"path"`
		DestDir *string `json:"dest_dir"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	srcAbs, info, err := a.resolveExisting(web.Domain, body.Path, false)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		writeFileOpError(w, r, fmt.Errorf("%w: not a regular file: %s", errFileValidation, cleanRel(body.Path)))
		return
	}
	destRel := parentRel(body.Path) // default: extract beside the zip
	if body.DestDir != nil {
		destRel = *body.DestDir
	}
	destAbs, destRelClean, err := a.resolveDestDir(web.Domain, destRel)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	f, err := os.Open(srcAbs)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		writeFileOpError(w, r, fmt.Errorf("%w: not a regular file", errFileValidation))
		return
	}
	zr, err := zip.NewReader(f, st.Size())
	if err != nil {
		writeFileOpError(w, r, fmt.Errorf("%w: not a valid zip archive", errFileValidation))
		return
	}
	if len(zr.File) > fileOpMaxEntries {
		writeFileOpError(w, r, fmt.Errorf("%w: more than %d entries in archive", errFileTooLarge, fileOpMaxEntries))
		return
	}
	// Preflight everything before writing a single byte: names,
	// types, limits, duplicates and existing-file conflicts.
	var plans []zipEntryPlan
	seen := map[string]bool{}        // cleaned path -> isDir
	impliedDirs := map[string]bool{} // ancestors implied by entries
	var total uint64
	for _, entry := range zr.File {
		if entry.Name == "./" || entry.Name == "." {
			continue
		}
		clean, err := validateZipEntryName(entry.Name)
		if err != nil {
			writeFileOpError(w, r, err)
			return
		}
		mode := entry.Mode()
		if mode&os.ModeSymlink != 0 {
			writeFileOpError(w, r, fmt.Errorf("%w: zip contains a symlink: %s", errFileValidation, clean))
			return
		}
		isDir := strings.HasSuffix(entry.Name, "/") || mode.IsDir()
		if !isDir && !mode.IsRegular() {
			writeFileOpError(w, r, fmt.Errorf("%w: zip contains an unsupported file type: %s", errFileValidation, clean))
			return
		}
		if _, dup := seen[clean]; dup {
			writeFileOpError(w, r, fmt.Errorf("%w: duplicate zip entry: %s", errFileValidation, clean))
			return
		}
		if !isDir && impliedDirs[clean] {
			writeFileOpError(w, r, fmt.Errorf("%w: zip entry conflicts with a folder: %s", errFileValidation, clean))
			return
		}
		parts := strings.Split(clean, "/")
		for i := 1; i < len(parts); i++ {
			ancestor := strings.Join(parts[:i], "/")
			if ancestorIsDir, exists := seen[ancestor]; exists && !ancestorIsDir {
				writeFileOpError(w, r, fmt.Errorf("%w: zip entry conflicts with a file: %s", errFileValidation, ancestor))
				return
			}
			impliedDirs[ancestor] = true
		}
		seen[clean] = isDir
		if !isDir {
			total += entry.UncompressedSize64
			if total > fileOpMaxTotalBytes || entry.UncompressedSize64 > fileOpMaxTotalBytes {
				writeFileOpError(w, r, fmt.Errorf("%w: archive expands to more than %d bytes", errFileTooLarge, fileOpMaxTotalBytes))
				return
			}
		}
		entryDestRel := joinRel(destRelClean, clean)
		entryAbs, err := a.prov.resolveInDocRoot(web.Domain, entryDestRel)
		if err != nil {
			writeFileOpError(w, r, err)
			return
		}
		// Existing ancestors must be real folders, never symlinks.
		for i := 1; i < len(parts); i++ {
			ancestorRel := joinRel(destRelClean, strings.Join(parts[:i], "/"))
			ancestorAbs, err := a.prov.resolveInDocRoot(web.Domain, ancestorRel)
			if err != nil {
				writeFileOpError(w, r, err)
				return
			}
			if ai, err := os.Lstat(ancestorAbs); err == nil &&
				(ai.Mode()&os.ModeSymlink != 0 || !ai.IsDir()) {
				writeFileOpError(w, r, fmt.Errorf("%w: %s is not a folder", errFileConflict, ancestorRel))
				return
			}
		}
		if existing, err := os.Lstat(entryAbs); err == nil {
			if !(isDir && existing.IsDir() && existing.Mode()&os.ModeSymlink == 0) {
				writeFileOpError(w, r, fmt.Errorf("%w: %s", errFileConflict, entryDestRel))
				return
			}
		}
		perm := mode.Perm()
		if perm == 0 {
			if isDir {
				perm = 0o755
			} else {
				perm = 0o644
			}
		}
		plans = append(plans, zipEntryPlan{entry: entry, clean: clean, isDir: isDir, perm: perm, destAbs: entryAbs})
	}
	// Extract; on any failure remove everything we created.
	var created []string
	rollback := func(err error) {
		for i := len(created) - 1; i >= 0; i-- {
			_ = os.RemoveAll(created[i])
		}
		writeFileOpError(w, r, err)
	}
	budget := int64(fileOpMaxTotalBytes)
	extracted := 0
	for _, plan := range plans {
		if plan.isDir {
			_, statErr := os.Lstat(plan.destAbs)
			if err := ensureDirUnder(destAbs, plan.clean, &created); err != nil {
				rollback(err)
				return
			}
			if os.IsNotExist(statErr) { // merged existing folders keep their mode
				_ = os.Chmod(plan.destAbs, plan.perm)
			}
			extracted++
			continue
		}
		if err := ensureDirUnder(destAbs, parentRel(plan.clean), &created); err != nil {
			rollback(err)
			return
		}
		// Re-resolve immediately before creating the file so a
		// swapped-in symlink ancestor cannot redirect the write.
		entryAbs, err := a.prov.resolveInDocRoot(web.Domain, joinRel(destRelClean, plan.clean))
		if err != nil {
			rollback(err)
			return
		}
		rc, err := plan.entry.Open()
		if err != nil {
			rollback(fmt.Errorf("%w: cannot read zip entry %s", errFileValidation, plan.clean))
			return
		}
		out, err := os.OpenFile(entryAbs, os.O_CREATE|os.O_EXCL|os.O_WRONLY, plan.perm)
		if err != nil {
			_ = rc.Close()
			if os.IsExist(err) {
				rollback(fmt.Errorf("%w: %s", errFileConflict, joinRel(destRelClean, plan.clean)))
			} else {
				rollback(err)
			}
			return
		}
		created = append(created, entryAbs)
		written, copyErr := io.Copy(out, io.LimitReader(rc, budget+1))
		_ = rc.Close()
		closeErr := out.Close()
		if copyErr != nil {
			rollback(copyErr)
			return
		}
		if closeErr != nil {
			rollback(closeErr)
			return
		}
		budget -= written
		if budget < 0 {
			rollback(fmt.Errorf("%w: archive expands to more than %d bytes", errFileTooLarge, fileOpMaxTotalBytes))
			return
		}
		_ = os.Chmod(entryAbs, plan.perm) // Perm only: no setuid/sticky
		if !plan.entry.Modified.IsZero() {
			_ = os.Chtimes(entryAbs, plan.entry.Modified, plan.entry.Modified)
		}
		extracted++
	}
	if destRelClean == "" {
		for _, c := range created {
			if filepath.Dir(c) == destAbs {
				a.prov.chownWeb(c)
			}
		}
	} else {
		a.prov.chownWeb(destAbs)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"path": destRelClean, "extracted": extracted, "entries": len(plans)}})
}

// --- chmod ---

// parseOctalMode accepts "644", "0644", "0o644" or the JSON number
// 644 (digits read as octal notation). Only 000–777 is valid, so
// setuid (4xxx), setgid (2xxx) and sticky (1xxx) are rejected.
func parseOctalMode(raw json.RawMessage) (os.FileMode, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0, fmt.Errorf("%w: mode is required (octal, e.g. \"0644\")", errFileValidation)
	}
	if strings.HasPrefix(s, "\"") {
		var str string
		if err := json.Unmarshal(raw, &str); err != nil {
			return 0, fmt.Errorf("%w: mode must be an octal string like \"0644\"", errFileValidation)
		}
		s = strings.TrimSpace(str)
	}
	s = strings.TrimPrefix(s, "0o")
	if len(s) < 3 || len(s) > 4 {
		return 0, fmt.Errorf("%w: mode must be 3–4 octal digits, e.g. \"0644\"", errFileValidation)
	}
	for _, c := range s {
		if c < '0' || c > '7' {
			return 0, fmt.Errorf("%w: mode must be octal digits 0–7, e.g. \"0644\"", errFileValidation)
		}
	}
	if len(s) == 4 && s[0] != '0' {
		return 0, fmt.Errorf("%w: setuid/setgid/sticky bits are not allowed", errFileValidation)
	}
	v, err := strconv.ParseUint(s, 8, 32)
	if err != nil || v > 0o777 {
		return 0, fmt.Errorf("%w: mode must be between 000 and 777", errFileValidation)
	}
	return os.FileMode(v), nil
}

func (a *app) handleChmodFile(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	var body struct {
		Path string          `json:"path"`
		Mode json.RawMessage `json:"mode"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	perm, err := parseOctalMode(body.Mode)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	abs, info, err := a.resolveExisting(web.Domain, body.Path, false)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	if info.Mode()&os.ModeSymlink != 0 {
		writeFileOpError(w, r, fmt.Errorf("%w: cannot chmod a symlink", errFileValidation))
		return
	}
	if err := os.Chmod(abs, perm); err != nil {
		writeFileOpError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"path": cleanRel(body.Path), "mode": modeString(perm),
		"permissions": permissionsString(perm), "is_dir": info.IsDir()}})
}

// --- create (new file, never overwrites) ---

func (a *app) handleCreateFile(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	var body struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	// Resolve the raw client path first so traversal ("../x") is
	// rejected by the sandbox instead of being cleaned away.
	abs, err := a.prov.resolveInDocRoot(web.Domain, body.Path)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	rel := a.relFromDocRoot(web.Domain, abs)
	if rel == "" {
		writeFileOpError(w, r, fmt.Errorf("%w: path is required", errFileValidation))
		return
	}
	if err := validateBaseName(path.Base(rel)); err != nil {
		writeFileOpError(w, r, err)
		return
	}
	if _, _, err := a.resolveDestDir(web.Domain, parentRel(rel)); err != nil {
		writeFileOpError(w, r, err)
		return
	}
	f, err := os.OpenFile(abs, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if os.IsExist(err) {
			writeFileOpError(w, r, fmt.Errorf("%w: %s", errFileConflict, rel))
			return
		}
		writeFileOpError(w, r, err)
		return
	}
	if _, err := f.WriteString(body.Content); err != nil {
		_ = f.Close()
		_ = os.Remove(abs)
		writeFileOpError(w, r, err)
		return
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(abs)
		writeFileOpError(w, r, err)
		return
	}
	a.prov.chownWeb(abs)
	mode := "0644"
	if st, err := os.Stat(abs); err == nil {
		mode = modeString(st.Mode())
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "data": map[string]any{
		"path": rel, "name": path.Base(rel), "is_dir": false,
		"size": len(body.Content), "mode": mode,
		"modified": time.Now().UTC()}})
}
