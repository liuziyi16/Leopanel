package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/liuziyi16/leopanel/internal/secret"
	"github.com/liuziyi16/leopanel/internal/store"
)

// mockMoviePilot is a stateful MoviePilot stand-in: subscription
// list/create/media-check/search with X-API-KEY auth and either
// bare or {success,message,data} envelope responses.
type mockMoviePilot struct {
	mu          sync.Mutex
	subs        []map[string]any
	search      []map[string]any
	envelope    bool
	creates     []map[string]any
	searchQ     []url.Values
	hits        int
	posterKey   string
	nextID      int
	history     map[string][]map[string]any // mtype -> items
	historyN    map[string]int              // mtype -> X-Total-Count
	histHits    int
	createDelay time.Duration
}

func (m *mockMoviePilot) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/subscribe/" && m.createDelay > 0 {
			time.Sleep(m.createDelay) // MP synchronous create slowness
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.hits++
		if r.URL.Path == "/poster.jpg" {
			m.posterKey = r.Header.Get("X-API-KEY")
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte("\xff\xd8\xff\xe0poster"))
			return
		}
		if r.Header.Get("X-API-KEY") != "mp-token" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"success":false,"message":"unauthorized"}`)
			return
		}
		respond := func(status int, data any, message string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			if m.envelope {
				json.NewEncoder(w).Encode(map[string]any{
					"success": status < 400, "message": message, "data": data,
				})
			} else {
				json.NewEncoder(w).Encode(data)
			}
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/system/ping":
			respond(200, map[string]any{"status": "ok"}, "")
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/media/recognize":
			// No recognition in mock: fall through to search.
			respond(200, map[string]any{}, "")
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/subscribe/list":
			subs := m.subs
			if subs == nil {
				subs = []map[string]any{}
			}
			respond(200, subs, "")
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/subscribe/history/"):
			m.histHits++
			mtype := strings.TrimPrefix(r.URL.Path, "/api/v1/subscribe/history/")
			items := m.history[mtype]
			if items == nil {
				items = []map[string]any{}
			}
			total := m.historyN[mtype]
			if total < len(items) {
				total = len(items)
			}
			w.Header().Set("X-Total-Count", strconv.Itoa(total))
			respond(200, items, "")
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/subscribe/":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			m.creates = append(m.creates, body)
			m.nextID++
			created := map[string]any{
				"id": m.nextID, "name": body["name"], "year": body["year"],
				"type": body["type"], "season": body["season"],
				"media_source": body["media_source"], "media_id": body["media_id"],
				"state": "R", "total_episode": 12, "lack_episode": 12,
			}
			m.subs = append(m.subs, created)
			respond(200, created, "订阅成功")
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/subscribe/media/tmdb:"):
			id, _ := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/api/v1/subscribe/media/tmdb:"), 10, 64)
			for _, sub := range m.subs {
				if (int64Value(sub["tmdbid"]) == id || int64Value(sub["media_id"]) == id || sub["media_id"] == strconv.FormatInt(id, 10)) && id > 0 {
					respond(200, sub, "")
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"success":false,"message":"未订阅"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/media/search":
			m.searchQ = append(m.searchQ, r.URL.Query())
			results := m.search
			if results == nil {
				results = []map[string]any{}
			}
			respond(200, results, "")
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"success":false,"message":"no such route"}`)
		}
	})
}

func int64Value(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int:
		return int64(n)
	case int64:
		return n
	case json.Number:
		i, _ := n.Int64()
		return i
	}
	return 0
}

func newMockMoviePilot(t *testing.T, envelope bool) (*mockMoviePilot, *httptest.Server) {
	t.Helper()
	mock := &mockMoviePilot{envelope: envelope, nextID: 100}
	srv := httptest.NewServer(mock.handler())
	t.Cleanup(srv.Close)
	return mock, srv
}

func configureMoviePilot(t *testing.T, h http.Handler, cookie *http.Cookie, mpURL string) {
	t.Helper()
	code, resp := doServiceReq(t, h, cookie, "PUT", "/api/moviepilot/config",
		fmt.Sprintf(`{"url":%q,"key":"mp-token"}`, mpURL))
	if code != 200 || !strings.Contains(resp, `"hasKey":true`) {
		t.Fatalf("configure moviepilot: %d %s", code, resp)
	}
}

func TestMoviePilotConfigEncryptNoEchoOriginBinding(t *testing.T) {
	srv, h, cookie := newServiceTestServer(t, true)
	_, mp := newMockMoviePilot(t, false)

	code, resp := doServiceReq(t, h, cookie, "GET", "/api/moviepilot/config", "")
	if code != 200 || !strings.Contains(resp, `"url":""`) || !strings.Contains(resp, `"hasKey":false`) {
		t.Fatalf("initial config: %d %s", code, resp)
	}
	configureMoviePilot(t, h, cookie, mp.URL)
	code, resp = doServiceReq(t, h, cookie, "GET", "/api/moviepilot/config", "")
	if code != 200 || strings.Contains(resp, "mp-token") || !strings.Contains(resp, mp.URL) {
		t.Fatalf("config echo: %d %s", code, resp)
	}
	enc, _ := srv.st.Setting(setMoviePilotKeyEnc)
	if enc == "" || enc == "mp-token" || strings.Contains(enc, "mp-token") {
		t.Fatalf("stored key not encrypted: %q", enc)
	}
	if plain, err := srv.box.Decrypt(enc); err != nil || plain != "mp-token" {
		t.Fatalf("decrypt stored key: %q %v", plain, err)
	}
	// Same-origin edit with blank key keeps it.
	code, resp = doServiceReq(t, h, cookie, "PUT", "/api/moviepilot/config",
		fmt.Sprintf(`{"url":%q}`, mp.URL+"/"))
	if code != 200 || !strings.Contains(resp, `"hasKey":true`) {
		t.Fatalf("same-origin keep: %d %s", code, resp)
	}
	// Host change without a new key clears it.
	code, resp = doServiceReq(t, h, cookie, "PUT", "/api/moviepilot/config",
		`{"url":"http://192.168.1.99:3000"}`)
	if code != 200 || !strings.Contains(resp, `"hasKey":false`) {
		t.Fatalf("host change must clear key: %d %s", code, resp)
	}
	if enc, _ := srv.st.Setting(setMoviePilotKeyEnc); enc != "" {
		t.Fatal("key still stored after host change")
	}
	// Host change with a fresh key stores it; clear=true drops only the key.
	configureMoviePilot(t, h, cookie, mp.URL)
	code, resp = doServiceReq(t, h, cookie, "PUT", "/api/moviepilot/config", `{"clear":true}`)
	if code != 200 || !strings.Contains(resp, `"hasKey":false`) || !strings.Contains(resp, mp.URL) {
		t.Fatalf("clear key: %d %s", code, resp)
	}
	// Clearing the URL clears the key too.
	configureMoviePilot(t, h, cookie, mp.URL)
	code, resp = doServiceReq(t, h, cookie, "PUT", "/api/moviepilot/config", `{"url":""}`)
	if code != 200 || !strings.Contains(resp, `"url":""`) || !strings.Contains(resp, `"hasKey":false`) {
		t.Fatalf("clear url: %d %s", code, resp)
	}
	// Invalid URL rejected.
	if code, _ := doServiceReq(t, h, cookie, "PUT", "/api/moviepilot/config",
		`{"url":"ftp://example.com"}`); code != 400 {
		t.Fatalf("invalid url want 400, got %d", code)
	}
	// No master key: supplying a key is a hard error.
	_, h2, cookie2 := newServiceTestServer(t, false)
	code, resp = doServiceReq(t, h2, cookie2, "PUT", "/api/moviepilot/config",
		fmt.Sprintf(`{"url":%q,"key":"mp-token"}`, mp.URL))
	if code != 400 || !strings.Contains(resp, "master_key_not_set") {
		t.Fatalf("no master key: %d %s", code, resp)
	}
}

func TestMoviePilotTestEndpoint(t *testing.T) {
	_, h, cookie := newServiceTestServer(t, true)
	mock, mp := newMockMoviePilot(t, true)
	mock.subs = []map[string]any{{"id": 1, "name": "剧集甲", "type": "电视剧"}}

	// Unconfigured + no overrides.
	code, resp := doServiceReq(t, h, cookie, "POST", "/api/moviepilot/test", `{}`)
	if code != 200 || !strings.Contains(resp, `"ok":false`) {
		t.Fatalf("unconfigured test: %d %s", code, resp)
	}
	// Unsaved config probes fine and counts subscriptions.
	code, resp = doServiceReq(t, h, cookie, "POST", "/api/moviepilot/test",
		fmt.Sprintf(`{"url":%q,"key":"mp-token"}`, mp.URL))
	var result moviePilotTestResult
	if err := json.Unmarshal([]byte(resp), &result); err != nil || code != 200 ||
		!result.Ok || result.SubscriptionCount != 1 || strings.Contains(resp, "mp-token") {
		t.Fatalf("unsaved test: %d %s", code, resp)
	}
	// Wrong token: business error, still HTTP 200.
	code, resp = doServiceReq(t, h, cookie, "POST", "/api/moviepilot/test",
		fmt.Sprintf(`{"url":%q,"key":"wrong"}`, mp.URL))
	if code != 200 || !strings.Contains(resp, `"ok":false`) || !strings.Contains(resp, "Token 无效") {
		t.Fatalf("wrong token test: %d %s", code, resp)
	}
	// Saved config: empty body uses it; a different origin without a
	// key must not receive the stored token.
	configureMoviePilot(t, h, cookie, mp.URL)
	code, resp = doServiceReq(t, h, cookie, "POST", "/api/moviepilot/test", `{}`)
	if code != 200 || !strings.Contains(resp, `"ok":true`) {
		t.Fatalf("saved test: %d %s", code, resp)
	}
	otherMock, other := newMockMoviePilot(t, false)
	code, resp = doServiceReq(t, h, cookie, "POST", "/api/moviepilot/test",
		fmt.Sprintf(`{"url":%q}`, other.URL))
	if code != 200 || !strings.Contains(resp, `"ok":false`) || otherMock.hits != 0 {
		t.Fatalf("origin-bound test must not probe other host: %d %s hits=%d",
			code, resp, otherMock.hits)
	}
}

func seedMoviePilotSubs(mock *mockMoviePilot, mpURL string) {
	mock.subs = []map[string]any{
		{"id": 1, "name": "旧剧集", "year": 2024, "type": "电视剧", "season": "第2季",
			"tmdbid": 202, "poster": "https://image.tmdb.org/t/p/w500/a.jpg",
			"state": "R", "total_episode": 24, "lack_episode": 6, "vote": "8.8",
			"overview": "简介甲", "date": "2026-12-01 10:00:00"},
		{"id": 2, "name": "新电影", "year": "2026", "type": "movie",
			"tmdbid": 101, "poster": "/poster.jpg", "state": "S",
			"total_episode": 1, "lack_episode": 0, "vote": 7.5,
			"last_update": "2026-12-15 09:00:00"},
		{"id": 3, "name": "番剧", "year": "2026", "type": "tv", "bangumiid": 55,
			"poster": "https://evil.example.com/x.jpg", "state": "P",
			"total_episode": 12, "current_episode": 3},
	}
}

func TestMoviePilotSubscriptionsEnvelopeVariants(t *testing.T) {
	for _, envelope := range []bool{false, true} {
		_, h, cookie := newServiceTestServer(t, true)
		mock, mp := newMockMoviePilot(t, envelope)
		seedMoviePilotSubs(mock, mp.URL)

		// Unconfigured shape.
		code, resp := doServiceReq(t, h, cookie, "GET", "/api/moviepilot/subscriptions", "")
		var unconfigured moviePilotListResult
		json.Unmarshal([]byte(resp), &unconfigured)
		if code != 200 || unconfigured.Configured || unconfigured.Ok ||
			unconfigured.Items == nil || len(unconfigured.Items) != 0 {
			t.Fatalf("envelope=%v unconfigured: %d %s", envelope, code, resp)
		}

		configureMoviePilot(t, h, cookie, mp.URL)
		code, resp = doServiceReq(t, h, cookie, "GET", "/api/moviepilot/subscriptions", "")
		var result moviePilotListResult
		if err := json.Unmarshal([]byte(resp), &result); err != nil {
			t.Fatal(err)
		}
		if code != 200 || !result.Ok || !result.Configured || len(result.Items) != 3 {
			t.Fatalf("envelope=%v list: %d %s", envelope, code, resp)
		}
		// Sorted by date desc: 新电影 (12-15) before 旧剧集 (12-01).
		if result.Items[0].Name != "新电影" || result.Items[1].Name != "旧剧集" {
			t.Fatalf("envelope=%v order: %+v", envelope, result.Items)
		}
		drama := result.Items[1]
		if drama.Type != "tv" || drama.Year != "2024" || drama.Season != 2 ||
			drama.TmdbID != 202 || drama.StateLabel != "订阅中" ||
			drama.Progress != 0.75 || drama.Vote != 8.8 ||
			!strings.HasPrefix(drama.PosterURL, "/api/moviepilot/poster?u=") {
			t.Fatalf("envelope=%v drama item: %+v", envelope, drama)
		}
		movie := result.Items[0]
		if movie.Progress != 1 || movie.StateLabel != "已暂停" ||
			!strings.HasPrefix(movie.PosterURL, "/api/moviepilot/poster?u=") {
			t.Fatalf("envelope=%v movie item: %+v", envelope, movie)
		}
		anime := result.Items[2]
		if anime.BangumiID != 55 || anime.PosterURL != "" || anime.Progress != 0.25 {
			t.Fatalf("envelope=%v anime item (evil poster must drop): %+v", envelope, anime)
		}
	}
}

func TestMoviePilotSubscribeFlows(t *testing.T) {
	_, h, cookie := newServiceTestServer(t, true)
	mock, mp := newMockMoviePilot(t, true)

	subscribe := func(body string) (int, moviePilotSubscribeResult, string) {
		code, resp := doServiceReq(t, h, cookie, "POST", "/api/moviepilot/subscribe", body)
		var result moviePilotSubscribeResult
		json.Unmarshal([]byte(resp), &result)
		return code, result, resp
	}

	// Unconfigured: business error, not HTTP error.
	if code, result, _ := subscribe(`{"title":"剧集甲","year":"2026","kind":"tv","tmdbId":202}`); code != 200 ||
		result.State != "error" || result.Ok {
		t.Fatalf("unconfigured subscribe: %d %+v", code, result)
	}
	configureMoviePilot(t, h, cookie, mp.URL)

	// Invalid kind is a 400.
	if code, _, _ := subscribe(`{"title":"x","kind":"book"}`); code != 400 {
		t.Fatalf("invalid kind want 400, got %d", code)
	}

	// Precise tmdb subscribe creates with season.
	code, result, resp := subscribe(
		`{"title":"剧集甲","year":2026,"kind":"tv","tmdbId":202,"season":2}`)
	if code != 200 || result.State != "subscribed" || !result.Ok ||
		result.Subscription == nil || result.Subscription.ID == 0 {
		t.Fatalf("tmdb subscribe: %d %s", code, resp)
	}
	if len(mock.creates) != 1 || mock.creates[0]["type"] != "电视剧" ||
		mock.creates[0]["media_source"] != "themoviedb" ||
		mock.creates[0]["media_id"] != "202" ||
		int64Value(mock.creates[0]["season"]) != 2 ||
		mock.creates[0]["year"] != "2026" {
		t.Fatalf("create body: %+v", mock.creates)
	}
	// Again: already via media endpoint, no second create.
	if _, result, _ = subscribe(
		`{"title":"剧集甲","year":"2026","kind":"tv","tmdbId":202,"season":2}`); result.State != "already" ||
		len(mock.creates) != 1 {
		t.Fatalf("repeat subscribe: %+v creates=%d", result, len(mock.creates))
	}
	// A different season is not covered by the existing one.
	if _, result, _ = subscribe(
		`{"title":"剧集甲","year":"2026","kind":"tv","tmdbId":202,"season":3}`); result.State != "subscribed" {
		t.Fatalf("other season subscribe: %+v", result)
	}

	// Resolve via MP search: exact title+year wins over decoys.
	mock.search = []map[string]any{
		{"tmdbid": 900, "title": "搜索剧集", "year": "2010", "type": "电视剧"},
		{"tmdbid": 901, "title": "搜索剧集外传", "year": "2026", "type": "电视剧"},
		{"tmdb_id": 902, "title": "搜索剧集", "release_date": "2026-05-01", "type": "tv"},
	}
	if _, result, resp = subscribe(`{"title":"搜索剧集","year":"2026","kind":"tv"}`); result.State != "subscribed" ||
		result.Subscription == nil || result.Subscription.TmdbID != 902 {
		t.Fatalf("search resolve: %s", resp)
	}
	if len(mock.searchQ) == 0 || mock.searchQ[0].Get("title") != "搜索剧集" ||
		mock.searchQ[0].Get("type") != "media" || mock.searchQ[0].Get("media_source") != "themoviedb" {
		t.Fatalf("search query: %v", mock.searchQ)
	}
	// No exact match: error, no create.
	createsBefore := len(mock.creates)
	mock.search = []map[string]any{
		{"tmdbid": 910, "title": "别的剧集", "year": "2026", "type": "tv"},
	}
	if _, result, _ = subscribe(`{"title":"不存在的剧集","year":"2026","kind":"tv"}`); result.State != "error" ||
		len(mock.creates) != createsBefore {
		t.Fatalf("no-match subscribe: %+v", result)
	}
	// Ambiguous exact matches: error, no guessing.
	mock.search = []map[string]any{
		{"tmdbid": 920, "title": "同名剧集", "year": "2026", "type": "tv"},
		{"tmdbid": 921, "title": "同名剧集", "year": "2026", "type": "tv"},
	}
	if _, result, _ = subscribe(`{"title":"同名剧集","year":"2026","kind":"tv"}`); result.State != "error" ||
		len(mock.creates) != createsBefore {
		t.Fatalf("ambiguous subscribe: %+v", result)
	}

	// Bangumi identity + variety maps to tv on the wire.
	if _, result, resp = subscribe(
		`{"title":"今日番剧","year":"2026","kind":"variety","bangumiId":55}`); result.State != "subscribed" {
		t.Fatalf("bangumi subscribe: %s", resp)
	}
	last := mock.creates[len(mock.creates)-1]
	if last["media_source"] != "bangumi" || last["media_id"] != "55" || last["type"] != "电视剧" {
		t.Fatalf("bangumi create body: %+v", last)
	}
	if _, result, _ = subscribe(
		`{"title":"今日番剧","year":"2026","kind":"variety","bangumiId":55}`); result.State != "already" {
		t.Fatalf("bangumi repeat: %+v", result)
	}
}

func TestMoviePilotSubscribeStatus(t *testing.T) {
	_, h, cookie := newServiceTestServer(t, true)
	mock, mp := newMockMoviePilot(t, false)
	seedMoviePilotSubs(mock, mp.URL)
	mock.history = map[string][]map[string]any{
		"电影": {{"id": 91, "name": "老电影", "year": "2020", "type": "电影",
			"media_source": "themoviedb", "media_id": "777",
			"date": "2026-01-01 10:00:00"}},
		"电视剧": {{"id": 92, "name": "完结剧", "year": "2024", "type": "电视剧",
			"date": "2026-02-01 10:00:00"}},
	}

	status := func(query string) (int, moviePilotStatusResult) {
		code, resp := doServiceReq(t, h, cookie, "GET",
			"/api/moviepilot/subscribe/status?"+query, "")
		var result moviePilotStatusResult
		json.Unmarshal([]byte(resp), &result)
		return code, result
	}
	if _, result := status("tmdbId=202"); result.Configured || result.Subscribed {
		t.Fatalf("unconfigured status: %+v", result)
	}
	configureMoviePilot(t, h, cookie, mp.URL)
	if _, result := status("tmdbId=202&season=2"); !result.Configured || !result.Ok ||
		!result.Subscribed || result.State != "R" || result.Subscription == nil {
		t.Fatalf("tmdb status: %+v", result)
	}
	if _, result := status("tmdbId=202&season=5"); result.Subscribed {
		t.Fatalf("wrong season must not count: %+v", result)
	}
	if _, result := status("title=" + url.QueryEscape("新电影") + "&year=2026&kind=movie"); !result.Subscribed {
		t.Fatalf("title status: %+v", result)
	}
	if _, result := status("bangumiId=55"); !result.Subscribed {
		t.Fatalf("bangumi status: %+v", result)
	}
	if _, result := status("tmdbId=424242"); !result.Ok || result.Subscribed {
		t.Fatalf("absent status: %+v", result)
	}
	if code, _ := status(""); code != 400 {
		t.Fatalf("empty status query want 400, got %d", code)
	}
	if code, _ := status("tmdbId=abc"); code != 400 {
		t.Fatalf("bad tmdbId want 400, got %d", code)
	}
	// Completed (history) match by tmdb identity and by title.
	if _, result := status("tmdbId=777"); result.Status != "completed" ||
		!result.Completed || result.Subscribed || result.Subscription == nil {
		t.Fatalf("completed tmdb status: %+v", result)
	}
	if _, result := status("title=" + url.QueryEscape("完结剧") + "&year=2024&kind=tv"); result.Status != "completed" {
		t.Fatalf("completed title status: %+v", result)
	}
	if _, result := status("title=" + url.QueryEscape("完结剧") + "&year=2025&kind=tv"); result.Status != "none" {
		t.Fatalf("wrong-year history must not match: %+v", result)
	}
	if _, result := status("tmdbId=202&season=2"); result.Status != "active" {
		t.Fatalf("active status field: %+v", result)
	}
	// Subscribe POST is guarded against history duplicates.
	code, resp := doServiceReq(t, h, cookie, "POST", "/api/moviepilot/subscribe",
		`{"title":"老电影","year":"2020","kind":"movie","tmdbId":777}`)
	var sub moviePilotSubscribeResult
	json.Unmarshal([]byte(resp), &sub)
	if code != 200 || sub.State != "completed" || !sub.Ok || len(mock.creates) != 0 {
		t.Fatalf("completed subscribe guard: %d %+v creates=%d", code, sub, len(mock.creates))
	}
}

func TestMoviePilotPosterProxy(t *testing.T) {
	_, h, cookie := newServiceTestServer(t, true)
	mock, mp := newMockMoviePilot(t, false)
	configureMoviePilot(t, h, cookie, mp.URL)

	// Same-host poster is proxied with the token + cache headers.
	req := httptest.NewRequest("GET",
		"/api/moviepilot/poster?u="+url.QueryEscape(mp.URL+"/poster.jpg"), nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" ||
		!strings.Contains(rec.Header().Get("Cache-Control"), "max-age=604800") ||
		mock.posterKey != "mp-token" {
		t.Fatalf("poster proxy: %d %s key=%q", rec.Code, rec.Body.String(), mock.posterKey)
	}
	// Arbitrary hosts are refused (not an open proxy).
	code, _ := doServiceReq(t, h, cookie, "GET",
		"/api/moviepilot/poster?u="+url.QueryEscape("https://evil.example.com/x.jpg"), "")
	if code != 400 {
		t.Fatalf("evil poster host want 400, got %d", code)
	}
	// TMDB image host is allowed by validation (no fetch in test).
	if !mpPosterTargetAllowed("https://image.tmdb.org/t/p/w500/a.jpg", mp.URL) ||
		mpPosterTargetAllowed("http://image.tmdb.org/t/p/w500/a.jpg", mp.URL) ||
		mpPosterTargetAllowed(mp.URL+"@evil.example.com/x.jpg", mp.URL) {
		t.Fatal("poster target validation wrong")
	}
	// Unauthenticated is refused.
	req = httptest.NewRequest("GET",
		"/api/moviepilot/poster?u="+url.QueryEscape(mp.URL+"/poster.jpg"), nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("unauth poster want 401, got %d", rec.Code)
	}
}

func TestMoviePilotWidgetDataAndOutbound(t *testing.T) {
	srv, h, cookie := newServiceTestServer(t, true)
	mock, mp := newMockMoviePilot(t, false)
	seedMoviePilotSubs(mock, mp.URL)

	// Unconfigured widget note + outbound item/check.
	data, err := srv.moviePilotWidgetData(context.Background(), 10, "all")
	if err != nil {
		t.Fatal(err)
	}
	if m := data.(map[string]any); m["configured"] != false || m["note"] == "" {
		t.Fatalf("unconfigured widget data: %v", m)
	}
	if st := srv.checkMoviePilot(context.Background(), nil); st.Status != "unconfigured" {
		t.Fatalf("unconfigured outbound check: %+v", st)
	}
	view := srv.outboundView()
	if routes := view["routes"].(map[string]bool); routes["moviepilot"] {
		t.Fatal("moviepilot must default to direct")
	}
	found := false
	for _, item := range view["items"].([]outboundItem) {
		if item.Key == "moviepilot" {
			found = true
			if !item.Proxyable || item.Proxy || item.Address != "未配置" {
				t.Fatalf("moviepilot outbound item: %+v", item)
			}
		}
	}
	if !found {
		t.Fatal("outbound list missing moviepilot")
	}
	// Route toggle is a known category.
	code, resp := doServiceReq(t, h, cookie, "PUT", "/api/outbound",
		`{"routes":{"moviepilot":true}}`)
	if code != 200 || srv.proxyFor("moviepilot") == nil && srv.hasGlobalProxy() {
		t.Fatalf("put outbound moviepilot route: %d %s", code, resp)
	}
	if !srv.proxyRoutes()["moviepilot"] {
		t.Fatal("moviepilot route not saved")
	}
	doServiceReq(t, h, cookie, "PUT", "/api/outbound", `{"routes":{"moviepilot":false}}`)

	mock.history = map[string][]map[string]any{
		"电影": {{"id": 11, "name": "完成电影", "year": "2025", "type": "电影",
			"poster": "https://image.tmdb.org/t/p/w500/h.jpg", "state": nil,
			"vote": 8.1, "date": "2026-12-10 08:00:00"}},
		"电视剧": {{"id": 12, "name": "完成剧集", "year": "2024", "type": "电视剧",
			"season": 1, "state": nil, "total_episode": 0, "lack_episode": 0,
			"date": "2026-12-12 08:00:00"}},
	}
	mock.historyN = map[string]int{"电影": 39, "电视剧": 53}
	configureMoviePilot(t, h, cookie, mp.URL)
	if st := srv.checkMoviePilot(context.Background(), nil); st.Status != "ok" ||
		!strings.Contains(st.Message, "订阅 3 条") {
		t.Fatalf("outbound check: %+v", st)
	}
	// Widget filter + limit.
	data, _ = srv.moviePilotWidgetData(context.Background(), 1, "tv")
	m := data.(map[string]any)
	if m["configured"] != true || m["total"] != 2 ||
		len(m["items"].([]moviePilotItem)) != 1 {
		t.Fatalf("widget tv filter: %v", m)
	}
	data, _ = srv.moviePilotWidgetData(context.Background(), 10, "movie")
	if m = data.(map[string]any); m["total"] != 1 {
		t.Fatalf("widget movie filter: %v", m)
	}
	// Category tabs: counts are pre-truncation totals and the
	// all-filter limit applies per category (1 movie + 2 tv seeded,
	// limit 1 keeps one of each instead of starving tv).
	data, _ = srv.moviePilotWidgetData(context.Background(), 1, "all")
	m = data.(map[string]any)
	counts := m["counts"].(map[string]int)
	if counts["all"] != 3 || counts["movie"] != 1 || counts["tv"] != 2 ||
		m["total"] != 3 || len(m["items"].([]moviePilotItem)) != 2 {
		t.Fatalf("widget category counts/limit: %v", m)
	}
	// History: counts from X-Total-Count, items merged by
	// completion date desc, no episode progress, 已完成 label.
	hist := m["history"].(map[string]any)
	hcounts := hist["counts"].(map[string]int)
	hitems := hist["items"].([]moviePilotItem)
	if hcounts["all"] != 92 || hcounts["movie"] != 39 || hcounts["tv"] != 53 ||
		len(hitems) != 2 || hitems[0].Name != "完成剧集" ||
		hitems[0].StateLabel != "已完成" || hitems[0].TotalEpisode != 0 ||
		hitems[1].PosterURL == "" || hitems[1].Date != "2026-12-10 08:00:00" {
		t.Fatalf("widget history: %v", hist)
	}
	// limit=0 (what the widget passes now) returns everything:
	// all 3 active + both history items, nothing hidden by scroll cap.
	data, _ = srv.moviePilotWidgetData(context.Background(), 0, "all")
	m = data.(map[string]any)
	if len(m["items"].([]moviePilotItem)) != 3 ||
		len(m["history"].(map[string]any)["items"].([]moviePilotItem)) != 2 {
		t.Fatalf("widget limit=0 must return all: %v", m)
	}
	// Second widget fetch hits the 5m history cache.
	hitsBefore := mock.histHits
	srv.moviePilotWidgetData(context.Background(), 10, "all")
	if mock.histHits != hitsBefore {
		t.Fatalf("history cache miss: %d -> %d", hitsBefore, mock.histHits)
	}
	// Bad token: outbound check is a business error.
	srv.st.SetSetting(setMoviePilotKeyEnc, mustEncrypt(t, srv, "wrong"))
	if st := srv.checkMoviePilot(context.Background(), nil); st.Status != "error" ||
		!strings.Contains(st.Message, "Token 无效") {
		t.Fatalf("bad-token outbound check: %+v", st)
	}
}

func mustEncrypt(t *testing.T, srv *Server, plain string) string {
	t.Helper()
	enc, err := srv.box.Encrypt(plain)
	if err != nil {
		t.Fatal(err)
	}
	return enc
}

func TestMoviePilotBackup(t *testing.T) {
	srv, h, cookie := newServiceTestServer(t, true)
	_, mp := newMockMoviePilot(t, false)
	configureMoviePilot(t, h, cookie, mp.URL)

	backup, err := srv.buildBackup()
	if err != nil {
		t.Fatal(err)
	}
	if backup.Settings.MoviePilotURL == nil || *backup.Settings.MoviePilotURL != mp.URL {
		t.Fatalf("backup moviepilotUrl: %+v", backup.Settings.MoviePilotURL)
	}
	raw, _ := json.Marshal(backup)
	if strings.Contains(string(raw), "mp-token") ||
		strings.Contains(string(raw), "moviepilotKeyEnc") {
		t.Fatal("backup leaks MoviePilot token")
	}

	// Import onto a different origin clears the stored token;
	// same-origin import keeps it.
	mux := http.NewServeMux()
	mux.Handle("POST /api/backup/import", srv.requireSession(srv.handleBackupImport))
	importURL := func(target string) {
		body := fmt.Sprintf(`{"mode":"merge","data":{"app":"leopanel","version":1,`+
			`"groups":[],"cards":[],"widgets":[],"importantDates":[],`+
			`"settings":{"moviepilotUrl":%q}}}`, target)
		code, resp := doServiceReq(t, mux, cookie, "POST", "/api/backup/import", body)
		if code != 200 {
			t.Fatalf("import %s: %d %s", target, code, resp)
		}
	}
	importURL(mp.URL)
	if enc, _ := srv.st.Setting(setMoviePilotKeyEnc); enc == "" {
		t.Fatal("same-origin import must keep token")
	}
	importURL("http://192.168.1.99:3000")
	if enc, _ := srv.st.Setting(setMoviePilotKeyEnc); enc != "" {
		t.Fatal("cross-origin import must clear token")
	}
	if got := srv.settingOr(setMoviePilotURL, ""); got != "http://192.168.1.99:3000" {
		t.Fatalf("imported url: %q", got)
	}
}

func TestMoviePilotMCPGrading(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, err := secret.NewBox("test-master-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(New(st, box, "/nonexistent/docker.sock").Handler())
	t.Cleanup(ts.Close)
	resp, err := http.Post(ts.URL+"/api/auth/setup", "application/json",
		strings.NewReader(`{"password":"test-password"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	var cookie string
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie {
			cookie = c.Name + "=" + c.Value
		}
	}
	readTok, _ := createToken(t, ts, cookie, "read")
	writeTok, _ := createToken(t, ts, cookie, "write")
	_, mp := newMockMoviePilot(t, true)

	call := func(tok, name, args string) map[string]any {
		_, out := rpc(t, ts, tok, fmt.Sprintf(
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`,
			name, args))
		result, _ := out["result"].(map[string]any)
		return result
	}
	structured := func(result map[string]any) map[string]any {
		sc, _ := result["structuredContent"].(map[string]any)
		return sc
	}

	// Read token: config/list/status readable, writes refused.
	if sc := structured(call(readTok, "get_moviepilot_config", `{}`)); sc["hasKey"] != false {
		t.Fatalf("read get config: %v", sc)
	}
	for _, name := range []string{"update_moviepilot_config", "test_moviepilot_config", "subscribe_moviepilot"} {
		if result := call(readTok, name, `{"title":"x","kind":"tv"}`); result["isError"] != true {
			t.Fatalf("read token %s must be refused: %v", name, result)
		}
	}
	// Write token configures (key write-only), tests, subscribes.
	sc := structured(call(writeTok, "update_moviepilot_config",
		fmt.Sprintf(`{"url":%q,"key":"mp-token"}`, mp.URL)))
	if sc["hasKey"] != true {
		t.Fatalf("update config: %v", sc)
	}
	if raw, _ := json.Marshal(sc); strings.Contains(string(raw), "mp-token") {
		t.Fatal("MCP config leaked token")
	}
	if sc = structured(call(writeTok, "test_moviepilot_config", `{}`)); sc["ok"] != true {
		t.Fatalf("test config: %v", sc)
	}
	if sc = structured(call(writeTok, "subscribe_moviepilot",
		`{"title":"MCP剧集","year":"2026","kind":"tv","tmdbId":777}`)); sc["state"] != "subscribed" {
		t.Fatalf("subscribe: %v", sc)
	}
	if sc = structured(call(readTok, "list_moviepilot_subscriptions", `{}`)); sc["configured"] != true ||
		len(sc["items"].([]any)) != 1 {
		t.Fatalf("list subscriptions: %v", sc)
	}
	if sc = structured(call(readTok, "get_moviepilot_subscribe_status",
		`{"tmdbId":777}`)); sc["subscribed"] != true {
		t.Fatalf("status: %v", sc)
	}
}

func TestMoviePilotSubscribePendingConfirm(t *testing.T) {
	srv, h, cookie := newServiceTestServer(t, true)
	mock, mp := newMockMoviePilot(t, true)
	configureMoviePilot(t, h, cookie, mp.URL)
	srv.mpSubscribeWait = 50 * time.Millisecond
	mock.createDelay = 600 * time.Millisecond

	subscribe := func() moviePilotSubscribeResult {
		_, resp := doServiceReq(t, h, cookie, "POST", "/api/moviepilot/subscribe",
			`{"title":"慢剧集","year":"2026","kind":"tv","tmdbId":555}`)
		var result moviePilotSubscribeResult
		json.Unmarshal([]byte(resp), &result)
		return result
	}
	// Slow MP create: short wait, pending intermediate state.
	if result := subscribe(); result.State != "pending" || !result.Ok {
		t.Fatalf("slow subscribe want pending: %+v", result)
	}
	// Duplicate while pending joins the job, no second create.
	if result := subscribe(); result.State != "pending" {
		t.Fatalf("duplicate while pending: %+v", result)
	}
	// Status reports pending while the job runs.
	_, resp := doServiceReq(t, h, cookie, "GET",
		"/api/moviepilot/subscribe/status?tmdbId=555&title="+url.QueryEscape("慢剧集")+"&year=2026&kind=tv", "")
	var st moviePilotStatusResult
	json.Unmarshal([]byte(resp), &st)
	if st.Status != "pending" || !st.Pending {
		t.Fatalf("status while pending: %+v", st)
	}
	// Poll until active; exactly one create reached MP.
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, resp = doServiceReq(t, h, cookie, "GET",
			"/api/moviepilot/subscribe/status?tmdbId=555&title="+url.QueryEscape("慢剧集")+"&year=2026&kind=tv", "")
		json.Unmarshal([]byte(resp), &st)
		if st.Subscribed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never became active: %+v", st)
		}
		time.Sleep(100 * time.Millisecond)
	}
	mock.mu.Lock()
	creates := len(mock.creates)
	mock.mu.Unlock()
	if creates != 1 {
		t.Fatalf("creates=%d want 1", creates)
	}
}
