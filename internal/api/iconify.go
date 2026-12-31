package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Iconify online icons: search + SVG fetch proxied through the backend
// so the browser never talks to api.iconify.design directly, and a
// picked icon is cached under DataDir/icons/iconify/ — after the first
// fetch it keeps working on a LAN-only panel with no internet.
//
// SSRF guard: the upstream host is fixed (iconifyBaseURL, overridable
// only in tests) and the icon name must match a strict
// "prefix:name" pattern of lowercase alphanumerics and hyphens, so no
// user input can steer the request anywhere else.

const (
	defaultIconifyBaseURL = "https://api.iconify.design"
	iconifySearchTTL      = 10 * time.Minute
	maxIconifySVGBytes    = 256 << 10
	maxIconifySearchBytes = 1 << 20
)

var iconifyNameRe = regexp.MustCompile(
	`^[a-z0-9]+(?:-[a-z0-9]+)*:[a-z0-9]+(?:-[a-z0-9]+)*$`)

func validIconifyName(name string) bool {
	return len(name) <= 128 && iconifyNameRe.MatchString(name)
}

type iconifySearchCacheEntry struct {
	names []string
	total int
	at    time.Time
}

func (s *Server) iconifyBase() string {
	if s.iconifyBaseURL != "" {
		return strings.TrimSuffix(s.iconifyBaseURL, "/")
	}
	return defaultIconifyBaseURL
}

func (s *Server) iconifyHTTPClient() *http.Client {
	if s.iconifyClient != nil {
		return s.iconifyClient
	}
	return &http.Client{
		Timeout:   8 * time.Second,
		Transport: s.applyProxy("iconify", &http.Transport{}),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("重定向次数过多")
			}
			// Redirects must stay on the Iconify host.
			base, err := url.Parse(s.iconifyBase())
			if err != nil || !strings.EqualFold(req.URL.Host, base.Host) {
				return errors.New("Iconify 重定向到了外部地址")
			}
			return nil
		},
	}
}

func (s *Server) iconifyDir() string {
	return filepath.Join(s.st.DataDir(), "icons", "iconify")
}

// iconifyCacheFile maps "mdi:home" to a bare cache filename.
func iconifyCacheFile(name string) string {
	return strings.Replace(name, ":", "__", 1) + ".svg"
}

// iconifyIconURL is the stable reference stored in a card's icon field.
func iconifyIconURL(name string) string {
	return "/api/iconify/icon?name=" + url.QueryEscape(name)
}

type iconifySearchResult struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// handleIconifySearch: GET /api/iconify/search?q=home →
// {icons:[{name,url}], total}. Results are cached in memory for
// iconifySearchTTL; an unreachable upstream is a graceful 502.
func (s *Server) handleIconifySearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" || len([]rune(q)) > 64 || strings.ContainsAny(q, "\r\n\x00") {
		writeError(w, http.StatusBadRequest, "搜索词无效（1–64 字）")
		return
	}
	names, total, err := s.iconifySearch(r.Context(), q)
	if err != nil {
		writeError(w, http.StatusBadGateway,
			"Iconify 搜索失败（面板可能离线，稍后再试）: "+err.Error())
		return
	}
	icons := make([]iconifySearchResult, 0, len(names))
	for _, name := range names {
		icons = append(icons, iconifySearchResult{Name: name, URL: iconifyIconURL(name)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"icons": icons, "total": total})
}

func (s *Server) iconifySearch(ctx context.Context, q string) ([]string, int, error) {
	key := strings.ToLower(q)
	s.iconifyMu.Lock()
	if entry, ok := s.iconifySearches[key]; ok &&
		s.now().Sub(entry.at) < iconifySearchTTL {
		s.iconifyMu.Unlock()
		return entry.names, entry.total, nil
	}
	s.iconifyMu.Unlock()

	endpoint := s.iconifyBase() + "/search?query=" + url.QueryEscape(q) + "&limit=64"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.iconifyHTTPClient().Do(req)
	if err != nil {
		return nil, 0, stripURLError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, errors.New("上游返回 " + resp.Status)
	}
	var payload struct {
		Icons []string `json:"icons"`
		Total int      `json:"total"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxIconifySearchBytes)).
		Decode(&payload); err != nil {
		return nil, 0, err
	}
	names := make([]string, 0, len(payload.Icons))
	for _, name := range payload.Icons {
		if validIconifyName(name) {
			names = append(names, name)
		}
	}
	s.iconifyMu.Lock()
	if s.iconifySearches == nil {
		s.iconifySearches = map[string]iconifySearchCacheEntry{}
	}
	// Bound the search cache: expired entries go first, then the
	// oldest, so distinct queries cannot grow the map without limit.
	if len(s.iconifySearches) >= 256 {
		now := s.now()
		for k, e := range s.iconifySearches {
			if now.Sub(e.at) >= iconifySearchTTL {
				delete(s.iconifySearches, k)
			}
		}
		for len(s.iconifySearches) >= 256 {
			oldestKey, oldestAt := "", time.Time{}
			for k, e := range s.iconifySearches {
				if oldestKey == "" || e.at.Before(oldestAt) {
					oldestKey, oldestAt = k, e.at
				}
			}
			delete(s.iconifySearches, oldestKey)
		}
	}
	s.iconifySearches[key] = iconifySearchCacheEntry{
		names: names, total: payload.Total, at: s.now(),
	}
	s.iconifyMu.Unlock()
	return names, payload.Total, nil
}

// handleIconifyIcon: GET /api/iconify/icon?name=mdi:home serves the
// SVG, from the on-disk cache when present, otherwise fetched once
// from Iconify and cached. This is both the editor preview URL and
// the reference stored on the card.
func (s *Server) handleIconifyIcon(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if !validIconifyName(name) {
		writeError(w, http.StatusBadRequest, "图标名无效（应为 prefix:name 形式）")
		return
	}
	path := filepath.Join(s.iconifyDir(), iconifyCacheFile(name))
	body, err := os.ReadFile(path)
	if err != nil || len(body) == 0 {
		body, err = s.fetchIconifySVG(r.Context(), name)
		if err != nil {
			writeError(w, http.StatusBadGateway,
				"Iconify 图标获取失败（面板可能离线）: "+err.Error())
			return
		}
		if werr := writeFileAtomic(path, body); werr != nil {
			// Serve the fetched bytes even if caching failed.
			_ = werr
		} else {
			s.pruneIconifyCache()
		}
	} else {
		touchCacheFile(path, s.now())
	}
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, max-age=604800, stale-while-revalidate=604800")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Upstream SVG must never run script in the panel origin.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (s *Server) fetchIconifySVG(ctx context.Context, name string) ([]byte, error) {
	prefix, icon, _ := strings.Cut(name, ":")
	// prefix/icon are pattern-validated above: [a-z0-9-] only.
	endpoint := s.iconifyBase() + "/" + prefix + "/" + icon + ".svg"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "image/svg+xml")
	resp, err := s.iconifyHTTPClient().Do(req)
	if err != nil {
		return nil, stripURLError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("上游返回 " + resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxIconifySVGBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) == 0 || len(body) > maxIconifySVGBytes {
		return nil, errors.New("图标文件大小异常")
	}
	if sniffImageType(body) != "image/svg+xml" {
		return nil, errors.New("上游返回的不是 SVG 图标")
	}
	return body, nil
}
