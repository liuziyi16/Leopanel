// Package webui embeds the built frontend. The frontend build outputs
// to internal/webui/dist (Vite outDir); a placeholder index.html is
// committed so the backend builds before the frontend exists.
//
// Serving is cache-aware: Vite's /assets/* filenames carry a content
// hash, so they are immutable for a year; the HTML shell, sw.js and
// the manifest must revalidate (ETag → 304 when unchanged) so a new
// deploy is picked up immediately. Text assets are gzip-compressed
// once at startup. Before this, embedded files had no validators at
// all (embed.FS reports a zero mtime, so no Last-Modified either)
// and every page load re-downloaded the full ~480KB JS+CSS.
package webui

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
)

//go:embed all:dist
var distFS embed.FS

type asset struct {
	body        []byte
	gz          []byte // nil when not compressible / not smaller
	etag        string
	contentType string
	cacheCtrl   string
}

func cacheControlFor(name string) string {
	switch {
	case strings.HasPrefix(name, "assets/"):
		// Content-hashed by Vite: bytes for a name never change.
		return "public, max-age=31536000, immutable"
	case strings.HasPrefix(name, "icons/") || name == "favicon.svg":
		return "public, max-age=604800, stale-while-revalidate=86400"
	default:
		// index.html, sw.js, manifest: always revalidate so a new
		// deploy (new asset hashes) takes effect on next load.
		return "no-cache"
	}
}

func compressible(contentType string) bool {
	mt, _, _ := strings.Cut(contentType, ";")
	switch strings.TrimSpace(mt) {
	case "text/html", "text/css", "text/javascript", "application/javascript",
		"application/json", "application/manifest+json", "image/svg+xml",
		"text/plain":
		return true
	}
	return false
}

func loadAssets() map[string]*asset {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic(err) // embed path is compile-time checked
	}
	assets := map[string]*asset{}
	err = fs.WalkDir(sub, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(sub, name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		ct := mime.TypeByExtension(path.Ext(name))
		switch {
		case name == "manifest.webmanifest":
			ct = "application/manifest+json"
		case strings.HasSuffix(name, ".svg"):
			ct = "image/svg+xml"
		case strings.HasSuffix(name, ".png"):
			ct = "image/png"
		case strings.HasSuffix(name, ".ico"):
			ct = "image/x-icon"
		}
		if ct == "" {
			ct = http.DetectContentType(body)
		}
		a := &asset{
			body:        body,
			etag:        `"` + hex.EncodeToString(sum[:16]) + `"`,
			contentType: ct,
			cacheCtrl:   cacheControlFor(name),
		}
		if compressible(ct) && len(body) > 512 {
			var buf bytes.Buffer
			zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
			_, _ = zw.Write(body)
			_ = zw.Close()
			if buf.Len() < len(body) {
				a.gz = buf.Bytes()
			}
		}
		assets[name] = a
		return nil
	})
	if err != nil {
		panic(err)
	}
	return assets
}

// etagMatches reports whether an If-None-Match header value matches
// etag (weak comparison, "*" and comma lists handled).
func etagMatches(ifNoneMatch, etag string) bool {
	for _, cand := range strings.Split(ifNoneMatch, ",") {
		cand = strings.TrimSpace(cand)
		if cand == "*" {
			return true
		}
		cand = strings.TrimPrefix(cand, "W/")
		if cand == etag {
			return true
		}
	}
	return false
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if (name == "gzip" || name == "*") && !strings.Contains(params, "q=0") {
			return true
		}
	}
	return false
}

// Handler serves static assets with SPA fallback to index.html.
// Unknown /api/ paths get a JSON 404 instead of the SPA shell.
func Handler() http.Handler {
	assets := loadAssets()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":"not_found"}`))
			return
		}
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if serveGeneratedIcon(w, r, clean) {
			return
		}
		a, ok := assets[clean]
		if !ok {
			a, ok = assets["index.html"] // SPA fallback
			if !ok {
				http.NotFound(w, r)
				return
			}
		}
		h := w.Header()
		h.Set("Content-Type", a.contentType)
		h.Set("ETag", a.etag)
		h.Set("Cache-Control", a.cacheCtrl)
		h.Add("Vary", "Accept-Encoding")
		if etagMatches(r.Header.Get("If-None-Match"), a.etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		body := a.body
		if a.gz != nil && acceptsGzip(r) {
			body = a.gz
			h.Set("Content-Encoding", "gzip")
		}
		h.Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(body)
		}
	})
}
