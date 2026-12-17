// SPDX-License-Identifier: AGPL-3.0-only
package main

// rc17 static file serving for the built web UI.
//
// Why this exists: the project owner saw the dashboard folder icons arrive with a
// delay after login and asked whether a CDN or third party was involved.
// It was not — the icons were self-hosted — but each of the 105 tiles was
// its own /icons/<slug>.png request, and this server sent no cache headers
// and no compression, so every login re-fetched everything slowly.
//
// rc17 fixes, all self-hosted, no CDN anywhere:
//   - icons ship as one preloaded sprite (see stock-icons.tsx);
//   - hashed build assets (/assets/*) and the versioned icon sprite get
//     Cache-Control: immutable for a year — the browser never re-asks;
//   - index.html is no-cache, so a panel upgrade is picked up at once;
//   - text assets (JS/CSS/HTML/SVG) are gzip-compressed when the browser
//     accepts it (the ~1 MB JS bundle becomes ~260 KB on the wire).

import (
	"bytes"
	"compress/gzip"
	"mime"
	"net/http"
	"os"
	"strconv"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// gzipCache holds compressed copies of static files, keyed by path and
// invalidated by modification time, so compression runs once per file.
var gzipCache sync.Map // path -> gzipEntry

type gzipEntry struct {
	modTime time.Time
	body    []byte
}

// staticCacheControl decides the Cache-Control header for a UI file.
// Only files whose name changes when their content changes may be cached
// forever: Vite's hashed /assets/* output and the versioned icon sprite.
func staticCacheControl(urlPath string) string {
	switch {
	case strings.HasPrefix(urlPath, "/assets/"):
		return "public, max-age=31536000, immutable"
	case strings.HasPrefix(urlPath, "/icons-sprite-"):
		return "public, max-age=31536000, immutable"
	case urlPath == "/favicon.svg":
		return "public, max-age=604800"
	default:
		// index.html and anything else: always revalidate so upgrades
		// and fixes show up immediately.
		return "no-cache"
	}
}

// compressible reports whether gzip is worthwhile for this file type.
// Images (webp/png) are already compressed; compressing them again
// only burns CPU.
func compressible(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".js", ".css", ".html", ".svg", ".json", ".md", ".txt":
		return true
	}
	return false
}

// serveStaticFile writes one file from the web dist directory with the
// rc17 cache and compression headers. Range requests are not needed for
// UI assets, so plain GET/HEAD handling is enough.
func serveStaticFile(w http.ResponseWriter, r *http.Request, path string) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	header := w.Header()
	header.Set("Cache-Control", staticCacheControl(r.URL.Path))
	if contentType := mime.TypeByExtension(filepath.Ext(path)); contentType != "" {
		header.Set("Content-Type", contentType)
	}
	// Let the browser skip the body entirely when nothing changed.
	ifModified := r.Header.Get("If-Modified-Since")
	if ifModified != "" {
		if since, err := http.ParseTime(ifModified); err == nil &&
			!info.ModTime().Truncate(time.Second).After(since) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	header.Set("Last-Modified", info.ModTime().UTC().Format(http.TimeFormat))

	if compressible(path) && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		if body, ok := gzippedFile(path, info.ModTime()); ok {
			header.Set("Content-Encoding", "gzip")
			header.Add("Vary", "Accept-Encoding")
			header.Set("Content-Length", strconv.Itoa(len(body)))
			if r.Method != http.MethodHead {
				_, _ = w.Write(body)
			}
			return
		}
	}
	header.Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	if r.Method == http.MethodHead {
		return
	}
	file, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	http.ServeContent(w, r, filepath.Base(path), info.ModTime(), file)
}

// gzippedFile returns the cached gzip copy of a file, compressing it on
// first use. Files under 1 KB are served as-is (gzip would not help).
func gzippedFile(path string, modTime time.Time) ([]byte, bool) {
	if cached, ok := gzipCache.Load(path); ok {
		if entry := cached.(gzipEntry); entry.modTime.Equal(modTime) {
			return entry.body, true
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) < 1024 {
		return nil, false
	}
	var buf bytes.Buffer
	writer, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if _, err := writer.Write(raw); err != nil {
		return nil, false
	}
	if err := writer.Close(); err != nil {
		return nil, false
	}
	body := buf.Bytes()
	gzipCache.Store(path, gzipEntry{modTime: modTime, body: body})
	return body, true
}

