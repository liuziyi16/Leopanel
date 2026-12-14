package api

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
)

// HTTP caching + compression for API responses.
//
// Two middlewares wrap the mux (see Server.Handler):
//
//   - apiCacheHeaders: every /api (and /mcp) response defaults to
//     Cache-Control: no-store unless the handler set its own (the
//     image endpoints do), so authenticated/sensitive payloads are
//     never heuristically cached. A whitelist of safe, idempotent
//     JSON GETs (groups/cards/settings/widgets/…) instead gets
//     "private, no-cache" + a weak ETag: the browser may store the
//     body but must revalidate, and an unchanged payload answers
//     304 with no body. Revalidation still costs a round trip —
//     the frontend localStorage snapshot (web/src/api.ts) is what
//     removes the wait; this layer removes the bytes and gives
//     non-SPA clients a validator.
//   - gzipResponses: GET responses with a compressible content type
//     are gzipped when the client accepts it. Static assets arrive
//     pre-compressed from webui and are skipped (Content-Encoding
//     already set); images and event streams are not compressible
//     types here and pass through untouched.

// etagCachePaths are the GET endpoints safe to store-and-revalidate
// in a private browser cache. Deliberately absent: auth, tokens,
// backup, magpie, service list (masked credential metadata),
// containers/health (live state, body changes every poll).
var etagCachePaths = map[string]bool{
	"/api/groups":            true,
	"/api/cards":             true,
	"/api/settings":          true,
	"/api/network":           true,
	"/api/alerts":            true,
	"/api/weather":           true,
	"/api/widgets/catalog":   true,
	"/api/widgets/instances": true,
	"/api/certs":             true,
	"/api/github/repos":      true,
	"/api/ports":             true,
	"/api/todos/summary":     true,
	"/api/important-dates":   true,
	"/api/services/status":   true,
	"/api/card-icons":        true,
	"/manifest.webmanifest":  true,
}

// captureWriter buffers a response so the middleware can decide on
// ETag/304/gzip after the handler ran. Bodies past the cap spill to
// the real writer untouched (streaming/large downloads).
type captureWriter struct {
	http.ResponseWriter
	status  int
	buf     bytes.Buffer
	spilled bool
	cap     int
}

func (c *captureWriter) WriteHeader(status int) {
	if c.status == 0 {
		c.status = status
	}
	if c.spilled {
		c.ResponseWriter.WriteHeader(status)
	}
}

func (c *captureWriter) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	if c.spilled {
		return c.ResponseWriter.Write(p)
	}
	if c.buf.Len()+len(p) > c.cap {
		c.spilled = true
		c.ResponseWriter.WriteHeader(c.status)
		if c.buf.Len() > 0 {
			if _, err := c.ResponseWriter.Write(c.buf.Bytes()); err != nil {
				return 0, err
			}
			c.buf.Reset()
		}
		return c.ResponseWriter.Write(p)
	}
	return c.buf.Write(p)
}

// Flush passes through once spilled; while buffering it is a no-op
// (whitelisted JSON handlers never flush mid-response).
func (c *captureWriter) Flush() {
	if c.spilled {
		if f, ok := c.ResponseWriter.(http.Flusher); ok {
			f.Flush()
		}
	}
}

func etagMatches(ifNoneMatch, etag string) bool {
	etag = strings.TrimPrefix(etag, "W/")
	for _, cand := range strings.Split(ifNoneMatch, ",") {
		cand = strings.TrimSpace(cand)
		if cand == "*" || strings.TrimPrefix(cand, "W/") == etag {
			return true
		}
	}
	return false
}

func apiCacheHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isAPI := strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" ||
			r.URL.Path == "/manifest.webmanifest"
		if !isAPI {
			next.ServeHTTP(w, r)
			return
		}
		// Default: never store. Handlers that serve cacheable bytes
		// (wallpaper/site-icon/card-icon/iconify/branding logo)
		// overwrite this with their own Cache-Control.
		w.Header().Set("Cache-Control", "no-store")

		if r.Method != http.MethodGet || !etagCachePaths[r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}
		cw := &captureWriter{ResponseWriter: w, cap: 2 << 20}
		next.ServeHTTP(cw, r)
		if cw.spilled {
			return
		}
		status := cw.status
		if status == 0 {
			status = http.StatusOK
		}
		body := cw.buf.Bytes()
		ct := w.Header().Get("Content-Type")
		// Only successful JSON gets a validator; errors and any
		// handler-set cache policy pass through as-is.
		if status != http.StatusOK || !(strings.HasPrefix(ct, "application/json") || strings.HasPrefix(ct, "application/manifest+json")) ||
			w.Header().Get("ETag") != "" {
			w.WriteHeader(status)
			_, _ = w.Write(body)
			return
		}
		sum := sha256.Sum256(body)
		etag := `W/"` + hex.EncodeToString(sum[:16]) + `"`
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Header().Add("Vary", "Accept-Encoding")
		if etagMatches(r.Header.Get("If-None-Match"), etag) {
			w.Header().Del("Content-Type")
			w.Header().Del("Content-Length")
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(status)
		if r.Method != http.MethodHead {
			_, _ = w.Write(body)
		}
	})
}

func gzipCompressible(contentType string) bool {
	mt, _, _ := strings.Cut(contentType, ";")
	switch strings.TrimSpace(mt) {
	case "application/json", "text/html", "text/css", "text/javascript",
		"application/javascript", "application/manifest+json",
		"image/svg+xml", "text/plain":
		return true
	}
	return false
}

func gzipResponses(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		accepts := false
		for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
			name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
			if (name == "gzip" || name == "*") && !strings.Contains(params, "q=0") {
				accepts = true
			}
		}
		if !accepts || r.Header.Get("Range") != "" {
			next.ServeHTTP(w, r)
			return
		}
		cw := &captureWriter{ResponseWriter: w, cap: 8 << 20}
		next.ServeHTTP(cw, r)
		if cw.spilled {
			return
		}
		status := cw.status
		if status == 0 {
			status = http.StatusOK
		}
		body := cw.buf.Bytes()
		if status != http.StatusOK || len(body) < 512 ||
			w.Header().Get("Content-Encoding") != "" ||
			!gzipCompressible(w.Header().Get("Content-Type")) {
			w.WriteHeader(status)
			_, _ = w.Write(body)
			return
		}
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.DefaultCompression)
		_, _ = zw.Write(body)
		_ = zw.Close()
		if buf.Len() >= len(body) {
			w.WriteHeader(status)
			_, _ = w.Write(body)
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Add("Vary", "Accept-Encoding")
		w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
		w.WriteHeader(status)
		if r.Method != http.MethodHead {
			_, _ = w.Write(buf.Bytes())
		}
	})
}
