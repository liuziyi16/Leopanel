package services

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFetchHA(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/api/states" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `[
			{"entity_id":"sensor.temp","state":"23.5","attributes":{"friendly_name":"客厅温度","unit_of_measurement":"°C"}},
			{"entity_id":"light.living","state":"on","attributes":{"friendly_name":"客厅灯"}}
		]`)
	}))
	defer srv.Close()

	res := Fetch(context.Background(), TypeHA, srv.URL, Auth{Token: "tok123"}, Config{
		Entities: []EntityConfig{
			{EntityID: "sensor.temp"},
			{EntityID: "light.living", Label: "灯"},
			{EntityID: "sensor.missing", Unit: "%"},
		},
	})
	if !res.Online {
		t.Fatalf("expected online, got error %q", res.Error)
	}
	if gotAuth != "Bearer tok123" {
		t.Fatalf("auth header = %q", gotAuth)
	}
	want := []Stat{
		{Label: "客厅温度", Value: "23.5 °C"},
		{Label: "灯", Value: "on"},
		{Label: "sensor.missing", Value: "—"},
	}
	if len(res.Stats) != len(want) {
		t.Fatalf("stats = %+v", res.Stats)
	}
	for i := range want {
		if res.Stats[i] != want[i] {
			t.Errorf("stat[%d] = %+v, want %+v", i, res.Stats[i], want[i])
		}
	}
}

func TestFetchQBPasswordLogin(t *testing.T) {
	var loggedIn atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			r.ParseForm()
			if r.Form.Get("username") != "admin" || r.Form.Get("password") != "pw" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "abc", Path: "/"})
			loggedIn.Store(true)
			fmt.Fprint(w, "Ok.")
		case "/api/v2/transfer/info":
			if c, err := r.Cookie("SID"); err != nil || c.Value != "abc" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			fmt.Fprint(w, `{"dl_info_speed":1048576,"up_info_speed":512,"free_space_on_disk":107374182400}`)
		case "/api/v2/torrents/info":
			fmt.Fprint(w, `[{"state":"downloading"},{"state":"stalledDL"},
				{"state":"uploading"},{"state":"pausedUP"},{"state":"error"}]`)
		case "/api/v2/app/version":
			fmt.Fprint(w, "v5.0.4")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	res := Fetch(context.Background(), TypeQB, srv.URL,
		Auth{Username: "admin", Password: "pw"}, Config{})
	if !res.Online {
		t.Fatalf("expected online, got %q", res.Error)
	}
	if !loggedIn.Load() {
		t.Fatal("login not called")
	}
	want := []Stat{
		{Label: "下载速度", Value: "1.0 MB/s"},
		{Label: "上传速度", Value: "512 B/s"},
		{Label: "活动种子", Value: "3"},
		{Label: "可用空间", Value: "100.0 GB"},
	}
	for i := range want {
		if res.Stats[i] != want[i] {
			t.Errorf("stat[%d] = %+v, want %+v", i, res.Stats[i], want[i])
		}
	}
	sum, ok := res.Extra["downloader"].(DownloaderSummary)
	if !ok || sum.Kind != "qb" || sum.Version != "v5.0.4" ||
		sum.DlSpeed != 1048576 || sum.UpSpeed != 512 ||
		sum.ActiveTorrents != 3 || sum.TotalTorrents != 5 ||
		sum.FreeSpaceBytes != 107374182400 {
		t.Errorf("downloader extra = %+v", res.Extra["downloader"])
	}

	bad := Fetch(context.Background(), TypeQB, srv.URL,
		Auth{Username: "admin", Password: "wrong"}, Config{})
	if bad.Online || !strings.Contains(bad.Error, "登录失败") {
		t.Errorf("bad password: %+v", bad)
	}
}

func TestFetchQBAPIKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "key42" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v2/transfer/info":
			fmt.Fprint(w, `{"dl_info_speed":0,"up_info_speed":2048}`)
		case "/api/v2/torrents/info":
			fmt.Fprint(w, `[]`)
		case "/api/v2/app/version":
			fmt.Fprint(w, "v4.6.7")
		default:
			t.Errorf("unexpected path %s (login must be skipped)", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	res := Fetch(context.Background(), TypeQB, srv.URL, Auth{APIKey: "key42"}, Config{})
	if !res.Online || res.Stats[1].Value != "2.0 KB/s" {
		t.Fatalf("res = %+v", res)
	}
}

func TestFetchEmby(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "embykey" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/emby/Items/Counts":
			fmt.Fprint(w, `{"MovieCount":10,"SeriesCount":3,"EpisodeCount":40,"SongCount":99}`)
		case "/emby/Sessions":
			fmt.Fprint(w, `[
				{"UserName":"jackie","NowPlayingItem":{"Id":"1","Name":"第一集","SeriesName":"某剧","RunTimeTicks":1000},"PlayState":{"PositionTicks":250,"IsPaused":false}},
				{"UserName":"idle"}
			]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	res := Fetch(context.Background(), TypeEmby, srv.URL, Auth{APIKey: "embykey"}, Config{})
	if !res.Online {
		t.Fatalf("expected online, got %q", res.Error)
	}
	if res.Stats[0] != (Stat{Label: "电影", Value: "10"}) ||
		res.Stats[3] != (Stat{Label: "歌曲", Value: "99"}) {
		t.Errorf("stats = %+v", res.Stats)
	}
	np, ok := res.Extra["nowPlaying"].([]NowPlaying)
	if !ok || len(np) != 1 {
		t.Fatalf("nowPlaying = %+v", res.Extra["nowPlaying"])
	}
	if np[0].User != "jackie" || np[0].Title != "某剧 · 第一集" || np[0].Progress != 0.25 {
		t.Errorf("np = %+v", np[0])
	}
}

func TestFetchMagpie(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Authorization") != "Bearer gwkey" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/v1/magpie/usage" && r.URL.Query().Get("period") == "today":
			fmt.Fprint(w, `{"period":"today","calls":3,"input":1070000,"output":90000,"cache_read":8090000,"cache_write":0,"reasoning":0,"cost":1.5,"sessionCount":2}`)
		case r.URL.Path == "/v1/magpie/usage" && r.URL.Query().Get("period") == "7d":
			fmt.Fprint(w, `{"period":"7d","input":18740000,"output":2750000,"cache_read":182000000,"cache_write":0}`)
		case r.URL.Path == "/v1/magpie/usage" && r.URL.Query().Get("period") == "30d":
			fmt.Fprint(w, `{"period":"30d","input":107000000,"output":19000000,"cache_read":1320000000,"cache_write":0}`)
		case r.URL.Path == "/v1/magpie/usage" && r.URL.Query().Get("period") == "all":
			fmt.Fprint(w, `{"period":"all","input":140000000,"output":26000000,"cache_read":1810000000,"cache_write":0}`)
		case r.URL.Path == "/v1/magpie/quotas/cards":
			fmt.Fprint(w, `[{"plan":"claude","remaining":0.5}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	usage := FetchMagpie(context.Background(), srv.URL, "gwkey")
	if !usage.OK || usage.Error != "" {
		t.Fatalf("usage = %+v", usage)
	}
	if string(usage.Usage["today"]) != `{"period":"today","calls":3,"input":1070000,"output":90000,"cache_read":8090000,"cache_write":0,"reasoning":0,"cost":1.5,"sessionCount":2}` {
		t.Errorf("today = %s", usage.Usage["today"])
	}
	if string(usage.Quotas) != `[{"plan":"claude","remaining":0.5}]` {
		t.Errorf("quotas = %s", usage.Quotas)
	}
	if string(usage.Usage["30d"]) != `{"period":"30d","input":107000000,"output":19000000,"cache_read":1320000000,"cache_write":0}` {
		t.Errorf("30d = %s", usage.Usage["30d"])
	}
	if hits.Load() != 5 {
		t.Errorf("hits = %d, want 5", hits.Load())
	}

	bad := FetchMagpie(context.Background(), srv.URL, "wrong")
	if bad.OK || bad.Error == "" {
		t.Errorf("bad key should fail: %+v", bad)
	}
}

func TestOfflineAndValidation(t *testing.T) {
	res := Fetch(context.Background(), TypeHA, "ftp://example.com", Auth{Token: "x"}, Config{})
	if res.Online || !strings.Contains(res.Error, "http") {
		t.Errorf("scheme check: %+v", res)
	}
	if _, err := ValidateBaseURL("http://user:pw@host:8080/"); err == nil {
		t.Error("embedded credentials should be rejected")
	}
	if err := RequireAuth(TypeQB, Auth{Username: "a"}); err == nil {
		t.Error("qb username without password should fail")
	}
	if err := ValidateConfig(TypeHA, Config{Entities: make([]EntityConfig, 17)}); err == nil {
		t.Error("17 entities should fail")
	}
}

func TestCrossHostRedirectRejected(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[]`)
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/api/states", http.StatusFound)
	}))
	defer srv.Close()

	res := Fetch(context.Background(), TypeHA, srv.URL, Auth{Token: "x"}, Config{})
	if res.Online || !strings.Contains(res.Error, "其他主机") {
		t.Errorf("cross-host redirect: %+v", res)
	}
}

func TestCacheTTL(t *testing.T) {
	c := NewCache[string](30 * time.Second)
	now := time.Now()
	c.now = func() time.Time { return now }
	c.Set("k", "v")
	if v, ok := c.Get("k"); !ok || v != "v" {
		t.Fatalf("get = %q %v", v, ok)
	}
	now = now.Add(31 * time.Second)
	if _, ok := c.Get("k"); ok {
		t.Fatal("entry should expire after TTL")
	}
	c.Set("k", "v2")
	c.Clear()
	if _, ok := c.Get("k"); ok {
		t.Fatal("clear should drop entries")
	}
}

func TestAuthMergeAndAliases(t *testing.T) {
	var a Auth
	if err := a.UnmarshalJSON([]byte(`{"api_key":"k1","username":" u "}`)); err != nil {
		t.Fatal(err)
	}
	if a.APIKey != "k1" || a.Username != "u" {
		t.Fatalf("a = %+v", a)
	}
	merged := Auth{Token: "old", Password: "pw"}.Merge(Auth{Token: "new"})
	if merged.Token != "new" || merged.Password != "pw" {
		t.Fatalf("merged = %+v", merged)
	}
}
