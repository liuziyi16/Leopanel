package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Wallpaper + site-icon media proxy/cache.
//
// Both features fetch images server-side and cache them under the data dir:
// the browser never hot-links third parties (CORS / anti-leech / mixed
// content), and a dead upstream degrades to the last cached image instead
// of a blank panel. Sources: Bing daily (cn.bing.com HPImageArchive),
// Picsum random, or a user-supplied URL; favicons come from the target
// site itself (LAN services included — that is the panel's whole job).

type wallpaperConfig struct {
	Source  string
	Refresh string
	URL     string
	Blur    int
	Dim     int
}

type mediaMeta struct {
	Source      string `json:"source"`
	SourceURL   string `json:"sourceUrl"`
	Title       string `json:"title,omitempty"`
	Copyright   string `json:"copyright,omitempty"`
	ContentType string `json:"contentType"`
	File        string `json:"file"`
	FetchedAt   string `json:"fetchedAt"`
}

const (
	maxWallpaperBytes = 12 << 20
	maxIconBytes      = 1 << 20
	maxHTMLBytes      = 512 << 10
	iconCacheTTL      = 7 * 24 * time.Hour
	iconFailTTL       = 10 * time.Minute
)

func (s *Server) now() time.Time {
	if s.nowFunc != nil {
		return s.nowFunc()
	}
	return time.Now()
}

func (s *Server) mediaHTTPClient() *http.Client {
	if s.mediaClient != nil {
		return s.mediaClient
	}
	return &http.Client{
		Timeout:   15 * time.Second,
		Transport: s.applyProxy("wallpaper", &http.Transport{}),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("重定向次数过多")
			}
			return validateFetchURL(req.URL)
		},
	}
}

// iconHTTPClient tolerates self-signed LAN certificates (DSM / HA / Emby
// commonly serve them); availability of the icon is the goal here, the
// certs module owns certificate-validity reporting.
func (s *Server) iconHTTPClient() *http.Client {
	if s.iconClient != nil {
		return s.iconClient
	}
	return &http.Client{
		Timeout: 8 * time.Second,
		Transport: s.applyProxy("cards", &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // LAN favicon fetch, see above
			DialContext:     (&net.Dialer{Timeout: 4 * time.Second}).DialContext,
		}),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("重定向次数过多")
			}
			return validateFetchURL(req.URL)
		},
	}
}

// validateFetchURL allows http(s) anywhere except credentialed URLs and
// cloud metadata endpoints. Private/LAN targets are intentionally allowed:
// fetching favicons of home services is a core panel function, and every
// caller is already authenticated.
func validateFetchURL(u *url.URL) error {
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("只允许 http(s) 地址")
	}
	if u.User != nil {
		return errors.New("地址不能包含账号密码")
	}
	host := strings.ToLower(u.Hostname())
	if host == "metadata.google.internal" || host == "169.254.169.254" ||
		host == "fd00:ec2::254" {
		return errors.New("该地址不允许抓取")
	}
	return nil
}

func parseFetchURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("地址不能为空")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("地址无效")
	}
	if err := validateFetchURL(u); err != nil {
		return nil, err
	}
	return u, nil
}

// fetchBytes GETs url with a hard size cap. It returns body, final URL and
// the response Content-Type (parameters stripped, lower-cased).
func fetchBytes(ctx context.Context, client *http.Client, rawURL string, maxBytes int64, accept string) ([]byte, string, string, error) {
	u, err := parseFetchURL(rawURL)
	if err != nil {
		return nil, "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", "", errors.New("地址无效")
	}
	req.Header.Set("User-Agent", "Leopanel/1.0 (+https://github.com/liuziyi16/Leopanel)")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := client.Do(req)
	if err != nil {
		// Strip the URL: custom wallpaper/icon addresses can carry
		// signed query tokens, and callers echo this error.
		return nil, "", "", stripURLError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil, "", "", fmt.Errorf("上游返回 %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, "", "", stripURLError(err)
	}
	if int64(len(body)) > maxBytes {
		return nil, "", "", fmt.Errorf("响应超过大小上限（%d 字节）", maxBytes)
	}
	ct := resp.Header.Get("Content-Type")
	if mt, _, err := mime.ParseMediaType(ct); err == nil {
		ct = mt
	}
	finalURL := u.String()
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	return body, finalURL, strings.ToLower(strings.TrimSpace(ct)), nil
}

// sniffImageType identifies raster/vector image payloads by magic bytes so
// servers that mislabel icons (octet-stream .ico is common) still work,
// while HTML error pages are rejected.
func sniffImageType(body []byte) string {
	switch {
	case len(body) >= 3 && body[0] == 0xff && body[1] == 0xd8 && body[2] == 0xff:
		return "image/jpeg"
	case len(body) >= 8 && bytes.Equal(body[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return "image/png"
	case len(body) >= 6 && (string(body[:6]) == "GIF87a" || string(body[:6]) == "GIF89a"):
		return "image/gif"
	case len(body) >= 12 && string(body[:4]) == "RIFF" && string(body[8:12]) == "WEBP":
		return "image/webp"
	case len(body) >= 4 && body[0] == 0 && body[1] == 0 && (body[2] == 1 || body[2] == 2) && body[3] == 0:
		return "image/x-icon"
	case len(body) >= 2 && body[0] == 'B' && body[1] == 'M':
		return "image/bmp"
	}
	head := strings.ToLower(string(body[:min(len(body), 512)]))
	if strings.Contains(head, "<svg") {
		return "image/svg+xml"
	}
	return ""
}

func imageExt(contentType string) string {
	switch contentType {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/x-icon", "image/vnd.microsoft.icon":
		return ".ico"
	case "image/svg+xml":
		return ".svg"
	case "image/bmp":
		return ".bmp"
	case "image/avif":
		return ".avif"
	}
	return ""
}

// resolveImageType prefers magic bytes, then a declared image/* type.
func resolveImageType(body []byte, declared string) string {
	if sniffed := sniffImageType(body); sniffed != "" {
		return sniffed
	}
	if strings.HasPrefix(declared, "image/") && imageExt(declared) != "" {
		return declared
	}
	return ""
}

func writeFileAtomic(path string, body []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readMediaMeta(path string) (mediaMeta, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return mediaMeta{}, false
	}
	var meta mediaMeta
	if json.Unmarshal(raw, &meta) != nil || meta.File == "" {
		return mediaMeta{}, false
	}
	return meta, true
}

func writeMediaMeta(path string, meta mediaMeta) {
	raw, err := json.Marshal(meta)
	if err == nil {
		_ = writeFileAtomic(path, raw)
	}
}

func serveCachedImage(w http.ResponseWriter, r *http.Request, dir string, meta mediaMeta, cacheControl string, stale bool) bool {
	// meta.File is a bare filename we generated; refuse anything else.
	if meta.File != filepath.Base(meta.File) {
		return false
	}
	path := filepath.Join(dir, meta.File)
	body, err := os.ReadFile(path)
	if err != nil || len(body) == 0 {
		return false
	}
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	w.Header().Set("Content-Type", meta.ContentType)
	// Cached images are upstream-controlled bytes served from the
	// panel origin: an SVG favicon/wallpaper must never execute
	// script here when navigated to directly. nosniff stops a
	// mislabeled payload being reinterpreted as HTML.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", cacheControl)
	if stale {
		w.Header().Set("X-Leopanel-Stale", "1")
	}
	if meta.Title != "" {
		w.Header().Set("X-Wallpaper-Title", meta.Title)
	}
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	return true
}

// --- wallpaper ---

func (s *Server) wallpaperDir() string {
	return filepath.Join(s.st.DataDir(), "wallpaper")
}

func wallpaperStale(cfg wallpaperConfig, meta mediaMeta, now time.Time) bool {
	if meta.Source != cfg.Source {
		return true
	}
	if cfg.Source == "custom" && meta.SourceURL != cfg.URL {
		return true
	}
	fetched, err := time.Parse(time.RFC3339, meta.FetchedAt)
	if err != nil {
		return true
	}
	switch cfg.Refresh {
	case "open":
		return true
	case "hourly":
		return now.Sub(fetched) >= time.Hour
	default: // daily: new calendar day (local) or >24h
		f := fetched.In(now.Location())
		return f.Year() != now.Year() || f.YearDay() != now.YearDay() ||
			now.Sub(fetched) >= 24*time.Hour
	}
}

type bingResponse struct {
	Images []struct {
		URL       string `json:"url"`
		URLBase   string `json:"urlbase"`
		Copyright string `json:"copyright"`
		Title     string `json:"title"`
	} `json:"images"`
}

func (s *Server) fetchWallpaper(ctx context.Context, cfg wallpaperConfig) (mediaMeta, error) {
	imageURL := cfg.URL
	title, copyright := "", ""
	switch cfg.Source {
	case "bing":
		base := s.bingBaseURL
		if base == "" {
			base = "https://cn.bing.com"
		}
		raw, _, _, err := fetchBytes(ctx, s.mediaHTTPClient(),
			strings.TrimRight(base, "/")+"/HPImageArchive.aspx?format=js&idx=0&n=1&mkt=zh-CN",
			256<<10, "application/json")
		if err != nil {
			return mediaMeta{}, fmt.Errorf("获取必应每日一图失败: %w", err)
		}
		var parsed bingResponse
		if json.Unmarshal(raw, &parsed) != nil || len(parsed.Images) == 0 {
			return mediaMeta{}, errors.New("必应每日一图响应无图片")
		}
		img := parsed.Images[0]
		title, copyright = img.Title, img.Copyright
		imageURL = img.URL
		if strings.HasPrefix(imageURL, "/") {
			imageURL = strings.TrimRight(base, "/") + imageURL
		}
	case "random":
		imageURL = s.randomImageURL
		if imageURL == "" {
			imageURL = "https://picsum.photos/1920/1080"
		}
		title = "随机壁纸（Picsum）"
	case "custom":
		// imageURL already cfg.URL
	default:
		return mediaMeta{}, errors.New("壁纸来源无效")
	}

	body, finalURL, declared, err := fetchBytes(ctx, s.mediaHTTPClient(), imageURL,
		maxWallpaperBytes, "image/*")
	if err != nil {
		return mediaMeta{}, err
	}
	ct := resolveImageType(body, declared)
	// SVG is not a wallpaper format here (script-bearing, scales poorly).
	if ct == "" || ct == "image/svg+xml" || ct == "image/x-icon" {
		return mediaMeta{}, errors.New("壁纸地址返回的不是图片")
	}
	dir := s.wallpaperDir()
	file := "current" + imageExt(ct)
	if err := writeFileAtomic(filepath.Join(dir, file), body); err != nil {
		return mediaMeta{}, err
	}
	// Remove a previous cache file with a different extension.
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "current.") && e.Name() != file {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	meta := mediaMeta{
		Source: cfg.Source, SourceURL: cfg.URL, Title: title, Copyright: copyright,
		ContentType: ct, File: file, FetchedAt: s.now().UTC().Format(time.RFC3339),
	}
	if cfg.Source != "custom" {
		meta.SourceURL = finalURL
	}
	writeMediaMeta(filepath.Join(dir, "meta.json"), meta)
	return meta, nil
}

// handleWallpaper serves the current background image. Fetch failures fall
// back to the last cached image (any source) so the panel never blanks.
func (s *Server) handleWallpaper(w http.ResponseWriter, r *http.Request) {
	cfg := s.wallpaperConfig()
	if cfg.Source == "off" {
		writeError(w, http.StatusNotFound, "wallpaper_off")
		return
	}
	dir := s.wallpaperDir()
	metaPath := filepath.Join(dir, "meta.json")

	for {
		meta, haveCache := readMediaMeta(metaPath)
		if haveCache && !wallpaperStale(cfg, meta, s.now()) {
			if serveCachedImage(w, r, dir, meta, "private, max-age=3600, stale-while-revalidate=86400", false) {
				return
			}
			haveCache = false
		}
		flight, leader := s.mediaFlight("wallpaper")
		if !leader {
			select {
			case <-flight:
				// Leader fetched; if the cache is still stale for
				// this config (refresh=open), serve what it got
				// instead of fetching again in a loop.
				if meta, ok := readMediaMeta(metaPath); ok &&
					serveCachedImage(w, r, dir, meta, "private, max-age=300", false) {
					return
				}
				continue
			case <-r.Context().Done():
				return
			}
		}
		fetchCtx, cancel := context.WithTimeout(
			context.WithoutCancel(r.Context()), 30*time.Second)
		fresh, err := s.fetchWallpaper(fetchCtx, cfg)
		cancel()
		s.finishMediaFlight("wallpaper", flight)
		if err != nil {
			if haveCache && serveCachedImage(w, r, dir, meta, "private, max-age=300", true) {
				return
			}
			writeError(w, http.StatusBadGateway, "壁纸获取失败: "+err.Error())
			return
		}
		cacheControl := "private, max-age=3600, stale-while-revalidate=86400"
		if cfg.Refresh == "open" {
			cacheControl = "private, no-cache"
		}
		if !serveCachedImage(w, r, dir, fresh, cacheControl, false) {
			writeError(w, http.StatusInternalServerError, "壁纸缓存读取失败")
		}
		return
	}
}

// --- site icons ---

func (s *Server) iconsDir() string {
	return filepath.Join(s.st.DataDir(), "icons")
}

// iconCacheKey hashes the normalized target URL (query/fragment dropped, so
// the same service page shares one cached icon).
func iconCacheKey(u *url.URL) string {
	normalized := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) +
		strings.TrimSuffix(u.EscapedPath(), "/")
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:16])
}

var (
	linkTagPattern = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	attrPattern    = regexp.MustCompile(`(?is)([a-zA-Z-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
)

type iconCandidate struct {
	URL   string
	Score int
}

// discoverIconCandidates parses <link rel="icon"> tags (largest declared
// size wins, apple-touch-icon preferred) and appends conventional paths.
func discoverIconCandidates(pageURL *url.URL, html []byte) []iconCandidate {
	var out []iconCandidate
	seen := map[string]bool{}
	add := func(raw string, score int) {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(strings.ToLower(raw), "data:") {
			return
		}
		ref, err := url.Parse(raw)
		if err != nil {
			return
		}
		abs := pageURL.ResolveReference(ref)
		if validateFetchURL(abs) != nil {
			return
		}
		key := abs.String()
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, iconCandidate{URL: key, Score: score})
	}

	for _, tag := range linkTagPattern.FindAll(html, -1) {
		attrs := map[string]string{}
		for _, m := range attrPattern.FindAllSubmatch(tag, -1) {
			value := string(m[2])
			if value == "" {
				value = string(m[3])
			}
			if value == "" {
				value = string(m[4])
			}
			attrs[strings.ToLower(string(m[1]))] = value
		}
		rel := strings.ToLower(attrs["rel"])
		if !strings.Contains(rel, "icon") {
			continue
		}
		score := 0
		if strings.Contains(rel, "apple-touch-icon") {
			score += 1000
		}
		if strings.Contains(rel, "mask-icon") {
			score -= 500
		}
		// sizes="192x192" / "any" (SVG scales to everything).
		sizes := strings.ToLower(attrs["sizes"])
		if sizes == "any" {
			score += 512
		} else if parts := strings.Split(sizes, "x"); len(parts) == 2 {
			if n, err := strconv.Atoi(strings.TrimSpace(parts[0])); err == nil {
				score += n
			}
		}
		if strings.Contains(strings.ToLower(attrs["type"]), "svg") {
			score += 256
		}
		add(attrs["href"], score)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	// Cap candidates: a page declaring hundreds of icons must not
	// turn one icon request into hundreds of upstream fetches.
	const maxIconCandidates = 8
	if len(out) > maxIconCandidates {
		out = out[:maxIconCandidates]
	}

	origin := &url.URL{Scheme: pageURL.Scheme, Host: pageURL.Host}
	for _, path := range []string{"/apple-touch-icon.png", "/favicon.png", "/favicon.ico"} {
		if len(out) >= maxIconCandidates {
			break
		}
		add(origin.ResolveReference(&url.URL{Path: path}).String(), -1000)
	}
	return out
}

func (s *Server) fetchSiteIcon(ctx context.Context, target *url.URL) (mediaMeta, error) {
	client := s.iconHTTPClient()
	var candidates []iconCandidate
	// The target may itself be an image URL (label-configured icon).
	if ext := strings.ToLower(filepath.Ext(target.Path)); ext == ".png" || ext == ".ico" ||
		ext == ".jpg" || ext == ".jpeg" || ext == ".svg" || ext == ".webp" || ext == ".gif" {
		candidates = append(candidates, iconCandidate{URL: target.String(), Score: 10000})
	}
	html, finalURL, declared, err := fetchBytes(ctx, client, target.String(),
		maxHTMLBytes, "text/html,application/xhtml+xml")
	if err == nil {
		if strings.HasPrefix(declared, "image/") || sniffImageType(html) != "" {
			candidates = append(candidates, iconCandidate{URL: finalURL, Score: 9000})
		} else {
			pageURL := target
			if parsed, perr := url.Parse(finalURL); perr == nil {
				pageURL = parsed
			}
			candidates = append(candidates, discoverIconCandidates(pageURL, html)...)
		}
	} else {
		// Page itself unreachable: conventional paths may still answer.
		origin := &url.URL{Scheme: target.Scheme, Host: target.Host}
		for _, path := range []string{"/apple-touch-icon.png", "/favicon.png", "/favicon.ico"} {
			candidates = append(candidates,
				iconCandidate{URL: origin.ResolveReference(&url.URL{Path: path}).String()})
		}
	}

	if len(candidates) > 8 {
		candidates = candidates[:8]
	}
	var lastErr error
	for _, cand := range candidates {
		body, _, declared, ferr := fetchBytes(ctx, client, cand.URL, maxIconBytes, "image/*")
		if ferr != nil {
			lastErr = ferr
			continue
		}
		ct := resolveImageType(body, declared)
		if ct == "" {
			lastErr = errors.New("候选图标不是图片")
			continue
		}
		key := iconCacheKey(target)
		file := key + imageExt(ct)
		dir := s.iconsDir()
		if err := writeFileAtomic(filepath.Join(dir, file), body); err != nil {
			return mediaMeta{}, err
		}
		if entries, err := os.ReadDir(dir); err == nil {
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), key+".") && e.Name() != file &&
					!strings.HasSuffix(e.Name(), ".json") {
					_ = os.Remove(filepath.Join(dir, e.Name()))
				}
			}
		}
		meta := mediaMeta{
			Source: "site-icon", SourceURL: cand.URL, ContentType: ct, File: file,
			FetchedAt: s.now().UTC().Format(time.RFC3339),
		}
		writeMediaMeta(filepath.Join(dir, key+".json"), meta)
		s.pruneSiteIconCache()
		return meta, nil
	}
	if lastErr == nil {
		lastErr = errors.New("未找到站点图标")
	}
	return mediaMeta{}, lastErr
}

// mediaFlight joins or starts a per-key fetch flight. It returns
// (flight, true) for the leader, which must call finishMediaFlight;
// followers get (flight, false) and wait on the channel. This keeps
// mediaMu for cache bookkeeping only — never held across network I/O,
// so one slow icon fetch cannot block every other media request.
func (s *Server) mediaFlight(key string) (chan struct{}, bool) {
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	if s.mediaFlights == nil {
		s.mediaFlights = map[string]chan struct{}{}
	}
	if flight, ok := s.mediaFlights[key]; ok {
		return flight, false
	}
	flight := make(chan struct{})
	s.mediaFlights[key] = flight
	return flight, true
}

func (s *Server) finishMediaFlight(key string, flight chan struct{}) {
	s.mediaMu.Lock()
	if s.mediaFlights[key] == flight {
		delete(s.mediaFlights, key)
	}
	s.mediaMu.Unlock()
	close(flight)
}

// siteIcon resolves (cache-first) the icon for target. force bypasses the
// TTL. Failures fall back to a stale cache; repeated failures are
// negative-cached briefly so a dead service is not hammered per card.
func (s *Server) siteIcon(ctx context.Context, target *url.URL, force bool) (mediaMeta, bool, error) {
	key := iconCacheKey(target)
	dir := s.iconsDir()
	metaPath := filepath.Join(dir, key+".json")

	for {
		s.mediaMu.Lock()
		meta, haveCache := readMediaMeta(metaPath)
		if haveCache && !force {
			if fetched, err := time.Parse(time.RFC3339, meta.FetchedAt); err == nil &&
				s.now().Sub(fetched) < iconCacheTTL {
				s.mediaMu.Unlock()
				touchCacheFile(metaPath, s.now())
				return meta, false, nil
			}
		}
		if !force {
			if failedAt, ok := s.iconFailures[key]; ok && s.now().Sub(failedAt) < iconFailTTL {
				s.mediaMu.Unlock()
				if haveCache {
					return meta, true, nil
				}
				return mediaMeta{}, false, errors.New("站点图标获取失败（稍后重试）")
			}
		}
		s.mediaMu.Unlock()

		flight, leader := s.mediaFlight("icon:" + key)
		if !leader {
			select {
			case <-flight:
				force = false // leader refreshed (or failed): re-check cache
				continue
			case <-ctx.Done():
				return mediaMeta{}, false, ctx.Err()
			}
		}
		// Leader: fetch without holding mediaMu, detached from this
		// caller's cancellation so followers still get a verdict.
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		fresh, err := s.fetchSiteIcon(fetchCtx, target)
		cancelled := fetchCtx.Err() == context.Canceled
		cancel()
		s.mediaMu.Lock()
		if err != nil && !cancelled {
			if s.iconFailures == nil {
				s.iconFailures = map[string]time.Time{}
			}
			// Bound the negative cache: expired entries go first,
			// then the oldest, so distinct dead URLs cannot grow
			// the map without limit. Caller holds mediaMu.
			if len(s.iconFailures) >= 1024 {
				cutoff := s.now().Add(-iconFailTTL)
				for k, at := range s.iconFailures {
					if at.Before(cutoff) {
						delete(s.iconFailures, k)
					}
				}
				for len(s.iconFailures) >= 1024 {
					oldestKey, oldestAt := "", time.Time{}
					for k, at := range s.iconFailures {
						if oldestKey == "" || at.Before(oldestAt) {
							oldestKey, oldestAt = k, at
						}
					}
					delete(s.iconFailures, oldestKey)
				}
			}
			s.iconFailures[key] = s.now()
		}
		if err == nil {
			delete(s.iconFailures, key)
		}
		s.mediaMu.Unlock()
		s.finishMediaFlight("icon:"+key, flight)
		if err != nil {
			if haveCache {
				return meta, true, nil
			}
			return mediaMeta{}, false, err
		}
		return fresh, false, nil
	}
}

// handleSiteIcon: GET /api/site-icon?url=<site> serves the cached/fetched
// favicon image. Frontend <img> falls back to emoji/initial on 404.
func (s *Server) handleSiteIcon(w http.ResponseWriter, r *http.Request) {
	target, err := parseFetchURL(r.URL.Query().Get("url"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	meta, stale, err := s.siteIcon(r.Context(), target, r.URL.Query().Get("refresh") == "1")
	if err != nil {
		writeError(w, http.StatusNotFound, "站点图标获取失败: "+err.Error())
		return
	}
	if !serveCachedImage(w, r, s.iconsDir(), meta, "private, max-age=86400, stale-while-revalidate=604800", stale) {
		writeError(w, http.StatusNotFound, "站点图标缓存读取失败")
	}
}

// handleFetchSiteIcon: POST /api/site-icon/fetch {url} forces a refresh and
// returns the stable icon URL the card editor stores in the icon field.
func (s *Server) handleFetchSiteIcon(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	target, err := parseFetchURL(req.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	meta, stale, err := s.siteIcon(r.Context(), target, true)
	if err != nil {
		writeError(w, http.StatusBadGateway, "站点图标获取失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"iconUrl":     "/api/site-icon?url=" + url.QueryEscape(target.String()),
		"sourceUrl":   meta.SourceURL,
		"contentType": meta.ContentType,
		"stale":       stale,
	})
}
