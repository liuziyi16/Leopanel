package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/liuziyi16/leopanel/internal/widgets"
)

// GET /api/media/detail?sourceId=&nativeId=&kind=&title=&...
// Read-only (GET) so read-only tokens / MCP read tools can use it.
// The server only fetches fixed per-source endpoints derived from
// sourceId+nativeId; caller-supplied poster/url values are display
// fallbacks, validated against same-origin / known-host rules and
// never fetched.

var mediaNativeIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{0,64}$`)

var mediaDetailURLHosts = map[string]bool{
	"v.qq.com": true, "www.bilibili.com": true, "www.iqiyi.com": true,
	"www.mgtv.com": true, "www.miguvideo.com": true,
	"tv.cctv.com": true, "bgm.tv": true, "www.themoviedb.org": true,
}

func validateMediaDetailRequest(req *widgets.MediaDetailRequest) error {
	req.SourceID = strings.TrimSpace(req.SourceID)
	req.NativeID = strings.TrimSpace(req.NativeID)
	req.Title = strings.TrimSpace(req.Title)
	if !widgets.ValidMediaSourceID(req.SourceID) {
		return errors.New("sourceId 无效")
	}
	if req.Title == "" || len([]rune(req.Title)) > 200 {
		return errors.New("title 必填且不超过 200 字")
	}
	if req.Kind != "movies" && req.Kind != "tv" && req.Kind != "variety" {
		return errors.New("kind 必须是 movies/tv/variety")
	}
	if !mediaNativeIDRe.MatchString(req.NativeID) {
		return errors.New("nativeId 无效")
	}
	if req.Year != "" {
		if len(req.Year) != 4 {
			return errors.New("year 无效")
		}
		if _, err := strconv.Atoi(req.Year); err != nil {
			return errors.New("year 无效")
		}
	}
	if req.Rating < 0 || req.Rating > 10 || req.VoteCount < 0 {
		return errors.New("rating/voteCount 无效")
	}
	if req.PosterURL != "" && !strings.HasPrefix(req.PosterURL, "/api/media/poster?") {
		req.PosterURL = ""
	}
	if req.URL != "" {
		u, err := url.Parse(req.URL)
		if err != nil || u.Scheme != "https" || !mediaDetailURLHosts[u.Host] {
			req.URL = ""
		}
	}
	if len(req.Genres) > 8 {
		req.Genres = req.Genres[:8]
	}
	if len([]rune(req.Overview)) > 1200 {
		req.Overview = string([]rune(req.Overview)[:1200])
	}
	if len([]rune(req.EpisodeInfo)) > 80 {
		req.EpisodeInfo = string([]rune(req.EpisodeInfo)[:80])
	}
	return nil
}

// mediaDetailCache: 24h for resolved details, 10min when the note
// says upstream was unavailable (transient failures retry sooner).
// Bounded FIFO; key includes a hashed config fingerprint so TMDB /
// proxy changes take effect immediately.
type mediaDetailCacheEntry struct {
	detail  widgets.MediaDetail
	expires time.Time
}

var mediaDetailCache = struct {
	sync.Mutex
	entries map[string]mediaDetailCacheEntry
	order   []string
}{entries: map[string]mediaDetailCacheEntry{}}

const mediaDetailCacheMax = 256

func (s *Server) mediaDetailFingerprint() string {
	cfg, _ := s.tmdbConfig()
	route := func(category string) string {
		if u := s.proxyFor(category); u != nil {
			return u.String()
		}
		return ""
	}
	raw := cfg.Key + "|" + cfg.BaseURL + "|" + cfg.ProxyURL +
		"|cn=" + route("media-cn") + "|bgm=" + route("media-bangumi")
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:8])
}

func (s *Server) mediaDetail(ctx context.Context, req widgets.MediaDetailRequest) (widgets.MediaDetail, error) {
	if err := validateMediaDetailRequest(&req); err != nil {
		return widgets.MediaDetail{}, err
	}
	keyRaw, _ := json.Marshal(req)
	key := s.mediaDetailFingerprint() + "|" + string(keyRaw)

	mediaDetailCache.Lock()
	if entry, ok := mediaDetailCache.entries[key]; ok && time.Now().Before(entry.expires) {
		mediaDetailCache.Unlock()
		return entry.detail, nil
	}
	mediaDetailCache.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	detail, err := widgets.FetchMediaDetail(ctx, s.widgetDeps(), req)
	if err != nil {
		return widgets.MediaDetail{}, err
	}

	ttl := 24 * time.Hour
	if strings.Contains(detail.Note, "暂不可用") {
		ttl = 10 * time.Minute
	}
	mediaDetailCache.Lock()
	if _, exists := mediaDetailCache.entries[key]; !exists {
		mediaDetailCache.order = append(mediaDetailCache.order, key)
	}
	mediaDetailCache.entries[key] = mediaDetailCacheEntry{
		detail: detail, expires: time.Now().Add(ttl),
	}
	for len(mediaDetailCache.order) > mediaDetailCacheMax {
		oldest := mediaDetailCache.order[0]
		mediaDetailCache.order = mediaDetailCache.order[1:]
		delete(mediaDetailCache.entries, oldest)
	}
	mediaDetailCache.Unlock()
	return detail, nil
}

func (s *Server) handleMediaDetail(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rating, _ := strconv.ParseFloat(q.Get("rating"), 64)
	voteCount, _ := strconv.Atoi(q.Get("voteCount"))
	var genres []string
	if g := strings.TrimSpace(q.Get("genres")); g != "" {
		genres = strings.Split(g, ",")
	}
	req := widgets.MediaDetailRequest{
		SourceID:    q.Get("sourceId"),
		Source:      q.Get("source"),
		NativeID:    q.Get("nativeId"),
		Kind:        q.Get("kind"),
		Title:       q.Get("title"),
		Year:        q.Get("year"),
		Rating:      rating,
		VoteCount:   voteCount,
		PosterURL:   q.Get("posterUrl"),
		URL:         q.Get("url"),
		Overview:    q.Get("overview"),
		Genres:      genres,
		EpisodeInfo: q.Get("episodeInfo"),
	}
	detail, err := s.mediaDetail(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}
