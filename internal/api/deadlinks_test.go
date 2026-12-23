package api

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/liuziyi16/leopanel/internal/store"
)

// TestDeadLinksCheck: per-address aggregation (ok/down/invalid),
// container-bound cards included, kinds/cardIds filters, manual run
// allowed with the global health switch off.
func TestDeadLinksCheck(t *testing.T) {
	// Own server+store: the "Bad" card below carries addresses the
	// API now rejects at write time (userinfo / ftp), so it is seeded
	// directly as a legacy row to prove the checker still reports
	// pre-existing invalid addresses instead of probing them.
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ts := httptest.NewServer(New(st, nil, "/nonexistent/docker.sock").Handler())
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
			cookie = sessionCookie + "=" + c.Value
		}
	}
	auth := map[string]string{"Cookie": cookie}

	if code, _ := doReq(t, "POST", ts.URL+"/api/cards/deadlinks/check", `{}`, nil); code != 401 {
		t.Fatalf("deadlinks unauth want 401, got %d", code)
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/boom" {
			w.WriteHeader(500)
			return
		}
		w.WriteHeader(200)
	}))
	defer upstream.Close()

	_, groups := doReqList(t, ts.URL+"/api/groups", auth)
	gid := itoa(int(groups[0]["id"].(float64)))
	mkCard := func(body string) map[string]any {
		t.Helper()
		code, card := doReq(t, "POST", ts.URL+"/api/cards", body, auth)
		if code != 200 {
			t.Fatalf("create card %s: %d %v", body, code, card)
		}
		return card
	}
	okCard := mkCard(`{"groupId":` + gid + `,"name":"OK","lanUrl":"` + upstream.URL + `/ok","wanUrl":"` + upstream.URL + `/boom"}`)
	boundCard := mkCard(`{"groupId":` + gid + `,"name":"Bound","lanUrl":"http://127.0.0.1:1/","containerName":"nocodb","healthCheckOff":true}`)
	gidNum, _ := strconv.ParseInt(gid, 10, 64)
	badRow, err := st.CreateCard(store.Card{
		GroupID: gidNum, Name: "Bad", Size: "1x2",
		LanURL: "http://user:pass@example.com/", CustomURL: "ftp://example.com/x",
	})
	if err != nil {
		t.Fatal(err)
	}
	badCard := map[string]any{"id": float64(badRow.ID)}
	mkCard(`{"groupId":` + gid + `,"name":"NoURL"}`)

	check := func(body string) map[string]any {
		t.Helper()
		code, out := doReq(t, "POST", ts.URL+"/api/cards/deadlinks/check", body, auth)
		if code != 200 {
			t.Fatalf("deadlinks %s: %d %v", body, code, out)
		}
		return out
	}
	byKey := func(out map[string]any) map[string]map[string]any {
		m := map[string]map[string]any{}
		for _, raw := range out["results"].([]any) {
			r := raw.(map[string]any)
			m[r["cardName"].(string)+"/"+r["kind"].(string)] = r
		}
		return m
	}

	out := check(`{}`)
	if out["healthCheckEnabled"] != true || out["checkedAt"] == "" {
		t.Fatalf("deadlinks header = %v", out)
	}
	results := byKey(out)
	if len(results) != 5 {
		t.Fatalf("results = %v", out["results"])
	}
	if r := results["OK/lan"]; r["status"] != "ok" || r["statusCode"] != float64(200) ||
		r["cardId"] != okCard["id"] || r["groupId"] != groups[0]["id"] || r["error"] != "" {
		t.Errorf("OK/lan = %v", r)
	}
	if r := results["OK/other"]; r["status"] != "down" || r["statusCode"] != float64(500) {
		t.Errorf("OK/other = %v", r)
	}
	if r := results["Bound/lan"]; r["status"] != "down" || r["cardId"] != boundCard["id"] {
		t.Errorf("Bound/lan (container-bound + health off card) = %v", r)
	}
	if r := results["Bad/lan"]; r["status"] != "invalid" || r["statusCode"] != float64(0) ||
		r["error"] == "" || r["cardId"] != badCard["id"] {
		t.Errorf("Bad/lan credentialed = %v", r)
	}
	if r := results["Bad/other"]; r["status"] != "invalid" {
		t.Errorf("Bad/other ftp = %v", r)
	}

	// kinds filter.
	out = check(`{"kinds":["other"]}`)
	if results := byKey(out); len(results) != 2 || results["OK/other"] == nil || results["Bad/other"] == nil {
		t.Errorf("kinds filter = %v", out["results"])
	}
	// cardIds filter.
	out = check(`{"cardIds":[` + itoa(int(badCard["id"].(float64))) + `]}`)
	if results := byKey(out); len(results) != 2 {
		t.Errorf("cardIds filter = %v", out["results"])
	}
	// Invalid kind rejected.
	if code, _ := doReq(t, "POST", ts.URL+"/api/cards/deadlinks/check",
		`{"kinds":["dmz"]}`, auth); code != 400 {
		t.Errorf("bad kind want 400, got %d", code)
	}

	// Global health switch off: manual check still runs, flag false.
	if code, out := doReq(t, "PUT", ts.URL+"/api/settings",
		`{"cardHealthCheck":false}`, auth); code != 200 {
		t.Fatalf("settings off: %d %v", code, out)
	}
	out = check(`{"cardIds":[` + itoa(int(okCard["id"].(float64))) + `],"kinds":["lan"]}`)
	if out["healthCheckEnabled"] != false {
		t.Errorf("healthCheckEnabled = %v", out)
	}
	if results := byKey(out); len(results) != 1 || results["OK/lan"]["status"] != "ok" {
		t.Errorf("manual run while off = %v", out["results"])
	}
}
