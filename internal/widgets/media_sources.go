package widgets

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/liuziyi16/leopanel/internal/outbound"
)

// Keyless media sources for the media-recommendations widget.
//
// Endpoint URLs and channel ids below are factual interface details
// (the same public web endpoints the platforms' own sites call),
// cross-checked against the module list of MoviePilot's 聚合搜索
// (exploreservicesselfuse) plugin and verified live where reachable.
// All parsing code here is original to Leopanel; no plugin code was
// copied (it carries no license).
//
// Every source is failure-isolated: one dead platform only drops its
// own tab entry (and is named in the widget note), never the card.

const mediaUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) " +
	"AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36"

// Tencent/CCTV are sensitive to the exact browser profile their
// public web endpoints expect; keep the newer Chrome profile used
// by the reference implementation for those two sources.
const mediaBrowserUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) " +
	"AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

type mediaSourceDef struct {
	id       string
	label    string
	category string // outbound proxy category
	base     string // default API base (no trailing slash)
	fetch    func(ctx context.Context, client *http.Client, base string, limit int, now time.Time) (movies, tv, variety []mediaItem, note string, err error)
}

// mediaSourceDefs in display/aggregate order (TMDB, when configured,
// is prepended by the caller).
var mediaSourceDefs = []mediaSourceDef{
	{"tencent", "腾讯视频", outbound.MediaCN, "https://pbaccess.video.qq.com", fetchTencent},
	{"bilibili", "哔哩哔哩", outbound.MediaCN, "https://api.bilibili.com", fetchBilibili},
	{"iqiyi", "爱奇艺", outbound.MediaCN, "https://pcw-api.iqiyi.com", fetchIqiyi},
	{"mango", "芒果TV", outbound.MediaCN, "https://pianku.api.mgtv.com", fetchMango},
	{"migu", "咪咕", outbound.MediaCN, "https://jadeite.migu.cn", fetchMigu},
	{"cctv", "CCTV", outbound.MediaCN, "https://api.cntv.cn", fetchCCTV},
	{"bangumi", "Bangumi", outbound.MediaBangumi, "https://api.bgm.tv", fetchBangumi},
}

// mediaPosterHostSuffixes are the only poster CDN hosts the poster
// proxy will fetch in ?u= mode (see internal/api/tmdb_poster.go).
var mediaPosterHostSuffixes = []string{
	"qpic.cn", "hdslb.com", "iqiyipic.com", "hitv.com",
	"cmvideo.cn", "bgm.tv", "cctvpic.com",
}

// NormalizeMediaPosterURL validates a non-TMDB poster URL for the
// poster proxy: http(s), no credentials, host on the CDN whitelist.
// http is upgraded to https (dropping the plain-http ports 80/8080,
// which do not serve TLS on these CDNs). ok=false = reject.
func NormalizeMediaPosterURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	if len(raw) == 0 || len(raw) > 2048 {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil ||
		(u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	allowed := false
	for _, suffix := range mediaPosterHostSuffixes {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", false
	}
	if u.Scheme == "http" {
		u.Scheme = "https"
		if port := u.Port(); port == "80" || port == "8080" {
			u.Host = u.Hostname()
		}
	}
	u.Fragment = ""
	return u.String(), true
}

// MediaPosterCategory returns the outbound proxy category for a
// whitelisted poster host: Bangumi via media-bangumi, domestic CDNs
// via media-cn.
func MediaPosterCategory(host string) string {
	host = strings.ToLower(host)
	if host == "bgm.tv" || strings.HasSuffix(host, ".bgm.tv") {
		return outbound.MediaBangumi
	}
	return outbound.MediaCN
}

// mediaPosterProxyURL turns an upstream poster URL into the
// same-origin proxy URL, or "" when the host is not whitelisted
// (the card then shows its letter fallback instead of a broken img).
func mediaPosterProxyURL(raw string) string {
	normalized, ok := NormalizeMediaPosterURL(raw)
	if !ok {
		return ""
	}
	return "/api/media/poster?u=" + url.QueryEscape(normalized)
}

func mediaSourceClient(deps *Deps, category string) *http.Client {
	if deps.MediaHTTPClient != nil {
		return deps.MediaHTTPClient
	}
	var proxy *url.URL
	if deps.ProxyFor != nil {
		proxy = deps.ProxyFor(category)
	}
	return outbound.Client(7*time.Second, proxy)
}

// fetchKeylessSources runs every enabled keyless source in parallel.
// Results keep definition order; failures come back as labels (for
// the widget note) instead of errors.
func fetchKeylessSources(ctx context.Context, deps *Deps, limit int, now time.Time) (sources []mediaSource, failed []string) {
	type result struct {
		source mediaSource
		ok     bool
		err    error
	}
	results := make([]result, len(mediaSourceDefs))
	var wg sync.WaitGroup
	for i, def := range mediaSourceDefs {
		base := def.base
		if override, present := deps.MediaSourceBases[def.id]; present {
			if strings.TrimSpace(override) == "" {
				continue // disabled (test hook)
			}
			base = strings.TrimSuffix(strings.TrimSpace(override), "/")
		}
		wg.Add(1)
		go func(i int, def mediaSourceDef, base string) {
			defer wg.Done()
			// Per-source budget inside the engine's 8s fetch cap so
			// one hanging platform cannot starve the others.
			sctx, cancel := context.WithTimeout(ctx, 5500*time.Millisecond)
			defer cancel()
			client := mediaSourceClient(deps, def.category)
			movies, tv, variety, note, err := def.fetch(sctx, client, base, limit, now)
			if err != nil || (len(movies) == 0 && len(tv) == 0 && len(variety) == 0) {
				if err == nil {
					err = fmt.Errorf("无数据")
				}
				results[i] = result{
					source: mediaSource{ID: def.id, Label: def.label},
					err:    err,
				}
				return
			}
			annotateMediaItems(movies, def.id, "movies")
			annotateMediaItems(tv, def.id, "tv")
			annotateMediaItems(variety, def.id, "variety")
			results[i] = result{ok: true, source: mediaSource{
				ID: def.id, Label: def.label, Note: note,
				Movies: nonNilItems(movies), TV: nonNilItems(tv), Variety: nonNilItems(variety),
			}}
		}(i, def, base)
	}
	wg.Wait()
	for _, r := range results {
		if r.source.ID == "" {
			continue // disabled
		}
		if r.ok {
			sources = append(sources, r.source)
		} else if r.err != nil {
			// Safe, bounded diagnostics (HTTP status / upstream
			// errcode / parse-empty); fetch helpers never include
			// credentials or response bodies in these errors.
			failed = append(failed, fmt.Sprintf("%s（%s）", r.source.Label, r.err))
		} else {
			failed = append(failed, r.source.Label)
		}
	}
	return sources, failed
}

// ProbeMediaSource exercises one source's real fetch path for the
// settings outbound diagnostics. This matters for Tencent (POST)
// and CCTV (HTTP 200 can still carry a business errcode), where a
// generic reachability probe would report a broken source as ok.
func ProbeMediaSource(ctx context.Context, client *http.Client, id string) (string, error) {
	for _, def := range mediaSourceDefs {
		if def.id == id {
			return def.label, probeMediaSource(ctx, client, def, def.base)
		}
	}
	return id, fmt.Errorf("未知影视来源")
}

func probeMediaSource(ctx context.Context, client *http.Client, def mediaSourceDef, base string) error {
	movies, tv, variety, _, err := def.fetch(ctx, client, base, 1, time.Now())
	if err != nil {
		return err
	}
	if len(movies) == 0 && len(tv) == 0 && len(variety) == 0 {
		return fmt.Errorf("无数据")
	}
	return nil
}

func nonNilItems(items []mediaItem) []mediaItem {
	if items == nil {
		return []mediaItem{}
	}
	return items
}

// annotateMediaItems stamps the machine source id + tab kind used by
// the detail endpoint (parsers fill NativeID and any list-level
// overview/genres themselves).
func annotateMediaItems(items []mediaItem, sourceID, kind string) {
	for i := range items {
		if items[i].SourceID == "" {
			items[i].SourceID = sourceID
		}
		if items[i].Kind == "" {
			items[i].Kind = kind
		}
		items[i].Overview = trimMediaText(items[i].Overview, 600)
		items[i].Genres = cleanMediaStrings(items[i].Genres, 8)
	}
}

// mediaStringList accepts either a JSON string or an array of
// strings; some platforms (芒果TV kind) return genre tags as an
// array while others use a single string.
type mediaStringList []string

func (l *mediaStringList) UnmarshalJSON(data []byte) error {
	var list []string
	if err := json.Unmarshal(data, &list); err == nil {
		*l = list
		return nil
	}
	var single string
	if err := json.Unmarshal(data, &single); err != nil {
		return err
	}
	if single == "" {
		*l = nil
		return nil
	}
	*l = splitMediaNames(single)
	return nil
}

// --- shared fetch helpers ---

func mediaGetJSON(ctx context.Context, client *http.Client, rawURL, referer string, out any) error {
	return mediaGetJSONWithUA(ctx, client, rawURL, referer, mediaUserAgent, out)
}

func mediaGetJSONWithUA(ctx context.Context, client *http.Client, rawURL, referer, userAgent string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fmt.Errorf("请求构造失败")
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	return mediaDoJSON(client, req, out)
}

func mediaDoJSON(client *http.Client, req *http.Request, out any) error {
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("连接失败或超时")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return fmt.Errorf("返回 %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out); err != nil {
		return fmt.Errorf("响应不是合法 JSON")
	}
	return nil
}

// mediaCategories runs one fetch per category in parallel; the
// source fails only when every category fails.
func mediaCategories(fetch func(kind string) ([]mediaItem, error)) (movies, tv, variety []mediaItem, err error) {
	kinds := []string{"movies", "tv", "variety"}
	lists := make([][]mediaItem, 3)
	errs := make([]error, 3)
	var wg sync.WaitGroup
	for i, kind := range kinds {
		wg.Add(1)
		go func(i int, kind string) {
			defer wg.Done()
			lists[i], errs[i] = fetch(kind)
		}(i, kind)
	}
	wg.Wait()
	if errs[0] != nil && errs[1] != nil && errs[2] != nil {
		return nil, nil, nil, errs[0]
	}
	return lists[0], lists[1], lists[2], nil
}

func trimItems(items []mediaItem, limit int) []mediaItem {
	// Dedupe by normalized title within the list, keep first.
	seen := map[string]bool{}
	out := items[:0]
	for _, item := range items {
		key := normalizeMediaTitle(item.Title)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, item)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// normalizeMediaTitle is the aggregate dedupe key: case-folded,
// letters/digits only （《》、空格、标点、第x季的括号等都不影响匹配）.
func normalizeMediaTitle(title string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func mediaTitleID(source, title string) int64 {
	h := fnv.New64a()
	h.Write([]byte(source + "|" + title))
	return int64(h.Sum64() & 0x7fffffffffffffff)
}

func parseMediaScore(raw string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || v <= 0 || v > 10 {
		return 0
	}
	return round1(v)
}

func mediaYear(raw string) string {
	raw = strings.TrimSpace(raw)
	for i := 0; i+4 <= len(raw); i++ {
		if y := raw[i : i+4]; y[0] == '1' || y[0] == '2' {
			if _, err := strconv.Atoi(y); err == nil {
				return y
			}
		}
	}
	return ""
}

// aggregateMediaLists merges per-category lists round-robin across
// sources (definition order), deduping by normalized title.
func aggregateMediaLists(sources []mediaSource, pick func(mediaSource) []mediaItem, limit int) []mediaItem {
	out := []mediaItem{}
	seen := map[string]bool{}
	for round := 0; len(out) < limit; round++ {
		progressed := false
		for _, src := range sources {
			list := pick(src)
			if round >= len(list) {
				continue
			}
			progressed = true
			item := list[round]
			key := normalizeMediaTitle(item.Title)
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, item)
			if len(out) >= limit {
				break
			}
		}
		if !progressed {
			break
		}
	}
	return out
}

// --- 腾讯视频 ---

// fetchTencent POSTs the channel-list endpoint used by Tencent
// Video's channel pages. The service name, page identifiers, app id
// and item_params schema all matter: the older vector_layout service
// returns ret=10401 for this request shape.
func fetchTencent(ctx context.Context, client *http.Client, base string, limit int, _ time.Time) ([]mediaItem, []mediaItem, []mediaItem, string, error) {
	channels := map[string]string{"movies": "100173", "tv": "100113", "variety": "100109"}
	movies, tv, variety, err := mediaCategories(func(kind string) ([]mediaItem, error) {
		payload := map[string]any{
			"page_params": map[string]any{
				"channel_id": channels[kind],
				"page_type":  "channel_operation",
				"page_id":    "channel_list_second_page",
			},
		}
		raw, _ := json.Marshal(payload)
		endpoint := base + "/trpc.universal_backend_service.page_server_rpc.PageServer/GetPageData" +
			"?video_appid=1000005&vplatform=2&vversion_name=8.9.10&new_mark_label_enabled=1"
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("请求构造失败")
		}
		req.Header.Set("User-Agent", mediaBrowserUserAgent)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Referer", "https://v.qq.com/")
		var payloadResp struct {
			Ret  any    `json:"ret"`
			Msg  string `json:"msg"`
			Data struct {
				ModuleListDatas []struct {
					ModuleDatas []struct {
						ItemDataLists struct {
							ItemDatas []struct {
								ItemType   any `json:"item_type"`
								ItemParams struct {
									Title       string `json:"title"`
									CID         string `json:"cid"`
									Year        any    `json:"year"`
									PublishDate string `json:"publish_date"`
									NewPicVT    string `json:"new_pic_vt"`
									PicURL      string `json:"pic_url"`
									ImageURL    string `json:"image_url"`
									Score       any    `json:"score"`
									Description string `json:"description"`
									Intro       string `json:"intro"`
									TypeName    string `json:"type_name"`
									Category    string `json:"category"`
								} `json:"item_params"`
							} `json:"item_datas"`
						} `json:"item_data_lists"`
					} `json:"module_datas"`
				} `json:"module_list_datas"`
			} `json:"data"`
		}
		if err := mediaDoJSON(client, req, &payloadResp); err != nil {
			return nil, err
		}
		if code := mediaCodeString(payloadResp.Ret); code != "" && code != "0" {
			return nil, mediaUpstreamError("腾讯视频", "ret", code, payloadResp.Msg)
		}
		items := []mediaItem{}
		for _, moduleList := range payloadResp.Data.ModuleListDatas {
			for _, module := range moduleList.ModuleDatas {
				for _, entry := range module.ItemDataLists.ItemDatas {
					if mediaCodeString(entry.ItemType) != "2" {
						continue
					}
					params := entry.ItemParams
					title := strings.TrimSpace(params.Title)
					cid := strings.TrimSpace(params.CID)
					if title == "" || cid == "" {
						continue
					}
					pic := firstNonEmpty(params.NewPicVT, params.PicURL, params.ImageURL)
					pic = strings.TrimSuffix(strings.TrimSpace(pic), "/350")
					items = append(items, mediaItem{
						ID:        mediaTitleID("tencent", cid),
						Title:     title,
						Year:      mediaYear(firstNonEmpty(mediaCodeString(params.Year), params.PublishDate)),
						Rating:    parseMediaScore(mediaCodeString(params.Score)),
						PosterURL: mediaPosterProxyURL(pic),
						URL:       "https://v.qq.com/x/cover/" + cid + ".html",
						Source:    "腾讯视频",
						NativeID:  cid,
						Overview:  firstNonEmpty(params.Description, params.Intro),
						Genres:    splitMediaNames(firstNonEmpty(params.TypeName, params.Category)),
					})
				}
			}
		}
		if len(items) == 0 {
			return nil, fmt.Errorf("腾讯视频无数据（响应无 item_type=2 卡片）")
		}
		return trimItems(items, limit), nil
	})
	return movies, tv, variety, "", err
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func firstNonEmptyList(lists ...mediaStringList) []string {
	for _, list := range lists {
		if len(list) > 0 {
			return []string(list)
		}
	}
	return nil
}

func mediaCodeString(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatInt(int64(v), 10)
	case json.Number:
		return v.String()
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func mediaUpstreamError(source, field, code, msg string) error {
	msg = strings.TrimSpace(msg)
	if len([]rune(msg)) > 80 {
		msg = string([]rune(msg)[:80])
	}
	if msg == "" {
		return fmt.Errorf("%s 返回 %s=%s", source, field, code)
	}
	return fmt.Errorf("%s 返回 %s=%s（%s）", source, field, code, msg)
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		case float64:
			if v != 0 {
				return strconv.FormatInt(int64(v), 10)
			}
		}
	}
	return ""
}

// --- 哔哩哔哩 ---

func fetchBilibili(ctx context.Context, client *http.Client, base string, limit int, _ time.Time) ([]mediaItem, []mediaItem, []mediaItem, string, error) {
	seasonTypes := map[string]int{"movies": 2, "tv": 5, "variety": 7}
	movies, tv, variety, err := mediaCategories(func(kind string) ([]mediaItem, error) {
		q := url.Values{}
		q.Set("order", "3") // 热度
		q.Set("st", "1")
		q.Set("season_version", "-1")
		q.Set("spoken_language_type", "-1")
		q.Set("area", "-1")
		q.Set("is_finish", "-1")
		q.Set("copyright", "-1")
		q.Set("season_status", "-1")
		q.Set("season_month", "-1")
		q.Set("year", "-1")
		q.Set("style_id", "-1")
		q.Set("sort", "0")
		q.Set("page", "1")
		q.Set("season_type", strconv.Itoa(seasonTypes[kind]))
		q.Set("pagesize", strconv.Itoa(limit))
		q.Set("type", "1")
		var payload struct {
			Code int `json:"code"`
			Data struct {
				List []struct {
					Title     string `json:"title"`
					Cover     string `json:"cover"`
					Link      string `json:"link"`
					Score     string `json:"score"`
					SeasonID  int64  `json:"season_id"`
					MediaID   int64  `json:"media_id"`
					IndexShow string `json:"index_show"`
					Desc      string `json:"desc"`
					Evaluate  string `json:"evaluate"`
				} `json:"list"`
			} `json:"data"`
		}
		endpoint := base + "/pgc/season/index/result?" + q.Encode()
		if err := mediaGetJSON(ctx, client, endpoint, "https://www.bilibili.com/", &payload); err != nil {
			return nil, err
		}
		if payload.Code != 0 {
			return nil, fmt.Errorf("哔哩哔哩返回 code=%d", payload.Code)
		}
		items := []mediaItem{}
		for _, r := range payload.Data.List {
			if r.Title == "" {
				continue
			}
			items = append(items, mediaItem{
				ID: r.SeasonID, Title: r.Title,
				Year:        mediaYear(r.IndexShow),
				Rating:      parseMediaScore(r.Score),
				PosterURL:   mediaPosterProxyURL(r.Cover),
				URL:         r.Link,
				Source:      "哔哩哔哩",
				NativeID:    strconv.FormatInt(r.SeasonID, 10),
				Overview:    firstNonEmpty(r.Evaluate, r.Desc),
				EpisodeInfo: mediaEpisodeInfo(r.IndexShow),
			})
		}
		return trimItems(items, limit), nil
	})
	return movies, tv, variety, "", err
}

// --- 爱奇艺（旧版推荐接口；新版有风控校验，不用）---

func fetchIqiyi(ctx context.Context, client *http.Client, base string, limit int, _ time.Time) ([]mediaItem, []mediaItem, []mediaItem, string, error) {
	channels := map[string]int{"movies": 1, "tv": 2, "variety": 6}
	movies, tv, variety, err := mediaCategories(func(kind string) ([]mediaItem, error) {
		q := url.Values{}
		q.Set("channel_id", strconv.Itoa(channels[kind]))
		q.Set("data_type", "1")
		q.Set("mode", "11")
		q.Set("page_id", "1")
		q.Set("ret_num", strconv.Itoa(limit))
		var payload struct {
			Code string `json:"code"`
			Data struct {
				List []struct {
					Name        string  `json:"name"`
					ImageURL    string  `json:"imageUrl"`
					PlayURL     string  `json:"playUrl"`
					Score       float64 `json:"score"`
					Period      string  `json:"period"`
					AlbumID     int64   `json:"albumId"`
					Focus       string  `json:"focus"`
					Description string  `json:"description"`
				} `json:"list"`
			} `json:"data"`
		}
		endpoint := base + "/search/recommend/list?" + q.Encode()
		if err := mediaGetJSON(ctx, client, endpoint, "https://www.iqiyi.com/", &payload); err != nil {
			return nil, err
		}
		if payload.Code != "A00000" {
			return nil, fmt.Errorf("爱奇艺返回 code=%s", payload.Code)
		}
		items := []mediaItem{}
		for _, r := range payload.Data.List {
			if r.Name == "" {
				continue
			}
			items = append(items, mediaItem{
				ID: r.AlbumID, Title: r.Name,
				Year:      mediaYear(r.Period),
				Rating:    round1(r.Score),
				PosterURL: mediaPosterProxyURL(r.ImageURL),
				URL:       strings.Replace(r.PlayURL, "http://", "https://", 1),
				Source:    "爱奇艺",
				NativeID:  strconv.FormatInt(r.AlbumID, 10),
				Overview:  firstNonEmpty(r.Description, r.Focus),
			})
		}
		return trimItems(items, limit), nil
	})
	return movies, tv, variety, "", err
}

// --- 芒果TV ---

func fetchMango(ctx context.Context, client *http.Client, base string, limit int, _ time.Time) ([]mediaItem, []mediaItem, []mediaItem, string, error) {
	channels := map[string]int{"variety": 1, "tv": 2, "movies": 3}
	movies, tv, variety, err := mediaCategories(func(kind string) ([]mediaItem, error) {
		q := url.Values{}
		q.Set("channelId", strconv.Itoa(channels[kind]))
		q.Set("page", "1")
		q.Set("pc", strconv.Itoa(limit))
		var payload struct {
			Code int `json:"code"`
			Data struct {
				HitDocs []struct {
					Title      string `json:"title"`
					Img        string `json:"img"`
					ClipID     string `json:"clipId"`
					PlayPartID string `json:"playPartId"`
					Year       string `json:"year"`
					ZhihuScore string `json:"zhihuScore"`
					Desc       string `json:"desc"`
					Story      string `json:"story"`
					Kind       mediaStringList `json:"kind"`
					Area       mediaStringList `json:"area"`
				} `json:"hitDocs"`
			} `json:"data"`
		}
		endpoint := base + "/rider/list/pcweb/v3?" + q.Encode()
		if err := mediaGetJSON(ctx, client, endpoint, "https://www.mgtv.com/", &payload); err != nil {
			return nil, err
		}
		if payload.Code != 200 {
			return nil, fmt.Errorf("芒果TV返回 code=%d", payload.Code)
		}
		items := []mediaItem{}
		for _, r := range payload.Data.HitDocs {
			if r.Title == "" {
				continue
			}
			link := ""
			if r.ClipID != "" {
				link = "https://www.mgtv.com/b/" + r.ClipID + ".html"
				if r.PlayPartID != "" {
					link = "https://www.mgtv.com/b/" + r.ClipID + "/" + r.PlayPartID + ".html"
				}
			}
			items = append(items, mediaItem{
				ID: mediaTitleID("mango", r.ClipID+r.Title), Title: r.Title,
				Year:      mediaYear(r.Year),
				Rating:    parseMediaScore(r.ZhihuScore),
				PosterURL: mediaPosterProxyURL(r.Img),
				URL:       link,
				Source:    "芒果TV",
				NativeID:  r.ClipID,
				Overview:  firstNonEmpty(r.Story, r.Desc),
				Genres:    firstNonEmptyList(r.Kind, r.Area),
			})
		}
		return trimItems(items, limit), nil
	})
	return movies, tv, variety, "", err
}

// --- 咪咕 ---

// miguPackIDs are the content pack ids the category endpoint filters
// by (same list serves 电影/电视剧/综艺 via contDisplayType).
const miguPackIDs = "1002581,1003861,1003863,1003866,1002601,1004761,1004121,1004641,1005521,1005261"

func fetchMigu(ctx context.Context, client *http.Client, base string, limit int, _ time.Time) ([]mediaItem, []mediaItem, []mediaItem, string, error) {
	types := map[string]int{"movies": 1000, "tv": 1001, "variety": 1005}
	movies, tv, variety, err := mediaCategories(func(kind string) ([]mediaItem, error) {
		q := url.Values{}
		q.Set("contDisplayType", strconv.Itoa(types[kind]))
		q.Set("packId", miguPackIDs)
		q.Set("pageSize", strconv.Itoa(limit))
		type pics struct {
			LowResolutionV  string `json:"lowResolutionV"`
			HighResolutionV string `json:"highResolutionV"`
			LowResolutionH  string `json:"lowResolutionH"`
		}
		var payload struct {
			Code int `json:"code"`
			Body struct {
				Data []struct {
					Name   string `json:"name"`
					PID    string `json:"pID"`
					Score  string `json:"score"`
					Year   string `json:"year"`
					Detail string `json:"detail"`
					Desc   string `json:"desc"`
					Pics   pics   `json:"pics"`
					H5Pics pics   `json:"h5pics"`
				} `json:"data"`
			} `json:"body"`
		}
		endpoint := base + "/search/v3/category?" + q.Encode()
		if err := mediaGetJSON(ctx, client, endpoint, "https://www.miguvideo.com/", &payload); err != nil {
			return nil, err
		}
		if payload.Code != 200 {
			return nil, fmt.Errorf("咪咕返回 code=%d", payload.Code)
		}
		items := []mediaItem{}
		for _, r := range payload.Body.Data {
			if r.Name == "" {
				continue
			}
			poster := r.H5Pics.LowResolutionV
			if poster == "" {
				poster = r.Pics.LowResolutionV
			}
			if poster == "" {
				poster = r.H5Pics.LowResolutionH
			}
			link := ""
			if r.PID != "" {
				link = "https://www.miguvideo.com/p/detail/" + r.PID
			}
			items = append(items, mediaItem{
				ID: mediaTitleID("migu", r.PID+r.Name), Title: r.Name,
				Year:      mediaYear(r.Year),
				Rating:    parseMediaScore(r.Score),
				PosterURL: mediaPosterProxyURL(poster),
				URL:       link,
				Source:    "咪咕",
				NativeID:  r.PID,
				Overview:  firstNonEmpty(r.Detail, r.Desc),
			})
		}
		return trimItems(items, limit), nil
	})
	return movies, tv, variety, "", err
}

// --- CCTV ---

// fetchCCTV uses the current newVideoset album-list endpoint
// （电影/电视剧/特别节目≈综艺）. The older /list/ path returns HTTP 200
// with errcode=1100, so the path and app.cctv.com referer are both
// part of the working request shape.
func fetchCCTV(ctx context.Context, client *http.Client, base string, limit int, _ time.Time) ([]mediaItem, []mediaItem, []mediaItem, string, error) {
	cats := map[string]string{"movies": "电影", "tv": "电视剧", "variety": "特别节目"}
	movies, tv, variety, err := mediaCategories(func(kind string) ([]mediaItem, error) {
		q := url.Values{}
		q.Set("serviceId", "cbox")
		q.Set("fc", cats[kind])
		q.Set("p", "1")
		q.Set("n", strconv.Itoa(limit))
		q.Set("sort", "desc")
		var payload struct {
			ErrCode any    `json:"errcode"`
			Msg     string `json:"msg"`
			Data    struct {
				Total any `json:"total"`
				List  []struct {
					Title   string `json:"title"`
					Image   string `json:"image"`
					Image2  string `json:"image2"`
					Image3  string `json:"image3"`
					ID      string `json:"id"`
					VSetID  string `json:"vsetid"`
					Channel string `json:"channel"`
					FC      string `json:"fc"`
					SC      string `json:"sc"`
				} `json:"list"`
			} `json:"data"`
		}
		endpoint := base + "/newVideoset/getCboxVideoAlbumList?" + q.Encode()
		if err := mediaGetJSONWithUA(ctx, client, endpoint, "https://app.cctv.com/", mediaBrowserUserAgent, &payload); err != nil {
			return nil, err
		}
		if code := mediaCodeString(payload.ErrCode); code != "" && code != "0" {
			return nil, mediaUpstreamError("CCTV", "errcode", code, payload.Msg)
		}
		items := []mediaItem{}
		for _, entry := range payload.Data.List {
			title := strings.TrimSpace(strings.Trim(entry.Title, "《》"))
			if title == "" {
				continue
			}
			id := firstNonEmpty(entry.VSetID, entry.ID, title)
			items = append(items, mediaItem{
				ID:        mediaTitleID("cctv", id),
				Title:     title,
				PosterURL: mediaPosterProxyURL(firstNonEmpty(entry.Image, entry.Image2, entry.Image3)),
				Source:    "CCTV",
				NativeID:  id,
				Genres:    cleanMediaStrings([]string{entry.FC, entry.SC, entry.Channel}, 4),
			})
		}
		if len(items) == 0 {
			return nil, fmt.Errorf("CCTV 无数据（data.list 为空）")
		}
		return trimItems(items, limit), nil
	})
	return movies, tv, variety, "", err
}

// --- Bangumi 每日放送 ---

// fetchBangumi puts today's weekday broadcast list into the TV tab
// (it is an anime schedule; movies/variety stay empty for this
// source). Sorted by rating vote count so well-known shows lead.
func fetchBangumi(ctx context.Context, client *http.Client, base string, limit int, now time.Time) ([]mediaItem, []mediaItem, []mediaItem, string, error) {
	var payload []struct {
		Weekday struct {
			ID int    `json:"id"` // 1=Mon .. 7=Sun
			CN string `json:"cn"`
		} `json:"weekday"`
		Items []struct {
			ID      int64  `json:"id"`
			URL     string `json:"url"`
			Name    string `json:"name"`
			NameCN  string `json:"name_cn"`
			Air     string `json:"air_date"`
			Summary string `json:"summary"`
			Rating  struct {
				Total int     `json:"total"`
				Score float64 `json:"score"`
			} `json:"rating"`
			Images struct {
				Large string `json:"large"`
			} `json:"images"`
		} `json:"items"`
	}
	if err := mediaGetJSON(ctx, client, base+"/calendar", "https://bgm.tv/", &payload); err != nil {
		return nil, nil, nil, "", err
	}
	today := int(now.Weekday()) // Sunday=0
	if today == 0 {
		today = 7
	}
	for _, day := range payload {
		if day.Weekday.ID != today {
			continue
		}
		raw := day.Items
		sort.SliceStable(raw, func(i, j int) bool {
			return raw[i].Rating.Total > raw[j].Rating.Total
		})
		items := []mediaItem{}
		for _, r := range raw {
			title := r.NameCN
			if title == "" {
				title = r.Name
			}
			if title == "" {
				continue
			}
			items = append(items, mediaItem{
				ID: r.ID, Title: title,
				Year:      mediaYear(r.Air),
				Rating:    round1(r.Rating.Score),
				VoteCount: r.Rating.Total,
				PosterURL: mediaPosterProxyURL(r.Images.Large),
				URL:       strings.Replace(r.URL, "http://", "https://", 1),
				Source:    "Bangumi",
				NativeID:  strconv.FormatInt(r.ID, 10),
				Overview:  r.Summary,
			})
		}
		note := "今日放送"
		if day.Weekday.CN != "" {
			note += "（" + day.Weekday.CN + "）"
		}
		return nil, trimItems(items, limit), nil, note, nil
	}
	return nil, nil, nil, "", fmt.Errorf("Bangumi 无今日放送数据")
}
