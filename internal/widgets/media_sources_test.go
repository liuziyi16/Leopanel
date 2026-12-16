package widgets

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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
				"playPartId":"44","year":"2026","zhihuScore":"7.7"}]}}`, title)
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
		mango.TV[0].Rating != 7.7 || mango.TV[0].Year != "2026" {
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

func TestTencentDefensiveWalk(t *testing.T) {
	tree := map[string]any{"data": map[string]any{"cards": []any{
		map[string]any{"item_type": 1, "title": "横幅不是卡片"},
		map[string]any{"item_type": 2, "title": "腾讯剧集", "cid": "abc123",
			"vertical_pic": "http://puui.qpic.cn/vcover/x.jpg", "score": "8.5"},
		map[string]any{"nested": []any{
			map[string]any{"item_type": "2", "name": "腾讯电影", "id": "def456",
				"pic": "https://puui.qpic.cn/vcover/y.jpg"},
		}},
	}}}
	items := []mediaItem{}
	walkTencentItems(tree, &items)
	if len(items) != 2 || items[0].Title != "腾讯剧集" ||
		items[0].URL != "https://v.qq.com/x/cover/abc123.html" ||
		items[0].Rating != 8.5 || items[1].Title != "腾讯电影" {
		t.Fatalf("tencent items = %+v", items)
	}
}
