package widgets

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// mockMediaDetail serves TMDB search/detail plus every platform
// detail shape from one mux (paths are distinct per platform).
func mockMediaDetail(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/3/search/tv":
			fmt.Fprint(w, `{"results":[
				{"id":999,"name":"同名不同年","first_air_date":"2010-01-01","vote_count":5000},
				{"id":202,"name":"测试剧集","original_name":"Test Show","first_air_date":"2026-09-01","vote_count":800},
				{"id":203,"name":"测试剧集外传","first_air_date":"2026-01-01","vote_count":9000}]}`)
		case r.URL.Path == "/3/tv/202":
			if r.URL.Query().Get("append_to_response") != "credits" {
				t.Errorf("tmdb detail missing credits: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"id":202,"name":"测试剧集","original_name":"Test Show",
				"overview":"TMDB 剧情简介","first_air_date":"2026-09-01",
				"vote_average":8.8,"vote_count":800,"poster_path":"/t.jpg",
				"episode_run_time":[45],"number_of_seasons":2,"number_of_episodes":24,
				"status":"Returning Series",
				"genres":[{"name":"剧情"},{"name":"悬疑"}],
				"created_by":[{"name":"主创甲"}],
				"credits":{"cast":[
					{"name":"演员乙","character":"女主","order":1},
					{"name":"演员甲","character":"男主","order":0}],
				 "crew":[{"name":"导演丙","job":"Director"},{"name":"制片丁","job":"Producer"}]}}`)
		case r.URL.Path == "/3/movie/101":
			fmt.Fprint(w, `{"id":101,"title":"测试电影","overview":"电影剧情",
				"release_date":"2026-11-01","vote_average":8.3,"vote_count":900,
				"runtime":121,"status":"Released","genres":[{"name":"动作"}],
				"credits":{"cast":[{"name":"影星甲","character":"","order":0}],
				 "crew":[{"name":"导演甲","job":"Director"}]}}`)
		case r.URL.Path == "/v0/subjects/55":
			fmt.Fprint(w, `{"name":"Anime","name_cn":"今日番剧","summary":"番剧简介",
				"date":"2026-10-01","rating":{"score":8.8,"total":100},
				"tags":[{"name":"治愈"},{"name":"日常"}],
				"infobox":[{"key":"导演","value":[{"v":"监督甲"}]}],
				"total_episodes":12}`)
		case r.URL.Path == "/v0/subjects/55/characters":
			fmt.Fprint(w, `[{"name":"主角","actors":[{"name":"声优甲"}]}]`)
		case r.URL.Path == "/pgc/view/web/season":
			if r.URL.Query().Get("season_id") != "11" {
				t.Errorf("bili season_id = %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"code":0,"result":{"title":"B站剧集","evaluate":"B站剧情",
				"actors":"男主：演员一 女主：演员二","staff":"脚本：编剧一 导演：导演一",
				"styles":[{"name":"国产"},{"name":"悬疑"}],
				"rating":{"score":9.1,"count":1234},"total":36,
				"new_ep":{"desc":"更新至第 20 集"},"is_finish":0,
				"publish":{"pub_time":"2026-01-01 20:00:00"},
				"cover":"http://i0.hdslb.com/bfs/x.jpg",
				"share_url":"https://www.bilibili.com/bangumi/play/ss11"}}`)
		case r.URL.Path == "/x/api/float_vinfo2":
			if r.URL.Query().Get("cid") != "cid-1" {
				t.Errorf("tencent cid = %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"c":{"title":"腾讯剧集","description":"腾讯剧情",
				"year":"2026","type_name":"剧情/都市","actors":"腾讯演员一、腾讯演员二",
				"directors":["腾讯导演"],"episode_all":40,"update_episode":12}}`)
		case r.URL.Path == "/program/v4/cont/content-info/pid-1/1":
			fmt.Fprint(w, `{"body":{"data":{"name":"咪咕剧集","detail":"咪咕剧情",
				"year":"2026","score":"7.9","type":"都市","actor":"咪咕演员",
				"director":"咪咕导演","totalEpisodes":30,"updatedEpisodes":8}}}`)
		case r.URL.Path == "/b/33/":
			fmt.Fprint(w, `<html><head><title>芒果剧集 - 芒果TV</title>
				<meta name="description" content="芒果剧情简介"></head>
				<body><script>{"actor":"芒果演员一/芒果演员二","director":"芒果导演"}</script></body></html>`)
		default:
			t.Errorf("unexpected detail path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func mediaDetailDeps(srv *httptest.Server, tmdbKey string) *Deps {
	bases := map[string]string{}
	for _, id := range []string{"bangumi", "bilibili", "tencent", "migu", "mango"} {
		bases[id] = srv.URL
	}
	return &Deps{
		TMDBBaseURL:      srv.URL,
		TMDBKey:          func() (string, error) { return tmdbKey, nil },
		MediaDetailBases: bases,
	}
}

func TestMediaDetailTMDBDirect(t *testing.T) {
	srv := mockMediaDetail(t)
	d, err := FetchMediaDetail(context.Background(), mediaDetailDeps(srv, "key"),
		MediaDetailRequest{SourceID: "tmdb", NativeID: "101", Kind: "movies", Title: "测试电影"})
	if err != nil {
		t.Fatal(err)
	}
	if d.TmdbID != 101 || d.BangumiID != 0 {
		t.Fatalf("tmdb source ids = tmdb %d bangumi %d, want 101/0", d.TmdbID, d.BangumiID)
	}
	if d.Overview != "电影剧情" || d.Rating != 8.3 || d.Runtime != "121 分钟" ||
		len(d.Genres) != 1 || d.Genres[0] != "动作" ||
		len(d.Directors) != 1 || d.Directors[0] != "导演甲" ||
		len(d.Cast) != 1 || d.Cast[0] != "影星甲" ||
		d.URL != "https://www.themoviedb.org/movie/101" || d.EnrichedBy != "" {
		t.Fatalf("detail = %+v", d)
	}
}

func TestMediaDetailEnrichmentPreservesSource(t *testing.T) {
	srv := mockMediaDetail(t)
	// Iqiyi has no detail endpoint: list metadata + TMDB enrichment,
	// source overview/rating win (MP plugin behaviour).
	d, err := FetchMediaDetail(context.Background(), mediaDetailDeps(srv, "key"),
		MediaDetailRequest{
			SourceID: "iqiyi", NativeID: "22", Kind: "tv", Title: "测试剧集",
			Year: "2026", Rating: 8.2, Overview: "爱奇艺列表简介",
			URL: "https://www.iqiyi.com/v_x.html",
		})
	if err != nil {
		t.Fatal(err)
	}
	if d.TmdbID != 202 {
		t.Fatalf("enrichment tmdbId = %d, want 202 (from TMDB payload id)", d.TmdbID)
	}
	if d.EnrichedBy != "TMDB" || d.Overview != "爱奇艺列表简介" || d.Rating != 8.2 {
		t.Fatalf("enrichment merge = %+v", d)
	}
	if len(d.Genres) != 2 || len(d.Cast) != 2 || d.Cast[0] != "演员甲（饰 男主）" ||
		len(d.Directors) != 2 || d.EpisodeInfo != "共 2 季 · 24 集" ||
		d.Runtime != "单集约 45 分钟" || d.Status != "连载中" ||
		d.URL != "https://www.iqiyi.com/v_x.html" {
		t.Fatalf("enriched fields = %+v", d)
	}
}

func TestMediaDetailEnrichmentRejectsMismatch(t *testing.T) {
	srv := mockMediaDetail(t)
	// Year far from every exact-title result: no enrichment, list
	// metadata fallback with an explanatory note.
	d, err := FetchMediaDetail(context.Background(), mediaDetailDeps(srv, "key"),
		MediaDetailRequest{
			SourceID: "cctv", NativeID: "VSET1", Kind: "tv", Title: "测试剧集",
			Year: "1999", Genres: []string{"电视剧", "CCTV-1"},
		})
	if err != nil {
		t.Fatal(err)
	}
	if d.EnrichedBy != "" || d.Overview != "" || len(d.Genres) != 2 ||
		!strings.Contains(d.Note, "暂无独立详情接口") {
		t.Fatalf("mismatch fallback = %+v", d)
	}
}

func TestMediaDetailPlatformSources(t *testing.T) {
	srv := mockMediaDetail(t)
	deps := mediaDetailDeps(srv, "") // no TMDB: platform detail only
	cases := []struct {
		req   MediaDetailRequest
		check func(MediaDetail) bool
	}{
		{MediaDetailRequest{SourceID: "bangumi", NativeID: "55", Kind: "tv", Title: "今日番剧"},
			func(d MediaDetail) bool {
				return d.BangumiID == 55 && d.TmdbID == 0 &&
					d.Overview == "番剧简介" && d.Rating == 8.8 &&
					len(d.Genres) == 2 && len(d.Directors) == 1 && d.Directors[0] == "监督甲" &&
					len(d.Cast) == 1 && d.Cast[0] == "主角（CV 声优甲）" &&
					d.EpisodeInfo == "全 12 话"
			}},
		{MediaDetailRequest{SourceID: "bilibili", NativeID: "11", Kind: "tv", Title: "B站剧集"},
			func(d MediaDetail) bool {
				return d.Overview == "B站剧情" && d.VoteCount == 1234 &&
					len(d.Cast) == 2 && d.Cast[0] == "演员一（饰 男主）" && len(d.Directors) == 1 && d.Directors[0] == "导演一" &&
					d.EpisodeInfo == "共 36 集 · 更新至第 20 集" &&
					strings.HasPrefix(d.PosterURL, "/api/media/poster?u=")
			}},
		{MediaDetailRequest{SourceID: "tencent", NativeID: "cid-1", Kind: "tv", Title: "腾讯剧集"},
			func(d MediaDetail) bool {
				return d.Overview == "腾讯剧情" && len(d.Genres) == 2 &&
					len(d.Cast) == 2 && len(d.Directors) == 1 &&
					d.EpisodeInfo == "共 40 集 · 更新至 12 集" &&
					d.URL == "https://v.qq.com/x/cover/cid-1.html"
			}},
		{MediaDetailRequest{SourceID: "migu", NativeID: "pid-1", Kind: "tv", Title: "咪咕剧集"},
			func(d MediaDetail) bool {
				return d.Overview == "咪咕剧情" && d.Rating == 7.9 &&
					len(d.Cast) == 1 && d.EpisodeInfo == "共 30 集 · 更新至 8 集"
			}},
		{MediaDetailRequest{SourceID: "mango", NativeID: "33", Kind: "tv", Title: "芒果剧集"},
			func(d MediaDetail) bool {
				return d.Overview == "芒果剧情简介" && len(d.Cast) == 2 &&
					len(d.Directors) == 1 && d.URL == srv.URL+"/b/33/"
			}},
	}
	for _, tc := range cases {
		d, err := FetchMediaDetail(context.Background(), deps, tc.req)
		if err != nil {
			t.Fatalf("%s: %v", tc.req.SourceID, err)
		}
		if !tc.check(d) {
			t.Errorf("%s detail = %+v", tc.req.SourceID, d)
		}
	}
}

func TestMediaDetailInvalidRequest(t *testing.T) {
	srv := mockMediaDetail(t)
	if _, err := FetchMediaDetail(context.Background(), mediaDetailDeps(srv, ""),
		MediaDetailRequest{SourceID: "nope", Title: "x"}); err == nil {
		t.Error("unknown source must error")
	}
}
