// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc7 file-manager operations: trash (soft delete / restore /
// permanent delete / empty), recursive search, properties and batch
// paste (copy/cut with conflict handling). Same sandbox contract as
// rc3: fileWebsite for ownership + prov.resolveInDocRoot for every
// client path (traversal and symlink-escape rejection); no shell.
//
// Trash layout inside the docroot:
//
//	.lira-trash/                       (0700, hidden from listings)
//	  <timestamp>-<rand>/              one batch dir per trashed item
//	    <original relative path>       item, rel path preserved
//	  <timestamp>-<rand>.json          metadata sidecar (0600)
//
// The batch id is the trash item id. The trash root itself, the
// website root and anything already inside the trash can never be
// trashed; destinations are never overwritten anywhere (restore
// conflicts are 409, paste conflicts are skipped or auto-renamed).

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	osuser "os/user"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	trashDirName        = ".lira-trash"
	fileOpMaxBatch      = 1000  // paths[]/ids[] per request
	searchMaxResults    = 500   // matches returned per search
	searchMaxScanned    = 50000 // entries visited per search
	searchMaxDepth      = 32
	propsMaxEntries     = 10000 // entries counted for a folder size
	pasteMaxRenameTries = 1000
)

var trashIDRe = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}(\.[0-9]+)?-[0-9a-f]{12}$`)

// --- shared helpers ---

func isTrashRel(rel string) bool {
	c := cleanRel(rel)
	return c == trashDirName || strings.HasPrefix(c, trashDirName+"/")
}

func ownerIDs(info os.FileInfo) (uid, gid *int) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		u, g := int(st.Uid), int(st.Gid)
		return &u, &g
	}
	return nil, nil
}

// entryMap is the common file-entry shape (list/search/properties).
func entryMap(rel string, info os.FileInfo) map[string]any {
	uid, gid := ownerIDs(info)
	m := map[string]any{
		"name":        path.Base(rel),
		"path":        rel,
		"is_dir":      info.IsDir(),
		"is_symlink":  info.Mode()&os.ModeSymlink != 0,
		"size":        info.Size(),
		"modified":    info.ModTime().UTC(),
		"modified_at": info.ModTime().UTC(),
		"mode":        modeString(info.Mode()),
		"permissions": permissionsString(info.Mode().Perm()),
		"owner_uid":   uid,
		"owner_gid":   gid,
	}
	if uid != nil {
		if u, err := osuser.LookupId(strconv.Itoa(*uid)); err == nil {
			m["owner"] = u.Username
		}
	}
	if gid != nil {
		if g, err := osuser.LookupGroupId(strconv.Itoa(*gid)); err == nil {
			m["group"] = g.Name
		}
	}
	return m
}

// treeSize sums regular-file sizes under abs without following
// symlinks, bounded by propsMaxEntries. Symlinks/special files count
// as their lstat size. Returns (bytes, files, dirs, truncated).
func treeSize(abs string) (int64, int, int, bool) {
	var total int64
	files, dirs, seen := 0, 0, 0
	truncated := false
	_ = filepath.WalkDir(abs, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entries are skipped, not fatal
		}
		seen++
		if seen > propsMaxEntries {
			truncated = true
			return filepath.SkipAll
		}
		if d.IsDir() {
			dirs++
			return nil
		}
		files++
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total, files, dirs, truncated
}

func itemSize(abs string, info os.FileInfo) int64 {
	if !info.IsDir() {
		return info.Size()
	}
	total, _, _, _ := treeSize(abs)
	return total
}

// handleListFilesRC7 wraps the v2 listing: .lira-trash is hidden at
// the docroot and every entry gains owner uid/gid (+ names when the
// system resolves them). Response shape is unchanged.
func (a *app) handleListFilesRC7(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	rel := r.URL.Query().Get("path")
	baseRel, entries, err := a.prov.ListFiles(web.Domain, rel)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "file_error", err.Error())
		return
	}
	docRoot := a.prov.docRoot(web.Domain)
	out := []map[string]any{}
	for _, e := range entries {
		if baseRel == "" && e.Name == trashDirName {
			continue
		}
		m := map[string]any{
			"name": e.Name, "path": e.Path, "is_dir": e.IsDir,
			"size": e.Size, "modified_at": e.ModifiedAt,
			"modified": e.Modified, "mode": e.Mode,
			"permissions": e.Permissions, "is_symlink": e.IsSymlink,
			"owner_uid": nil, "owner_gid": nil,
		}
		// e.Path comes from ReadDir inside the docroot; Lstat (never
		// Stat) so a symlink entry reports its own owner.
		if info, err := os.Lstat(filepath.Join(docRoot, filepath.FromSlash(e.Path))); err == nil {
			uid, gid := ownerIDs(info)
			m["owner_uid"], m["owner_gid"] = uid, gid
			if uid != nil {
				if u, err := osuser.LookupId(strconv.Itoa(*uid)); err == nil {
					m["owner"] = u.Username
				}
			}
			if gid != nil {
				if g, err := osuser.LookupGroupId(strconv.Itoa(*gid)); err == nil {
					m["group"] = g.Name
				}
			}
		}
		out = append(out, m)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"path": baseRel, "entries": out, "domain": web.Domain}})
}

// --- trash ---

type trashMeta struct {
	ID           string    `json:"id"`
	OriginalPath string    `json:"original_path"`
	Name         string    `json:"name"`
	IsDir        bool      `json:"is_dir"`
	Size         int64     `json:"size"`
	DeletedAt    time.Time `json:"deleted_at"`
}

func (m trashMeta) toMap() map[string]any {
	return map[string]any{
		"id": m.ID, "original_path": m.OriginalPath, "name": m.Name,
		"is_dir": m.IsDir, "size": m.Size, "deleted_at": m.DeletedAt.UTC(),
		"trash_path": trashDirName + "/" + m.ID + "/" + m.OriginalPath,
	}
}

// trashRootAbs resolves (and optionally creates, 0700) the trash
// folder, rejecting a symlinked or non-folder .lira-trash outright.
func (a *app) trashRootAbs(domain string, create bool) (string, error) {
	abs, err := a.prov.resolveInDocRoot(domain, trashDirName)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(abs)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", fmt.Errorf("%w: %s is not a folder", errFileValidation, trashDirName)
		}
		return abs, nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	if !create {
		return abs, nil // caller treats missing as empty trash
	}
	if err := os.Mkdir(abs, 0o700); err != nil {
		if !os.IsExist(err) {
			return "", err
		}
		// Lost a race: re-validate whatever appeared.
		return a.trashRootAbs(domain, false)
	}
	_ = os.Chmod(abs, 0o700)
	return abs, nil
}

func newTrashID() (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return time.Now().UTC().Format("20060102T150405.000000000") + "-" + hex.EncodeToString(b[:]), nil
}

func validateBatchPaths(paths []string) error {
	if len(paths) == 0 || len(paths) > fileOpMaxBatch {
		return fmt.Errorf("%w: paths must list 1–%d items", errFileValidation, fileOpMaxBatch)
	}
	seen := map[string]bool{}
	for _, p := range paths {
		rel := cleanRel(p)
		if seen[rel] {
			return fmt.Errorf("%w: duplicate path %s", errFileValidation, rel)
		}
		seen[rel] = true
	}
	for rel := range seen {
		for other := range seen {
			if rel != other && strings.HasPrefix(other, rel+"/") {
				return fmt.Errorf("%w: %s already contains %s", errFileValidation, rel, other)
			}
		}
	}
	return nil
}

func (a *app) handleTrashFiles(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	var body struct {
		Paths []string `json:"paths"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := validateBatchPaths(body.Paths); err != nil {
		writeFileOpError(w, r, err)
		return
	}
	type item struct {
		rel, abs string
		info     os.FileInfo
	}
	// Preflight everything before moving a single item.
	items := make([]item, 0, len(body.Paths))
	for _, p := range body.Paths {
		rel := cleanRel(p)
		if rel == "" {
			writeFileOpError(w, r, fmt.Errorf("%w: refusing to trash the website root", errFileValidation))
			return
		}
		if isTrashRel(rel) {
			writeFileOpError(w, r, fmt.Errorf("%w: refusing to trash %s itself", errFileValidation, trashDirName))
			return
		}
		abs, info, err := a.resolveExisting(web.Domain, p, false)
		if err != nil {
			writeFileOpError(w, r, err)
			return
		}
		items = append(items, item{rel, abs, info})
	}
	trashAbs, err := a.trashRootAbs(web.Domain, true)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	type done struct {
		meta             trashMeta
		batchAbs, stored string
		srcAbs           string
	}
	var moved []done
	rollback := func(err error) {
		for i := len(moved) - 1; i >= 0; i-- {
			_ = os.Rename(moved[i].stored, moved[i].srcAbs)
			_ = os.RemoveAll(moved[i].batchAbs)
			_ = os.Remove(filepath.Join(trashAbs, moved[i].meta.ID+".json"))
		}
		writeFileOpError(w, r, err)
	}
	now := time.Now().UTC()
	for _, it := range items {
		id, err := newTrashID()
		if err != nil {
			rollback(err)
			return
		}
		batchAbs := filepath.Join(trashAbs, id)
		if destExists(batchAbs) || destExists(batchAbs+".json") {
			rollback(fmt.Errorf("%w: trash id collision, retry", errFileConflict))
			return
		}
		if err := os.Mkdir(batchAbs, 0o700); err != nil {
			rollback(err)
			return
		}
		var created []string
		stored := filepath.Join(batchAbs, filepath.FromSlash(it.rel))
		if err := ensureDirUnder(batchAbs, parentRel(it.rel), &created); err != nil {
			_ = os.RemoveAll(batchAbs)
			rollback(err)
			return
		}
		if destExists(stored) { // never overwrite, even inside trash
			_ = os.RemoveAll(batchAbs)
			rollback(fmt.Errorf("%w: %s", errFileConflict, it.rel))
			return
		}
		if err := os.Rename(it.abs, stored); err != nil {
			_ = os.RemoveAll(batchAbs)
			rollback(err)
			return
		}
		meta := trashMeta{ID: id, OriginalPath: it.rel, Name: path.Base(it.rel),
			IsDir: it.info.IsDir(), Size: itemSize(stored, it.info), DeletedAt: now}
		d := done{meta, batchAbs, stored, it.abs}
		moved = append(moved, d)
		raw, err := json.MarshalIndent(meta, "", "  ")
		if err == nil {
			var f *os.File
			f, err = os.OpenFile(batchAbs+".json", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err == nil {
				_, err = f.Write(raw)
				if cerr := f.Close(); err == nil {
					err = cerr
				}
			}
		}
		if err != nil {
			rollback(err)
			return
		}
	}
	out := make([]map[string]any, 0, len(moved))
	for _, d := range moved {
		out = append(out, d.meta.toMap())
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"items": out, "trashed": len(out)}})
}

// readTrashMeta loads and validates one sidecar. The stored item's
// existence is checked by the caller.
func (a *app) readTrashMeta(trashAbs, id string) (trashMeta, string, error) {
	if !trashIDRe.MatchString(id) {
		return trashMeta{}, "", fmt.Errorf("%w: invalid trash id %q", errFileValidation, id)
	}
	raw, err := os.ReadFile(filepath.Join(trashAbs, id+".json"))
	if err != nil {
		if os.IsNotExist(err) {
			return trashMeta{}, "", fmt.Errorf("%w: trash item %s", errFileNotFound, id)
		}
		return trashMeta{}, "", err
	}
	var meta trashMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return trashMeta{}, "", fmt.Errorf("%w: corrupt trash metadata for %s", errFileValidation, id)
	}
	rel := cleanRel(meta.OriginalPath)
	if meta.ID != id || rel == "" || rel != meta.OriginalPath || isTrashRel(rel) ||
		strings.Contains(meta.OriginalPath, "..") {
		return trashMeta{}, "", fmt.Errorf("%w: corrupt trash metadata for %s", errFileValidation, id)
	}
	stored := filepath.Join(trashAbs, id, filepath.FromSlash(rel))
	return meta, stored, nil
}

func (a *app) handleListTrash(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	trashAbs, err := a.trashRootAbs(web.Domain, false)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	items := []map[string]any{}
	entries, err := os.ReadDir(trashAbs)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
				"items": items, "entries": items, "count": 0}})
			return
		}
		writeFileOpError(w, r, err)
		return
	}
	metas := []trashMeta{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		meta, stored, err := a.readTrashMeta(trashAbs, id)
		if err != nil {
			continue // stray/corrupt sidecar: not a restorable item
		}
		if _, err := os.Lstat(stored); err != nil {
			continue
		}
		metas = append(metas, meta)
	}
	sort.Slice(metas, func(i, j int) bool { return metas[i].DeletedAt.After(metas[j].DeletedAt) })
	for _, m := range metas {
		items = append(items, m.toMap())
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"items": items, "entries": items, "count": len(items)}})
}

func decodeTrashIDs(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if !decodeJSON(w, r, &body) {
		return nil, false
	}
	if len(body.IDs) == 0 || len(body.IDs) > fileOpMaxBatch {
		writeFileOpError(w, r, fmt.Errorf("%w: ids must list 1–%d items", errFileValidation, fileOpMaxBatch))
		return nil, false
	}
	seen := map[string]bool{}
	for _, id := range body.IDs {
		if seen[id] {
			writeFileOpError(w, r, fmt.Errorf("%w: duplicate id %s", errFileValidation, id))
			return nil, false
		}
		seen[id] = true
	}
	return body.IDs, true
}

func (a *app) handleRestoreTrash(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	ids, ok := decodeTrashIDs(w, r)
	if !ok {
		return
	}
	trashAbs, err := a.trashRootAbs(web.Domain, false)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	docRootAbs, err := a.prov.resolveInDocRoot(web.Domain, "")
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	type item struct {
		meta              trashMeta
		stored, destAbs   string
		batchAbs, sidecar string
	}
	// Preflight all: metadata valid, stored item present, original
	// location free (409) and sandbox-clean.
	items := make([]item, 0, len(ids))
	for _, id := range ids {
		meta, stored, err := a.readTrashMeta(trashAbs, id)
		if err != nil {
			writeFileOpError(w, r, err)
			return
		}
		if _, err := os.Lstat(stored); err != nil {
			writeFileOpError(w, r, fmt.Errorf("%w: trash item %s", errFileNotFound, id))
			return
		}
		destAbs, err := a.prov.resolveInDocRoot(web.Domain, meta.OriginalPath)
		if err != nil {
			writeFileOpError(w, r, err)
			return
		}
		if destExists(destAbs) {
			writeFileOpError(w, r, fmt.Errorf("%w: %s", errFileConflict, meta.OriginalPath))
			return
		}
		items = append(items, item{meta, stored, destAbs,
			filepath.Join(trashAbs, id), filepath.Join(trashAbs, id+".json")})
	}
	// Two items restoring to the same original path would overwrite.
	seenDest := map[string]bool{}
	for _, it := range items {
		if seenDest[it.destAbs] {
			writeFileOpError(w, r, fmt.Errorf("%w: %s", errFileConflict, it.meta.OriginalPath))
			return
		}
		seenDest[it.destAbs] = true
	}
	var restored []item
	rollback := func(err error) {
		for i := len(restored) - 1; i >= 0; i-- {
			_ = os.Rename(restored[i].destAbs, restored[i].stored)
		}
		writeFileOpError(w, r, err)
	}
	for _, it := range items {
		// Recreate parents component-by-component; a symlinked or
		// file ancestor is rejected, never followed/written through.
		var created []string
		if err := ensureDirUnder(docRootAbs, parentRel(it.meta.OriginalPath), &created); err != nil {
			rollback(err)
			return
		}
		if _, err := a.prov.resolveInDocRoot(web.Domain, it.meta.OriginalPath); err != nil {
			rollback(err)
			return
		}
		if destExists(it.destAbs) {
			rollback(fmt.Errorf("%w: %s", errFileConflict, it.meta.OriginalPath))
			return
		}
		if err := os.Rename(it.stored, it.destAbs); err != nil {
			rollback(err)
			return
		}
		restored = append(restored, it)
		a.prov.chownWeb(it.destAbs)
	}
	out := make([]map[string]any, 0, len(restored))
	for _, it := range restored {
		_ = os.RemoveAll(it.batchAbs) // only empty ancestor dirs remain
		_ = os.Remove(it.sidecar)
		m := it.meta.toMap()
		m["path"] = it.meta.OriginalPath
		out = append(out, m)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"items": out, "restored": len(out)}})
}

func (a *app) handleDeleteTrash(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	ids, ok := decodeTrashIDs(w, r)
	if !ok {
		return
	}
	trashAbs, err := a.trashRootAbs(web.Domain, false)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	for _, id := range ids { // preflight: every id must be a real item
		if _, stored, err := a.readTrashMeta(trashAbs, id); err != nil {
			writeFileOpError(w, r, err)
			return
		} else if _, err := os.Lstat(stored); err != nil {
			writeFileOpError(w, r, fmt.Errorf("%w: trash item %s", errFileNotFound, id))
			return
		}
	}
	for _, id := range ids {
		// RemoveAll never follows symlinks inside the batch.
		if err := os.RemoveAll(filepath.Join(trashAbs, id)); err != nil {
			writeFileOpError(w, r, err)
			return
		}
		_ = os.Remove(filepath.Join(trashAbs, id+".json"))
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"deleted": len(ids), "ids": ids}})
}

func (a *app) handleEmptyTrash(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	// Body is optional ({} or empty); nothing to decode.
	trashAbs, err := a.trashRootAbs(web.Domain, false)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	entries, err := os.ReadDir(trashAbs)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{"deleted": 0}})
			return
		}
		writeFileOpError(w, r, err)
		return
	}
	deleted := 0
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(trashAbs, e.Name())); err != nil {
			writeFileOpError(w, r, err)
			return
		}
		if e.IsDir() {
			deleted++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{"deleted": deleted}})
}

// --- search ---

func (a *app) handleSearchFiles(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeFileOpError(w, r, fmt.Errorf("%w: q is required", errFileValidation))
		return
	}
	baseRel := cleanRel(r.URL.Query().Get("path"))
	entries := []map[string]any{}
	truncated := false
	if !isTrashRel(baseRel) { // searching the trash itself yields nothing
		baseAbs, baseRelClean, err := a.resolveDestDir(web.Domain, r.URL.Query().Get("path"))
		if err != nil {
			writeFileOpError(w, r, err)
			return
		}
		baseRel = baseRelClean
		needle := strings.ToLower(q)
		scanned := 0
		_ = filepath.WalkDir(baseAbs, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			rel, rerr := filepath.Rel(baseAbs, p)
			if rerr != nil || rel == "." {
				return nil
			}
			relSlash := filepath.ToSlash(rel)
			fullRel := joinRel(baseRel, relSlash)
			if fullRel == trashDirName {
				return filepath.SkipDir // never search the trash
			}
			if strings.Count(relSlash, "/")+1 > searchMaxDepth {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			scanned++
			if scanned > searchMaxScanned {
				truncated = true
				return filepath.SkipAll
			}
			// WalkDir never follows symlinks; a symlinked dir is
			// reported as an entry but not descended into.
			if strings.Contains(strings.ToLower(d.Name()), needle) {
				if info, err := d.Info(); err == nil {
					entries = append(entries, entryMap(fullRel, info))
					if len(entries) >= searchMaxResults {
						truncated = true
						return filepath.SkipAll
					}
				}
			}
			return nil
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i]["is_dir"] != entries[j]["is_dir"] {
			return entries[i]["is_dir"].(bool)
		}
		return entries[i]["path"].(string) < entries[j]["path"].(string)
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"entries": entries, "results": entries, "count": len(entries),
		"truncated": truncated, "query": q, "path": baseRel}})
}

// --- properties ---

func mimeishType(rel string, info os.FileInfo) string {
	switch {
	case info.IsDir():
		return "inode/directory"
	case info.Mode()&os.ModeSymlink != 0:
		return "inode/symlink"
	case !info.Mode().IsRegular():
		return "application/octet-stream"
	}
	if t := mime.TypeByExtension(strings.ToLower(path.Ext(rel))); t != "" {
		return t
	}
	return "application/octet-stream"
}

func (a *app) handleFileProperties(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	raw := r.URL.Query().Get("path")
	abs, info, err := a.resolveExisting(web.Domain, raw, true)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	rel := cleanRel(raw)
	m := entryMap(rel, info)
	if rel == "" {
		m["name"] = web.Domain
	}
	m["type"] = mimeishType(rel, info)
	m["mime_type"] = m["type"]
	m["extension"] = strings.TrimPrefix(strings.ToLower(path.Ext(rel)), ".")
	m["children_count"] = 0
	m["file_count"] = 0
	m["dir_count"] = 0
	m["truncated"] = false
	if info.IsDir() {
		if kids, err := os.ReadDir(abs); err == nil {
			m["children_count"] = len(kids)
		}
		total, files, dirs, trunc := treeSize(abs)
		m["size"] = total // recursive, bounded
		m["file_count"] = files
		m["dir_count"] = dirs
		m["truncated"] = trunc
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": m})
}

// --- paste (batch copy / cut) ---

// copyName builds "name (copy).ext" / "name (copy 2).ext" variants.
func copyName(name string, n int) string {
	suffix := " (copy)"
	if n > 1 {
		suffix = fmt.Sprintf(" (copy %d)", n)
	}
	ext := path.Ext(name)
	if ext == name { // dotfile like ".env": no extension split
		ext = ""
	}
	return strings.TrimSuffix(name, ext) + suffix + ext
}

func (a *app) handlePasteFiles(w http.ResponseWriter, r *http.Request) {
	web, ok := a.fileWebsite(w, r)
	if !ok {
		return
	}
	var body struct {
		Paths    []string `json:"paths"`
		DestDir  string   `json:"dest_dir"`
		Mode     string   `json:"mode"`     // copy | cut (move accepted)
		Conflict string   `json:"conflict"` // skip (default) | rename
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode == "move" {
		mode = "cut"
	}
	if mode != "copy" && mode != "cut" {
		writeFileOpError(w, r, fmt.Errorf("%w: mode must be \"copy\" or \"cut\"", errFileValidation))
		return
	}
	conflict := strings.ToLower(strings.TrimSpace(body.Conflict))
	if conflict == "" {
		conflict = "skip"
	}
	if conflict != "skip" && conflict != "rename" {
		writeFileOpError(w, r, fmt.Errorf("%w: conflict must be \"skip\" or \"rename\"", errFileValidation))
		return
	}
	if len(body.Paths) == 0 || len(body.Paths) > fileOpMaxBatch {
		writeFileOpError(w, r, fmt.Errorf("%w: paths must list 1–%d items", errFileValidation, fileOpMaxBatch))
		return
	}
	if isTrashRel(body.DestDir) {
		writeFileOpError(w, r, fmt.Errorf("%w: cannot paste into %s", errFileValidation, trashDirName))
		return
	}
	destDirAbs, destDirRel, err := a.resolveDestDir(web.Domain, body.DestDir)
	if err != nil {
		writeFileOpError(w, r, err)
		return
	}
	results := []map[string]any{}
	counts := map[string]int{"copied": 0, "moved": 0, "skipped": 0, "errors": 0}
	budget := int64(fileOpMaxTotalBytes) // shared across the batch
	entryCount := 0
	seenSrc := map[string]bool{}
	for _, p := range body.Paths {
		rel := cleanRel(p)
		res := map[string]any{"source_path": rel, "path": rel, "ok": false}
		fail := func(status string, err error) {
			res["status"] = status
			if err != nil {
				res["error"] = err.Error()
			}
			if status == "skipped" {
				counts["skipped"]++
			} else {
				counts["errors"]++
			}
			results = append(results, res)
		}
		if rel == "" {
			fail("error", fmt.Errorf("%w: refusing to paste the website root", errFileValidation))
			continue
		}
		if isTrashRel(rel) {
			fail("error", fmt.Errorf("%w: cannot paste from %s; restore instead", errFileValidation, trashDirName))
			continue
		}
		if seenSrc[rel] {
			fail("error", fmt.Errorf("%w: duplicate path %s", errFileValidation, rel))
			continue
		}
		seenSrc[rel] = true
		srcAbs, info, err := a.resolveExisting(web.Domain, p, false)
		if err != nil {
			fail("error", err)
			continue
		}
		res["name"] = path.Base(rel)
		res["is_dir"] = info.IsDir()
		if info.IsDir() && isInsideAbs(srcAbs, destDirAbs) {
			fail("error", fmt.Errorf("%w: cannot paste a folder into itself", errFileValidation))
			continue
		}
		name := path.Base(rel)
		destAbs := filepath.Join(destDirAbs, name)
		destRel := joinRel(destDirRel, name)
		if destAbs == srcAbs && mode == "cut" {
			res["dest_path"] = destRel
			fail("skipped", errors.New("already in the destination folder"))
			continue
		}
		if destExists(destAbs) {
			if conflict == "skip" {
				res["dest_path"] = destRel
				fail("skipped", fmt.Errorf("%w: %s", errFileConflict, destRel))
				continue
			}
			renamed := ""
			for n := 1; n <= pasteMaxRenameTries; n++ {
				cand := copyName(name, n)
				if err := validateBaseName(cand); err != nil {
					break
				}
				if !destExists(filepath.Join(destDirAbs, cand)) {
					renamed = cand
					break
				}
			}
			if renamed == "" {
				fail("error", fmt.Errorf("%w: no free \"(copy)\" name for %s", errFileConflict, name))
				continue
			}
			name = renamed
			destAbs = filepath.Join(destDirAbs, name)
			destRel = joinRel(destDirRel, name)
		}
		// Re-check the final destination through the sandbox.
		if _, err := a.prov.resolveInDocRoot(web.Domain, destRel); err != nil {
			fail("error", err)
			continue
		}
		if mode == "cut" {
			if info.IsDir() && isInsideAbs(srcAbs, destDirAbs) {
				fail("error", fmt.Errorf("%w: cannot paste a folder into itself", errFileValidation))
				continue
			}
			if err := os.Rename(srcAbs, destAbs); err != nil {
				fail("error", err)
				continue
			}
			a.prov.chownWeb(destAbs)
			res["status"], res["ok"], res["dest_path"], res["name"] = "moved", true, destRel, name
			res["size"] = itemSize(destAbs, info)
			counts["moved"]++
			results = append(results, res)
			continue
		}
		// copy
		if info.Mode()&os.ModeSymlink != 0 {
			fail("error", fmt.Errorf("%w: symlinks cannot be copied", errFileValidation))
			continue
		}
		if _, _, err := scanTree(srcAbs); err != nil {
			fail("error", err)
			continue
		}
		if err := copyTree(srcAbs, destAbs, &budget, &entryCount); err != nil {
			_ = os.RemoveAll(destAbs) // never leave a partial copy
			fail("error", err)
			continue
		}
		a.prov.chownWeb(destAbs)
		res["status"], res["ok"], res["dest_path"], res["name"] = "copied", true, destRel, name
		res["size"] = itemSize(destAbs, info)
		counts["copied"]++
		results = append(results, res)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"results": results, "mode": mode, "conflict": conflict,
		"dest_dir": destDirRel,
		"copied":   counts["copied"], "moved": counts["moved"],
		"skipped": counts["skipped"], "errors": counts["errors"]}})
}
