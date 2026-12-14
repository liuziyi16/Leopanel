package api

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func cacheTestHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/cards", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"pad": strings.Repeat("x", 2000)})
	})
	mux.HandleFunc("GET /api/tokens", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, []string{"secret-ish"})
	})
	mux.HandleFunc("GET /api/wallpaper", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		w.Write([]byte(strings.Repeat("j", 2000)))
	})
	mux.HandleFunc("POST /api/cards", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	return gzipResponses(apiCacheHeaders(mux))
}

func TestAPICacheETagAndNoStore(t *testing.T) {
	h := cacheTestHandler()

	// Whitelisted GET: private/no-cache + ETag + gzip.
	req := httptest.NewRequest("GET", "/api/cards", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-cache" {
		t.Errorf("cards Cache-Control = %q", cc)
	}
	etag := rec.Header().Get("ETag")
	if !strings.HasPrefix(etag, `W/"`) {
		t.Fatalf("cards ETag = %q", etag)
	}
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Errorf("cards not gzipped")
	}
	zr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatalf("gzip: %v", err)
	}
	if plain, _ := io.ReadAll(zr); len(plain) < 2000 {
		t.Errorf("decompressed cards = %d bytes", len(plain))
	}

	// Revalidation → 304, empty body, validator preserved.
	req = httptest.NewRequest("GET", "/api/cards", nil)
	req.Header.Set("If-None-Match", etag)
	req.Header.Set("Accept-Encoding", "gzip")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Errorf("revalidate = %d/%d bytes, want 304/0", rec.Code, rec.Body.Len())
	}
	if rec.Header().Get("ETag") != etag {
		t.Errorf("304 lost ETag: %q", rec.Header().Get("ETag"))
	}

	// Sensitive endpoint: no-store, no ETag.
	req = httptest.NewRequest("GET", "/api/tokens", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("tokens Cache-Control = %q, want no-store", cc)
	}
	if rec.Header().Get("ETag") != "" {
		t.Errorf("tokens got ETag %q", rec.Header().Get("ETag"))
	}

	// Handler-set cache policy (images) is not overridden, and
	// image bytes are not gzipped.
	req = httptest.NewRequest("GET", "/api/wallpaper", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if cc := rec.Header().Get("Cache-Control"); cc != "private, max-age=3600" {
		t.Errorf("wallpaper Cache-Control = %q", cc)
	}
	if rec.Header().Get("Content-Encoding") != "" {
		t.Errorf("wallpaper gzipped")
	}

	// Mutations: no-store, no ETag.
	req = httptest.NewRequest("POST", "/api/cards", strings.NewReader("{}"))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("POST Cache-Control = %q", cc)
	}
}
