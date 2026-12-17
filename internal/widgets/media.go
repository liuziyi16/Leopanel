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
// Recent popular movies, TV series and variety shows, three tabs on
// the card, from multiple sources merged into a 聚合 view with a
// per-source switcher: keyless domestic platforms （腾讯视频 /
// 哔哩哔哩 / 爱奇艺 / 芒果TV / 咪咕 / CCTV, see media_sources.go),
// Bangumi 每日放送 (TV tab), and TMDB discover when the user has
// configured a key (optional now — the card works without one).
// Sources fetch in parallel and fail independently; failed ones are
// named in the note. Data is cached per calendar day (plus
// language/limit/source-config fingerprint): the widget polls daily
// and a manual refresh re-checks the cache, so upstreams see at most
// one round per day per configuration. A round where every source
// fails is not cached (refresh retries) and falls back to the
// previous data marked stale when available.
//
// The TMDB key is user-supplied (settings, encrypted at rest, never
// echoed) and reaches this package only through Deps.TMDBKey. Both
// credential shapes work: a v3 API key (api_key query) and a v4 Read
// Access Token (JWT, Authorization: Bearer).
//
// TMDB variety shows have no media type: they are TV discover with
// genres Reality (10764) | Talk (10767); the domestic sources carry
// real variety channels, which covers Chinese variety better.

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
	// Source is the display label of the platform this item came
	// from （聚合视图里的角标）; IDs may collide across sources, so
	// frontend keys combine source+id+title.
	Source string `json:"source,omitempty"`
	// SourceID/NativeID/Kind identify the item for the detail
	// endpoint. NativeID is the platform's own album/season/subject
	// id (string: several platforms use non-numeric ids); Kind is
	// the widget tab the item was listed under
	// (movies|tv|variety), which also disambiguates TMDB movie vs
	// TV ids. Overview/Genres/EpisodeInfo carry whatever the list
	// payload already knew so the detail modal can render instantly
	// and degrade gracefully when a detail fetch fails.
	SourceID    string   `json:"sourceId,omitempty"`
	NativeID    string   `json:"nativeId,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	Overview    string   `json:"overview,omitempty"`
	Genres      []string `json:"genres,omitempty"`
	EpisodeInfo string   `json:"episodeInfo,omitempty"`
}

// mediaSource is one switchable source tab-set. The first entry in
// mediaData.Sources is always 聚合 (id "aggregate").
type mediaSource struct {
	ID      string      `json:"id"`
	Label   string      `json:"label"`
	Note    string      `json:"note,omitempty"`
	Movies  []mediaItem `json:"movies"`
	TV      []mediaItem `json:"tv"`
	Variety []mediaItem `json:"variety"`
}

type mediaData struct {
	Configured bool   `json:"configured"`
	Note       string `json:"note,omitempty"`
	Stale      bool   `json:"stale,omitempty"`
	FetchedAt  string `json:"fetchedAt,omitempty"`
	// Movies/TV/Variety mirror the aggregate for back-compat.
	Movies  []mediaItem   `json:"movies"`
	TV      []mediaItem   `json:"tv"`
	Variety []mediaItem   `json:"variety"`
	Sources []mediaSource `json:"sources,omitempty"`
}

// CacheTTLSeconds implements cacheTTLer: only a fresh, configured
// payload earns the daily cache; prompts/stale data retry soon (the
// user may be about to paste a key in settings).
func (d mediaData) CacheTTLSeconds() int {
	if !d.Configured || d.Stale {
		return 60
	}
	if strings.Contains(d.Note, "部分来源暂不可用") {
		return 300 // retry failed sources within the day
	}
	// NOT a day: the fetcher already caches per calendar day +
	// config fingerprint. An equal engine TTL stacks on top, so
	// yesterday's payload (or pre-config-edit sources) could serve
	// all day; 300s re-checks the fetcher cache cheaply.
	return 300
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
		Description: "近期热门电影 / 电视剧 / 综艺，多源聚合（腾讯/B站/爱奇艺/芒果/咪咕/CCTV/Bangumi，每日更新）；TMDB Key 可选，填了多一个来源。",
		RefreshSec:  300, // fetcher caches daily; see CacheTTLSeconds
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
	// TMDB is one optional source among many: config problems only
	// drop TMDB (named in the note), never the whole card.
	cfg := TMDBConfig{BaseURL: deps.TMDBBaseURL}
	var tmdbNote string
	if deps.TMDBConfig != nil {
		c, err := deps.TMDBConfig()
		if err != nil {
			tmdbNote = err.Error()
		} else {
			cfg = c
		}
	} else if deps.TMDBKey != nil {
		k, err := deps.TMDBKey()
		if err != nil {
			tmdbNote = err.Error()
		} else {
			cfg.Key = k
		}
	}
	cfg.Key = strings.TrimSpace(cfg.Key)
	tmdbConfigured := cfg.Key != ""
	if tmdbConfigured {
		base, err := NormalizeTMDBBaseURL(cfg.BaseURL)
		if err != nil {
			tmdbNote = err.Error() + "，请在「设置 → 服务集成 → 影视推荐」检查 API 地址。"
			tmdbConfigured = false
		} else {
			if base == "" {
				base = defaultTMDBBaseURL
			}
			cfg.BaseURL = base
		}
	}

	now := deps.now()
	// Fingerprint covers TMDB key/base/proxy, the media proxy routes
	// and source endpoint overrides so changing any of them busts
	// the daily cache immediately (secrets hashed, never logged).
	routeOf := func(category string) string {
		if deps.ProxyFor != nil {
			if u := deps.ProxyFor(category); u != nil {
				return u.String()
			}
		}
		return ""
	}
	fingerprint := cfg.Key + "|" + cfg.BaseURL + "|" + cfg.ImageBaseURL + "|" + cfg.ProxyURL +
		"|cn=" + routeOf("media-cn") + "|bgm=" + routeOf("media-bangumi")
	for _, def := range mediaSourceDefs {
		if override, present := deps.MediaSourceBases[def.id]; present {
			fingerprint += "|" + def.id + "=" + override
		}
	}
	sum := sha256.Sum256([]byte(fingerprint))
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

	// All sources in parallel; each fails independently.
	type tmdbOutcome struct {
		source mediaSource
		err    error
	}
	tmdbCh := make(chan tmdbOutcome, 1)
	if tmdbConfigured {
		go func() {
			movies, tv, variety, err := fetchTMDB(ctx, deps, cfg, language, limit, now)
			tmdbCh <- tmdbOutcome{mediaSource{
				ID: "tmdb", Label: "TMDB",
				Movies: nonNilItems(movies), TV: nonNilItems(tv), Variety: nonNilItems(variety),
			}, err}
		}()
	}
	keyless, failed := fetchKeylessSources(ctx, deps, limit, now)

	var sources []mediaSource
	var tmdbErr error
	if tmdbConfigured {
		out := <-tmdbCh
		if out.err != nil {
			tmdbErr = out.err
			failed = append([]string{"TMDB"}, failed...)
		} else {
			// TMDB entry shows whenever configured, even if a
			// category came back empty.
			sources = append(sources, out.source)
		}
	}
	sources = append(sources, keyless...)

	if len(sources) == 0 {
		// Nothing worked. Stale beats blank; a configured-but-
		// broken TMDB with no other source keeps the old error
		// surface (bad key message); otherwise an unconfigured
		// prompt naming the failures.
		if hadPrev && prev.Configured {
			prev.Stale = true
			prev.Note = "影视来源拉取失败，显示上次数据。"
			if len(failed) > 0 {
				prev.Note += "不可用：" + strings.Join(failed, "、")
			}
			return prev, nil
		}
		if tmdbErr != nil && len(failed) == 1 {
			return nil, tmdbErr
		}
		data := emptyMediaData()
		data.Note = "影视来源暂时都拉不到数据，稍后刷新重试。"
		if len(failed) > 0 {
			data.Note += "不可用：" + strings.Join(failed, "、") + "。"
		}
		if tmdbNote != "" {
			data.Note += tmdbNote
		} else if !tmdbConfigured {
			data.Note += "（国内源免配置；也可在设置里填 TMDB Key 增加一个来源。）"
		}
		return data, nil
	}

	data := emptyMediaData()
	data.Configured = true
	data.FetchedAt = now.UTC().Format(time.RFC3339)
	data.Movies = aggregateMediaLists(sources, func(s mediaSource) []mediaItem { return s.Movies }, limit)
	data.TV = aggregateMediaLists(sources, func(s mediaSource) []mediaItem { return s.TV }, limit)
	data.Variety = aggregateMediaLists(sources, func(s mediaSource) []mediaItem { return s.Variety }, limit)
	data.Sources = append([]mediaSource{{
		ID: "aggregate", Label: "聚合",
		Movies: data.Movies, TV: data.TV, Variety: data.Variety,
	}}, sources...)
	var notes []string
	if len(failed) > 0 {
		notes = append(notes, "部分来源暂不可用："+strings.Join(failed, "、"))
	}
	if tmdbErr != nil {
		notes = append(notes, tmdbErr.Error())
	} else if tmdbNote != "" {
		notes = append(notes, tmdbNote)
	}
	data.Note = strings.Join(notes, "；")
	f.mu.Lock()
	// Only a complete round earns the daily cache; a partial round
	// is kept as stale fallback but the next fetch retries the
	// failed sources (manual refresh must be able to recover them).
	if len(failed) == 0 {
		f.cacheKey = cacheKey
	} else {
		f.cacheKey = ""
	}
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
	Overview     string  `json:"overview"`
}

func fetchTMDB(ctx context.Context, deps *Deps, cfg TMDBConfig, language string, limit int, now time.Time) (movies, tv, variety []mediaItem, err error) {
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
		tab   string // movies | tv | variety (detail kind)
	}
	jobs := []job{
		{"/discover/movie", movieQ, "movie", "movies"},
		{"/discover/tv", tvQ, "tv", "tv"},
		{"/discover/tv", varietyQ, "tv", "variety"},
	}
	results := make([][]mediaItem, len(jobs))
	errs := make([]error, len(jobs))
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Add(1)
		go func(i int, j job) {
			defer wg.Done()
			items, err := tmdbDiscover(ctx, deps, cfg, base, j.path, j.query, j.kind, j.tab, limit)
			results[i] = items
			errs[i] = err
		}(i, j)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, nil, nil, err
		}
	}
	return results[0], results[1], results[2], nil
}

func cloneValues(v url.Values) url.Values {
	out := url.Values{}
	for k, vals := range v {
		out[k] = append([]string{}, vals...)
	}
	return out
}

func tmdbDiscover(ctx context.Context, deps *Deps, cfg TMDBConfig, base, path string,
	query url.Values, kind, tab string, limit int) ([]mediaItem, error) {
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
			Source:    "TMDB",
			SourceID:  "tmdb",
			NativeID:  strconv.FormatInt(r.ID, 10),
			Kind:      tab,
			Overview:  trimMediaText(r.Overview, 600),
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
