// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rc17: hashed assets and the icon sprite are immutable-cached, the SPA
// shell revalidates, text assets gzip, unchanged files answer 304.
func TestStaticCacheControlRC17(t *testing.T) {
	cases := map[string]string{
		"/assets/index-abc123.js":  "immutable",
		"/assets/index-abc123.css": "immutable",
		"/icons-sprite-v18.webp":   "immutable",
		"/icons-sprite-v18.png":    "immutable",
		"/favicon.svg":             "max-age=604800",
		"/":                        "no-cache",
		"/index.html":              "no-cache",
		"/websites":                "no-cache",
	}
	for path, want := range cases {
		if got := staticCacheControl(path); !strings.Contains(got, want) {
			t.Errorf("staticCacheControl(%q) = %q, want containing %q", path, got, want)
		}
	}
}

func TestServeStaticFileGzipAnd304RC17(t *testing.T) {
	dir := t.TempDir()
	jsPath := filepath.Join(dir, "index-abc123.js")
	body := strings.Repeat("console.log('lirapanel');\n", 200)
	if err := os.WriteFile(jsPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/assets/index-abc123.js", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	serveStaticFile(rec, req, jsPath)
	res := rec.Result()
	if res.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", res.Header.Get("Content-Encoding"))
	}
	if !strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("Cache-Control = %q, want immutable", res.Header.Get("Cache-Control"))
	}
	reader, err := gzip.NewReader(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(reader)
	if err != nil || string(plain) != body {
		t.Fatalf("gzip round-trip mismatch: %v", err)
	}
	if rec.Body.Len() >= len(body) {
		t.Fatalf("gzip body %d bytes not smaller than %d", rec.Body.Len(), len(body))
	}

	// Second request with If-Modified-Since answers 304 with no body.
	req = httptest.NewRequest(http.MethodGet, "/assets/index-abc123.js", nil)
	req.Header.Set("If-Modified-Since", res.Header.Get("Last-Modified"))
	rec = httptest.NewRecorder()
	serveStaticFile(rec, req, jsPath)
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("revalidate = %d with %d body bytes, want 304 empty", rec.Code, rec.Body.Len())
	}
}
