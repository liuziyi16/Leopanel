package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/liuziyi16/leopanel/internal/store"
)

// TestCardHealthAndSiteMeta covers the borrowed-UX batch: card health
// dots (probe/cache/opt-out/global switch), site-meta autofill,
// accent color + health settings, and backup/MCP round-trips.
func TestCardHealthAndSiteMeta(t *testing.T) {
	ts, cookie := testServer(t)
	auth := map[string]string{"Cookie": cookie}

	// Unauthenticated: both new endpoints are 401.
	if code, _ := doReq(t, "GET", ts.URL+"/api/cards/health", "", nil); code != 401 {
		t.Fatalf("health unauth want 401, got %d", code)
	}
	if code, _ := doReq(t, "POST", ts.URL+"/api/site-meta", `{"url":"http://example.com"}`, nil); code != 401 {
		t.Fatalf("site-meta unauth want 401, got %d", code)
	}

	// Defaults preserve the historical look/behavior.
	code, out := doReq(t, "GET", ts.URL+"/api/settings", "", auth)
	if code != 200 || out["accentColor"] != "" || out["cardHealthCheck"] != true {
		t.Fatalf("default accent/health settings: %d %v", code, out)
	}

	// Mock upstreams: ok / login-wall(401) / 500 / HEAD-rejecting.
	var okHits atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			okHits.Add(1)
			w.WriteHeader(200)
		case "/login":
			w.WriteHeader(401)
		case "/boom":
			w.WriteHeader(500)
		case "/head405":
			if r.Method == http.MethodHead {
				w.WriteHeader(405)
				return
			}
			w.WriteHeader(200)
		case "/page":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<html><head><title>  我的 &amp; 服务 </title>`+
				`<meta name="description" content="一个   好用的服务"></head><body>hi</body></html>`)
		case "/og":
			fmt.Fprint(w, `<html><head><meta property="og:title" content="OG 标题">`+
				`<meta property="og:description" content="OG 描述"></head></html>`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer upstream.Close()

	_, groups := doReqList(t, ts.URL+"/api/groups", auth)
	gid := int64(groups[0]["id"].(float64))
	mkCard := func(body string) map[string]any {
		t.Helper()
		code, card := doReq(t, "POST", ts.URL+"/api/cards", body, auth)
		if code != 200 {
			t.Fatalf("create card %s: %d %v", body, code, card)
		}
		return card
	}
	g := strconv.FormatInt(gid, 10)
	okCard := mkCard(`{"groupId":` + g + `,"name":"OK","lanUrl":"` + upstream.URL + `/ok"}`)
	loginCard := mkCard(`{"groupId":` + g + `,"name":"Login","lanUrl":"` + upstream.URL + `/login"}`)
	boomCard := mkCard(`{"groupId":` + g + `,"name":"Boom","lanUrl":"` + upstream.URL + `/boom"}`)
	headCard := mkCard(`{"groupId":` + g + `,"name":"Head405","lanUrl":"` + upstream.URL + `/head405"}`)
	downCard := mkCard(`{"groupId":` + g + `,"name":"Down","lanUrl":"http://127.0.0.1:1/"}`)
	offCard := mkCard(`{"groupId":` + g + `,"name":"Off","lanUrl":"` + upstream.URL + `/ok","healthCheckOff":true}`)
	boundCard := mkCard(`{"groupId":` + g + `,"name":"Bound","lanUrl":"` + upstream.URL + `/ok","containerName":"nocodb"}`)
	mkCard(`{"groupId":` + g + `,"name":"NoURL"}`)
	if offCard["healthCheckOff"] != true || okCard["healthCheckOff"] != false {
		t.Fatalf("healthCheckOff round-trip: off=%v ok=%v", offCard, okCard)
	}

	healthByID := func() map[int64]map[string]any {
		t.Helper()
		code, out := doReq(t, "GET", ts.URL+"/api/cards/health", "", auth)
		if code != 200 || out["enabled"] != true {
			t.Fatalf("health: %d %v", code, out)
		}
		byID := map[int64]map[string]any{}
		for _, raw := range out["items"].([]any) {
			item := raw.(map[string]any)
			byID[int64(item["cardId"].(float64))] = item
		}
		return byID
	}
	byID := healthByID()
	want := []struct {
		card   map[string]any
		status string
	}{
		{okCard, "ok"}, {loginCard, "ok"}, {boomCard, "down"},
		{headCard, "ok"}, {downCard, "down"},
	}
	for _, w := range want {
		card, status := w.card, w.status
		id := int64(card["id"].(float64))
		item, present := byID[id]
		if !present || item["status"] != status {
			t.Fatalf("card %v want health %s, got %v", card["name"], status, item)
		}
		if item["checkedAt"] == "" || item["checkedAt"] == nil {
			t.Fatalf("card %v missing checkedAt: %v", card["name"], item)
		}
	}
	if code := byID[int64(loginCard["id"].(float64))]["statusCode"]; code != float64(401) {
		t.Fatalf("login-wall statusCode want 401, got %v", code)
	}
	// Opted-out and container-bound cards are not probed.
	if _, present := byID[int64(offCard["id"].(float64))]; present {
		t.Fatal("opted-out card must not be probed")
	}
	if _, present := byID[int64(boundCard["id"].(float64))]; present {
		t.Fatal("container-bound card must not be probed")
	}
	// Cache: a second batch within the TTL does not re-probe.
	hitsBefore := okHits.Load()
	healthByID()
	if okHits.Load() != hitsBefore {
		t.Fatalf("health cache not honored: hits %d -> %d", hitsBefore, okHits.Load())
	}

	// Duplicate preserves the opt-out.
	code, dup := doReq(t, "POST",
		ts.URL+"/api/cards/"+strconv.FormatInt(int64(offCard["id"].(float64)), 10)+"/duplicate",
		"", auth)
	if code != 200 || dup["healthCheckOff"] != true {
		t.Fatalf("duplicate healthCheckOff: %d %v", code, dup)
	}

	// Site meta: title/description, og fallback, SSRF guards.
	code, out = doReq(t, "POST", ts.URL+"/api/site-meta",
		`{"url":"`+upstream.URL+`/page"}`, auth)
	if code != 200 || out["title"] != "我的 & 服务" || out["description"] != "一个 好用的服务" {
		t.Fatalf("site-meta: %d %v", code, out)
	}
	code, out = doReq(t, "POST", ts.URL+"/api/site-meta",
		`{"url":"`+upstream.URL+`/og"}`, auth)
	if code != 200 || out["title"] != "OG 标题" || out["description"] != "OG 描述" {
		t.Fatalf("site-meta og: %d %v", code, out)
	}
	for _, bad := range []string{
		`{"url":"http://169.254.169.254/latest/meta-data"}`,
		`{"url":"http://user:pass@example.com/"}`,
		`{"url":"ftp://example.com/"}`,
	} {
		if code, _ := doReq(t, "POST", ts.URL+"/api/site-meta", bad, auth); code != 400 {
			t.Fatalf("site-meta guard %s want 400, got %d", bad, code)
		}
	}

	// Accent + global health switch round-trip (partial PUT keeps rest).
	code, out = doReq(t, "PUT", ts.URL+"/api/settings",
		`{"weatherCity":"北京","weatherProvider":"openmeteo","theme":"system","lanCidrs":"",`+
			`"accentColor":"#ABC","cardHealthCheck":false}`, auth)
	if code != 200 || out["accentColor"] != "#aabbcc" || out["cardHealthCheck"] != false {
		t.Fatalf("settings accent/health: %d %v", code, out)
	}
	code, out = doReq(t, "GET", ts.URL+"/api/cards/health", "", auth)
	if code != 200 || out["enabled"] != false {
		t.Fatalf("health globally off: %d %v", code, out)
	}
	if code, _ := doReq(t, "PUT", ts.URL+"/api/settings",
		`{"weatherCity":"北京","weatherProvider":"openmeteo","theme":"system","lanCidrs":"",`+
			`"accentColor":"red;}"}`, auth); code != 400 {
		t.Fatalf("invalid accent want 400, got %d", code)
	}
	// Restore for the backup checks below.
	code, out = doReq(t, "PUT", ts.URL+"/api/settings",
		`{"weatherCity":"北京","weatherProvider":"openmeteo","theme":"system","lanCidrs":"",`+
			`"accentColor":"#2563eb","cardHealthCheck":true}`, auth)
	if code != 200 || out["accentColor"] != "#2563eb" || out["cardHealthCheck"] != true {
		t.Fatalf("settings restore: %d %v", code, out)
	}

	// Backup export carries the new fields.
	_, body, _ := getWithCookie(t, ts.URL+"/api/backup/export", cookie)
	for _, needle := range []string{`"accentColor": "#2563eb"`, `"cardHealthCheck": true`, `"healthCheckOff": true`} {
		if !strings.Contains(string(body), needle) {
			t.Fatalf("backup export missing %s", needle)
		}
	}
	// Old backups (fields absent) import with defaults: probe on.
	srv := &Server{}
	data, _, err := srv.validateBackup(backupFile{
		App: "leopanel", Version: 1,
		Groups: []store.Group{{ID: 1, Name: "g"}},
		Cards:  []store.Card{{GroupID: 1, Name: "old", LanURL: "http://192.168.1.2:8090"}},
	})
	if err != nil || len(data.Cards) != 1 || data.Cards[0].HealthCheckOff {
		t.Fatalf("old backup defaults: %v %+v", err, data.Cards)
	}
	if _, present := data.Settings[setAccentColor]; present {
		t.Fatal("absent accentColor must keep current setting")
	}

	// MCP create/update carry healthCheckOff; get_settings shows accent.
	writeTok, _ := createToken(t, ts, cookie, "write")
	call := func(id int, name, args string) map[string]any {
		t.Helper()
		code, out := rpc(t, ts, writeTok,
			`{"jsonrpc":"2.0","id":`+strconv.Itoa(id)+
				`,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`)
		if code != 200 {
			t.Fatalf("%s: %d %v", name, code, out)
		}
		return out
	}
	created := call(1, "create_card",
		`{"groupId":`+g+`,"name":"MCPOff","lanUrl":"http://192.168.1.3:9000","healthCheckOff":true}`)
	if !strings.Contains(mustJSON(t, created), `"healthCheckOff":true`) {
		t.Fatalf("MCP create_card healthCheckOff: %v", created)
	}
	settings := call(2, "get_settings", `{}`)
	raw, _ := json.Marshal(settings)
	if !strings.Contains(string(raw), "accentColor") ||
		!strings.Contains(string(raw), "cardHealthCheck") {
		t.Fatalf("MCP get_settings missing new fields: %s", raw)
	}
}

func TestParseSiteMeta(t *testing.T) {
	title, desc := parseSiteMeta([]byte(
		`<TITLE>Example</TITLE><meta content='single quoted' name="description">`))
	if title != "Example" || desc != "single quoted" {
		t.Fatalf("parse: %q %q", title, desc)
	}
	title, desc = parseSiteMeta([]byte(`<html><body>no head</body></html>`))
	if title != "" || desc != "" {
		t.Fatalf("empty parse: %q %q", title, desc)
	}
}
