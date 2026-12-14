package webui

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStaticCacheHeadersAndETag(t *testing.T) {
	h := Handler()
	assets := loadAssets()
	var assetPath string
	for name := range assets {
		if strings.HasPrefix(name, "assets/") && strings.HasSuffix(name, ".js") {
			assetPath = "/" + name
		}
	}
	if assetPath == "" {
		t.Skip("no built JS asset in dist")
	}

	// Hashed asset: immutable + ETag, gzip when accepted.
	req := httptest.NewRequest("GET", assetPath, nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("asset status %d", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("asset Cache-Control = %q, want immutable", cc)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("asset has no ETag")
	}
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Errorf("asset not gzipped: %q", rec.Header().Get("Content-Encoding"))
	}
	zr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatalf("gzip body: %v", err)
	}
	plain, _ := io.ReadAll(zr)
	if len(plain) <= rec.Body.Len() && len(plain) < 1000 {
		t.Errorf("decompressed JS suspiciously small: %d", len(plain))
	}

	// Revalidation with the ETag answers 304 with no body.
	req = httptest.NewRequest("GET", assetPath, nil)
	req.Header.Set("If-None-Match", etag)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Errorf("revalidate = %d, %d bytes; want 304/0", rec.Code, rec.Body.Len())
	}

	// Shell revalidates (no-cache) and also 304s.
	req = httptest.NewRequest("GET", "/", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("index Cache-Control = %q, want no-cache", cc)
	}
	req = httptest.NewRequest("GET", "/some/spa/route", nil)
	req.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusNotModified {
		t.Errorf("SPA fallback revalidate = %d, want 304", rec2.Code)
	}

	// Unknown API path stays a JSON 404, never stored.
	req = httptest.NewRequest("GET", "/api/nope", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 404 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("api 404 = %d cc=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}
}

func TestFaviconRoutesServeIconsNotSPA(t *testing.T) {
	h := Handler()
	cases := map[string]string{
		"/favicon.ico":                      "image/x-icon",
		"/favicon.png":                      "image/png",
		"/favicon.svg":                      "image/svg+xml",
		"/apple-touch-icon.png":             "image/png",
		"/apple-touch-icon-precomposed.png": "image/png",
		"/icons/icon-192.png":               "image/png",
		"/icons/icon-512.png":               "image/png",
		"/icons/icon.svg":                   "image/svg+xml",
	}
	for path, wantCT := range cases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 200 {
			t.Errorf("%s status %d", path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != wantCT {
			t.Errorf("%s Content-Type = %q, want %q", path, ct, wantCT)
		}
		if strings.Contains(rec.Body.String(), "<!doctype html") {
			t.Errorf("%s returned SPA HTML instead of icon", path)
		}
	}
	// ICO magic + PNG magic inside.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/favicon.ico", nil))
	b := rec.Body.Bytes()
	if len(b) < 30 || b[0] != 0 || b[2] != 1 || string(b[22:26]) != "\x89PNG" {
		t.Errorf("favicon.ico not a PNG-wrapped ICO: % x", b[:min(30, len(b))])
	}
}
