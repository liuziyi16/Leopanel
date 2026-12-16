package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOutboundListDefaultsAndSave(t *testing.T) {
	srv, h, cookie := newServiceTestServer(t, true)

	code, resp := doServiceReq(t, h, cookie, "GET", "/api/outbound", "")
	if code != 200 {
		t.Fatalf("get outbound: %d %s", code, resp)
	}
	var view struct {
		HasProxy bool            `json:"hasProxy"`
		Routes   map[string]bool `json:"routes"`
		Items    []outboundItem  `json:"items"`
	}
	if err := json.Unmarshal([]byte(resp), &view); err != nil {
		t.Fatal(err)
	}
	if view.HasProxy {
		t.Fatal("no proxy initially")
	}
	if !view.Routes["tmdb-api"] || !view.Routes["tmdb-image"] || view.Routes["github"] ||
		!view.Routes["media-bangumi"] || view.Routes["media-cn"] {
		t.Fatalf("default routes wrong: %v", view.Routes)
	}
	keys := map[string]bool{}
	for _, it := range view.Items {
		keys[it.Key] = true
		if it.Address == "" || it.Purpose == "" {
			t.Fatalf("item missing address/purpose: %+v", it)
		}
	}
	for _, want := range []string{"tmdb-api", "tmdb-image", "media-cn", "media-bangumi",
		"weather-openmeteo", "weather-gaode",
		"weather-qweather", "github", "iconify", "wallpaper", "cards", "services", "magpie", "moviepilot",
		"certs", "probe", "browser", "docker"} {
		if !keys[want] {
			t.Fatalf("outbound list missing %s", want)
		}
	}

	// Save proxy + routes + an editable address; credentials never echo.
	code, resp = doServiceReq(t, h, cookie, "PUT", "/api/outbound",
		`{"proxyUrl":"socks5://u:secretpw@127.0.0.1:1080","routes":{"github":true,"tmdb-api":false},"addresses":{"tmdbApiBaseUrl":"api.tmdb.org"}}`)
	if code != 200 || strings.Contains(resp, "secretpw") ||
		!strings.Contains(resp, `"proxyDisplay":"socks5://127.0.0.1:1080"`) {
		t.Fatalf("put outbound: %d %s", code, resp)
	}
	if srv.proxyFor("github") == nil {
		t.Fatal("github should route via proxy")
	}
	if srv.proxyFor("tmdb-api") != nil {
		t.Fatal("tmdb-api toggled off must be direct")
	}
	if srv.proxyFor("tmdb-image") == nil {
		t.Fatal("tmdb-image default proxied")
	}
	if base, _ := srv.st.Setting(setTMDBApiBaseURL); base != "https://api.tmdb.org/3" {
		t.Fatalf("tmdb base = %q", base)
	}
	// Legacy TMDB key kept in sync.
	if enc, _ := srv.st.Setting(setTMDBProxyEnc); enc == "" || strings.Contains(enc, "secretpw") {
		t.Fatal("legacy tmdb proxy key not synced/encrypted")
	}
	// Unknown category rejected.
	code, _ = doServiceReq(t, h, cookie, "PUT", "/api/outbound", `{"routes":{"nope":true}}`)
	if code != 400 {
		t.Fatalf("unknown route: %d", code)
	}
	// Clear proxy clears both keys.
	code, resp = doServiceReq(t, h, cookie, "PUT", "/api/outbound", `{"clearProxy":true}`)
	if code != 200 || !strings.Contains(resp, `"hasProxy":false`) {
		t.Fatalf("clear: %d %s", code, resp)
	}
	if srv.proxyFor("github") != nil {
		t.Fatal("no proxy => direct everywhere")
	}
}

func TestOutboundLegacyTMDBProxyMigration(t *testing.T) {
	srv, h, cookie := newServiceTestServer(t, true)
	// Simulate a pre-global-proxy install: only tmdbProxyEnc set
	// (via the TMDB config endpoint, which now syncs both — so clear
	// the global key afterwards to mimic the old state).
	code, resp := doServiceReq(t, h, cookie, "PUT", "/api/media/tmdb/config",
		`{"proxyUrl":"http://127.0.0.1:7890"}`)
	if code != 200 {
		t.Fatalf("put tmdb proxy: %d %s", code, resp)
	}
	if err := srv.st.SetSetting(setProxyURLEnc, ""); err != nil {
		t.Fatal(err)
	}
	if !srv.hasGlobalProxy() {
		t.Fatal("legacy proxy must count as global")
	}
	if u := srv.proxyFor("tmdb-api"); u == nil || u.Host != "127.0.0.1:7890" {
		t.Fatalf("tmdb-api proxy = %v", u)
	}
	code, resp = doServiceReq(t, h, cookie, "GET", "/api/outbound", "")
	if code != 200 || !strings.Contains(resp, `"hasProxy":true`) ||
		!strings.Contains(resp, "http://127.0.0.1:7890") {
		t.Fatalf("outbound view migration: %d %s", code, resp)
	}
}

func TestOutboundCheckStatuses(t *testing.T) {
	_, h, cookie := newServiceTestServer(t, true)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer upstream.Close()
	body := `{"addresses":{"tmdbApiBaseUrl":"` + upstream.URL + `","tmdbImageBaseUrl":"` + upstream.URL + `"}}`
	code, resp := doServiceReq(t, h, cookie, "POST", "/api/outbound/check", body)
	if code != 200 {
		t.Fatalf("check: %d %s", code, resp)
	}
	var view struct {
		Statuses map[string]outboundStatus `json:"statuses"`
	}
	if err := json.Unmarshal([]byte(resp), &view); err != nil {
		t.Fatal(err)
	}
	if view.Statuses["tmdb-api"].Status != "ok" || view.Statuses["tmdb-api"].CheckedAt == "" {
		t.Fatalf("tmdb-api status: %+v", view.Statuses["tmdb-api"])
	}
	if view.Statuses["magpie"].Status != "unconfigured" {
		t.Fatalf("magpie should be unconfigured: %+v", view.Statuses["magpie"])
	}
	if view.Statuses["browser"].Status != "unknown" {
		t.Fatalf("browser status: %+v", view.Statuses["browser"])
	}
	// Unsaved route toggle + bogus proxy: tmdb-api must report viaProxy
	// and fail through the dead proxy, proving re-check follows edits.
	body = `{"proxyUrl":"http://127.0.0.1:1","routes":{"tmdb-api":true},"addresses":{"tmdbApiBaseUrl":"` + upstream.URL + `"}}`
	code, resp = doServiceReq(t, h, cookie, "POST", "/api/outbound/check", body)
	if code != 200 {
		t.Fatalf("check2: %d %s", code, resp)
	}
	if err := json.Unmarshal([]byte(resp), &view); err != nil {
		t.Fatal(err)
	}
	st := view.Statuses["tmdb-api"]
	if !st.ViaProxy || st.Status != "error" {
		t.Fatalf("dead-proxy status: %+v", st)
	}
}
