package widgets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// --- media-recommendations （影视推荐）---
//
// Recent high-rated / popular movies, TV series and variety shows from
// TMDB discover, three tabs on the card. Data is cached per calendar
// day (plus language/limit/key fingerprint): the widget polls daily
// and a manual refresh re-checks the cache, so TMDB sees at most one
// round of three requests per day per configuration. A failed round
// is not cached (refresh retries) and falls back to the previous
// day's data marked stale when available.
//
// The TMDB key is user-supplied (settings, encrypted at rest, never
// echoed) and reaches this package only through Deps.TMDBKey. Both
// credential shapes work: a v3 API key (api_key query) and a v4 Read
// Access Token (JWT, Authorization: Bearer).
//
// No-key fallback was evaluated and deliberately not implemented:
// Trakt requires a registered client_id (and app creation is now a
// paid VIP feature), TVmaze is keyless but TV-only with no movie /
// variety split, and Douban has no official public API (unofficial
// endpoints are fragile and against its ToS). Without a key the card
// shows a configure-me prompt instead of half a catalog.
//
// Variety shows have no TMDB media type: they are TV discover with
// genres Reality (10764) | Talk (10767). Chinese variety coverage in
// TMDB is thinner than movies/series, so the variety tab may skew
// international — a data limitation, noted on the card.

const (
	defaultTMDBBaseURL = "https://api.themoviedb.org/3"
	tmdbWebBase        = "https://www.themoviedb.org"
)

type mediaItem struct {
	ID        int64   `json:"id"`
	Title     string  `json:"title"`
	Year      string  `json:"year"`
	Rating    float64 `json:"rating"`
	VoteCount int     `json:"voteCount"`
	PosterURL string  `json:"posterUrl"`
	URL       string  `json:"url"`
}

type mediaData struct {
	Configured bool        `json:"configured"`
	Note       string      `json:"note,omitempty"`
	Stale      bool        `json:"stale,omitempty"`
	FetchedAt  string      `json:"fetchedAt,omitempty"`
	Movies     []mediaItem `json:"movies"`
	TV         []mediaItem `json:"tv"`
	Variety    []mediaItem `json:"variety"`
}

// CacheTTLSeconds implements cacheTTLer: only a fresh, configured
// payload earns the daily cache; prompts/stale data retry soon (the
// user may be about to paste a key in settings).
func (d mediaData) CacheTTLSeconds() int {
	if !d.Configured || d.Stale {
		return 60
	}
	return 86400
}

func emptyMediaData() mediaData {
	return mediaData{Movies: []mediaItem{}, TV: []mediaItem{}, Variety: []mediaItem{}}
}

// mediaFetcher holds the daily cache. One instance per widget
// definition (i.e. per engine), shared by all placed instances.
type mediaFetcher struct {
	mu       sync.Mutex
	cacheKey string
	data     mediaData
	hasData  bool
}

func mediaRecommendationsWidget() *Widget {
	f := &mediaFetcher{}
	return &Widget{
		ID:          "media-recommendations",
		Name:        "影视推荐",
		Description: "近期热门高分电影 / 电视剧 / 综艺（TMDB，每日更新）。需在设置里填写 TMDB API Key。",
		RefreshSec:  86400,
		DefaultSize: "2x2",
		ParamsSchema: []ParamSchema{
			{Key: "language", Label: "语言（如 zh-CN）", Type: "text", Default: "zh-CN"},
			{Key: "limit", Label: "每类条数（6–20）", Type: "number", Default: 12},
		},
		Fetch:         f.fetch,
		ErrorCacheSec: 300,
	}
}

func (f *mediaFetcher) fetch(ctx context.Context, deps *Deps, params map[string]any) (any, error) {
	language := paramString(params, "language")
	if language == "" {
		language = "zh-CN"
	}
	limit := paramInt(params, "limit", 12)
	if limit < 6 {
		limit = 6
	}
	if limit > 20 {
		limit = 20
	}
	cfg := TMDBConfig{BaseURL: deps.TMDBBaseURL}
	if deps.TMDBConfig != nil {
		c, err := deps.TMDBConfig()
		if err != nil {
			data := emptyMediaData()
			data.Note = err.Error()
			return data, nil
		}
		cfg = c
	} else if deps.TMDBKey != nil {
		k, err := deps.TMDBKey()
		if err != nil {
			data := emptyMediaData()
			data.Note = err.Error()
			return data, nil
		}
		cfg.Key = k
	}
	cfg.Key = strings.TrimSpace(cfg.Key)
	if cfg.Key == "" {
		data := emptyMediaData()
		data.Note = "未配置 TMDB API Key：在「设置 → 服务集成 → 影视推荐」填写后显示近期热门高分影视（key 免费申请，加密存储不回显）。"
		return data, nil
	}
	base, err := NormalizeTMDBBaseURL(cfg.BaseURL)
	if err != nil {
		data := emptyMediaData()
		data.Note = err.Error() + "，请在「设置 → 服务集成 → 影视推荐」检查 API 地址。"
		return data, nil
	}
	if base == "" {
		base = defaultTMDBBaseURL
	}
	cfg.BaseURL = base

	now := deps.now()
	// Fingerprint covers key + base + proxy so changing any of them
	// busts the daily cache immediately (proxy hashed, never logged).
	sum := sha256.Sum256([]byte(cfg.Key + "|" + cfg.BaseURL + "|" + cfg.ImageBaseURL + "|" + cfg.ProxyURL))
	cacheKey := now.Format("2006-01-02") + "|" + language + "|" +
		strconv.Itoa(limit) + "|" + hex.EncodeToString(sum[:6])

	f.mu.Lock()
	if f.hasData && f.cacheKey == cacheKey {
		data := f.data
		f.mu.Unlock()
		return data, nil
	}
	prev, hadPrev := f.data, f.hasData
	f.mu.Unlock()

	data, err := fetchTMDB(ctx, deps, cfg, language, limit, now)
	if err != nil {
		if hadPrev && prev.Configured {
			prev.Stale = true
			prev.Note = "TMDB 拉取失败，显示上次数据：" + err.Error()
			return prev, nil
		}
		return nil, err
	}
	f.mu.Lock()
	f.cacheKey = cacheKey
	f.data = data
	f.hasData = true
	f.mu.Unlock()
	return data, nil
}

type tmdbResult struct {
	ID           int64   `json:"id"`
	Title        string  `json:"title"` // movie
	Name         string  `json:"name"`  // tv
	ReleaseDate  string  `json:"release_date"`
	FirstAirDate string  `json:"first_air_date"`
	VoteAverage  float64 `json:"vote_average"`
	VoteCount    int     `json:"vote_count"`
	Popularity   float64 `json:"popularity"`
	PosterPath   string  `json:"poster_path"`
}

func fetchTMDB(ctx context.Context, deps *Deps, cfg TMDBConfig, language string, limit int, now time.Time) (mediaData, error) {
	base := strings.TrimSuffix(cfg.BaseURL, "/")
	if base == "" {
		base = defaultTMDBBaseURL
	}
	day := func(d time.Time) string { return d.Format("2006-01-02") }
	common := url.Values{}
	common.Set("language", language)
	common.Set("sort_by", "popularity.desc")
	common.Set("include_adult", "false")
	common.Set("page", "1")

	movieQ := cloneValues(common)
	movieQ.Set("primary_release_date.gte", day(now.AddDate(0, -6, 0)))
	movieQ.Set("primary_release_date.lte", day(now))
	movieQ.Set("vote_average.gte", "6.5")
	movieQ.Set("vote_count.gte", "50")

	tvQ := cloneValues(common)
	tvQ.Set("first_air_date.gte", day(now.AddDate(-1, 0, 0)))
	tvQ.Set("first_air_date.lte", day(now))
	tvQ.Set("vote_average.gte", "6.5")
	tvQ.Set("vote_count.gte", "30")
	// Keep variety/news out of the series tab.
	tvQ.Set("without_genres", "10764,10767,10763")

	varietyQ := cloneValues(common)
	varietyQ.Set("with_genres", "10764|10767") // Reality | Talk
	varietyQ.Set("first_air_date.gte", day(now.AddDate(-2, 0, 0)))
	varietyQ.Set("first_air_date.lte", day(now))
	varietyQ.Set("vote_count.gte", "10")

	type job struct {
		path  string
		query url.Values
		kind  string // movie | tv (web URL + title field)
	}
	jobs := []job{
		{"/discover/movie", movieQ, "movie"},
		{"/discover/tv", tvQ, "tv"},
		{"/discover/tv", varietyQ, "tv"},
	}
	results := make([][]mediaItem, len(jobs))
	errs := make([]error, len(jobs))
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Add(1)
		go func(i int, j job) {
			defer wg.Done()
			items, err := tmdbDiscover(ctx, deps, cfg, base, j.path, j.query, j.kind, limit)
			results[i] = items
			errs[i] = err
		}(i, j)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return mediaData{}, err
		}
	}
	data := emptyMediaData()
	data.Configured = true
	data.FetchedAt = now.UTC().Format(time.RFC3339)
	data.Movies = results[0]
	data.TV = results[1]
	data.Variety = results[2]
	return data, nil
}

func cloneValues(v url.Values) url.Values {
	out := url.Values{}
	for k, vals := range v {
		out[k] = append([]string{}, vals...)
	}
	return out
}

func tmdbDiscover(ctx context.Context, deps *Deps, cfg TMDBConfig, base, path string,
	query url.Values, kind string, limit int) ([]mediaItem, error) {
	key := cfg.Key
	q := cloneValues(query)
	headers := map[string]string{"Accept": "application/json"}
	if strings.Count(key, ".") == 2 {
		// v4 Read Access Token (JWT): Bearer auth, never in the URL.
		headers["Authorization"] = "Bearer " + key
	} else {
		q.Set("api_key", key)
	}
	rawURL := base + path + "?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("TMDB 请求构造失败")
	}
	req.Header.Set("User-Agent", "Leopanel/0.1")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := deps.TMDBHTTPClient
	if client == nil {
		c, err := NewTMDBHTTPClient(cfg.ProxyURL)
		if err != nil {
			return nil, err
		}
		client = c
	}
	resp, err := client.Do(req)
	if err != nil {
		// Never surface the URL: it may carry the api_key.
		if cfg.ProxyURL != "" {
			return nil, fmt.Errorf("TMDB 连接失败（经代理 %s 不可达或超时）", RedactedProxy(cfg.ProxyURL))
		}
		return nil, fmt.Errorf("TMDB 连接失败（网络不可达或超时；可在设置里换 API 地址或填代理）")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil, fmt.Errorf("TMDB API Key 无效或无权限，请在设置中检查")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil, fmt.Errorf("TMDB 返回 %d", resp.StatusCode)
	}
	var payload struct {
		Results []tmdbResult `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("TMDB 响应不是合法 JSON")
	}
	// Popularity order is TMDB's; keep it, just drop poster-less noise
	// only when we have plenty (a posterless card still beats empty).
	items := []mediaItem{}
	for _, r := range payload.Results {
		title := r.Title
		date := r.ReleaseDate
		if kind == "tv" {
			title = r.Name
			date = r.FirstAirDate
		}
		if title == "" {
			continue
		}
		year := ""
		if len(date) >= 4 {
			year = date[:4]
		}
		// Posters go through the Leopanel server proxy (same TMDB
		// proxy config), never browser-direct to image.tmdb.org:
		// the CDN is unreachable from some networks even when the
		// API works via api.tmdb.org/proxy.
		poster := ""
		if ValidTMDBPosterPath(r.PosterPath) {
			poster = "/api/media/poster?size=w342&path=" + url.QueryEscape(r.PosterPath)
		}
		items = append(items, mediaItem{
			ID: r.ID, Title: title, Year: year,
			Rating:    round1(r.VoteAverage),
			VoteCount: r.VoteCount,
			PosterURL: poster,
			URL:       fmt.Sprintf("%s/%s/%d", tmdbWebBase, kind, r.ID),
		})
	}
	if len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

func round1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10
}
