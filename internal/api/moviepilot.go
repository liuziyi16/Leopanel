package api

// MoviePilot subscription integration: config (address plain, API
// Token AES-GCM encrypted + origin-bound, magpie pattern), proxied
// subscription list, one-click subscribe from media cards, status
// lookup, poster proxy and the homepage widget data callback.
//
// MP API (public docs): auth header X-API-KEY = API_TOKEN;
// GET /api/v1/subscribe/ list, POST /api/v1/subscribe/ create
// {name,year,type:movie|tv,tmdbid|bangumiid,season?},
// GET /api/v1/subscribe/media/tmdb:{id} existing check,
// GET /api/v1/media/search?title=&type= recognition search.
// Responses may be a bare list/object or a {success,message,data}
// envelope, and field types drift (year/season/vote as string or
// number, type as movie/tv or 电影/电视剧）, so parsing is defensive
// throughout. The Token only ever leaves the server as the
// X-API-KEY header to the configured origin: redirects to a
// different origin are refused, and a stored Token is never sent
// to a different origin than the one it was saved for.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/liuziyi16/leopanel/internal/services"
	"github.com/liuziyi16/leopanel/internal/widgets"
)

const (
	setMoviePilotURL    = "moviepilotUrl"
	setMoviePilotKeyEnc = "moviepilotKeyEnc"
)

func (s *Server) registerMoviePilotRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/moviepilot/config", s.requireAuth(s.handleGetMoviePilotConfig))
	mux.Handle("PUT /api/moviepilot/config", s.requireAuth(s.handlePutMoviePilotConfig))
	mux.Handle("POST /api/moviepilot/test", s.requireAuth(s.handleTestMoviePilot))
	mux.Handle("GET /api/moviepilot/subscriptions", s.requireAuth(s.handleMoviePilotSubscriptions))
	mux.Handle("POST /api/moviepilot/subscribe", s.requireAuth(s.handleMoviePilotSubscribe))
	mux.Handle("GET /api/moviepilot/subscribe/status", s.requireAuth(s.handleMoviePilotSubscribeStatus))
	mux.Handle("GET /api/moviepilot/poster", s.requireAuth(s.handleMoviePilotPoster))
}

// --- config ---

// validateMoviePilotURL normalizes a MoviePilot base address
// (shared by config PUT, test and backup import).
func validateMoviePilotURL(raw string) (string, error) {
	return services.ValidateBaseURL(raw)
}

func (s *Server) moviePilotConfigView() map[string]any {
	keyEnc, _ := s.st.Setting(setMoviePilotKeyEnc)
	return map[string]any{
		"url":    s.settingOr(setMoviePilotURL, ""),
		"hasKey": keyEnc != "",
	}
}

func (s *Server) handleGetMoviePilotConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.moviePilotConfigView())
}

type moviePilotConfigRequest struct {
	URL      *string `json:"url"`
	Key      *string `json:"key"`
	Clear    bool    `json:"clear"`    // clear the stored Token, keep the address
	ClearKey bool    `json:"clearKey"` // frontend alias for Clear
}

// handlePutMoviePilotConfig: partial update. Omitted url/key keep
// the stored values; url="" clears address and Token together;
// clear=true clears only the Token. Origin binding (services /
// magpie pattern): moving to a different origin without supplying
// a fresh Token clears the stored one instead of leaking it to the
// new host (hasKey=false in the response).
func (s *Server) handlePutMoviePilotConfig(w http.ResponseWriter, r *http.Request) {
	var req moviePilotConfigRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	key := ""
	if req.Key != nil {
		key = strings.TrimSpace(*req.Key)
		if key != "" && (len(key) > 4096 || strings.ContainsAny(key, " \t\r\n")) {
			writeError(w, http.StatusBadRequest, "MoviePilot API Token 格式不合法")
			return
		}
	}
	if key != "" && s.box == nil {
		writeError(w, http.StatusBadRequest, "master_key_not_set")
		return
	}
	storedURL := s.settingOr(setMoviePilotURL, "")
	newURL := storedURL
	if req.URL != nil {
		newURL = strings.TrimSpace(*req.URL)
		if newURL != "" {
			normalized, err := validateMoviePilotURL(newURL)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			newURL = normalized
		}
	}
	if err := s.st.SetSetting(setMoviePilotURL, newURL); err != nil {
		storeError(w, err)
		return
	}
	switch {
	case req.Clear || req.ClearKey || newURL == "":
		if err := s.st.SetSetting(setMoviePilotKeyEnc, ""); err != nil {
			storeError(w, err)
			return
		}
	case key != "":
		enc, err := s.box.Encrypt(key)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		if err := s.st.SetSetting(setMoviePilotKeyEnc, enc); err != nil {
			storeError(w, err)
			return
		}
	case !sameOrigin(storedURL, newURL):
		// Blank key + new origin: drop the stored Token.
		if err := s.st.SetSetting(setMoviePilotKeyEnc, ""); err != nil {
			storeError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, s.moviePilotConfigView())
}

// moviePilotStored resolves the saved address + decrypted Token.
// keyErr is set when a Token is stored but unreadable (master key
// changed/unset); url/key are then still returned for display.
func (s *Server) moviePilotStored() (base, key string, keyErr error) {
	base = s.settingOr(setMoviePilotURL, "")
	key, keyErr = s.decryptSetting(setMoviePilotKeyEnc, "MoviePilot API Token")
	return base, key, keyErr
}

func moviePilotConfigured(base, key string, keyErr error) bool {
	return base != "" && key != "" && keyErr == nil
}

const moviePilotUnconfiguredMsg = "未配置 MoviePilot（在设置里填写地址与 API Token）"

// --- MP client ---

type mpClient struct {
	base string
	key  string
	http *http.Client
}

func newMPClient(base, key string, proxy *url.URL, timeout time.Duration) *mpClient {
	client := outbound.Client(timeout, proxy)
	// Pin redirects to the configured origin: X-API-KEY is a custom
	// header Go does not strip cross-host, so following a redirect
	// elsewhere would leak the Token.
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return http.ErrUseLastResponse
		}
		if originOf(req.URL.String()) != originOf(via[0].URL.String()) {
			return http.ErrUseLastResponse
		}
		return nil
	}
	return &mpClient{base: strings.TrimRight(base, "/"), key: key, http: client}
}

func (s *Server) mpClient(base, key string) *mpClient {
	return newMPClient(base, key, s.proxyFor(outbound.MoviePilot), 15*time.Second)
}

var errMPNotFound = errors.New("moviepilot: not found")

// do performs one MP API call and returns status + raw body.
// Transport errors are sanitized (no URL, never the Token).
func (c *mpClient) do(ctx context.Context, method, path string, body any) (int, []byte, error) {
	status, _, raw, err := c.doHeaders(ctx, method, path, body)
	return status, raw, err
}

// doHeaders is do plus response headers (history pagination total
// rides in X-Total-Count).
func (c *mpClient) doHeaders(ctx context.Context, method, path string, body any) (int, http.Header, []byte, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("MoviePilot 地址不合法")
	}
	req.Header.Set("X-API-KEY", c.key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Leopanel/0.1")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("连接 MoviePilot 失败：%s", friendlyCheckError(err))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, resp.Header, nil, fmt.Errorf("读取 MoviePilot 响应失败")
	}
	return resp.StatusCode, resp.Header, raw, nil
}

// mpEnvelopeMessage extracts the message from an envelope body.
func mpEnvelopeMessage(raw []byte) string {
	var env struct {
		Message string `json:"message"`
		Msg     string `json:"msg"`
		Detail  string `json:"detail"`
	}
	if json.Unmarshal(raw, &env) == nil {
		for _, m := range []string{env.Message, env.Msg, env.Detail} {
			if strings.TrimSpace(m) != "" {
				return strings.TrimSpace(m)
			}
		}
	}
	return ""
}

// mpStatusError maps an HTTP status to a user-facing error, or nil
// for 2xx. 404 returns errMPNotFound so callers can treat "no such
// subscription" as a definitive negative.
func mpStatusError(status int, raw []byte) error {
	switch {
	case status >= 200 && status < 300:
		return nil
	case status == http.StatusNotFound:
		return errMPNotFound
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return fmt.Errorf("MoviePilot API Token 无效或无权限（HTTP %d）", status)
	case status >= 300 && status < 400:
		return fmt.Errorf("MoviePilot 返回重定向（HTTP %d），请检查地址（含子路径/协议）", status)
	default:
		if msg := mpEnvelopeMessage(raw); msg != "" {
			return fmt.Errorf("MoviePilot 返回 %d：%s", status, msg)
		}
		return fmt.Errorf("MoviePilot 返回 HTTP %d", status)
	}
}

// mpUnwrap decodes a response body and strips the
// {success,message,data} envelope when present. A success=false
// envelope is an error carrying the upstream message.
func mpUnwrap(raw []byte) (any, string, error) {
	var value any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		return nil, "", fmt.Errorf("MoviePilot 响应不是 JSON（地址可能不是 MoviePilot，或被反代拦截）")
	}
	if m, ok := value.(map[string]any); ok {
		if success, present := m["success"]; present {
			msg := mpStr(m, "message", "msg")
			if ok, isBool := success.(bool); isBool && !ok {
				if msg == "" {
					msg = "MoviePilot 操作失败"
				}
				return nil, msg, errors.New(msg)
			}
			return m["data"], msg, nil
		}
		if data, present := m["data"]; present {
			if _, hasMsg := m["message"]; hasMsg {
				return data, mpStr(m, "message"), nil
			}
		}
	}
	return value, "", nil
}

// mpAsList normalizes list-ish payloads: bare array, or an object
// wrapping one under list/items/results/data, or a single object.
func mpAsList(value any) []map[string]any {
	switch v := value.(type) {
	case []any:
		out := []map[string]any{}
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	case map[string]any:
		for _, key := range []string{"list", "items", "results", "subscribes", "data"} {
			if inner, present := v[key]; present {
				if list := mpAsList(inner); list != nil {
					return list
				}
			}
		}
		if mpStr(v, "name", "title") != "" || mpInt(v, "id", "tmdbid", "tmdb_id") != 0 {
			return []map[string]any{v}
		}
		return []map[string]any{}
	}
	return nil
}

// mpAsObject normalizes single-object payloads (object, first list
// element, or null/empty for "not subscribed").
func mpAsObject(value any) (map[string]any, bool) {
	switch v := value.(type) {
	case map[string]any:
		if len(v) == 0 {
			return nil, false
		}
		if mpStr(v, "name", "title") == "" &&
			mpInt(v, "id", "tmdbid", "tmdb_id", "bangumiid", "bangumi_id") == 0 {
			return nil, false
		}
		return v, true
	case []any:
		if list := mpAsList(v); len(list) > 0 {
			return list[0], true
		}
	}
	return nil, false
}

// --- defensive field extraction ---

func mpStr(m map[string]any, keys ...string) string {
	for _, key := range keys {
		switch v := m[key].(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		case json.Number:
			return v.String()
		case float64:
			if v == math.Trunc(v) {
				return strconv.FormatInt(int64(v), 10)
			}
			return strconv.FormatFloat(v, 'f', -1, 64)
		}
	}
	return ""
}

var mpDigitsRe = regexp.MustCompile(`-?\d+`)

func mpInt(m map[string]any, keys ...string) int64 {
	for _, key := range keys {
		switch v := m[key].(type) {
		case json.Number:
			if n, err := v.Int64(); err == nil {
				return n
			}
			if f, err := v.Float64(); err == nil {
				return int64(f)
			}
		case float64:
			return int64(v)
		case string:
			// Season may arrive as "第2季"; take the first integer.
			if digits := mpDigitsRe.FindString(strings.TrimSpace(v)); digits != "" {
				if n, err := strconv.ParseInt(digits, 10, 64); err == nil {
					return n
				}
			}
		}
	}
	return 0
}

func mpHas(m map[string]any, keys ...string) bool {
	for _, key := range keys {
		if v, present := m[key]; present && v != nil {
			return true
		}
	}
	return false
}

func mpFloat(m map[string]any, keys ...string) float64 {
	for _, key := range keys {
		switch v := m[key].(type) {
		case json.Number:
			if f, err := v.Float64(); err == nil {
				return f
			}
		case float64:
			return v
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				return f
			}
		}
	}
	return 0
}

// mpNormalizeType maps MP type values （电影/电视剧/movie/tv/综艺）
// to movie/tv/variety; unknown values pass through lower-cased.
func mpNormalizeType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "movie", "movies", "电影":
		return "movie"
	case "tv", "series", "电视剧", "剧集", "动漫", "anime":
		return "tv"
	case "variety", "综艺":
		return "variety"
	}
	return strings.ToLower(strings.TrimSpace(raw))
}

var mpStateLabels = map[string]string{
	"N": "新建", "R": "订阅中", "P": "待定", "S": "已暂停",
}

func mpStateLabel(state string) string {
	if label, ok := mpStateLabels[strings.ToUpper(strings.TrimSpace(state))]; ok {
		return label
	}
	return state
}

// --- subscription items ---

type moviePilotItem struct {
	ID           int64   `json:"id"`
	Name         string  `json:"name"`
	Year         string  `json:"year"`
	Type         string  `json:"type"` // movie | tv | variety
	Season       int64   `json:"season"`
	TmdbID       int64   `json:"tmdbId"`
	BangumiID    int64   `json:"bangumiId"`
	PosterURL    string  `json:"posterUrl"`
	State        string  `json:"state"`
	StateLabel   string  `json:"stateLabel"`
	TotalEpisode int64   `json:"totalEpisode"`
	LackEpisode  int64   `json:"lackEpisode"`
	Progress     float64 `json:"progress"` // 0..1, have/total episodes
	Vote         float64 `json:"vote"`
	Overview     string  `json:"overview"`
	Date         string  `json:"date"`
}

// mpPosterProxyURL routes a poster through a same-origin proxy:
// MP-host or image.tmdb.org posters via /api/moviepilot/poster,
// known media CDNs via the existing /api/media/poster whitelist,
// anything else dropped (letter fallback beats a broken img or an
// open proxy).
func mpPosterProxyURL(raw, base string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		raw = strings.TrimRight(base, "/") + raw
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil ||
		(u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	if originOf(raw) == originOf(base) ||
		(u.Scheme == "https" && strings.EqualFold(u.Hostname(), "image.tmdb.org")) {
		return "/api/moviepilot/poster?u=" + url.QueryEscape(raw)
	}
	if normalized, ok := widgets.NormalizeMediaPosterURL(raw); ok {
		return "/api/media/poster?u=" + url.QueryEscape(normalized)
	}
	return ""
}

func mpConvertSubscription(m map[string]any, base string) moviePilotItem {
	item := moviePilotItem{
		ID:           mpInt(m, "id"),
		Name:         mpStr(m, "name", "title"),
		Year:         mpYear(mpStr(m, "year", "release_date", "first_air_date")),
		Type:         mpNormalizeType(mpStr(m, "type", "media_type")),
		Season:       mpInt(m, "season"),
		TmdbID:       mpInt(m, "tmdbid", "tmdb_id", "tmdbId"),
		BangumiID:    mpInt(m, "bangumiid", "bangumi_id", "bangumiId"),
		State:        mpStr(m, "state", "status"),
		TotalEpisode: mpInt(m, "total_episode", "total_episodes", "totalEpisode"),
		LackEpisode:  mpInt(m, "lack_episode", "lack_episodes", "lackEpisode"),
		Vote:         mpFloat(m, "vote", "vote_average", "rating"),
		Overview:     mpStr(m, "overview", "description"),
		Date:         mpStr(m, "date", "last_update", "lastUpdate", "update_time"),
	}
	// media_source/media_id identity (newer MP) as a fallback.
	if item.TmdbID == 0 || item.BangumiID == 0 {
		source := strings.ToLower(mpStr(m, "media_source", "source"))
		mediaID := mpInt(m, "media_id")
		switch {
		case mediaID > 0 && strings.Contains(source, "bangumi"):
			if item.BangumiID == 0 {
				item.BangumiID = mediaID
			}
		case mediaID > 0 && (strings.Contains(source, "tmdb") || strings.Contains(source, "themoviedb")):
			if item.TmdbID == 0 {
				item.TmdbID = mediaID
			}
		}
	}
	item.StateLabel = mpStateLabel(item.State)
	item.PosterURL = mpPosterProxyURL(
		mpStr(m, "poster", "poster_path", "backdrop", "image"), base)
	if len([]rune(item.Overview)) > 600 {
		item.Overview = string([]rune(item.Overview)[:600]) + "…"
	}
	// Progress: lack_episode is authoritative when present;
	// current_episode is the fallback.
	if item.TotalEpisode > 0 {
		have := int64(-1)
		if mpHas(m, "lack_episode", "lack_episodes", "lackEpisode") {
			have = item.TotalEpisode - item.LackEpisode
		} else if current := mpInt(m, "completed_episode", "current_episode", "currentEpisode"); current > 0 {
			have = current
		}
		if have >= 0 {
			if have > item.TotalEpisode {
				have = item.TotalEpisode
			}
			if have < 0 {
				have = 0
			}
			item.Progress = math.Round(float64(have)/float64(item.TotalEpisode)*1000) / 1000
		}
	}
	return item
}

// mpYear extracts a 4-digit year prefix from a year/date string.
func mpYear(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 4 {
		if _, err := strconv.Atoi(raw[:4]); err == nil {
			return raw[:4]
		}
	}
	return ""
}

type moviePilotListResult struct {
	Ok         bool             `json:"ok"`
	Configured bool             `json:"configured"`
	Error      string           `json:"error,omitempty"`
	Items      []moviePilotItem `json:"items"`
}

// mpFetchSubscriptions lists subscriptions through an explicit
// client (shared by REST, widget, outbound check and MCP).
func mpFetchSubscriptions(ctx context.Context, client *mpClient) ([]moviePilotItem, error) {
	status, raw, err := client.do(ctx, http.MethodGet, "/api/v1/subscribe/list", nil)
	if err != nil {
		return nil, err
	}
	if err := mpStatusError(status, raw); err != nil {
		if errors.Is(err, errMPNotFound) {
			return nil, fmt.Errorf("MoviePilot 订阅接口不存在（HTTP 404，请确认地址与版本）")
		}
		return nil, err
	}
	value, _, err := mpUnwrap(raw)
	if err != nil {
		return nil, err
	}
	list := mpAsList(value)
	if list == nil {
		return nil, fmt.Errorf("MoviePilot 订阅列表格式无法识别")
	}
	items := make([]moviePilotItem, 0, len(list))
	for _, m := range list {
		items = append(items, mpConvertSubscription(m, client.base))
	}
	// Most recently updated first when dates are comparable;
	// otherwise MP's own order is preserved (stable sort).
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Date == "" || items[j].Date == "" {
			return false
		}
		return items[i].Date > items[j].Date
	})
	return items, nil
}

// --- subscription history （已完成） ---
// GET /api/v1/subscribe/history/{mtype} (mtype=电影/电视剧/音乐）,
// paginated page/count, total in X-Total-Count, bare list body.
// date is the completion time; state is null and TV episode counts
// are forced to 0 upstream, so history items carry no progress.

type mpHistoryResult struct {
	Items  []moviePilotItem
	Counts map[string]int // all/movie/tv, from X-Total-Count
}

type mpHistoryCacheEntry struct {
	key    string // base + token fingerprint
	at     time.Time
	result mpHistoryResult
}

const mpHistoryTTL = 5 * time.Minute

// mpHistoryPageSize / mpHistoryMaxItems bound history fetching:
// page through everything (the widget scrolls + searches, so all
// history must be present) up to a generous safety cap per type.
const (
	mpHistoryPageSize = 100
	mpHistoryMaxItems = 1000
)

// mpFetchHistoryType fetches all pages of one mtype's history and
// its X-Total-Count. Stops on a short/empty page or the cap.
func mpFetchHistoryType(ctx context.Context, client *mpClient, mtype, bucket string) ([]moviePilotItem, int, error) {
	items := []moviePilotItem{}
	total := 0
	for page := 1; ; page++ {
		path := fmt.Sprintf("/api/v1/subscribe/history/%s?page=%d&count=%d",
			url.PathEscape(mtype), page, mpHistoryPageSize)
		status, header, raw, err := client.doHeaders(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, 0, err
		}
		if err := mpStatusError(status, raw); err != nil {
			if errors.Is(err, errMPNotFound) {
				return nil, 0, fmt.Errorf("MoviePilot 历史订阅接口不存在（HTTP 404，请确认地址与版本）")
			}
			return nil, 0, err
		}
		value, _, err := mpUnwrap(raw)
		if err != nil {
			return nil, 0, err
		}
		list := mpAsList(value)
		if list == nil {
			return nil, 0, fmt.Errorf("MoviePilot 历史订阅格式无法识别")
		}
		for _, m := range list {
			item := mpConvertSubscription(m, client.base)
			item.Type = bucket
			item.State = ""
			item.StateLabel = "已完成"
			item.TotalEpisode, item.LackEpisode, item.Progress = 0, 0, 0
			items = append(items, item)
		}
		if n, err := strconv.Atoi(strings.TrimSpace(header.Get("X-Total-Count"))); err == nil && n > total {
			total = n
		}
		if len(list) < mpHistoryPageSize || len(items) >= total && total > 0 ||
			len(items) >= mpHistoryMaxItems {
			break
		}
	}
	if total < len(items) {
		total = len(items)
	}
	return items, total, nil
}

// moviePilotHistory fetches movie+tv history (merged, completion
// date desc) with a 5m cache keyed by address+token fingerprint,
// so toggling 订阅中/已完成 in the widget never refetches.
func (s *Server) moviePilotHistory(ctx context.Context, base, key string) (mpHistoryResult, error) {
	fp := fmt.Sprintf("%x", sha256.Sum256([]byte(key)))[:12]
	cacheKey := base + "|" + fp
	now := time.Now()
	if s.nowFunc != nil {
		now = s.nowFunc()
	}
	s.mpHistoryMu.Lock()
	if s.mpHistoryCache.key == cacheKey && now.Sub(s.mpHistoryCache.at) < mpHistoryTTL {
		cached := s.mpHistoryCache.result
		s.mpHistoryMu.Unlock()
		return cached, nil
	}
	s.mpHistoryMu.Unlock()

	client := s.mpClient(base, key)
	type histRes struct {
		items []moviePilotItem
		total int
		err   error
	}
	movieCh, tvCh := make(chan histRes, 1), make(chan histRes, 1)
	go func() {
		items, total, err := mpFetchHistoryType(ctx, client, "电影", "movie")
		movieCh <- histRes{items, total, err}
	}()
	go func() {
		items, total, err := mpFetchHistoryType(ctx, client, "电视剧", "tv")
		tvCh <- histRes{items, total, err}
	}()
	mr, tr := <-movieCh, <-tvCh
	movies, movieTotal, tv, tvTotal := mr.items, mr.total, tr.items, tr.total
	if mr.err != nil || tr.err != nil {
		// Serve stale history rather than blanking 已完成 on a
		// transient timeout (cache may be past TTL but same config).
		s.mpHistoryMu.Lock()
		stale, hit := s.mpHistoryCache, s.mpHistoryCache.key == cacheKey
		s.mpHistoryMu.Unlock()
		if hit {
			return stale.result, nil
		}
		if mr.err != nil {
			return mpHistoryResult{}, mr.err
		}
		return mpHistoryResult{}, tr.err
	}
	items := append(movies, tv...)
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Date == "" || items[j].Date == "" {
			return false
		}
		return items[i].Date > items[j].Date
	})
	result := mpHistoryResult{
		Items:  items,
		Counts: map[string]int{"all": movieTotal + tvTotal, "movie": movieTotal, "tv": tvTotal},
	}
	s.mpHistoryMu.Lock()
	s.mpHistoryCache = mpHistoryCacheEntry{key: cacheKey, at: now, result: result}
	s.mpHistoryMu.Unlock()
	return result, nil
}

// mpFindInHistory matches a title against completed subscriptions
// (5m-cached history), same identity/title rules as active.
func (s *Server) mpFindInHistory(ctx context.Context, base, key,
	title, year, kind string, tmdbID, bangumiID, season int64) (*moviePilotItem, error) {
	history, err := s.moviePilotHistory(ctx, base, key)
	if err != nil {
		return nil, err
	}
	for i := range history.Items {
		if mpItemMatches(history.Items[i], title, year, kind, tmdbID, bangumiID, season) {
			return &history.Items[i], nil
		}
	}
	return nil, nil
}

type mpActiveCacheEntry struct {
	key   string
	at    time.Time
	items []moviePilotItem
}

func (s *Server) moviePilotSubscriptions(ctx context.Context) moviePilotListResult {
	base, key, keyErr := s.moviePilotStored()
	result := moviePilotListResult{Items: []moviePilotItem{}}
	if keyErr != nil {
		result.Configured = base != ""
		result.Error = keyErr.Error()
		return result
	}
	if !moviePilotConfigured(base, key, nil) {
		result.Error = moviePilotUnconfiguredMsg
		return result
	}
	result.Configured = true
	items, err := mpFetchSubscriptions(ctx, s.mpClient(base, key))
	fp := fmt.Sprintf("%x", sha256.Sum256([]byte(key)))[:12]
	cacheKey := base + "|" + fp
	if err != nil {
		// Transient timeout/unreachable: serve last good list stale
		// (note flags it) instead of blanking the widget.
		s.mpActiveMu.Lock()
		stale, hit := s.mpActiveCache, s.mpActiveCache.key == cacheKey
		s.mpActiveMu.Unlock()
		if hit {
			result.Ok = true
			result.Items = stale.items
			result.Error = "MoviePilot 暂时不可达，显示上次数据（" + err.Error() + "）"
			return result
		}
		result.Error = err.Error()
		return result
	}
	s.mpActiveMu.Lock()
	s.mpActiveCache = mpActiveCacheEntry{key: cacheKey, at: time.Now(), items: items}
	s.mpActiveMu.Unlock()
	result.Ok = true
	result.Items = items
	return result
}

func (s *Server) handleMoviePilotSubscriptions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.moviePilotSubscriptions(r.Context()))
}

// mpWidgetSlice counts buckets and (only when limit > 0) truncates
// items for the widget. The widget passes limit=0 (all): the card
// scrolls and searches client-side, so nothing may be hidden. A
// positive limit (kept for callers/tests) applies per category
// under typeFilter=all so tabs never starve one category.
func mpWidgetSlice(items []moviePilotItem, limit int, typeFilter string) (map[string]int, []moviePilotItem) {
	counts := map[string]int{"all": 0, "movie": 0, "tv": 0}
	for _, item := range items {
		counts["all"]++
		if item.Type == "movie" {
			counts["movie"]++
		} else {
			counts["tv"]++
		}
	}
	out := []moviePilotItem{}
	kept := map[string]int{}
	for _, item := range items {
		bucket := "tv"
		if item.Type == "movie" {
			bucket = "movie"
		}
		switch typeFilter {
		case "movie":
			if bucket != "movie" {
				continue
			}
		case "tv":
			if bucket != "tv" {
				continue
			}
		}
		if limit > 0 {
			if typeFilter == "all" {
				if kept[bucket] >= limit {
					continue
				}
			} else if len(out) >= limit {
				continue
			}
		}
		kept[bucket]++
		out = append(out, item)
	}
	return counts, out
}

// moviePilotWidgetData is the Deps callback for the
// moviepilot-subscriptions widget: active subscriptions
// (items/counts/total, as before) plus history under "history"
// ({counts, items, error?}) for the 订阅中/已完成 toggle. History
// counts come from X-Total-Count (pre-truncation totals); a history
// failure degrades to history.error without blanking the active
// list. MCP widget-data passthrough carries both modes.
func (s *Server) moviePilotWidgetData(ctx context.Context, limit int, typeFilter string) (any, error) {
	// Active list and history in parallel: sequential fetches (each
	// up to the 15s client timeout) blew the widget fetch budget
	// and surfaced as 连接超时 even when MP was merely slow.
	type histOutcome struct {
		history mpHistoryResult
		err     error
		ok      bool
	}
	histCh := make(chan histOutcome, 1)
	if base, key, keyErr := s.moviePilotStored(); keyErr == nil && moviePilotConfigured(base, key, nil) {
		go func() {
			h, err := s.moviePilotHistory(ctx, base, key)
			histCh <- histOutcome{h, err, true}
		}()
	} else {
		histCh <- histOutcome{}
	}
	result := s.moviePilotSubscriptions(ctx)
	counts, items := mpWidgetSlice(result.Items, limit, typeFilter)
	total := counts["all"]
	if typeFilter == "movie" || typeFilter == "tv" {
		total = counts[typeFilter]
	}
	out := map[string]any{
		"configured": result.Configured,
		"ok":         result.Ok,
		"total":      total,
		"counts":     counts,
		"items":      items,
		"history": map[string]any{
			"counts": map[string]int{"all": 0, "movie": 0, "tv": 0},
			"items":  []moviePilotItem{},
		},
	}
	if result.Error != "" {
		out["error"] = result.Error
	}
	switch {
	case !result.Configured:
		out["note"] = moviePilotUnconfiguredMsg
	case result.Ok && total == 0:
		out["note"] = "暂无订阅"
	}
	if outcome := <-histCh; result.Configured && result.Ok && outcome.ok {
		history, err := outcome.history, outcome.err
		if err != nil {
			out["history"] = map[string]any{
				"counts": map[string]int{"all": 0, "movie": 0, "tv": 0},
				"items":  []moviePilotItem{},
				"error":  err.Error(),
			}
		} else {
			_, historyItems := mpWidgetSlice(history.Items, limit, typeFilter)
			out["history"] = map[string]any{
				"counts": history.Counts,
				"items":  historyItems,
			}
		}
	}
	return out, nil
}

// --- test connection ---

type moviePilotTestResult struct {
	Ok                bool   `json:"ok"`
	Message           string `json:"message"`
	LatencyMs         int64  `json:"latencyMs"`
	SubscriptionCount int    `json:"subscriptionCount"`
}

type moviePilotTestRequest struct {
	URL *string `json:"url"`
	Key *string `json:"key"`
}

// moviePilotTest probes the (possibly unsaved) configuration with a
// real subscription-list call. The stored Token is only used when
// the probed address stays on the stored origin.
func (s *Server) moviePilotTest(ctx context.Context, req moviePilotTestRequest) moviePilotTestResult {
	storedURL, storedKey, keyErr := s.moviePilotStored()
	base := storedURL
	if req.URL != nil && strings.TrimSpace(*req.URL) != "" {
		normalized, err := validateMoviePilotURL(*req.URL)
		if err != nil {
			return moviePilotTestResult{Message: err.Error()}
		}
		base = normalized
	}
	key := ""
	if req.Key != nil {
		key = strings.TrimSpace(*req.Key)
	}
	if key == "" {
		if keyErr != nil {
			return moviePilotTestResult{Message: keyErr.Error()}
		}
		if base != "" && storedURL != "" && !sameOrigin(storedURL, base) {
			return moviePilotTestResult{Message: "地址已更换，请填写该地址的 API Token 再测试（已存 Token 不会发送到新地址）"}
		}
		key = storedKey
	}
	if base == "" {
		return moviePilotTestResult{Message: "未填写 MoviePilot 地址"}
	}
	if key == "" {
		return moviePilotTestResult{Message: "未填写 MoviePilot API Token"}
	}
	start := time.Now()
	client := s.mpClient(base, key)
	if status, raw, perr := client.do(ctx, http.MethodGet, "/api/v1/system/ping", nil); perr == nil {
		if serr := mpStatusError(status, raw); serr != nil && !errors.Is(serr, errMPNotFound) {
			return moviePilotTestResult{Message: serr.Error(), LatencyMs: time.Since(start).Milliseconds()}
		}
	}
	items, err := mpFetchSubscriptions(ctx, client)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return moviePilotTestResult{Message: err.Error(), LatencyMs: latency}
	}
	return moviePilotTestResult{
		Ok: true, LatencyMs: latency, SubscriptionCount: len(items),
		Message: fmt.Sprintf("连接成功，当前订阅 %d 条", len(items)),
	}
}

func (s *Server) handleTestMoviePilot(w http.ResponseWriter, r *http.Request) {
	var req moviePilotTestRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	writeJSON(w, http.StatusOK, s.moviePilotTest(r.Context(), req))
}

// --- subscribe / status ---

// mpFlexString accepts a JSON string or number (year as 2024 or
// "2024" from different frontend paths).
type mpFlexString string

func (f *mpFlexString) UnmarshalJSON(raw []byte) error {
	if string(raw) == "null" {
		*f = ""
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		*f = mpFlexString(strings.TrimSpace(s))
		return nil
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		*f = mpFlexString(n.String())
		return nil
	}
	return fmt.Errorf("invalid string value")
}

type moviePilotSubscribeRequest struct {
	Title      string       `json:"title"`
	Name       string       `json:"name"` // alias
	Year       mpFlexString `json:"year"`
	Kind       string       `json:"kind"` // movie | movies | tv | variety
	TmdbID     int64        `json:"tmdbId"`
	TmdbIDAlt  int64        `json:"tmdbid"`
	BangumiID  int64        `json:"bangumiId"`
	BangumiAlt int64        `json:"bangumiid"`
	Season     int64        `json:"season"`
}

func (req *moviePilotSubscribeRequest) normalize() error {
	req.Title = strings.TrimSpace(req.Title)
	if req.Title == "" {
		req.Title = strings.TrimSpace(req.Name)
	}
	if req.Title == "" || len([]rune(req.Title)) > 200 {
		return fmt.Errorf("title 必填且不超过 200 字")
	}
	req.Kind = mpNormalizeType(req.Kind)
	if req.Kind != "movie" && req.Kind != "tv" && req.Kind != "variety" {
		return fmt.Errorf("kind 必须是 movie / tv / variety")
	}
	if req.TmdbID == 0 {
		req.TmdbID = req.TmdbIDAlt
	}
	if req.BangumiID == 0 {
		req.BangumiID = req.BangumiAlt
	}
	if req.TmdbID < 0 || req.BangumiID < 0 {
		return fmt.Errorf("tmdbId/bangumiId 无效")
	}
	if req.Season < 0 || req.Season > 99 {
		return fmt.Errorf("season 无效")
	}
	if year := mpYear(string(req.Year)); year != "" {
		req.Year = mpFlexString(year)
	} else if strings.TrimSpace(string(req.Year)) != "" {
		return fmt.Errorf("year 无效")
	}
	return nil
}

type moviePilotSubscribeResult struct {
	Ok           bool            `json:"ok"`
	State        string          `json:"state"` // subscribed | already | completed | pending | error
	Message      string          `json:"message"`
	Subscription *moviePilotItem `json:"subscription,omitempty"`
}

var mpSeasonSuffixRe = regexp.MustCompile(`第[0-9一二三四五六七八九十]+[季部]$`)

// mpNormalizeTitle folds a title for exact-match comparison:
// case/space/punctuation-insensitive, season suffix stripped.
func mpNormalizeTitle(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return mpSeasonSuffixRe.ReplaceAllString(b.String(), "")
}

func mpKindCompatible(want, got string) bool {
	if want == "" || got == "" {
		return true
	}
	if want == got {
		return true
	}
	// Variety is subscribed as tv in MoviePilot.
	return (want == "tv" && got == "variety") || (want == "variety" && got == "tv")
}

// mpItemMatches reports whether a subscription item is the
// requested title (identity first, then exact title+year+kind),
// honoring an explicit season.
func mpItemMatches(item moviePilotItem, title, year, kind string, tmdbID, bangumiID, season int64) bool {
	if season > 0 && item.Season > 0 && item.Season != season {
		return false
	}
	if tmdbID > 0 && item.TmdbID == tmdbID {
		return true
	}
	if bangumiID > 0 && item.BangumiID == bangumiID {
		return true
	}
	if tmdbID > 0 || bangumiID > 0 {
		return false
	}
	if mpNormalizeTitle(item.Name) != mpNormalizeTitle(title) {
		return false
	}
	if year != "" && item.Year != "" && item.Year != year {
		return false
	}
	return mpKindCompatible(kind, item.Type)
}

// mpFindExisting checks the media endpoint (tmdb identity) or the
// subscription list for an existing subscription.
func mpFindExisting(ctx context.Context, client *mpClient,
	title, year, kind string, tmdbID, bangumiID, season int64) (*moviePilotItem, error) {
	if tmdbID > 0 {
		status, raw, err := client.do(ctx, http.MethodGet,
			"/api/v1/subscribe/media/tmdb:"+strconv.FormatInt(tmdbID, 10), nil)
		if err == nil {
			if statusErr := mpStatusError(status, raw); statusErr == nil {
				value, _, unwrapErr := mpUnwrap(raw)
				if unwrapErr == nil {
					if obj, found := mpAsObject(value); found {
						item := mpConvertSubscription(obj, client.base)
						if mpItemMatches(item, title, year, kind, tmdbID, bangumiID, season) {
							return &item, nil
						}
						// Subscribed, but a different season:
						// the requested season is not covered.
						return nil, nil
					}
					return nil, nil // definitive empty
				}
			} else if errors.Is(statusErr, errMPNotFound) {
				return nil, nil
			}
			// Other failures (5xx, envelope error, bad JSON) fall
			// through to the authoritative list check.
		}
	}
	items, err := mpFetchSubscriptions(ctx, client)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if mpItemMatches(items[i], title, year, kind, tmdbID, bangumiID, season) {
			return &items[i], nil
		}
	}
	return nil, nil
}

type mpSearchCandidate struct {
	tmdbID, bangumiID int64
	titles            []string
	year, typ         string
}

func mpParseSearchCandidate(m map[string]any) mpSearchCandidate {
	c := mpSearchCandidate{
		tmdbID:    mpInt(m, "tmdbid", "tmdb_id", "tmdbId"),
		bangumiID: mpInt(m, "bangumiid", "bangumi_id", "bangumiId"),
		year:      mpYear(mpStr(m, "year", "release_date", "first_air_date", "date")),
		typ:       mpNormalizeType(mpStr(m, "type", "media_type")),
	}
	for _, key := range []string{"title", "name", "original_title", "original_name", "en_title"} {
		if t := mpStr(m, key); t != "" {
			c.titles = append(c.titles, t)
		}
	}
	// "tmdb:123" / "bangumi:123" style ids and media_source+media_id.
	for _, rawID := range []string{mpStr(m, "id"), mpStr(m, "media_id")} {
		if prefix, digits, found := strings.Cut(rawID, ":"); found {
			if n, err := strconv.ParseInt(strings.TrimSpace(digits), 10, 64); err == nil && n > 0 {
				switch strings.ToLower(prefix) {
				case "tmdb", "themoviedb":
					if c.tmdbID == 0 {
						c.tmdbID = n
					}
				case "bangumi":
					if c.bangumiID == 0 {
						c.bangumiID = n
					}
				}
			}
		}
	}
	source := strings.ToLower(mpStr(m, "media_source", "source"))
	if mediaID := mpInt(m, "media_id"); mediaID > 0 {
		switch {
		case strings.Contains(source, "bangumi"):
			if c.bangumiID == 0 {
				c.bangumiID = mediaID
			}
		case strings.Contains(source, "tmdb") || strings.Contains(source, "themoviedb"):
			if c.tmdbID == 0 {
				c.tmdbID = mediaID
			}
		}
	}
	return c
}

// mpRecognize calls GET /api/v1/media/recognize and accepts only an
// exact normalized title match (year within 1, kind compatible).
func mpRecognize(ctx context.Context, client *mpClient, title, year, kind string) (int64, int64, bool) {
	q := url.Values{"title": {title}}
	if year != "" {
		q.Set("subtitle", year)
	}
	status, raw, err := client.do(ctx, http.MethodGet, "/api/v1/media/recognize?"+q.Encode(), nil)
	if err != nil || mpStatusError(status, raw) != nil {
		return 0, 0, false
	}
	value, _, err := mpUnwrap(raw)
	if err != nil {
		return 0, 0, false
	}
	obj, found := mpAsObject(value)
	if !found {
		return 0, 0, false
	}
	info, found := mpAsObject(obj["media_info"])
	if !found {
		info = obj
	}
	c := mpParseSearchCandidate(info)
	if c.tmdbID == 0 && c.bangumiID == 0 {
		return 0, 0, false
	}
	want := mpNormalizeTitle(title)
	titleOK := false
	for _, t := range c.titles {
		if mpNormalizeTitle(t) == want {
			titleOK = true
			break
		}
	}
	if !titleOK || !mpKindCompatible(kind, c.typ) {
		return 0, 0, false
	}
	if year != "" && c.year != "" {
		wy, _ := strconv.Atoi(year)
		gy, _ := strconv.Atoi(c.year)
		if wy-gy > 1 || gy-wy > 1 {
			return 0, 0, false
		}
	}
	return c.tmdbID, c.bangumiID, true
}

// mpResolveIdentity searches MP media recognition for an exact
// title (+year, +kind) match when the caller has no tmdb/bangumi
// id. Ambiguous exact matches are an error, never a guess.
func mpResolveIdentity(ctx context.Context, client *mpClient,
	title, year, kind string) (tmdbID, bangumiID int64, err error) {
	mpType := "tv"
	if kind == "movie" {
		mpType = "movie"
	}
	// MP v3 recognize first (verified): exact title/year/type match
	// on data.media_info, else fall through to media search.
	if tmdbID, bangumiID, ok := mpRecognize(ctx, client, title, year, kind); ok {
		return tmdbID, bangumiID, nil
	}
	q := url.Values{"title": {title}, "type": {"media"}, "page": {"1"}, "count": {"8"}, "media_source": {"themoviedb"}}
	_ = mpType
	status, raw, err := client.do(ctx, http.MethodGet, "/api/v1/media/search?"+q.Encode(), nil)
	if err != nil {
		return 0, 0, err
	}
	if err := mpStatusError(status, raw); err != nil {
		if errors.Is(err, errMPNotFound) {
			return 0, 0, fmt.Errorf("MoviePilot 媒体搜索接口不存在（HTTP 404，请确认版本）")
		}
		return 0, 0, err
	}
	value, _, err := mpUnwrap(raw)
	if err != nil {
		return 0, 0, err
	}
	want := mpNormalizeTitle(title)
	identities := map[[2]int64]bool{}
	var matched []mpSearchCandidate
	for _, m := range mpAsList(value) {
		c := mpParseSearchCandidate(m)
		if c.tmdbID == 0 && c.bangumiID == 0 {
			continue
		}
		titleOK := false
		for _, t := range c.titles {
			if mpNormalizeTitle(t) == want {
				titleOK = true
				break
			}
		}
		if !titleOK || !mpKindCompatible(kind, c.typ) {
			continue
		}
		if year != "" && c.year != "" && c.year != year {
			continue
		}
		matched = append(matched, c)
		identities[[2]int64{c.tmdbID, c.bangumiID}] = true
	}
	switch {
	case len(matched) == 0:
		return 0, 0, fmt.Errorf("未在 MoviePilot 中找到与《%s》精确匹配的条目，请在 MoviePilot 中手动搜索订阅", title)
	case len(identities) > 1:
		return 0, 0, fmt.Errorf("MoviePilot 中有多个与《%s》同名同年的条目，无法唯一确定，请在 MoviePilot 中手动订阅", title)
	}
	return matched[0].tmdbID, matched[0].bangumiID, nil
}

// moviePilotSubscribe resolves, dedupes and creates a subscription.
// Validation problems return an error (HTTP 400); every business
// outcome is a 200 result with state subscribed/already/error.
func (s *Server) moviePilotSubscribeSync(ctx context.Context,
	req moviePilotSubscribeRequest) (moviePilotSubscribeResult, error) {
	if err := req.normalize(); err != nil {
		return moviePilotSubscribeResult{}, err
	}
	fail := func(msg string) (moviePilotSubscribeResult, error) {
		return moviePilotSubscribeResult{State: "error", Message: msg}, nil
	}
	base, key, keyErr := s.moviePilotStored()
	if keyErr != nil {
		return fail(keyErr.Error())
	}
	if !moviePilotConfigured(base, key, nil) {
		return fail(moviePilotUnconfiguredMsg)
	}
	// MP create is synchronous (TMDB/fanart/notify/search queue,
	// measured ~14s, worse when busy): 60s so a committed
	// subscription is not misreported as failure.
	client := newMPClient(base, key, s.proxyFor(outbound.MoviePilot), 60*time.Second)
	tmdbID, bangumiID := req.TmdbID, req.BangumiID
	if tmdbID == 0 && bangumiID == 0 {
		var err error
		tmdbID, bangumiID, err = mpResolveIdentity(ctx, client,
			req.Title, string(req.Year), req.Kind)
		if err != nil {
			return fail(err.Error())
		}
	}
	existing, err := mpFindExisting(ctx, client, req.Title,
		string(req.Year), req.Kind, tmdbID, bangumiID, req.Season)
	if err != nil {
		return fail(err.Error())
	}
	if existing != nil {
		return moviePilotSubscribeResult{
			Ok: true, State: "already", Subscription: existing,
			Message: fmt.Sprintf("《%s》已在 MoviePilot 订阅中", req.Title),
		}, nil
	}
	// Completed subscriptions must not be re-subscribed. A history
	// lookup failure does not block subscribing (active dedupe
	// above already ran); a known history match does.
	if done, herr := s.mpFindInHistory(ctx, base, key, req.Title,
		string(req.Year), req.Kind, tmdbID, bangumiID, req.Season); herr == nil && done != nil {
		return moviePilotSubscribeResult{
			Ok: true, State: "completed", Subscription: done,
			Message: fmt.Sprintf("《%s》已完成订阅，不能重复订阅", req.Title),
		}, nil
	}
	// MP v3 (verified on Jackie's NAS): type is Chinese and the
	// identity is media_source + media_id (tmdbid was removed).
	mpType := "电视剧"
	if req.Kind == "movie" {
		mpType = "电影"
	}
	body := map[string]any{"name": req.Title, "type": mpType}
	if req.Year != "" {
		body["year"] = string(req.Year)
	}
	if tmdbID > 0 {
		body["media_source"] = "themoviedb"
		body["media_id"] = strconv.FormatInt(tmdbID, 10)
	} else if bangumiID > 0 {
		body["media_source"] = "bangumi"
		body["media_id"] = strconv.FormatInt(bangumiID, 10)
	}
	if req.Kind != "movie" && req.Season > 0 {
		body["season"] = req.Season
	}
	status, raw, err := client.do(ctx, http.MethodPost, "/api/v1/subscribe/", body)
	if err != nil {
		return fail(err.Error())
	}
	alreadyMsg := func(msg string) bool {
		return strings.Contains(msg, "已存在") || strings.Contains(msg, "已订阅") ||
			strings.Contains(strings.ToLower(msg), "already")
	}
	if status == http.StatusConflict || alreadyMsg(mpEnvelopeMessage(raw)) {
		// Created between our check and POST, or MP dedupes itself.
		found, _ := mpFindExisting(ctx, client, req.Title,
			string(req.Year), req.Kind, tmdbID, bangumiID, req.Season)
		return moviePilotSubscribeResult{
			Ok: true, State: "already", Subscription: found,
			Message: fmt.Sprintf("《%s》已在 MoviePilot 订阅中", req.Title),
		}, nil
	}
	if err := mpStatusError(status, raw); err != nil {
		return fail(err.Error())
	}
	value, message, err := mpUnwrap(raw)
	if err != nil {
		if alreadyMsg(err.Error()) {
			return moviePilotSubscribeResult{
				Ok: true, State: "already",
				Message: fmt.Sprintf("《%s》已在 MoviePilot 订阅中", req.Title),
			}, nil
		}
		return fail(err.Error())
	}
	var subscription *moviePilotItem
	if obj, found := mpAsObject(value); found {
		item := mpConvertSubscription(obj, base)
		subscription = &item
	}
	if subscription == nil || subscription.ID == 0 {
		// Best effort: read the created row back from the list.
		if found, ferr := mpFindExisting(ctx, client, req.Title,
			string(req.Year), req.Kind, tmdbID, bangumiID, req.Season); ferr == nil && found != nil {
			subscription = found
		}
	}
	if subscription == nil {
		subscription = &moviePilotItem{
			Name: req.Title, Year: string(req.Year), Type: req.Kind,
			Season: req.Season, TmdbID: tmdbID, BangumiID: bangumiID,
			State: "R", StateLabel: mpStateLabel("R"),
		}
	}
	if message == "" {
		message = fmt.Sprintf("已订阅《%s》", req.Title)
	}
	return moviePilotSubscribeResult{
		Ok: true, State: "subscribed", Message: message,
		Subscription: subscription,
	}, nil
}

// --- async subscribe jobs ---
// MP POST /subscribe/ can take tens of seconds; blocking the UI on
// it (old 15s timeout) produced false failures for subscriptions MP
// had already committed. Subscribe now runs as a background job:
// callers wait a short grace period, then get state=pending and
// poll subscribe/status (which reports pending) until active.

type mpSubscribeJob struct {
	done     chan struct{}
	result   moviePilotSubscribeResult
	finished time.Time
}

func mpSubscribeKeys(title, year, kind string, tmdbID, bangumiID, season int64) []string {
	keys := []string{fmt.Sprintf("t|%s|%s|%s|%d", kind, mpNormalizeTitle(title), year, season)}
	if tmdbID > 0 {
		keys = append(keys, fmt.Sprintf("tmdb|%d|%d", tmdbID, season))
	}
	if bangumiID > 0 {
		keys = append(keys, fmt.Sprintf("bgm|%d|%d", bangumiID, season))
	}
	return keys
}

// mpSubscribeJobFor returns the job matching any alias, pruning
// finished jobs older than 2 minutes.
func (s *Server) mpSubscribeJobFor(keys []string) *mpSubscribeJob {
	s.mpSubMu.Lock()
	defer s.mpSubMu.Unlock()
	now := time.Now()
	for k, j := range s.mpSubJobs {
		select {
		case <-j.done:
			if now.Sub(j.finished) > 2*time.Minute {
				delete(s.mpSubJobs, k)
			}
		default:
		}
	}
	for _, k := range keys {
		if j := s.mpSubJobs[k]; j != nil {
			return j
		}
	}
	return nil
}

func (j *mpSubscribeJob) running() bool {
	select {
	case <-j.done:
		return false
	default:
		return true
	}
}

// moviePilotSubscribe starts (or joins) a background subscribe job
// and waits up to the grace period for a final result; otherwise
// returns state=pending. Duplicate clicks join the same job, so MP
// never receives a second create for one intent.
func (s *Server) moviePilotSubscribe(ctx context.Context,
	req moviePilotSubscribeRequest) (moviePilotSubscribeResult, error) {
	if err := req.normalize(); err != nil {
		return moviePilotSubscribeResult{}, err
	}
	keys := mpSubscribeKeys(req.Title, string(req.Year), req.Kind,
		req.TmdbID, req.BangumiID, req.Season)
	job := s.mpSubscribeJobFor(keys)
	if job == nil || !job.running() {
		s.mpSubMu.Lock()
		if s.mpSubJobs == nil {
			s.mpSubJobs = map[string]*mpSubscribeJob{}
		}
		// Re-check under lock: a concurrent identical request may
		// have registered while we were looking.
		job = nil
		for _, k := range keys {
			if existing := s.mpSubJobs[k]; existing != nil && existing.running() {
				job = existing
				break
			}
		}
		if job == nil {
			job = &mpSubscribeJob{done: make(chan struct{})}
			for _, k := range keys {
				s.mpSubJobs[k] = job
			}
			go func() {
				bg, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				result, err := s.moviePilotSubscribeSync(bg, req)
				if err != nil {
					result = moviePilotSubscribeResult{State: "error", Message: err.Error()}
				}
				job.result = result
				job.finished = time.Now()
				close(job.done)
			}()
		}
		s.mpSubMu.Unlock()
	}
	wait := s.mpSubscribeWait
	if wait <= 0 {
		wait = 2500 * time.Millisecond
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-job.done:
		return job.result, nil
	case <-timer.C:
	case <-ctx.Done():
	}
	return moviePilotSubscribeResult{
		Ok: true, State: "pending",
		Message: "已提交 MoviePilot，正在确认订阅状态…",
	}, nil
}

func (s *Server) handleMoviePilotSubscribe(w http.ResponseWriter, r *http.Request) {
	var req moviePilotSubscribeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.moviePilotSubscribe(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

type moviePilotStatusResult struct {
	Configured bool `json:"configured"`
	// Status: none | pending （已提交确认中） | active | completed.
	Status  string `json:"status,omitempty"`
	Pending bool   `json:"pending,omitempty"`
	// JobState: error when a finished background job failed and MP
	// has no such subscription (real failure, retry is safe).
	JobState string `json:"jobState,omitempty"`
	// Subscribed is kept for compatibility: true only when active.
	Subscribed   bool            `json:"subscribed"`
	Completed    bool            `json:"completed"`
	Ok           bool            `json:"ok"` // the lookup itself succeeded
	State        string          `json:"state,omitempty"`
	Message      string          `json:"message,omitempty"`
	Subscription *moviePilotItem `json:"subscription,omitempty"`
}

func (s *Server) moviePilotSubscribeStatus(ctx context.Context,
	title, year, kind string, tmdbID, bangumiID, season int64) moviePilotStatusResult {
	base, key, keyErr := s.moviePilotStored()
	if keyErr != nil {
		return moviePilotStatusResult{Configured: base != "", Message: keyErr.Error()}
	}
	if !moviePilotConfigured(base, key, nil) {
		return moviePilotStatusResult{Message: moviePilotUnconfiguredMsg}
	}
	job := s.mpSubscribeJobFor(mpSubscribeKeys(title, year, kind, tmdbID, bangumiID, season))
	pendingResult := moviePilotStatusResult{
		Configured: true, Ok: true, Status: "pending", Pending: true,
		Message: "已提交 MoviePilot，正在确认订阅状态…",
	}
	found, err := mpFindExisting(ctx, s.mpClient(base, key),
		title, year, kind, tmdbID, bangumiID, season)
	if err != nil {
		if job != nil && job.running() {
			return pendingResult
		}
		return moviePilotStatusResult{Configured: true, Message: err.Error()}
	}
	result := moviePilotStatusResult{Configured: true, Ok: true, Status: "none"}
	if found != nil {
		result.Status = "active"
		result.Subscribed = true
		result.State = found.State
		result.Subscription = found
		result.Message = "已在 MoviePilot 订阅中"
		return result
	}
	done, herr := s.mpFindInHistory(ctx, base, key,
		title, year, kind, tmdbID, bangumiID, season)
	if herr != nil {
		// Active lookup succeeded; history unknown must not blank
		// the button, but say so (subscribe POST re-checks).
		result.Message = "历史订阅状态确认失败：" + herr.Error()
		return result
	}
	if done != nil {
		result.Status = "completed"
		result.Completed = true
		result.State = "completed"
		result.Subscription = done
		result.Message = "已完成订阅，不能重复订阅"
		return result
	}
	// MP has nothing (yet): a running job means pending, a finished
	// failed job is a real error the UI may retry. MP lookup above
	// wins over job state, so a create that committed despite a
	// client timeout still reports active, never failure.
	if job != nil && job.running() {
		return pendingResult
	}
	if job != nil && job.result.State == "error" {
		result.JobState = "error"
		result.Message = job.result.Message
	}
	return result
}

func (s *Server) handleMoviePilotSubscribeStatus(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	title := strings.TrimSpace(q.Get("title"))
	kind := mpNormalizeType(q.Get("kind"))
	if kind != "" && kind != "movie" && kind != "tv" && kind != "variety" {
		writeError(w, http.StatusBadRequest, "kind 必须是 movie / tv / variety")
		return
	}
	parseID := func(name string) (int64, bool) {
		raw := strings.TrimSpace(q.Get(name))
		if raw == "" {
			return 0, true
		}
		n, err := strconv.ParseInt(raw, 10, 64)
		return n, err == nil && n >= 0
	}
	tmdbID, ok1 := parseID("tmdbId")
	bangumiID, ok2 := parseID("bangumiId")
	season, ok3 := parseID("season")
	if !ok1 || !ok2 || !ok3 || season > 99 {
		writeError(w, http.StatusBadRequest, "tmdbId/bangumiId/season 无效")
		return
	}
	if title == "" && tmdbID == 0 && bangumiID == 0 {
		writeError(w, http.StatusBadRequest, "title 或 tmdbId/bangumiId 必填其一")
		return
	}
	year := mpYear(q.Get("year"))
	writeJSON(w, http.StatusOK, s.moviePilotSubscribeStatus(
		r.Context(), title, year, kind, tmdbID, bangumiID, season))
}

// --- poster proxy ---

// handleMoviePilotPoster: GET /api/moviepilot/poster?u=<url>
// Only the configured MP origin or https://image.tmdb.org may be
// fetched (redirects re-validated per hop); the API Token is sent
// only to the MP origin itself. Auth required, cached like the
// TMDB poster proxy.
func (s *Server) handleMoviePilotPoster(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("u"))
	base, key, _ := s.moviePilotStored()
	if !mpPosterTargetAllowed(raw, base) {
		writeError(w, http.StatusBadRequest, "海报地址不在允许范围内")
		return
	}
	u, _ := url.Parse(raw)
	category := outbound.MoviePilot
	if strings.EqualFold(u.Hostname(), "image.tmdb.org") {
		category = outbound.TMDBImage
	}
	proxyURL := s.proxyStringFor(category)
	servePosterWithFetch(w, r, "mp|"+raw, func() (tmdbPosterEntry, error) {
		return fetchMoviePilotPoster(r, proxyURL, raw, base, key)
	})
}

func mpPosterTargetAllowed(raw, base string) bool {
	if raw == "" || len(raw) > 2048 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil ||
		(u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if base != "" && originOf(raw) == originOf(base) {
		return true
	}
	return u.Scheme == "https" && strings.EqualFold(u.Hostname(), "image.tmdb.org")
}

func fetchMoviePilotPoster(r *http.Request, proxyURL, upstream, base, key string) (tmdbPosterEntry, error) {
	client, err := widgets.NewTMDBHTTPClient(proxyURL)
	if err != nil {
		return tmdbPosterEntry{}, err
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || !mpPosterTargetAllowed(req.URL.String(), base) {
			return http.ErrUseLastResponse
		}
		if originOf(req.URL.String()) != originOf(base) {
			req.Header.Del("X-API-KEY")
		}
		return nil
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, upstream, nil)
	if err != nil {
		return tmdbPosterEntry{}, errPosterFetch
	}
	req.Header.Set("User-Agent", "Leopanel/0.1")
	req.Header.Set("Accept", "image/*")
	if key != "" && base != "" && originOf(upstream) == originOf(base) {
		req.Header.Set("X-API-KEY", key)
	}
	resp, err := client.Do(req)
	if err != nil {
		if proxyURL != "" {
			return tmdbPosterEntry{}, errPosterProxy
		}
		return tmdbPosterEntry{}, errPosterFetch
	}
	defer resp.Body.Close()
	return readPosterResponse(resp)
}

// --- outbound connection check ---

// checkMoviePilot is the real outbound check for the moviepilot
// category: subscription list with the Token, business-validated,
// following the (possibly unsaved) proxy toggle via proxy.
func (s *Server) checkMoviePilot(ctx context.Context, proxy *url.URL) outboundStatus {
	base, key, keyErr := s.moviePilotStored()
	if keyErr != nil {
		return outboundStatus{Status: "error", Message: keyErr.Error()}
	}
	if !moviePilotConfigured(base, key, nil) {
		return outboundStatus{Status: "unconfigured", Message: "未配置 MoviePilot 地址与 API Token"}
	}
	start := time.Now()
	cctx, cancel := context.WithTimeout(ctx, outboundCheckTimeout)
	defer cancel()
	items, err := mpFetchSubscriptions(cctx,
		newMPClient(base, key, proxy, outboundCheckTimeout))
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return outboundStatus{Status: "error", LatencyMs: latency, Message: err.Error()}
	}
	return outboundStatus{Status: "ok", LatencyMs: latency,
		Message: fmt.Sprintf("订阅 %d 条", len(items))}
}
