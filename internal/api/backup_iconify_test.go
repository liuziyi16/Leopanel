package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func doJSON(t *testing.T, method, url, cookie, body string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestCardOpenModeAndDuplicate(t *testing.T) {
	_, ts, cookie, _ := mediaTestServer(t)

	_, groupsBody, _ := getWithCookie(t, ts.URL+"/api/groups", cookie)
	var groups []map[string]any
	if err := json.Unmarshal(groupsBody, &groups); err != nil || len(groups) == 0 {
		t.Fatalf("groups: %v %s", err, groupsBody)
	}
	gid := int64(groups[0]["id"].(float64))

	// Invalid openMode rejected.
	code, out := doJSON(t, http.MethodPost, ts.URL+"/api/cards", cookie,
		`{"groupId":`+strconv.FormatInt(gid, 10)+`,"name":"Bad","openMode":"popup"}`)
	if code != 400 {
		t.Fatalf("invalid openMode want 400, got %d %v", code, out)
	}

	code, card := doJSON(t, http.MethodPost, ts.URL+"/api/cards", cookie,
		`{"groupId":`+strconv.FormatInt(gid, 10)+`,"name":"DSM","lanUrl":"http://192.168.1.10:5000","openMode":"window"}`)
	if code != 200 || card["openMode"] != "window" {
		t.Fatalf("create: %d %v", code, card)
	}
	cardID := int64(card["id"].(float64))
	// A second card after it, to prove the copy lands between them.
	_, second := doJSON(t, http.MethodPost, ts.URL+"/api/cards", cookie,
		`{"groupId":`+strconv.FormatInt(gid, 10)+`,"name":"Second"}`)
	secondSort := int(second["sort"].(float64))

	code, dup := doJSON(t, http.MethodPost,
		ts.URL+"/api/cards/"+strconv.FormatInt(cardID, 10)+"/duplicate", cookie, "")
	if code != 200 {
		t.Fatalf("duplicate: %d %v", code, dup)
	}
	if dup["name"] != "DSM 副本" || dup["openMode"] != "window" ||
		dup["lanUrl"] != "http://192.168.1.10:5000" {
		t.Fatalf("dup fields: %v", dup)
	}
	if int(dup["sort"].(float64)) != int(card["sort"].(float64))+1 {
		t.Fatalf("dup sort = %v, want right after original %v", dup["sort"], card["sort"])
	}
	// The following card shifted down.
	_, cardsBody, _ := getWithCookie(t, ts.URL+"/api/cards", cookie)
	var cards []map[string]any
	json.Unmarshal(cardsBody, &cards)
	for _, c := range cards {
		if c["name"] == "Second" && int(c["sort"].(float64)) != secondSort+1 {
			t.Fatalf("second sort = %v, want %d", c["sort"], secondSort+1)
		}
	}
	if code, _ := doJSON(t, http.MethodPost, ts.URL+"/api/cards/99999/duplicate", cookie, ""); code != 404 {
		t.Fatalf("duplicate missing want 404, got %d", code)
	}
}

func TestSettingsOpenModeSearchAndCustomCSS(t *testing.T) {
	_, ts, cookie, _ := mediaTestServer(t)
	base := `{"weatherCity":"北京","weatherProvider":"openmeteo","theme":"system","lanCidrs":""`

	// Invalid values rejected.
	for _, extra := range []string{
		`,"defaultOpenMode":"popup"}`,
		`,"searchEngine":"yahoo"}`,
		`,"customSearchUrl":"https://example.com/search"}`,
		`,"customSearchUrl":"javascript:alert(%s)"}`,
	} {
		if code, out := doJSON(t, http.MethodPut, ts.URL+"/api/settings", cookie, base+extra); code != 400 {
			t.Fatalf("settings %s want 400, got %d %v", extra, code, out)
		}
	}

	// Valid update; custom CSS is sanitized on the way in.
	code, out := doJSON(t, http.MethodPut, ts.URL+"/api/settings", cookie, base+
		`,"defaultOpenMode":"window","searchEngine":"custom",`+
		`"customSearchUrl":"https://example.com/s?q=%s",`+
		`"customCss":"body{color:red}</style><script>x</script>a{background:url(javascript:evil)}b{width:expression(1)}"}`)
	if code != 200 {
		t.Fatalf("put settings: %d %v", code, out)
	}
	if out["defaultOpenMode"] != "window" || out["searchEngine"] != "custom" {
		t.Fatalf("settings view: %v", out)
	}
	css, _ := out["customCss"].(string)
	for _, bad := range []string{"</style", "javascript:", "expression("} {
		if strings.Contains(strings.ToLower(css), bad) {
			t.Fatalf("customCss still contains %q: %q", bad, css)
		}
	}
	if !strings.Contains(css, "body{color:red}") {
		t.Fatalf("customCss lost legit rules: %q", css)
	}

	// Partial update (no new fields) preserves them.
	code, out = doJSON(t, http.MethodPut, ts.URL+"/api/settings", cookie, base+`}`)
	if code != 200 || out["defaultOpenMode"] != "window" || out["customCss"] != css {
		t.Fatalf("partial update reset new fields: %d %v", code, out)
	}
}

func TestBackupExportImportRoundTrip(t *testing.T) {
	srv, ts, cookie, _ := mediaTestServer(t)

	// Seed a secret that must never appear in the export.
	if err := srv.st.SetSetting(setGaodeKeyEnc, "enc-secret-value"); err != nil {
		t.Fatal(err)
	}
	_, groupsBody, _ := getWithCookie(t, ts.URL+"/api/groups", cookie)
	var groups []map[string]any
	json.Unmarshal(groupsBody, &groups)
	gid := int64(groups[0]["id"].(float64))
	if code, out := doJSON(t, http.MethodPost, ts.URL+"/api/cards", cookie,
		`{"groupId":`+strconv.FormatInt(gid, 10)+`,"name":"DSM","lanUrl":"http://192.168.1.10:5000","openMode":"current","size":"2x2"}`); code != 200 {
		t.Fatalf("create card: %d %v", code, out)
	}
	if code, out := doJSON(t, http.MethodPut, ts.URL+"/api/settings", cookie,
		`{"weatherCity":"上海","weatherProvider":"openmeteo","theme":"dark","lanCidrs":"","defaultOpenMode":"window"}`); code != 200 {
		t.Fatalf("put settings: %d %v", code, out)
	}

	// Unauthenticated export rejected; API token also rejected (session-only).
	if code, _, _ := getWithCookie(t, ts.URL+"/api/backup/export", ""); code != 401 {
		t.Fatalf("unauth export want 401, got %d", code)
	}
	token, _ := createToken(t, ts, cookie, "write")
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/backup/export", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 && resp.StatusCode != 403 {
		t.Fatalf("token export want 401/403, got %d", resp.StatusCode)
	}

	code, exported, header := getWithCookie(t, ts.URL+"/api/backup/export", cookie)
	if code != 200 {
		t.Fatalf("export: %d %s", code, exported)
	}
	if !strings.Contains(header.Get("Content-Disposition"), "leopanel-backup-") {
		t.Fatalf("export filename header: %q", header.Get("Content-Disposition"))
	}
	for _, secret := range []string{"enc-secret-value", "gaodeKeyEnc", "password", token} {
		if bytes.Contains(exported, []byte(secret)) {
			t.Fatalf("export leaks %q", secret)
		}
	}
	var file map[string]any
	if err := json.Unmarshal(exported, &file); err != nil {
		t.Fatal(err)
	}
	if file["version"].(float64) != 2 || file["exportedAt"] == "" {
		t.Fatalf("export header fields: %v", file)
	}
	exportedGroups := len(file["groups"].([]any))
	exportedCards := len(file["cards"].([]any))
	exportedWidgets := len(file["widgets"].([]any))
	if exportedCards != 1 || exportedWidgets == 0 {
		t.Fatalf("export counts groups=%d cards=%d widgets=%d",
			exportedGroups, exportedCards, exportedWidgets)
	}

	importBody := func(mode string, data any) string {
		b, _ := json.Marshal(map[string]any{"mode": mode, "data": data})
		return string(b)
	}
	// Bad mode / bad version / dangling group reference rejected.
	if code, _ := doJSON(t, http.MethodPost, ts.URL+"/api/backup/import", cookie,
		importBody("overwrite", file)); code != 400 {
		t.Fatalf("bad mode want 400, got %d", code)
	}
	badVersion := cloneMap(t, file)
	badVersion["version"] = float64(99)
	if code, _ := doJSON(t, http.MethodPost, ts.URL+"/api/backup/import", cookie,
		importBody("merge", badVersion)); code != 400 {
		t.Fatalf("bad version want 400, got %d", code)
	}

	// Merge: re-importing the panel's own export dedupes by
	// group name + URL/container (and the v2 identities: todo list
	// name, GitHub fullName, …) instead of appending copies.
	code, out := doJSON(t, http.MethodPost, ts.URL+"/api/backup/import", cookie,
		importBody("merge", file))
	wantSkipped := exportedCards + len(file["todoLists"].([]any)) +
		len(file["githubRepos"].([]any))
	if code != 200 || int(out["cards"].(float64)) != 0 ||
		int(out["skippedDuplicates"].(float64)) != wantSkipped {
		t.Fatalf("merge import: %d %v (want skipped %d)", code, out, wantSkipped)
	}
	_, cardsBody, _ := getWithCookie(t, ts.URL+"/api/cards", cookie)
	var cards []map[string]any
	json.Unmarshal(cardsBody, &cards)
	if len(cards) != exportedCards {
		t.Fatalf("after merge cards = %d, want %d (deduped)", len(cards), exportedCards)
	}
	ids := map[float64]bool{}
	for _, c := range cards {
		if ids[c["id"].(float64)] {
			t.Fatalf("duplicate card id after merge: %v", cards)
		}
		ids[c["id"].(float64)] = true
		if c["openMode"] != "current" {
			t.Fatalf("openMode lost in round-trip: %v", c)
		}
	}

	// Replace: back to exactly the exported counts, settings applied.
	if code, out := doJSON(t, http.MethodPut, ts.URL+"/api/settings", cookie,
		`{"weatherCity":"北京","weatherProvider":"openmeteo","theme":"light","lanCidrs":"","defaultOpenMode":"new"}`); code != 200 {
		t.Fatalf("reset settings: %d %v", code, out)
	}
	code, out = doJSON(t, http.MethodPost, ts.URL+"/api/backup/import", cookie,
		importBody("replace", file))
	if code != 200 {
		t.Fatalf("replace import: %d %v", code, out)
	}
	_, cardsBody, _ = getWithCookie(t, ts.URL+"/api/cards", cookie)
	json.Unmarshal(cardsBody, &cards)
	if len(cards) != exportedCards {
		t.Fatalf("after replace cards = %d, want %d", len(cards), exportedCards)
	}
	_, settingsBody, _ := getWithCookie(t, ts.URL+"/api/settings", cookie)
	var settings map[string]any
	json.Unmarshal(settingsBody, &settings)
	if settings["weatherCity"] != "上海" || settings["defaultOpenMode"] != "window" {
		t.Fatalf("settings not restored: %v", settings)
	}
	// Secret setting untouched by import.
	if v, _ := srv.st.Setting(setGaodeKeyEnc); v != "enc-secret-value" {
		t.Fatalf("secret setting clobbered: %q", v)
	}
}

func cloneMap(t *testing.T, in map[string]any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(in)
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestIconifySearchAndIconCache(t *testing.T) {
	srv, ts, cookie, _ := mediaTestServer(t)
	var searchHits, iconHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/search":
			searchHits.Add(1)
			if r.URL.Query().Get("query") != "home" {
				t.Errorf("search query = %q", r.URL.Query().Get("query"))
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"icons":["mdi:home","mdi:home-outline","bad name!","../etc:passwd"],"total":4}`))
		case r.URL.Path == "/mdi/home.svg":
			iconHits.Add(1)
			w.Header().Set("Content-Type", "image/svg+xml")
			w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0h24v24H0z"/></svg>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	srv.iconifyBaseURL = upstream.URL

	code, body, _ := getWithCookie(t, ts.URL+"/api/iconify/search?q=home", cookie)
	if code != 200 {
		t.Fatalf("search: %d %s", code, body)
	}
	var result struct {
		Icons []struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		} `json:"icons"`
		Total int `json:"total"`
	}
	json.Unmarshal(body, &result)
	// Malformed upstream names are filtered out.
	if len(result.Icons) != 2 || result.Icons[0].Name != "mdi:home" ||
		result.Icons[0].URL != "/api/iconify/icon?name=mdi%3Ahome" {
		t.Fatalf("search result: %+v", result)
	}
	// Second search served from cache.
	getWithCookie(t, ts.URL+"/api/iconify/search?q=home", cookie)
	if searchHits.Load() != 1 {
		t.Fatalf("search cache missed, upstream hits = %d", searchHits.Load())
	}
	if code, _, _ := getWithCookie(t, ts.URL+"/api/iconify/search?q=", cookie); code != 400 {
		t.Fatalf("empty q want 400, got %d", code)
	}

	// Icon fetch caches to disk; second serve does not hit upstream.
	code, body, header := getWithCookie(t, ts.URL+"/api/iconify/icon?name=mdi%3Ahome", cookie)
	if code != 200 || !strings.Contains(string(body), "<svg") ||
		header.Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("icon: %d %s %v", code, body, header)
	}
	getWithCookie(t, ts.URL+"/api/iconify/icon?name=mdi%3Ahome", cookie)
	if iconHits.Load() != 1 {
		t.Fatalf("icon cache missed, upstream hits = %d", iconHits.Load())
	}

	// SSRF guard: anything outside prefix:name is rejected before fetch.
	for _, name := range []string{
		"../etc:passwd", "mdi:home/../../secret", "http://evil.example/x",
		"MDI:HOME", "mdi:", ":home", "mdi:home.svg", "mdi:home?x=1",
	} {
		u := ts.URL + "/api/iconify/icon?name=" + strings.ReplaceAll(name, "?", "%3F")
		if code, _, _ := getWithCookie(t, u, cookie); code != 400 {
			t.Fatalf("icon name %q want 400, got %d", name, code)
		}
	}

	// Offline upstream: graceful 502 on search, cached icon still served.
	srv.iconifyBaseURL = "http://127.0.0.1:1"
	if code, body, _ := getWithCookie(t, ts.URL+"/api/iconify/search?q=server", cookie); code != 502 {
		t.Fatalf("offline search want 502, got %d %s", code, body)
	}
	if code, _, _ := getWithCookie(t, ts.URL+"/api/iconify/icon?name=mdi%3Ahome", cookie); code != 200 {
		t.Fatalf("cached icon offline want 200, got %d", code)
	}
	if code, _, _ := getWithCookie(t, ts.URL+"/api/iconify/icon?name=mdi%3Aserver", cookie); code != 502 {
		t.Fatalf("uncached icon offline want 502, got %d", code)
	}
}

func TestMCPCardOpenMode(t *testing.T) {
	ts, cookie := testServer(t)
	writeTok, _ := createToken(t, ts, cookie, "write")
	_, groupsBody, _ := getWithCookie(t, ts.URL+"/api/groups", cookie)
	var groups []map[string]any
	json.Unmarshal(groupsBody, &groups)
	gid := int64(groups[0]["id"].(float64))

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
		`{"groupId":`+strconv.FormatInt(gid, 10)+`,"name":"Win","openMode":"window"}`)
	if !strings.Contains(mustJSON(t, created), `"openMode":"window"`) {
		t.Fatalf("create_card openMode: %v", created)
	}
	_, cardsBody, _ := getWithCookie(t, ts.URL+"/api/cards", cookie)
	var cards []map[string]any
	json.Unmarshal(cardsBody, &cards)
	cardID := int64(cards[0]["id"].(float64))
	updated := call(2, "update_card",
		`{"id":`+strconv.FormatInt(cardID, 10)+`,"openMode":"current"}`)
	if !strings.Contains(mustJSON(t, updated), `"openMode":"current"`) {
		t.Fatalf("update_card openMode: %v", updated)
	}
	invalid := call(3, "update_card",
		`{"id":`+strconv.FormatInt(cardID, 10)+`,"openMode":"popup"}`)
	if !strings.Contains(mustJSON(t, invalid), "openMode") ||
		strings.Contains(mustJSON(t, invalid), `"openMode":"popup"`) {
		t.Fatalf("update_card invalid openMode should error: %v", invalid)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
