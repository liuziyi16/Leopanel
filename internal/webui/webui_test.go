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
