package api

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/liuziyi16/leopanel/internal/widgets"
)

// TMDB poster proxy: GET /api/media/poster?size=w342&path=/xxx.jpg
//
// Poster images used to load browser-direct from image.tmdb.org,
// which is unreachable from some networks even when the API works
// via api.tmdb.org / the configured proxy (Jackie, 2026-12-15:
// data loaded, posters blank). The server now fetches posters from
// the (configurable) image base through the same TMDB proxy config
// and serves them same-origin behind auth.
//
// Safety: size is whitelisted, path must match the TMDB poster_path
// shape exactly (widgets.ValidTMDBPosterPath), the upstream host is
// the admin-configured image base only — this is not an open proxy.
// Responses are size-capped, content-type checked, and cached in
// memory (posters are immutable) with ETag + private cache headers.

const (
	tmdbPosterMaxBytes   = 8 << 20 // 8 MiB; w342 posters are ~50 KiB
	tmdbPosterCacheMax   = 128     // entries
	tmdbPosterCacheBytes = 32 << 20
	tmdbPosterCacheTTL   = 7 * 24 * time.Hour
)

type tmdbPosterEntry struct {
	body        []byte
	contentType string
	etag        string
	expires     time.Time
}

type tmdbPosterCache struct {
	mu      sync.Mutex
	entries map[string]tmdbPosterEntry
	order   []string // insertion order for FIFO eviction
	bytes   int
}

var posterCache = &tmdbPosterCache{entries: map[string]tmdbPosterEntry{}}

func (c *tmdbPosterCache) get(key string) (tmdbPosterEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return tmdbPosterEntry{}, false
	}
	if time.Now().After(e.expires) {
		c.removeLocked(key)
		return tmdbPosterEntry{}, false
	}
	return e, true
}

func (c *tmdbPosterCache) put(key string, e tmdbPosterEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.entries[key]; ok {
		c.bytes -= len(old.body)
	} else {
		c.order = append(c.order, key)
	}
	c.entries[key] = e
	c.bytes += len(e.body)
	for len(c.order) > 0 &&
		(len(c.entries) > tmdbPosterCacheMax || c.bytes > tmdbPosterCacheBytes) {
		c.removeLocked(c.order[0])
	}
}

func (c *tmdbPosterCache) removeLocked(key string) {
	if e, ok := c.entries[key]; ok {
		c.bytes -= len(e.body)
		delete(c.entries, key)
	}
	for i, k := range c.order {
		if k == key {
			c.order = append(c.order[:i], c.order[i+1:]...)
			break
		}
	}
}

func (s *Server) handleTMDBPoster(w http.ResponseWriter, r *http.Request) {
	size := r.URL.Query().Get("size")
	if size == "" {
		size = "w342"
	}
	path := r.URL.Query().Get("path")
	if !widgets.ValidTMDBPosterSize(size) || !widgets.ValidTMDBPosterPath(path) {
		writeError(w, http.StatusBadRequest, "海报参数不合法")
		return
	}
	cfg, err := s.tmdbConfig()
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	imageBase, err := widgets.NormalizeTMDBImageBaseURL(cfg.ImageBaseURL)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if imageBase == "" {
		imageBase = widgets.DefaultTMDBImageBaseURL
	}
	// Cache key includes the image base so switching mirrors does
	// not serve stale bytes from the old host.
	cacheKey := imageBase + "|" + size + path
	entry, cached := posterCache.get(cacheKey)
	if !cached {
		fetched, ferr := fetchTMDBPoster(r, s.proxyStringFor("tmdb-image"), imageBase, size, path)
		if ferr != nil {
			writeError(w, http.StatusBadGateway, ferr.Error())
			return
		}
		entry = fetched
		posterCache.put(cacheKey, entry)
	}
	w.Header().Set("Content-Type", entry.contentType)
	w.Header().Set("Cache-Control", "private, max-age=604800, immutable")
	w.Header().Set("ETag", entry.etag)
	if match := r.Header.Get("If-None-Match"); match != "" &&
		(match == entry.etag || match == "*") {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	w.Write(entry.body)
}

func fetchTMDBPoster(r *http.Request, proxyURL, imageBase, size, path string) (tmdbPosterEntry, error) {
	client, err := widgets.NewTMDBHTTPClient(proxyURL)
	if err != nil {
		return tmdbPosterEntry{}, err
	}
	upstream := strings.TrimSuffix(imageBase, "/") + "/" + size + path
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, upstream, nil)
	if err != nil {
		return tmdbPosterEntry{}, errPosterFetch
	}
	req.Header.Set("User-Agent", "Leopanel/0.1")
	req.Header.Set("Accept", "image/*")
	resp, err := client.Do(req)
	if err != nil {
		if proxyURL != "" {
			return tmdbPosterEntry{}, errPosterProxy
		}
		return tmdbPosterEntry{}, errPosterFetch
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return tmdbPosterEntry{}, errPosterFetch
	}
	contentType := resp.Header.Get("Content-Type")
	if i := strings.Index(contentType, ";"); i >= 0 {
		contentType = strings.TrimSpace(contentType[:i])
	}
	if !strings.HasPrefix(contentType, "image/") {
		return tmdbPosterEntry{}, errPosterFetch
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, tmdbPosterMaxBytes+1))
	if err != nil || len(body) == 0 || len(body) > tmdbPosterMaxBytes {
		return tmdbPosterEntry{}, errPosterFetch
	}
	sum := sha256.Sum256(body)
	return tmdbPosterEntry{
		body:        body,
		contentType: contentType,
		etag:        `"` + hex.EncodeToString(sum[:16]) + `"`,
		expires:     time.Now().Add(tmdbPosterCacheTTL),
	}, nil
}

type posterError string

func (e posterError) Error() string { return string(e) }

const (
	errPosterFetch = posterError("TMDB 海报拉取失败（图片域名不可达或返回异常；可在设置里填代理或换图片地址）")
	errPosterProxy = posterError("TMDB 海报经代理拉取失败（代理不可达或超时）")
)
