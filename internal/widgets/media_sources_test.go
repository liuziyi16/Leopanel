package widgets

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// mockKeylessSources serves bili/iqiyi/mango/bangumi shapes from one
// mux (paths are distinct per platform). mangoStatus != 0 makes
// 芒果TV fail. The shared movie title exercises aggregate dedupe.
func mockKeylessSources(t *testing.T, now time.Time, mangoStatus int) *httptest.Server {
	t.Helper()
	weekday := int(now.Weekday())
	if weekday == 0 {
		weekday = 7
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/pgc/season/index/result": // bilibili
			kind := r.URL.Query().Get("season_type")
			title := map[string]string{"2": "共同电影", "5": "B站剧集", "7": "B站综艺"}[kind]
			fmt.Fprintf(w, `{"code":0,"data":{"list":[{"title":%q,
				"cover":"http://i0.hdslb.com/bfs/x.jpg",
				"link":"https://www.bilibili.com/bangumi/play/ss1",
				"score":"9.1","season_id":11,"index_show":"2026年1月1日上映"}]}}`, title)
		case r.URL.Path == "/search/recommend/list": // iqiyi
			kind := r.URL.Query().Get("channel_id")
			title := map[string]string{"1": "爱奇艺电影", "2": "爱奇艺剧集", "6": "爱奇艺综艺"}[kind]
			fmt.Fprintf(w, `{"code":"A00000","data":{"list":[{"name":%q,
				"imageUrl":"http://pic2.iqiyipic.com/image/x.jpg",
				"playUrl":"http://www.iqiyi.com/v_x.html","score":8.2,
				"period":"2026-11-01","albumId":22}]}}`, title)
		case r.URL.Path == "/rider/list/pcweb/v3": // mango
			if mangoStatus != 0 {
				w.WriteHeader(mangoStatus)
				return
			}
			kind := r.URL.Query().Get("channelId")
			title := map[string]string{"3": "共同电影", "2": "芒果剧集", "1": "芒果综艺"}[kind]
			fmt.Fprintf(w, `{"code":200,"data":{"hitDocs":[{"title":%q,
				"img":"http://1img.hitv.com/x.jpg","clipId":"33",
				"playPartId":"44","year":"2026","zhihuScore":"7.7",
				"kind":["言情","都市"],"story":"芒果简介"}]}}`, title)
		case r.URL.Path == "/calendar": // bangumi
			fmt.Fprintf(w, `[{"weekday":{"id":%d,"cn":"星期X"},"items":[
				{"id":55,"url":"http://bgm.tv/subject/55","name":"Anime",
				 "name_cn":"今日番剧","air_date":"2026-10-01",
				 "rating":{"total":100,"score":8.8},
				 "images":{"large":"http://lain.bgm.tv/pic/cover/l/x.jpg"}}]}]`, weekday)
		default:
			t.Errorf("unexpected keyless path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func keylessDeps(srv *httptest.Server, now time.Time, enabled ...string) *Deps {
	bases := noKeylessSources()
	for _, id := range enabled {
		bases[id] = srv.URL
	}
	return &Deps{
		TMDBKey:          func() (string, error) { return "", nil },
		MediaSourceBases: bases,
		Now:              func() time.Time { return now },
	}
}

func TestMediaKeylessSourcesAggregate(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	srv := mockKeylessSources(t, now, 0)
	w := mediaRecommendationsWidget()
	data, err := w.Fetch(context.Background(),
		keylessDeps(srv, now, "bilibili", "iqiyi", "mango", "bangumi"),
		map[string]any{"limit": int64(12)})
	if err != nil {
		t.Fatal(err)
	}
	md := data.(mediaData)
	// No TMDB key, yet configured from keyless sources alone.
	if !md.Configured || md.Note != "" {
		t.Fatalf("data configured=%v note=%q", md.Configured, md.Note)
	}
	ids := []string{}
	for _, s := range md.Sources {
		ids = append(ids, s.ID)
	}
	if strings.Join(ids, ",") != "aggregate,bilibili,iqiyi,mango,bangumi" {
		t.Fatalf("source order = %v", ids)
	}
	// Aggregate movies: round-robin, 共同电影 deduped (bili wins).
	titles := []string{}
	for _, item := range md.Movies {
		titles = append(titles, item.Title+"@"+item.Source)
	}
	if strings.Join(titles, ",") != "共同电影@哔哩哔哩,爱奇艺电影@爱奇艺" {
		t.Fatalf("aggregate movies = %v", titles)
	}
	// Posters go through the u-mode proxy, https-upgraded.
	if !strings.HasPrefix(md.Movies[0].PosterURL, "/api/media/poster?u=https%3A%2F%2Fi0.hdslb.com") {
		t.Errorf("poster = %q", md.Movies[0].PosterURL)
	}
	// Bangumi: TV only, with 今日放送 note; aggregate TV includes it.
	bgm := md.Sources[4]
	if len(bgm.Movies) != 0 || len(bgm.Variety) != 0 || len(bgm.TV) != 1 ||
		bgm.TV[0].Title != "今日番剧" || !strings.Contains(bgm.Note, "今日放送") {
		t.Errorf("bangumi source = %+v", bgm)
	}
	found := false
	for _, item := range md.TV {
		if item.Title == "今日番剧" && item.Source == "Bangumi" {
			found = true
		}
	}
	if !found {
		t.Errorf("aggregate TV missing bangumi item: %+v", md.TV)
	}
	// Per-source fields parsed (mango link/score/year).
	mango := md.Sources[3]
	if mango.TV[0].URL != "https://www.mgtv.com/b/33/44.html" ||
		mango.TV[0].Rating != 7.7 || mango.TV[0].Year != "2026" ||
		strings.Join(mango.TV[0].Genres, "/") != "言情/都市" {
		t.Errorf("mango tv = %+v", mango.TV[0])
	}
}

func TestMediaOneSourceFailsOthersSucceed(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	srv := mockKeylessSources(t, now, http.StatusInternalServerError)
	w := mediaRecommendationsWidget()
	data, err := w.Fetch(context.Background(),
		keylessDeps(srv, now, "bilibili", "mango"),
		map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	md := data.(mediaData)
	if !md.Configured || len(md.Movies) != 1 {
		t.Fatalf("data = %+v", md)
	}
	if !strings.Contains(md.Note, "部分来源暂不可用") || !strings.Contains(md.Note, "芒果TV") {
		t.Errorf("note = %q, want failed source named", md.Note)
	}
	for _, s := range md.Sources {
		if s.ID == "mango" {
			t.Errorf("failed mango must not appear: %+v", md.Sources)
		}
	}
	// Partial round retries sooner than the daily cache.
	if md.CacheTTLSeconds() != 1800 {
		t.Errorf("partial TTL = %d, want 1800", md.CacheTTLSeconds())
	}
}

func TestAggregateDedupeAndNormalize(t *testing.T) {
	sources := []mediaSource{
		{ID: "a", Movies: []mediaItem{{Title: "《共同 电影》"}, {Title: "甲"}}},
		{ID: "b", Movies: []mediaItem{{Title: "共同电影"}, {Title: "乙"}}},
	}
	got := aggregateMediaLists(sources, func(s mediaSource) []mediaItem { return s.Movies }, 12)
	titles := []string{}
	for _, item := range got {
		titles = append(titles, item.Title)
	}
	// Round-robin: a[0], b[0](dup, skipped), a[1], b[1].
	if strings.Join(titles, ",") != "《共同 电影》,甲,乙" {
		t.Fatalf("aggregate = %v", titles)
	}
}

func TestNormalizeMediaPosterURLWhitelist(t *testing.T) {
	good := map[string]string{
		"http://i0.hdslb.com/bfs/x.jpg":         "https://i0.hdslb.com/bfs/x.jpg",
		"//pic2.iqiyipic.com/x.jpg":             "https://pic2.iqiyipic.com/x.jpg",
		"http://wapx.cmvideo.cn:8080/p/x.webp":  "https://wapx.cmvideo.cn/p/x.webp",
		"https://lain.bgm.tv/pic/cover/l/x.jpg": "https://lain.bgm.tv/pic/cover/l/x.jpg",
		"http://puui.qpic.cn/vcover/x.jpg":      "https://puui.qpic.cn/vcover/x.jpg",
		"http://p2.cctvpic.com/x.jpg":           "https://p2.cctvpic.com/x.jpg",
		"http://1img.hitv.com/x.jpg":            "https://1img.hitv.com/x.jpg",
	}
	for in, want := range good {
		if got, ok := NormalizeMediaPosterURL(in); !ok || got != want {
			t.Errorf("NormalizeMediaPosterURL(%q) = %q,%v want %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{
		"https://evil.example.com/x.jpg",
		"https://evilqpic.cn/x.jpg",      // suffix without dot boundary
		"https://qpic.cn.evil.com/x.jpg", // whitelist as subdomain
		"ftp://i0.hdslb.com/x.jpg",
		"https://user:pass@i0.hdslb.com/x.jpg",
		"http://169.254.169.254/latest/meta-data",
		"",
	} {
		if got, ok := NormalizeMediaPosterURL(bad); ok {
			t.Errorf("NormalizeMediaPosterURL(%q) = %q, want reject", bad, got)
		}
	}
	if MediaPosterCategory("lain.bgm.tv") != "media-bangumi" ||
		MediaPosterCategory("i0.hdslb.com") != "media-cn" {
		t.Error("poster category routing wrong")
	}
}

func TestFetchTencentPluginEquivalentRequestAndSchema(t *testing.T) {
	seen := map[string]bool{}
	var seenMu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost ||
			r.URL.Path != "/trpc.universal_backend_service.page_server_rpc.PageServer/GetPageData" {
			t.Errorf("tencent request = %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Get("video_appid") != "1000005" || q.Get("vplatform") != "2" ||
			q.Get("vversion_name") != "8.9.10" || q.Get("new_mark_label_enabled") != "1" {
			t.Errorf("tencent query = %s", r.URL.RawQuery)
		}
		if r.Header.Get("Referer") != "https://v.qq.com/" ||
			!strings.Contains(r.Header.Get("User-Agent"), "Chrome/131.0.0.0") {
			t.Errorf("tencent headers = %v", r.Header)
		}
		var body struct {
			PageParams map[string]string `json:"page_params"`
		}
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("tencent body: %v", err)
		}
		if body.PageParams["page_type"] != "channel_operation" ||
			body.PageParams["page_id"] != "channel_list_second_page" {
			t.Errorf("tencent page params = %+v", body.PageParams)
		}
		channel := body.PageParams["channel_id"]
		seenMu.Lock()
		seen[channel] = true
		seenMu.Unlock()
		title := map[string]string{"100173": "腾讯电影", "100113": "腾讯剧集", "100109": "腾讯综艺"}[channel]
		fmt.Fprintf(w, `{"ret":0,"msg":"","data":{"module_list_datas":[
			{"module_datas":[{"item_data_lists":{"item_datas":[
				{"item_type":11,"item_params":{"title":"筛选不是卡片"}}
			]}}]},
			{"module_datas":[{"item_data_lists":{"item_datas":[
				{"item_type":2,"item_params":{"title":%q,"cid":"cid-%s","year":"2026",
				 "new_pic_vt":"https://vcover-vt-pic.puui.qpic.cn/vcover_vt_pic/0/x/350"}}
			]}}]}
		]}}`, title, channel)
	}))
	defer srv.Close()

	movies, tv, variety, _, err := fetchTencent(context.Background(), srv.Client(), srv.URL, 12, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != 3 || len(movies) != 1 || len(tv) != 1 || len(variety) != 1 {
		t.Fatalf("seen=%v movies=%+v tv=%+v variety=%+v", seen, movies, tv, variety)
	}
	if movies[0].Title != "腾讯电影" || movies[0].Year != "2026" ||
		movies[0].URL != "https://v.qq.com/x/cover/cid-100173.html" ||
		!strings.Contains(movies[0].PosterURL, "puui.qpic.cn") ||
		strings.Contains(movies[0].PosterURL, "%2F350") {
		t.Fatalf("tencent movie = %+v", movies[0])
	}
}

func TestFetchTencentUpstreamErrorDiagnostic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ret":10401,"msg":"unknow error."}`)
	}))
	defer srv.Close()
	_, _, _, _, err := fetchTencent(context.Background(), srv.Client(), srv.URL, 12, time.Now())
	if err == nil || !strings.Contains(err.Error(), "ret=10401") {
		t.Fatalf("err = %v, want ret diagnostic", err)
	}
}

func TestFetchCCTVPluginEquivalentRequestAndSchema(t *testing.T) {
	seen := map[string]bool{}
	var seenMu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/newVideoset/getCboxVideoAlbumList" {
			t.Errorf("cctv path = %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Get("serviceId") != "cbox" || q.Get("p") != "1" ||
			q.Get("n") != "12" || q.Get("sort") != "desc" {
			t.Errorf("cctv query = %s", r.URL.RawQuery)
		}
		if r.Header.Get("Referer") != "https://app.cctv.com/" ||
			!strings.Contains(r.Header.Get("User-Agent"), "Chrome/131.0.0.0") {
			t.Errorf("cctv headers = %v", r.Header)
		}
		fc := q.Get("fc")
		seenMu.Lock()
		seen[fc] = true
		seenMu.Unlock()
		title := map[string]string{"电影": "CCTV电影", "电视剧": "CCTV剧集", "特别节目": "CCTV综艺"}[fc]
		fmt.Fprintf(w, `{"data":{"total":1000,"list":[
			{"title":"《%s》","image":"https://p1.img.cctvpic.com/photoAlbum/x.jpg",
			 "image2":"","image3":"","id":"VID1","vsetid":"VSET1","fc":%q,"channel":"CCTV-1"}
		]}}`, title, fc)
	}))
	defer srv.Close()

	movies, tv, variety, _, err := fetchCCTV(context.Background(), srv.Client(), srv.URL, 12, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != 3 || len(movies) != 1 || len(tv) != 1 || len(variety) != 1 {
		t.Fatalf("seen=%v movies=%+v tv=%+v variety=%+v", seen, movies, tv, variety)
	}
	if movies[0].Title != "CCTV电影" ||
		!strings.Contains(movies[0].PosterURL, "cctvpic.com") {
		t.Fatalf("cctv movie = %+v", movies[0])
	}
}

func TestFetchCCTVErrcodeDiagnosticAndProbe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"errcode":1100,"msg":"拒绝访问"}`)
	}))
	defer srv.Close()
	_, _, _, _, err := fetchCCTV(context.Background(), srv.Client(), srv.URL, 12, time.Now())
	if err == nil || !strings.Contains(err.Error(), "errcode=1100") {
		t.Fatalf("err = %v, want errcode diagnostic", err)
	}
	def := mediaSourceDef{id: "cctv", label: "CCTV", fetch: fetchCCTV}
	if err := probeMediaSource(context.Background(), srv.Client(), def, srv.URL); err == nil ||
		!strings.Contains(err.Error(), "errcode=1100") {
		t.Fatalf("probe err = %v, want errcode diagnostic", err)
	}
}
