package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liuziyi16/leopanel/internal/secret"
	"github.com/liuziyi16/leopanel/internal/store"
)

// newServiceTestServer builds a Server on a temp DB with a session
// cookie and the service routes registered.
func newServiceTestServer(t *testing.T, withBox bool) (*Server, http.Handler, *http.Cookie) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	var box *secret.Box
	if withBox {
		box, err = secret.NewBox("test-master-passphrase")
		if err != nil {
			t.Fatal(err)
		}
	}
	srv := New(st, box, "")
	if err := st.CreateSession("test-session", time.Hour); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv.registerServiceRoutes(mux)
	statusCache.Clear()
	magpieCache.Clear()
	return srv, mux, &http.Cookie{Name: sessionCookie, Value: "test-session"}
}

func doServiceReq(t *testing.T, h http.Handler, cookie *http.Cookie, method, path, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func mockHA(t *testing.T, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Authorization") != "Bearer secret-token-xyz" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var sb strings.Builder
		sb.WriteString("[")
		for i := 0; i < 5; i++ {
			if i > 0 {
				sb.WriteString(",")
			}
			fmt.Fprintf(&sb, `{"entity_id":"sensor.s%d","state":"%d","attributes":{"friendly_name":"传感%d"}}`, i, i, i)
		}
		sb.WriteString("]")
		fmt.Fprint(w, sb.String())
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestServiceCRUDNoCredentialEchoAndKeepOnBlank(t *testing.T) {
	_, h, cookie := newServiceTestServer(t, true)
	var hits atomic.Int32
	ha := mockHA(t, &hits)

	body := fmt.Sprintf(`{"type":"ha","name":"家里","url":%q,
		"auth":{"token":"secret-token-xyz"},
		"config":{"entities":[{"entityId":"sensor.s0"},{"entityId":"sensor.s1"},
		{"entityId":"sensor.s2"},{"entityId":"sensor.s3"},{"entityId":"sensor.s4"}]}}`, ha.URL)
	code, resp := doServiceReq(t, h, cookie, "POST", "/api/services", body)
	if code != 200 {
		t.Fatalf("create: %d %s", code, resp)
	}
	if strings.Contains(resp, "secret-token-xyz") {
		t.Fatalf("credential echoed in create response: %s", resp)
	}
	var created integrationView
	if err := json.Unmarshal([]byte(resp), &created); err != nil || !created.HasAuth {
		t.Fatalf("created = %s err=%v", resp, err)
	}

	code, resp = doServiceReq(t, h, cookie, "GET", "/api/services", "")
	if code != 200 || strings.Contains(resp, "secret-token-xyz") {
		t.Fatalf("list: %d %s", code, resp)
	}

	// Status: 5 entities split into 2 cards, second named "家里 · 2";
	// second call served from the 30s cache (no extra upstream hit).
	code, resp = doServiceReq(t, h, cookie, "GET", "/api/services/status", "")
	if code != 200 || !strings.Contains(resp, "家里 · 2") || !strings.Contains(resp, `"online":true`) {
		t.Fatalf("status: %d %s", code, resp)
	}
	hitsAfterFirst := hits.Load()
	doServiceReq(t, h, cookie, "GET", "/api/services/status", "")
	if hits.Load() != hitsAfterFirst {
		t.Fatalf("cache miss: hits %d -> %d", hitsAfterFirst, hits.Load())
	}

	// Edit with blank auth keeps the stored token: rename only, then
	// a test-by-id must still authenticate upstream.
	put := fmt.Sprintf(`{"type":"ha","name":"新家","url":%q,"auth":{},
		"config":{"entities":[{"entityId":"sensor.s0"}]}}`, ha.URL)
	code, resp = doServiceReq(t, h, cookie, "PUT", fmt.Sprintf("/api/services/%d", created.ID), put)
	if code != 200 || strings.Contains(resp, "secret-token-xyz") {
		t.Fatalf("update: %d %s", code, resp)
	}
	code, resp = doServiceReq(t, h, cookie, "POST", "/api/services/test",
		fmt.Sprintf(`{"id":%d}`, created.ID))
	if code != 200 || !strings.Contains(resp, `"ok":true`) {
		t.Fatalf("test by id after blank-auth edit: %d %s", code, resp)
	}

	// Reorder + delete.
	code, _ = doServiceReq(t, h, cookie, "POST", "/api/services/reorder",
		fmt.Sprintf(`{"ids":[%d]}`, created.ID))
	if code != 200 {
		t.Fatalf("reorder: %d", code)
	}
	code, _ = doServiceReq(t, h, cookie, "DELETE", fmt.Sprintf("/api/services/%d", created.ID), "")
	if code != 200 {
		t.Fatalf("delete: %d", code)
	}
	_, resp = doServiceReq(t, h, cookie, "GET", "/api/services", "")
	if !strings.Contains(resp, `"integrations":[]`) {
		t.Fatalf("after delete: %s", resp)
	}
}

func TestServiceCreateWithoutMasterKey(t *testing.T) {
	_, h, cookie := newServiceTestServer(t, false)
	code, resp := doServiceReq(t, h, cookie, "POST", "/api/services",
		`{"type":"emby","name":"Emby","url":"http://127.0.0.1:8096","auth":{"apiKey":"k"}}`)
	if code != 400 || !strings.Contains(resp, "master_key_not_set") {
		t.Fatalf("want 400 master_key_not_set, got %d %s", code, resp)
	}
}

func TestEmbyHistoryDiff(t *testing.T) {
	srv, h, cookie := newServiceTestServer(t, true)
	emby := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/emby/Items/Counts":
			fmt.Fprint(w, `{"MovieCount":1,"SeriesCount":0,"EpisodeCount":0,"SongCount":0}`)
		case "/emby/Sessions":
			fmt.Fprint(w, `[{"UserName":"jackie","NowPlayingItem":{"Id":"m1","Name":"电影A","RunTimeTicks":1000},"PlayState":{"PositionTicks":100,"IsPaused":false}}]`)
		}
	}))
	defer emby.Close()

	code, resp := doServiceReq(t, h, cookie, "POST", "/api/services",
		fmt.Sprintf(`{"type":"emby","name":"Emby","url":%q,"auth":{"apiKey":"k"}}`, emby.URL))
	if code != 200 {
		t.Fatalf("create emby: %d %s", code, resp)
	}
	t0 := time.Now()
	srv.pollEmbyHistory(context.Background(), t0)
	srv.pollEmbyHistory(context.Background(), t0.Add(30*time.Second))
	srv.pollEmbyHistory(context.Background(), t0.Add(60*time.Second))

	code, resp = doServiceReq(t, h, cookie, "GET", "/api/services/emby/history?days=30", "")
	if code != 200 {
		t.Fatalf("history: %d %s", code, resp)
	}
	var hist struct {
		TotalSeconds int64 `json:"totalSeconds"`
		TotalPlays   int   `json:"totalPlays"`
		Items        []struct {
			Title         string `json:"title"`
			PlayedSeconds int64  `json:"playedSeconds"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(resp), &hist); err != nil {
		t.Fatal(err)
	}
	if hist.TotalPlays != 1 || hist.TotalSeconds != 60 ||
		len(hist.Items) != 1 || hist.Items[0].Title != "电影A" {
		t.Fatalf("history = %s", resp)
	}
}

func TestMagpieConfigAndUsage(t *testing.T) {
	_, h, cookie := newServiceTestServer(t, true)
	var hits atomic.Int32
	magpie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Authorization") != "Bearer gw-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/v1/magpie/quotas/cards" {
			fmt.Fprint(w, `[{"plan":"claude"}]`)
		} else {
			fmt.Fprint(w, `{"period":"today","input":42,"output":1,"cache_read":100,"cache_write":0}`)
		}
	}))
	defer magpie.Close()

	// Unconfigured usage degrades to ok:false, not an HTTP error.
	code, resp := doServiceReq(t, h, cookie, "GET", "/api/magpie/usage", "")
	if code != 200 || !strings.Contains(resp, `"ok":false`) {
		t.Fatalf("unconfigured usage: %d %s", code, resp)
	}

	code, resp = doServiceReq(t, h, cookie, "PUT", "/api/magpie/config",
		fmt.Sprintf(`{"url":%q,"key":"gw-secret"}`, magpie.URL))
	if code != 200 || strings.Contains(resp, "gw-secret") || !strings.Contains(resp, `"hasKey":true`) {
		t.Fatalf("put config: %d %s", code, resp)
	}
	// Blank key keeps existing.
	code, resp = doServiceReq(t, h, cookie, "PUT", "/api/magpie/config",
		fmt.Sprintf(`{"url":%q,"key":""}`, magpie.URL))
	if code != 200 || !strings.Contains(resp, `"hasKey":true`) {
		t.Fatalf("put config blank key: %d %s", code, resp)
	}

	code, resp = doServiceReq(t, h, cookie, "GET", "/api/magpie/usage", "")
	if code != 200 || !strings.Contains(resp, `"ok":true`) ||
		!strings.Contains(resp, `"plan":"claude"`) || strings.Contains(resp, "gw-secret") {
		t.Fatalf("usage: %d %s", code, resp)
	}
	hitsAfterFirst := hits.Load()
	doServiceReq(t, h, cookie, "GET", "/api/magpie/usage", "")
	if hits.Load() != hitsAfterFirst {
		t.Fatalf("magpie cache miss: %d -> %d", hitsAfterFirst, hits.Load())
	}
}

// 打开地址三件套（内/外/自定义）全链路：创建回显、状态卡下发、
// 更新保留、非法外网地址拒绝。前端按内/外/自动选址依赖这三个字段。
func TestServiceOpenURLTrio(t *testing.T) {
	_, h, cookie := newServiceTestServer(t, true)
	code, body := doServiceReq(t, h, cookie, http.MethodPost, "/api/services",
		`{"type":"qb","name":"qB","url":"http://192.168.1.10:8080",`+
			`"openUrl":"http://192.168.1.10:8080","openUrlWan":"https://qb.example.com",`+
			`"openUrlCustom":"http://100.68.2.33:8080",`+
			`"auth":{"username":"u","password":"p"},"config":{}}`)
	if code != http.StatusOK {
		t.Fatalf("create = %d %s", code, body)
	}
	for _, want := range []string{`"openUrlWan":"https://qb.example.com"`, `"openUrlCustom":"http://100.68.2.33:8080"`} {
		if !strings.Contains(body, want) {
			t.Errorf("create response missing %s: %s", want, body)
		}
	}
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatal(err)
	}
	// 状态卡下发三件套（前端选址数据源）
	code, body = doServiceReq(t, h, cookie, http.MethodGet, "/api/services/status", "")
	if code != http.StatusOK || !strings.Contains(body, `"openUrlWan":"https://qb.example.com"`) ||
		!strings.Contains(body, `"openUrlCustom":"http://100.68.2.33:8080"`) {
		t.Errorf("status = %d %s", code, body)
	}
	// 更新（启停切换同形请求带回三件套）不丢失
	code, body = doServiceReq(t, h, cookie, http.MethodPut,
		fmt.Sprintf("/api/services/%d", created.ID),
		`{"type":"qb","name":"qB","url":"http://192.168.1.10:8080",`+
			`"openUrl":"http://192.168.1.10:8080","openUrlWan":"https://qb.example.com",`+
			`"openUrlCustom":"http://100.68.2.33:8080","enabled":false,"config":{}}`)
	if code != http.StatusOK || !strings.Contains(body, `"openUrlWan":"https://qb.example.com"`) {
		t.Errorf("update = %d %s", code, body)
	}
	// 非法外网打开地址拒绝
	code, _ = doServiceReq(t, h, cookie, http.MethodPost, "/api/services",
		`{"type":"qb","name":"bad","url":"http://192.168.1.10:8080",`+
			`"openUrlWan":"javascript:alert(1)","auth":{"username":"u","password":"p"},"config":{}}`)
	if code != http.StatusBadRequest {
		t.Errorf("bad openUrlWan create = %d, want 400", code)
	}
}
