package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/liuziyi16/leopanel/internal/services"
	"github.com/liuziyi16/leopanel/internal/store"
)

func TestTMDBConfigEncryptNoEchoClear(t *testing.T) {
	srv, h, cookie := newServiceTestServer(t, true)

	code, resp := doServiceReq(t, h, cookie, "GET", "/api/media/tmdb/config", "")
	if code != 200 || !strings.Contains(resp, `"hasKey":false`) {
		t.Fatalf("initial config: %d %s", code, resp)
	}
	code, resp = doServiceReq(t, h, cookie, "PUT", "/api/media/tmdb/config",
		`{"key":"tmdb-secret-key"}`)
	if code != 200 || !strings.Contains(resp, `"hasKey":true`) ||
		strings.Contains(resp, "tmdb-secret-key") {
		t.Fatalf("put config: %d %s", code, resp)
	}
	// Stored value is ciphertext, decryptable server-side only.
	stored, _ := srv.st.Setting(setTMDBKeyEnc)
	if stored == "" || strings.Contains(stored, "tmdb-secret-key") {
		t.Fatalf("stored tmdb key not encrypted: %q", stored)
	}
	if key, err := srv.tmdbKey(); err != nil || key != "tmdb-secret-key" {
		t.Fatalf("tmdbKey = %q err=%v", key, err)
	}
	// Blank = keep.
	code, resp = doServiceReq(t, h, cookie, "PUT", "/api/media/tmdb/config", `{"key":""}`)
	if code != 200 || !strings.Contains(resp, `"hasKey":true`) {
		t.Fatalf("blank keep: %d %s", code, resp)
	}
	// Clear removes it.
	code, resp = doServiceReq(t, h, cookie, "PUT", "/api/media/tmdb/config", `{"clear":true}`)
	if code != 200 || !strings.Contains(resp, `"hasKey":false`) {
		t.Fatalf("clear: %d %s", code, resp)
	}
	if key, _ := srv.tmdbKey(); key != "" {
		t.Errorf("key after clear = %q", key)
	}
}

func TestTMDBConfigWithoutMasterKey(t *testing.T) {
	_, h, cookie := newServiceTestServer(t, false)
	code, resp := doServiceReq(t, h, cookie, "PUT", "/api/media/tmdb/config",
		`{"key":"abc"}`)
	if code != 400 || !strings.Contains(resp, "master_key_not_set") {
		t.Fatalf("want 400 master_key_not_set, got %d %s", code, resp)
	}
}

func TestEmbyPosterProxy(t *testing.T) {
	_, h, cookie := newServiceTestServer(t, true)
	emby := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "embykey" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/emby/Items/m1/Images/Primary" {
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte("\x89PNG\r\n\x1a\nfake"))
			return
		}
		http.NotFound(w, r)
	}))
	defer emby.Close()

	code, resp := doServiceReq(t, h, cookie, "POST", "/api/services",
		fmt.Sprintf(`{"type":"emby","name":"Emby","url":%q,"auth":{"apiKey":"embykey"}}`, emby.URL))
	if code != 200 {
		t.Fatalf("create emby: %d %s", code, resp)
	}
	var created integrationView
	if err := json.Unmarshal([]byte(resp), &created); err != nil {
		t.Fatal(err)
	}
	code, resp = doServiceReq(t, h, cookie, "GET",
		fmt.Sprintf("/api/services/%d/emby/poster/m1", created.ID), "")
	if code != 200 || !strings.Contains(resp, "PNG") ||
		strings.Contains(resp, "embykey") {
		t.Fatalf("poster proxy: %d %q", code, resp)
	}
	// Unknown integration 404s; non-Emby rejected in handler.
	code, _ = doServiceReq(t, h, cookie, "GET", "/api/services/9999/emby/poster/m1", "")
	if code != 404 {
		t.Errorf("unknown integration poster = %d, want 404", code)
	}
}

func TestCardsForEnergyOnFirstChunkOnly(t *testing.T) {
	stats := make([]services.Stat, 6)
	for i := range stats {
		stats[i] = services.Stat{Label: fmt.Sprint(i), Value: "1"}
	}
	in := store.Integration{ID: 7, Type: services.TypeHA, Name: "HA", URL: "http://ha:8123"}
	result := services.Result{Online: true, Stats: stats,
		Extra: map[string]any{"energy": services.EnergyData{Configured: true}}}
	cards := cardsFor(in, result)
	if len(cards) != 2 {
		t.Fatalf("cards = %d, want 2 chunks", len(cards))
	}
	if _, ok := cards[0].Extra["energy"]; !ok {
		t.Error("first chunk should carry energy")
	}
	if _, ok := cards[1].Extra["energy"]; ok {
		t.Error("second chunk must not duplicate energy")
	}
}

func TestTMDBConfigBaseURLAndProxy(t *testing.T) {
	srv, h, cookie := newServiceTestServer(t, true)

	// Custom base (bare host gets https + /3) and proxy with credentials.
	code, resp := doServiceReq(t, h, cookie, "PUT", "/api/media/tmdb/config",
		`{"key":"k1","apiBaseUrl":"api.tmdb.org","proxyUrl":"socks5://user:proxy-secret@127.0.0.1:1080"}`)
	if code != 200 || !strings.Contains(resp, `"apiBaseUrl":"https://api.tmdb.org/3"`) ||
		!strings.Contains(resp, `"hasProxy":true`) ||
		!strings.Contains(resp, `"proxyDisplay":"socks5://127.0.0.1:1080"`) ||
		strings.Contains(resp, "proxy-secret") || strings.Contains(resp, "user:") {
		t.Fatalf("put base+proxy: %d %s", code, resp)
	}
	stored, _ := srv.st.Setting(setTMDBProxyEnc)
	if stored == "" || strings.Contains(stored, "proxy-secret") {
		t.Fatalf("stored proxy not encrypted: %q", stored)
	}
	cfg, err := srv.tmdbConfig()
	if err != nil || cfg.BaseURL != "https://api.tmdb.org/3" ||
		cfg.ProxyURL != "socks5://user:proxy-secret@127.0.0.1:1080" || cfg.Key != "k1" {
		t.Fatalf("tmdbConfig = %+v err=%v", cfg, err)
	}
	// Settings view (MCP get_settings) exposes base + flags, no secrets.
	view := srv.settingsViewOf()
	if view.TmdbApiBaseURL != "https://api.tmdb.org/3" || !view.HasTmdbKey || !view.HasTmdbProxy {
		t.Fatalf("settingsView tmdb fields: %+v", view)
	}
	// Blank proxy keeps; invalid values rejected without clobbering.
	code, resp = doServiceReq(t, h, cookie, "PUT", "/api/media/tmdb/config", `{"proxyUrl":""}`)
	if code != 200 || !strings.Contains(resp, `"hasProxy":true`) {
		t.Fatalf("blank proxy keep: %d %s", code, resp)
	}
	for _, bad := range []string{
		`{"apiBaseUrl":"ftp://api.tmdb.org"}`,
		`{"proxyUrl":"ftp://127.0.0.1:21"}`,
		`{"proxyUrl":"http://127.0.0.1:99999"}`,
	} {
		if code, resp := doServiceReq(t, h, cookie, "PUT", "/api/media/tmdb/config", bad); code != 400 {
			t.Fatalf("bad %s: %d %s", bad, code, resp)
		}
	}
	// Reset base to default + clear proxy.
	code, resp = doServiceReq(t, h, cookie, "PUT", "/api/media/tmdb/config",
		`{"apiBaseUrl":"","clearProxy":true}`)
	if code != 200 || !strings.Contains(resp, `"apiBaseUrl":""`) ||
		!strings.Contains(resp, `"hasProxy":false`) {
		t.Fatalf("reset base/clear proxy: %d %s", code, resp)
	}
}

func TestTMDBTestConnection(t *testing.T) {
	_, h, cookie := newServiceTestServer(t, true)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/3/configuration" || r.URL.Query().Get("api_key") != "good-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"images":{}}`)
	}))
	defer upstream.Close()

	// Unsaved overrides are probed as-is.
	code, resp := doServiceReq(t, h, cookie, "POST", "/api/media/tmdb/test",
		`{"key":"good-key","apiBaseUrl":"`+upstream.URL+`"}`)
	if code != 200 || !strings.Contains(resp, `"ok":true`) || strings.Contains(resp, "good-key") {
		t.Fatalf("test ok: %d %s", code, resp)
	}
	code, resp = doServiceReq(t, h, cookie, "POST", "/api/media/tmdb/test",
		`{"key":"bad-key","apiBaseUrl":"`+upstream.URL+`"}`)
	if code != 200 || !strings.Contains(resp, `"ok":false`) || !strings.Contains(resp, "API Key") {
		t.Fatalf("test bad key: %d %s", code, resp)
	}
	code, resp = doServiceReq(t, h, cookie, "POST", "/api/media/tmdb/test", `{}`)
	if code != 200 || !strings.Contains(resp, "未配置") {
		t.Fatalf("test no key: %d %s", code, resp)
	}
}

func TestTMDBPosterProxy(t *testing.T) {
	_, h, cookie := newServiceTestServer(t, true)
	var hits int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path != "/t/p/w342/abc-123.jpg" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write([]byte("\xff\xd8\xffposter-bytes"))
	}))
	defer upstream.Close()

	// Point the image base at the mock CDN (path kept as-is).
	code, resp := doServiceReq(t, h, cookie, "PUT", "/api/media/tmdb/config",
		`{"imageBaseUrl":"`+upstream.URL+`/t/p"}`)
	if code != 200 || !strings.Contains(resp, `"imageBaseUrl":"`+upstream.URL+`/t/p"`) {
		t.Fatalf("put image base: %d %s", code, resp)
	}
	code, resp = doServiceReq(t, h, cookie, "GET",
		"/api/media/poster?size=w342&path=%2Fabc-123.jpg", "")
	if code != 200 || !strings.Contains(resp, "poster-bytes") {
		t.Fatalf("poster: %d %q", code, resp)
	}
	// Second load is served from the in-memory cache.
	code, _ = doServiceReq(t, h, cookie, "GET",
		"/api/media/poster?size=w342&path=%2Fabc-123.jpg", "")
	if code != 200 || hits != 1 {
		t.Fatalf("cached poster: code=%d upstream hits=%d, want 200/1", code, hits)
	}
	// Whitelist: traversal / nested / bad size / missing path -> 400,
	// never fetched upstream.
	for _, bad := range []string{
		"/api/media/poster?path=%2F..%2Fsecret.jpg",
		"/api/media/poster?path=%2Fa%2Fb.jpg",
		"/api/media/poster?path=abc.jpg",
		"/api/media/poster?path=%2Fabc.jpg%3Fx%3D1",
		"/api/media/poster?size=w9999&path=%2Fabc-123.jpg",
		"/api/media/poster",
		// ?u= mode: non-whitelisted / suffix-trick / credentialed /
		// metadata hosts are rejected, never fetched.
		"/api/media/poster?u=https%3A%2F%2Fevil.example.com%2Fx.jpg",
		"/api/media/poster?u=https%3A%2F%2Fevilqpic.cn%2Fx.jpg",
		"/api/media/poster?u=https%3A%2F%2Fqpic.cn.evil.com%2Fx.jpg",
		"/api/media/poster?u=https%3A%2F%2Fuser%3Apass%40i0.hdslb.com%2Fx.jpg",
		"/api/media/poster?u=http%3A%2F%2F169.254.169.254%2Flatest%2Fmeta-data",
	} {
		if code, _ := doServiceReq(t, h, cookie, "GET", bad, ""); code != 400 {
			t.Errorf("bad poster %s = %d, want 400", bad, code)
		}
	}
	if hits != 1 {
		t.Fatalf("bad requests reached upstream: hits=%d", hits)
	}
	// Unauthenticated is rejected.
	req := httptest.NewRequest("GET", "/api/media/poster?path=%2Fabc-123.jpg", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == 200 {
		t.Errorf("unauthenticated poster = 200, want rejection")
	}
	// Invalid image base rejected without clobbering.
	if code, _ := doServiceReq(t, h, cookie, "PUT", "/api/media/tmdb/config",
		`{"imageBaseUrl":"ftp://image.tmdb.org"}`); code != 400 {
		t.Errorf("bad image base = %d, want 400", code)
	}
}
