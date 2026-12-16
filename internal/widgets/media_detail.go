package widgets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/liuziyi16/leopanel/internal/outbound"
)

// Media detail aggregation, modelled on the MoviePilot
// exploreservicesselfuse plugin: clicking a card resolves the
// platform identity (native id → title/year/overview) and then
// enriches it through TMDB recognition by title+year+type. Leopanel
// has no host recognition service, so the same shape is reproduced
// here: fetch the platform's own detail endpoint where one exists,
// then fill the gaps (剧情/类型/演职员/评分） from a strictly matched
// TMDB search+detail when a TMDB key is configured. The platform
// overview and rating always win over TMDB's, mirroring the plugin
// preserving the source overview. Any failure degrades to the list
// metadata the frontend already had — the modal never goes blank.

// MediaDetailRequest is the identity + list metadata of one media
// item, as sent by the frontend (or MCP) when opening the detail
// modal. Only SourceID/NativeID/Kind/Title drive upstream fetches;
// the rest is fallback display data. The server never fetches a
// caller-supplied URL.
type MediaDetailRequest struct {
	SourceID    string   `json:"sourceId"`
	Source      string   `json:"source,omitempty"`
	NativeID    string   `json:"nativeId,omitempty"`
	Kind        string   `json:"kind,omitempty"` // movies | tv | variety
	Title       string   `json:"title"`
	Year        string   `json:"year,omitempty"`
	Rating      float64  `json:"rating,omitempty"`
	VoteCount   int      `json:"voteCount,omitempty"`
	PosterURL   string   `json:"posterUrl,omitempty"`
	URL         string   `json:"url,omitempty"`
	Overview    string   `json:"overview,omitempty"`
	Genres      []string `json:"genres,omitempty"`
	EpisodeInfo string   `json:"episodeInfo,omitempty"`
}

// MediaDetail is the modal payload.
type MediaDetail struct {
	Title         string `json:"title"`
	OriginalTitle string `json:"originalTitle,omitempty"`
	SourceID      string `json:"sourceId"`
	Source        string `json:"source"`
	NativeID      string `json:"nativeId,omitempty"`
	// TmdbID/BangumiID identify the title for MoviePilot subscribe:
	// from the TMDB/Bangumi source nativeId, or from the TMDB
	// enrichment payload id when another source was enriched.
	TmdbID      int64    `json:"tmdbId,omitempty"`
	BangumiID   int64    `json:"bangumiId,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	Year        string   `json:"year,omitempty"`
	ReleaseDate string   `json:"releaseDate,omitempty"`
	Rating      float64  `json:"rating,omitempty"`
	VoteCount   int      `json:"voteCount,omitempty"`
	PosterURL   string   `json:"posterUrl,omitempty"`
	URL         string   `json:"url,omitempty"`
	Overview    string   `json:"overview,omitempty"`
	Genres      []string `json:"genres,omitempty"`
	Directors   []string `json:"directors,omitempty"`
	Cast        []string `json:"cast,omitempty"`
	Runtime     string   `json:"runtime,omitempty"`
	EpisodeInfo string   `json:"episodeInfo,omitempty"`
	Status      string   `json:"status,omitempty"`
	// EnrichedBy names the secondary source that filled gaps
	// (currently "TMDB"); Note explains any degradation.
	EnrichedBy string `json:"enrichedBy,omitempty"`
	Note       string `json:"note,omitempty"`
}

var mediaSourceLabels = map[string]string{
	"tmdb": "TMDB", "tencent": "腾讯视频", "bilibili": "哔哩哔哩",
	"iqiyi": "爱奇艺", "mango": "芒果TV", "migu": "咪咕",
	"cctv": "CCTV", "bangumi": "Bangumi",
}

// ValidMediaSourceID reports whether id is a known media source.
func ValidMediaSourceID(id string) bool {
	_, ok := mediaSourceLabels[id]
	return ok
}

var errNoSourceDetail = errors.New("该来源暂无独立详情接口")

// FetchMediaDetail resolves one item's detail. It only errors on a
// fundamentally invalid request; upstream failures return the best
// available detail with an explanatory Note.
func FetchMediaDetail(ctx context.Context, deps *Deps, req MediaDetailRequest) (MediaDetail, error) {
	req.Title = trimMediaText(req.Title, 200)
	if req.Title == "" || !ValidMediaSourceID(req.SourceID) {
		return MediaDetail{}, errors.New("参数无效: sourceId/title 必填")
	}
	if req.Kind != "movies" && req.Kind != "tv" && req.Kind != "variety" {
		req.Kind = "tv"
	}
	detail := MediaDetail{
		Title: req.Title, SourceID: req.SourceID,
		Source:   firstNonEmpty(req.Source, mediaSourceLabels[req.SourceID]),
		NativeID: req.NativeID, Kind: req.Kind, Year: mediaYear(req.Year),
		Rating: req.Rating, VoteCount: req.VoteCount,
		PosterURL: req.PosterURL, URL: req.URL,
		Overview: trimMediaText(req.Overview, 1200),
		Genres:   cleanMediaStrings(req.Genres, 8),
		// EpisodeInfo from the list (e.g. B站 index_show).
		EpisodeInfo: trimMediaText(req.EpisodeInfo, 80),
	}
	if id, err := strconv.ParseInt(strings.TrimSpace(req.NativeID), 10, 64); err == nil && id > 0 {
		switch req.SourceID {
		case "tmdb":
			detail.TmdbID = id
		case "bangumi":
			detail.BangumiID = id
		}
	}

	type outcome struct {
		partial MediaDetail
		err     error
	}
	sourceCh := make(chan outcome, 1)
	enrichCh := make(chan outcome, 1)
	go func() {
		partial, err := fetchSourceDetail(ctx, deps, req)
		sourceCh <- outcome{partial, err}
	}()
	enrich := req.SourceID != "tmdb"
	if enrich {
		go func() {
			partial, err := fetchTMDBEnrichment(ctx, deps, req)
			enrichCh <- outcome{partial, err}
		}()
	}

	source := <-sourceCh
	if source.err == nil {
		mergeMediaDetail(&detail, source.partial, false)
	}
	var notes []string
	if enrich {
		enriched := <-enrichCh
		if enriched.err == nil && enriched.partial.Title != "" {
			mergeMediaDetail(&detail, enriched.partial, true)
			detail.EnrichedBy = "TMDB"
		}
	}
	switch {
	case source.err != nil && errors.Is(source.err, errNoSourceDetail):
		if detail.EnrichedBy == "" {
			notes = append(notes, "该来源暂无独立详情接口，已展示列表信息；配置 TMDB 后可自动补全剧情与演职员")
		}
	case source.err != nil:
		if detail.EnrichedBy != "" {
			notes = append(notes, "平台详情暂不可用，部分信息由 TMDB 补全")
		} else {
			notes = append(notes, "详情暂不可用，已展示列表信息")
		}
	}
	if detail.EnrichedBy != "" && source.err == nil {
		notes = append(notes, "剧情/演职员等信息由 TMDB 补全")
	}
	detail.Note = strings.Join(notes, "；")
	detail.Overview = trimMediaText(detail.Overview, 1600)
	detail.Genres = cleanMediaStrings(detail.Genres, 10)
	detail.Directors = cleanMediaStrings(detail.Directors, 6)
	detail.Cast = cleanMediaStrings(detail.Cast, 10)
	return detail, nil
}

// mergeMediaDetail folds partial into dst. fillOnly=true (TMDB
// enrichment) never overwrites platform title/overview/rating/
// poster/url; fillOnly=false (platform detail) may refine them but
// still keeps existing values when the partial lacks a field.
func mergeMediaDetail(dst *MediaDetail, src MediaDetail, fillOnly bool) {
	setStr := func(target *string, value string) {
		if value == "" {
			return
		}
		if fillOnly && *target != "" {
			return
		}
		*target = value
	}
	setStr(&dst.Title, src.Title)
	setStr(&dst.OriginalTitle, src.OriginalTitle)
	setStr(&dst.Year, src.Year)
	setStr(&dst.ReleaseDate, src.ReleaseDate)
	setStr(&dst.PosterURL, src.PosterURL)
	setStr(&dst.URL, src.URL)
	setStr(&dst.Overview, src.Overview)
	setStr(&dst.Runtime, src.Runtime)
	setStr(&dst.EpisodeInfo, src.EpisodeInfo)
	setStr(&dst.Status, src.Status)
	if dst.TmdbID == 0 {
		dst.TmdbID = src.TmdbID
	}
	if dst.BangumiID == 0 {
		dst.BangumiID = src.BangumiID
	}
	if src.Rating > 0 && (!fillOnly || dst.Rating == 0) {
		dst.Rating = src.Rating
	}
	if src.VoteCount > 0 && (!fillOnly || dst.VoteCount == 0) {
		dst.VoteCount = src.VoteCount
	}
	if len(src.Genres) > 0 && (!fillOnly || len(dst.Genres) == 0) {
		dst.Genres = src.Genres
	}
	if len(src.Directors) > 0 && len(dst.Directors) == 0 {
		dst.Directors = src.Directors
	}
	if len(src.Cast) > 0 && len(dst.Cast) == 0 {
		dst.Cast = src.Cast
	}
	if dst.Year == "" && len(dst.ReleaseDate) >= 4 {
		dst.Year = dst.ReleaseDate[:4]
	}
}

func mediaDetailBase(deps *Deps, sourceID, fallback string) string {
	if deps != nil && deps.MediaDetailBases != nil {
		if base, ok := deps.MediaDetailBases[sourceID]; ok {
			return strings.TrimRight(base, "/")
		}
	}
	return fallback
}

func mediaDetailClient(deps *Deps, category string) *http.Client {
	if deps == nil {
		return outbound.Client(8*time.Second, nil)
	}
	// Same outbound routing as the list fetchers: domestic sources
	// follow media-cn, Bangumi follows media-bangumi.
	return mediaSourceClient(deps, category)
}

func fetchSourceDetail(ctx context.Context, deps *Deps, req MediaDetailRequest) (MediaDetail, error) {
	switch req.SourceID {
	case "tmdb":
		cfg, base, err := tmdbDetailConfig(deps)
		if err != nil {
			return MediaDetail{}, err
		}
		return fetchTMDBDetail(ctx, deps, cfg, base, req.Kind, req.NativeID)
	case "bangumi":
		return fetchBangumiDetail(ctx, deps, req.NativeID)
	case "bilibili":
		return fetchBilibiliDetail(ctx, deps, req.NativeID)
	case "tencent":
		return fetchTencentDetail(ctx, deps, req.NativeID)
	case "migu":
		return fetchMiguDetail(ctx, deps, req.NativeID)
	case "mango":
		return fetchMangoDetail(ctx, deps, req.NativeID)
	case "iqiyi", "cctv":
		// No stable keyless detail endpoint (the MP plugin also
		// resolves these from its identity cache + TMDB
		// recognition); list metadata + TMDB enrichment covers it.
		return MediaDetail{}, errNoSourceDetail
	}
	return MediaDetail{}, errNoSourceDetail
}

// tmdbDetailConfig resolves the effective TMDB config + API base
// the same way the discover widget does.
func tmdbDetailConfig(deps *Deps) (TMDBConfig, string, error) {
	var cfg TMDBConfig
	if deps != nil && deps.TMDBConfig != nil {
		var err error
		cfg, err = deps.TMDBConfig()
		if err != nil {
			return cfg, "", fmt.Errorf("读取 TMDB 配置失败")
		}
	} else if deps != nil && deps.TMDBKey != nil {
		key, err := deps.TMDBKey()
		if err != nil {
			return cfg, "", fmt.Errorf("读取 TMDB 配置失败")
		}
		cfg.Key = strings.TrimSpace(key)
	}
	if cfg.Key == "" {
		return cfg, "", fmt.Errorf("TMDB 未配置")
	}
	if cfg.BaseURL == "" && deps != nil {
		cfg.BaseURL = deps.TMDBBaseURL
	}
	base, err := NormalizeTMDBBaseURL(cfg.BaseURL)
	if err != nil {
		return cfg, "", err
	}
	if base == "" {
		base = defaultTMDBBaseURL
	}
	cfg.BaseURL = base
	return cfg, strings.TrimRight(base, "/"), nil
}

func tmdbDetailClient(deps *Deps, cfg TMDBConfig) *http.Client {
	if deps != nil && deps.TMDBHTTPClient != nil {
		return deps.TMDBHTTPClient
	}
	// cfg.ProxyURL already reflects the outbound tmdb-api route
	// (resolved by the api layer, legacy TMDB proxy migrated).
	if client, err := NewTMDBHTTPClient(cfg.ProxyURL); err == nil {
		return client
	}
	return &http.Client{Timeout: 8 * time.Second}
}

func tmdbGetJSON(ctx context.Context, deps *Deps, cfg TMDBConfig, endpoint string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if strings.Count(cfg.Key, ".") == 2 {
		req.Header.Set("Authorization", "Bearer "+cfg.Key)
	}
	resp, err := tmdbDetailClient(deps, cfg).Do(req)
	if err != nil {
		return fmt.Errorf("TMDB 请求失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("TMDB 返回 HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

func tmdbEndpoint(base, path string, cfg TMDBConfig, extra url.Values) string {
	q := url.Values{"language": {"zh-CN"}}
	for k, vs := range extra {
		q[k] = vs
	}
	if strings.Count(cfg.Key, ".") != 2 {
		q.Set("api_key", cfg.Key)
	}
	return base + path + "?" + q.Encode()
}

type tmdbDetailPayload struct {
	ID               int64   `json:"id"`
	Title            string  `json:"title"`
	Name             string  `json:"name"`
	OriginalTitle    string  `json:"original_title"`
	OriginalName     string  `json:"original_name"`
	Overview         string  `json:"overview"`
	ReleaseDate      string  `json:"release_date"`
	FirstAirDate     string  `json:"first_air_date"`
	VoteAverage      float64 `json:"vote_average"`
	VoteCount        int     `json:"vote_count"`
	PosterPath       string  `json:"poster_path"`
	Runtime          int     `json:"runtime"`
	EpisodeRunTime   []int   `json:"episode_run_time"`
	NumberOfSeasons  int     `json:"number_of_seasons"`
	NumberOfEpisodes int     `json:"number_of_episodes"`
	Status           string  `json:"status"`
	Genres           []struct {
		Name string `json:"name"`
	} `json:"genres"`
	CreatedBy []struct {
		Name string `json:"name"`
	} `json:"created_by"`
	Credits struct {
		Cast []struct {
			Name      string `json:"name"`
			Character string `json:"character"`
			Order     int    `json:"order"`
		} `json:"cast"`
		Crew []struct {
			Name string `json:"name"`
			Job  string `json:"job"`
		} `json:"crew"`
	} `json:"credits"`
}

var tmdbStatusLabels = map[string]string{
	"Returning Series": "连载中", "Ended": "已完结", "Canceled": "已取消",
	"In Production": "制作中", "Planned": "计划中", "Pilot": "试播",
	"Released": "已上映", "Post Production": "后期制作",
	"Rumored": "传闻中", "In Development": "开发中",
}

func (p tmdbDetailPayload) toDetail(kind string) MediaDetail {
	d := MediaDetail{
		TmdbID:        p.ID,
		Title:         firstNonEmpty(p.Title, p.Name),
		OriginalTitle: firstNonEmpty(p.OriginalTitle, p.OriginalName),
		Overview:      p.Overview,
		ReleaseDate:   firstNonEmpty(p.ReleaseDate, p.FirstAirDate),
		Rating:        round1(p.VoteAverage),
		VoteCount:     p.VoteCount,
		Status:        tmdbStatusLabels[p.Status],
	}
	if d.Status == "" {
		d.Status = p.Status
	}
	d.Year = mediaYear(d.ReleaseDate)
	for _, g := range p.Genres {
		d.Genres = append(d.Genres, g.Name)
	}
	if p.PosterPath != "" {
		d.PosterURL = "/api/media/poster?size=w500&path=" + url.QueryEscape(p.PosterPath)
	}
	if kind == "movies" {
		if p.Runtime > 0 {
			d.Runtime = fmt.Sprintf("%d 分钟", p.Runtime)
		}
	} else {
		if len(p.EpisodeRunTime) > 0 && p.EpisodeRunTime[0] > 0 {
			d.Runtime = fmt.Sprintf("单集约 %d 分钟", p.EpisodeRunTime[0])
		}
		var parts []string
		if p.NumberOfSeasons > 0 {
			parts = append(parts, fmt.Sprintf("共 %d 季", p.NumberOfSeasons))
		}
		if p.NumberOfEpisodes > 0 {
			parts = append(parts, fmt.Sprintf("%d 集", p.NumberOfEpisodes))
		}
		d.EpisodeInfo = strings.Join(parts, " · ")
	}
	for _, c := range p.CreatedBy {
		d.Directors = append(d.Directors, c.Name)
	}
	for _, c := range p.Credits.Crew {
		if c.Job == "Director" {
			d.Directors = append(d.Directors, c.Name)
		}
	}
	cast := append([]struct {
		Name      string `json:"name"`
		Character string `json:"character"`
		Order     int    `json:"order"`
	}{}, p.Credits.Cast...)
	sort.SliceStable(cast, func(i, j int) bool { return cast[i].Order < cast[j].Order })
	for _, c := range cast {
		name := c.Name
		if c.Character != "" && c.Character != name {
			name += "（饰 " + c.Character + "）"
		}
		d.Cast = append(d.Cast, name)
	}
	return d
}

// fetchTMDBDetail loads /movie/{id} or /tv/{id} with credits.
func fetchTMDBDetail(ctx context.Context, deps *Deps, cfg TMDBConfig, base, kind, nativeID string) (MediaDetail, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(nativeID), 10, 64)
	if err != nil || id <= 0 {
		return MediaDetail{}, fmt.Errorf("TMDB id 无效")
	}
	mediaType := "tv"
	if kind == "movies" {
		mediaType = "movie"
	}
	endpoint := tmdbEndpoint(base, fmt.Sprintf("/%s/%d", mediaType, id), cfg,
		url.Values{"append_to_response": {"credits"}})
	var payload tmdbDetailPayload
	if err := tmdbGetJSON(ctx, deps, cfg, endpoint, &payload); err != nil {
		return MediaDetail{}, err
	}
	d := payload.toDetail(kind)
	if d.URL == "" {
		d.URL = fmt.Sprintf("%s/%s/%d", tmdbWebBase, mediaType, id)
	}
	return d, nil
}

// fetchTMDBEnrichment mirrors the MP plugin's host recognition:
// search TMDB by title+year+type, accept only an exact normalized
// title match (year within 1 when both known), then load detail.
func fetchTMDBEnrichment(ctx context.Context, deps *Deps, req MediaDetailRequest) (MediaDetail, error) {
	cfg, base, err := tmdbDetailConfig(deps)
	if err != nil {
		return MediaDetail{}, err
	}
	mediaType := "tv"
	yearParam := "first_air_date_year"
	if req.Kind == "movies" {
		mediaType = "movie"
		yearParam = "primary_release_year"
	}
	q := url.Values{
		"query":         {req.Title},
		"include_adult": {"false"},
		"page":          {"1"},
	}
	if y := mediaYear(req.Year); y != "" {
		q.Set(yearParam, y)
	}
	var search struct {
		Results []struct {
			ID            int64  `json:"id"`
			Title         string `json:"title"`
			Name          string `json:"name"`
			OriginalTitle string `json:"original_title"`
			OriginalName  string `json:"original_name"`
			ReleaseDate   string `json:"release_date"`
			FirstAirDate  string `json:"first_air_date"`
			VoteCount     int    `json:"vote_count"`
		} `json:"results"`
	}
	endpoint := tmdbEndpoint(base, "/search/"+mediaType, cfg, q)
	if err := tmdbGetJSON(ctx, deps, cfg, endpoint, &search); err != nil {
		return MediaDetail{}, err
	}
	want := normalizeMediaTitleForMatch(req.Title)
	wantYear := mediaYear(req.Year)
	bestID := int64(0)
	bestScore := -1
	for _, r := range search.Results {
		titles := []string{r.Title, r.Name, r.OriginalTitle, r.OriginalName}
		matched := false
		for _, t := range titles {
			if t != "" && normalizeMediaTitleForMatch(t) == want {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		year := mediaYear(firstNonEmpty(r.ReleaseDate, r.FirstAirDate))
		if wantYear != "" && year != "" {
			wy, _ := strconv.Atoi(wantYear)
			gy, _ := strconv.Atoi(year)
			if math.Abs(float64(wy-gy)) > 1 {
				continue
			}
		}
		score := r.VoteCount
		if year == wantYear {
			score += 1 << 30
		}
		if score > bestScore {
			bestScore, bestID = score, r.ID
		}
	}
	if bestID <= 0 {
		return MediaDetail{}, fmt.Errorf("TMDB 未找到可靠匹配")
	}
	return fetchTMDBDetail(ctx, deps, cfg, base, req.Kind, strconv.FormatInt(bestID, 10))
}

var mediaSeasonSuffix = regexp.MustCompile(`第[0-9一二三四五六七八九十]+[季部]$`)

// normalizeMediaTitle folds a title for exact-match comparison:
// case/space/punctuation-insensitive, season suffix stripped.
func normalizeMediaTitleForMatch(s string) string {
	s = strings.ToLower(trimMediaText(s, 200))
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	out := b.String()
	out = mediaSeasonSuffix.ReplaceAllString(out, "")
	return out
}

// --- platform detail fetchers -------------------------------------
// Response shapes vary and drift; parsers read defensively through
// generic maps with several candidate keys, so a renamed field
// degrades one row instead of breaking the modal.

func mediaDetailGetJSON(ctx context.Context, client *http.Client, endpoint, referer string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", mediaBrowserUserAgent)
	req.Header.Set("Accept", "application/json")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

// fetchBangumiDetail: api.bgm.tv subject + persons/characters.
// Rich: summary, rating, tags, staff （导演/监督）, cast with roles.
func fetchBangumiDetail(ctx context.Context, deps *Deps, nativeID string) (MediaDetail, error) {
	id := strings.TrimSpace(nativeID)
	if id == "" {
		return MediaDetail{}, fmt.Errorf("Bangumi id 缺失")
	}
	base := mediaDetailBase(deps, "bangumi", "https://api.bgm.tv")
	client := mediaDetailClient(deps, outbound.MediaBangumi)
	var subject struct {
		Name    string `json:"name"`
		NameCN  string `json:"name_cn"`
		Summary string `json:"summary"`
		Date    string `json:"date"`
		Rating  struct {
			Score float64 `json:"score"`
			Total int     `json:"total"`
		} `json:"rating"`
		Tags []struct {
			Name string `json:"name"`
		} `json:"tags"`
		Infobox []struct {
			Key   string `json:"key"`
			Value any    `json:"value"`
		} `json:"infobox"`
		TotalEpisodes int `json:"total_episodes"`
		Eps           int `json:"eps"`
	}
	if err := mediaDetailGetJSON(ctx, client, base+"/v0/subjects/"+url.PathEscape(id),
		"https://bgm.tv/", &subject); err != nil {
		return MediaDetail{}, err
	}
	bangumiID, _ := strconv.ParseInt(id, 10, 64)
	d := MediaDetail{
		BangumiID:     bangumiID,
		Title:         firstNonEmpty(subject.NameCN, subject.Name),
		OriginalTitle: subject.Name,
		Overview:      subject.Summary,
		ReleaseDate:   subject.Date,
		Rating:        round1(subject.Rating.Score),
		VoteCount:     subject.Rating.Total,
		URL:           "https://bgm.tv/subject/" + id,
	}
	d.Year = mediaYear(d.ReleaseDate)
	for _, t := range subject.Tags {
		// Tags mix genres with studio/year/format noise; the
		// highest-count ones come first, keep only the head.
		if len(d.Genres) >= 6 {
			break
		}
		d.Genres = append(d.Genres, t.Name)
	}
	eps := subject.TotalEpisodes
	if eps == 0 {
		eps = subject.Eps
	}
	if eps > 0 {
		d.EpisodeInfo = fmt.Sprintf("全 %d 话", eps)
	}
	for _, box := range subject.Infobox {
		switch box.Key {
		case "导演", "监督", "总导演":
			d.Directors = append(d.Directors, mediaNamesFromAny(box.Value)...)
		case "放送开始", "上映年度":
			if d.ReleaseDate == "" {
				d.ReleaseDate = mediaStringFromAny(box.Value)
				d.Year = mediaYear(d.ReleaseDate)
			}
		}
	}
	// Cast: characters with their voice actors (best effort).
	var characters []struct {
		Name   string `json:"name"`
		Actors []struct {
			Name string `json:"name"`
		} `json:"actors"`
	}
	if err := mediaDetailGetJSON(ctx, client,
		base+"/v0/subjects/"+url.PathEscape(id)+"/characters",
		"https://bgm.tv/", &characters); err == nil {
		for _, c := range characters {
			name := c.Name
			if len(c.Actors) > 0 && c.Actors[0].Name != "" {
				name += "（CV " + c.Actors[0].Name + "）"
			}
			d.Cast = append(d.Cast, name)
		}
	}
	// Staff fallback for directors (best effort).
	if len(d.Directors) == 0 {
		var persons []struct {
			Name     string `json:"name"`
			Relation string `json:"relation"`
		}
		if err := mediaDetailGetJSON(ctx, client,
			base+"/v0/subjects/"+url.PathEscape(id)+"/persons",
			"https://bgm.tv/", &persons); err == nil {
			for _, p := range persons {
				if strings.Contains(p.Relation, "导演") || strings.Contains(p.Relation, "监督") {
					d.Directors = append(d.Directors, p.Name)
				}
			}
		}
	}
	return d, nil
}

// fetchBilibiliDetail: pgc season view. Rich: evaluate （剧情）,
// actors/staff, styles, rating, episode progress.
func fetchBilibiliDetail(ctx context.Context, deps *Deps, nativeID string) (MediaDetail, error) {
	id := strings.TrimSpace(nativeID)
	if id == "" {
		return MediaDetail{}, fmt.Errorf("B站 season_id 缺失")
	}
	base := mediaDetailBase(deps, "bilibili", "https://api.bilibili.com")
	if deps != nil && deps.MediaDetailBases == nil && deps.MediaSourceBases != nil {
		if b, ok := deps.MediaSourceBases["bilibili"]; ok && b != "" {
			base = strings.TrimRight(b, "/")
		}
	}
	client := mediaDetailClient(deps, outbound.MediaCN)
	endpoint := base + "/pgc/view/web/season?season_id=" + url.QueryEscape(id)
	var payload struct {
		Code    int            `json:"code"`
		Message string         `json:"message"`
		Result  map[string]any `json:"result"`
	}
	if err := mediaDetailGetJSON(ctx, client, endpoint, "https://www.bilibili.com/", &payload); err != nil {
		return MediaDetail{}, err
	}
	if payload.Code != 0 || payload.Result == nil {
		return MediaDetail{}, fmt.Errorf("哔哩哔哩返回 code=%d %s", payload.Code, payload.Message)
	}
	r := payload.Result
	d := MediaDetail{
		Title:    mediaString(r, "title", "season_title"),
		Overview: mediaString(r, "evaluate", "desc", "subtitle"),
	}
	if rating, ok := r["rating"].(map[string]any); ok {
		d.Rating = round1(mediaFloat(rating, "score"))
		d.VoteCount = mediaInt(rating, "count")
	}
	d.Genres = mediaNamesFromAny(r["styles"])
	if len(d.Genres) == 0 {
		d.Genres = mediaNamesFromAny(r["areas"])
	}
	d.Cast = parseBilibiliCast(mediaString(r, "actors"))
	d.Directors = parseBilibiliStaff(mediaString(r, "staff"))
	if cover := mediaString(r, "cover", "square_cover"); cover != "" {
		d.PosterURL = mediaPosterProxyURL(cover)
	}
	if publish, ok := r["publish"].(map[string]any); ok {
		d.ReleaseDate = mediaString(publish, "pub_time", "release_date_show")
		if len(d.ReleaseDate) > 10 && d.ReleaseDate[10] == ' ' {
			d.ReleaseDate = d.ReleaseDate[:10]
		}
		d.Year = mediaYear(d.ReleaseDate)
	}
	var ep []string
	if total := mediaInt(r, "total"); total > 0 {
		ep = append(ep, fmt.Sprintf("共 %d 集", total))
	}
	if newEp, ok := r["new_ep"].(map[string]any); ok {
		if desc := mediaString(newEp, "desc", "index_show", "title"); desc != "" {
			ep = append(ep, desc)
		}
	}
	d.EpisodeInfo = strings.Join(ep, " · ")
	if mediaInt(r, "is_finish") == 1 {
		d.Status = "已完结"
	}
	d.URL = mediaString(r, "share_url", "link")
	return d, nil
}

// fetchTencentDetail: float_vinfo2 by cid (the endpoint the MP
// plugin reads title/year/description from), parsed defensively
// for actors/directors/episode fields too.
func fetchTencentDetail(ctx context.Context, deps *Deps, nativeID string) (MediaDetail, error) {
	cid := strings.TrimSpace(nativeID)
	if cid == "" {
		return MediaDetail{}, fmt.Errorf("腾讯 cid 缺失")
	}
	base := mediaDetailBase(deps, "tencent", "https://node.video.qq.com")
	client := mediaDetailClient(deps, outbound.MediaCN)
	endpoint := base + "/x/api/float_vinfo2?cid=" + url.QueryEscape(cid)
	var payload map[string]any
	if err := mediaDetailGetJSON(ctx, client, endpoint, "https://v.qq.com/", &payload); err != nil {
		return MediaDetail{}, err
	}
	c, _ := payload["c"].(map[string]any)
	if c == nil {
		return MediaDetail{}, fmt.Errorf("腾讯详情为空")
	}
	d := MediaDetail{
		Title:     mediaString(c, "title"),
		Overview:  mediaString(c, "description", "intro", "desc"),
		Year:      mediaYear(mediaString(c, "year", "publish_date", "pub_date")),
		Rating:    parseMediaScore(mediaString(c, "score", "rating", "douban_score")),
		Genres:    splitMediaNames(mediaString(c, "type_name", "category", "types", "genre")),
		Cast:      mediaPeople(c, "actors", "actor", "cast", "starring"),
		Directors: mediaPeople(c, "directors", "director"),
		URL:       "https://v.qq.com/x/cover/" + cid + ".html",
	}
	if pic := mediaString(c, "pic", "poster", "cover", "new_pic_vt"); pic != "" {
		d.PosterURL = mediaPosterProxyURL(pic)
	}
	var ep []string
	if total := mediaInt(c, "episode_all", "total_episode", "total_episodes", "episode_count"); total > 0 {
		ep = append(ep, fmt.Sprintf("共 %d 集", total))
	}
	if updated := mediaInt(c, "update_episode", "updated_episode", "current_episode"); updated > 0 {
		ep = append(ep, fmt.Sprintf("更新至 %d 集", updated))
	}
	d.EpisodeInfo = strings.Join(ep, " · ")
	return d, nil
}

// fetchMiguDetail: content-info by pID (MP plugin endpoint).
func fetchMiguDetail(ctx context.Context, deps *Deps, nativeID string) (MediaDetail, error) {
	pid := strings.TrimSpace(nativeID)
	if pid == "" {
		return MediaDetail{}, fmt.Errorf("咪咕 pID 缺失")
	}
	base := mediaDetailBase(deps, "migu", "https://program-sc.miguvideo.com")
	client := mediaDetailClient(deps, outbound.MediaCN)
	endpoint := base + "/program/v4/cont/content-info/" + url.PathEscape(pid) + "/1"
	var payload map[string]any
	if err := mediaDetailGetJSON(ctx, client, endpoint, "https://www.miguvideo.com/", &payload); err != nil {
		return MediaDetail{}, err
	}
	data := mediaNestedMap(payload, "body", "data")
	if data == nil {
		data = mediaNestedMap(payload, "data")
	}
	if data == nil {
		return MediaDetail{}, fmt.Errorf("咪咕详情为空")
	}
	d := MediaDetail{
		Title:     mediaString(data, "name", "title"),
		Overview:  mediaString(data, "detail", "desc", "description", "intro"),
		Year:      mediaYear(mediaString(data, "year", "publishTime", "releaseTime")),
		Rating:    parseMediaScore(mediaString(data, "score", "rating")),
		Genres:    splitMediaNames(mediaString(data, "type", "category", "genre", "kind")),
		Cast:      mediaPeople(data, "actors", "actor", "cast", "starring"),
		Directors: mediaPeople(data, "directors", "director"),
	}
	var ep []string
	if total := mediaInt(data, "totalEpisodes", "episodeCount", "total_episodes"); total > 0 {
		ep = append(ep, fmt.Sprintf("共 %d 集", total))
	}
	if updated := mediaInt(data, "updatedEpisodes", "updateEpisode"); updated > 0 {
		ep = append(ep, fmt.Sprintf("更新至 %d 集", updated))
	}
	d.EpisodeInfo = strings.Join(ep, " · ")
	return d, nil
}

var (
	mangoMetaDesc  = regexp.MustCompile(`(?i)<meta[^>]+(?:name="description"|property="og:description")[^>]+content="([^"]*)"`)
	mangoMetaDesc2 = regexp.MustCompile(`(?i)<meta[^>]+content="([^"]*)"[^>]+(?:name="description"|property="og:description")`)
	mangoTitleRe   = regexp.MustCompile(`(?is)<title>(.*?)</title>`)
)

// fetchMangoDetail: the album page HTML (MP plugin reads the title
// from it); meta description gives the synopsis, TMDB enrichment
// fills cast/genres.
func fetchMangoDetail(ctx context.Context, deps *Deps, nativeID string) (MediaDetail, error) {
	clipID := strings.TrimSpace(nativeID)
	if clipID == "" {
		return MediaDetail{}, fmt.Errorf("芒果 clipId 缺失")
	}
	base := mediaDetailBase(deps, "mango", "https://www.mgtv.com")
	client := mediaDetailClient(deps, outbound.MediaCN)
	endpoint := base + "/b/" + url.PathEscape(clipID) + "/"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return MediaDetail{}, err
	}
	req.Header.Set("User-Agent", mediaBrowserUserAgent)
	req.Header.Set("Referer", "https://www.mgtv.com/")
	resp, err := client.Do(req)
	if err != nil {
		return MediaDetail{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return MediaDetail{}, fmt.Errorf("芒果TV 返回 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return MediaDetail{}, err
	}
	page := string(raw)
	d := MediaDetail{URL: endpoint}
	if m := mangoMetaDesc.FindStringSubmatch(page); m != nil {
		d.Overview = html.UnescapeString(m[1])
	} else if m := mangoMetaDesc2.FindStringSubmatch(page); m != nil {
		d.Overview = html.UnescapeString(m[1])
	}
	if m := mangoTitleRe.FindStringSubmatch(page); m != nil {
		title := html.UnescapeString(strings.TrimSpace(m[1]))
		title = strings.TrimSuffix(title, "- 芒果TV")
		title = strings.TrimSuffix(title, "-芒果TV")
		d.Title = strings.TrimSpace(title)
	}
	// Embedded JSON actor/director fields when present.
	for _, key := range []string{"actor", "actors", "starring"} {
		if names := mangoJSONStringField(page, key); len(names) > 0 {
			d.Cast = names
			break
		}
	}
	for _, key := range []string{"director", "directors"} {
		if names := mangoJSONStringField(page, key); len(names) > 0 {
			d.Directors = names
			break
		}
	}
	if d.Title == "" && d.Overview == "" {
		return MediaDetail{}, fmt.Errorf("芒果TV 详情为空")
	}
	return d, nil
}

func mangoJSONStringField(page, key string) []string {
	re := regexp.MustCompile(`"` + regexp.QuoteMeta(key) + `"\s*:\s*"((?:[^"\\]|\\.)*)"`)
	m := re.FindStringSubmatch(page)
	if m == nil {
		return nil
	}
	var value string
	if err := json.Unmarshal([]byte(`"`+m[1]+`"`), &value); err != nil {
		return nil
	}
	return splitMediaNames(value)
}

// --- generic extraction helpers -----------------------------------

var mediaHTMLTag = regexp.MustCompile(`<[^>]+>`)

// trimMediaText strips markup, collapses whitespace and caps length
// (in runes) so upstream text can't bloat the modal or cache.
func trimMediaText(s string, maxRunes int) string {
	s = mediaHTMLTag.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.Join(strings.Fields(s), " ")
	if maxRunes > 0 {
		runes := []rune(s)
		if len(runes) > maxRunes {
			s = string(runes[:maxRunes]) + "…"
		}
	}
	return strings.TrimSpace(s)
}

func cleanMediaStrings(list []string, max int) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range list {
		s = trimMediaText(s, 60)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if max > 0 && len(out) >= max {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// splitMediaNames splits "张三/李四、王五" style name/genre strings.
func splitMediaNames(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.FieldsFunc(s, func(r rune) bool {
		switch r {
		case '/', '、', ',', '，', '|', ';', '；':
			return true
		}
		return false
	})
	return cleanMediaStrings(parts, 12)
}

// mediaEpisodeInfo keeps an index_show string only when it actually
// describes episode progress (not a release date).
func mediaEpisodeInfo(s string) string {
	s = strings.TrimSpace(s)
	for _, marker := range []string{"集", "更新", "期", "话", "完结"} {
		if strings.Contains(s, marker) {
			return trimMediaText(s, 80)
		}
	}
	return ""
}

func mediaString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if v, ok := m[key]; ok {
			if s := mediaStringFromAny(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func mediaStringFromAny(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		if t == math.Trunc(t) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case json.Number:
		return t.String()
	}
	return ""
}

func mediaFloat(m map[string]any, keys ...string) float64 {
	for _, key := range keys {
		switch t := m[key].(type) {
		case float64:
			return t
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
				return f
			}
		}
	}
	return 0
}

func mediaInt(m map[string]any, keys ...string) int {
	return int(mediaFloat(m, keys...))
}

func mediaNestedMap(m map[string]any, keys ...string) map[string]any {
	current := m
	for _, key := range keys {
		next, ok := current[key].(map[string]any)
		if !ok {
			return nil
		}
		current = next
	}
	return current
}

// mediaNamesFromAny extracts names from strings, string arrays, or
// arrays of {name|title} objects (Bangumi infobox values nest one
// more level: [{v: "..."}]).
func mediaNamesFromAny(v any) []string {
	switch t := v.(type) {
	case string:
		return splitMediaNames(t)
	case []any:
		var out []string
		for _, item := range t {
			out = append(out, mediaNamesFromAny(item)...)
		}
		return cleanMediaStrings(out, 12)
	case map[string]any:
		for _, key := range []string{"name", "title", "v", "value"} {
			if s := mediaStringFromAny(t[key]); s != "" {
				return splitMediaNames(s)
			}
		}
	}
	return nil
}

// mediaPeople reads the first present people field from a payload.
func mediaPeople(m map[string]any, keys ...string) []string {
	for _, key := range keys {
		if names := mediaNamesFromAny(m[key]); len(names) > 0 {
			return names
		}
	}
	return nil
}

// parseBilibiliCast: "藤泽浩纪：吉冈秀隆 白川拓也：萩原圣人" (role：actor
// pairs, space separated) or plain slash/comma lists.
func parseBilibiliCast(s string) []string {
	if !strings.Contains(s, "：") && !strings.Contains(s, ":") {
		return splitMediaNames(s)
	}
	var out []string
	for _, pair := range strings.Fields(s) {
		parts := strings.FieldsFunc(pair, func(r rune) bool { return r == '：' || r == ':' })
		if len(parts) == 2 {
			out = append(out, parts[1]+"（饰 "+parts[0]+"）")
		} else if len(parts) == 1 {
			out = append(out, parts[0])
		}
	}
	return cleanMediaStrings(out, 12)
}

// parseBilibiliStaff: "脚本：新海誠 导演：新海誠 音响监督：…" — keep
// only director entries; plain name lists pass through.
func parseBilibiliStaff(s string) []string {
	if !strings.Contains(s, "：") && !strings.Contains(s, ":") {
		return splitMediaNames(s)
	}
	var out []string
	for _, pair := range strings.Fields(s) {
		parts := strings.FieldsFunc(pair, func(r rune) bool { return r == '：' || r == ':' })
		if len(parts) == 2 && (strings.Contains(parts[0], "导演") || strings.Contains(parts[0], "监督")) {
			out = append(out, parts[1])
		}
	}
	return cleanMediaStrings(out, 6)
}
