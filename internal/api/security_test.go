package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liuziyi16/leopanel/internal/secret"
	"github.com/liuziyi16/leopanel/internal/store"
	"golang.org/x/crypto/bcrypt"
)

func TestOriginOfAndSameOrigin(t *testing.T) {
	cases := []struct {
		a, b string
		same bool
	}{
		{"http://192.168.1.10:8090", "http://192.168.1.10:8090/path?x=1", true},
		{"http://example.com", "http://EXAMPLE.com:80/other", true},
		{"https://example.com", "https://example.com:443", true},
		{"http://example.com", "https://example.com", false},          // scheme change
		{"http://example.com:8090", "http://example.com:8091", false}, // port change
		{"http://a.example.com", "http://b.example.com", false},       // host change
		{"", "http://example.com", false},                             // unset -> set
		{"http://example.com", "", false},
		{"not a url", "http://example.com", false},
		{"http://[::1]:8090", "http://[::1]:8090/x", true},
	}
	for _, c := range cases {
		if got := sameOrigin(c.a, c.b); got != c.same {
			t.Errorf("sameOrigin(%q, %q) = %v, want %v", c.a, c.b, got, c.same)
		}
	}
}

// TestServiceOriginBinding: stored credentials survive same-origin
// edits, are cleared on an origin move with blank auth, and are never
// partially merged across origins.
func TestServiceOriginBinding(t *testing.T) {
	_, h, cookie := newServiceTestServer(t, true)
	var hits1, hits2 atomic.Int32
	ha1 := mockHA(t, &hits1)
	ha2 := mockHA(t, &hits2)

	create := fmt.Sprintf(`{"type":"ha","name":"家里","url":%q,
		"auth":{"token":"secret-token-xyz"},
		"config":{"entities":[{"entityId":"sensor.s0"}]}}`, ha1.URL)
	code, resp := doServiceReq(t, h, cookie, "POST", "/api/services", create)
	if code != 200 {
		t.Fatalf("create: %d %s", code, resp)
	}
	var created integrationView
	if err := json.Unmarshal([]byte(resp), &created); err != nil || !created.HasAuth {
		t.Fatalf("created = %s err=%v", resp, err)
	}
	put := func(url, auth string) (int, integrationView, string) {
		body := fmt.Sprintf(`{"type":"ha","name":"家里","url":%q,"auth":%s,
			"config":{"entities":[{"entityId":"sensor.s0"}]}}`, url, auth)
		code, resp := doServiceReq(t, h, cookie, "PUT",
			fmt.Sprintf("/api/services/%d", created.ID), body)
		var view integrationView
		json.Unmarshal([]byte(resp), &view)
		return code, view, resp
	}

	// Same origin (path change only), blank auth: credentials kept.
	if code, view, resp := put(ha1.URL+"/lovelace", `{}`); code != 200 || !view.HasAuth {
		t.Fatalf("same-origin blank-auth edit: %d %s", code, resp)
	}
	// Origin move, blank auth: saved, but credentials cleared.
	if code, view, resp := put(ha2.URL, `{}`); code != 200 || view.HasAuth {
		t.Fatalf("origin-move blank-auth edit want 200 hasAuth=false: %d %s", code, resp)
	}
	// Fresh credentials against the new origin work.
	if code, view, resp := put(ha2.URL, `{"token":"secret-token-xyz"}`); code != 200 || !view.HasAuth {
		t.Fatalf("re-enter credentials: %d %s", code, resp)
	}

	// Test endpoint: probing a different origin with blank auth must
	// not send (or even attempt with) the stored token.
	hits1Before := hits1.Load()
	code, resp = doServiceReq(t, h, cookie, "POST", "/api/services/test",
		fmt.Sprintf(`{"id":%d,"url":%q,"auth":{}}`, created.ID, ha1.URL))
	if code != 200 || !strings.Contains(resp, `"ok":false`) {
		t.Fatalf("cross-origin test want ok=false: %d %s", code, resp)
	}
	if hits1.Load() != hits1Before {
		t.Fatalf("cross-origin test reached upstream (%d -> %d hits)", hits1Before, hits1.Load())
	}
	// Test endpoint, stored origin, blank auth: stored token used.
	code, resp = doServiceReq(t, h, cookie, "POST", "/api/services/test",
		fmt.Sprintf(`{"id":%d,"auth":{}}`, created.ID))
	if code != 200 || !strings.Contains(resp, `"ok":true`) {
		t.Fatalf("same-origin test want ok=true: %d %s", code, resp)
	}
	// Test endpoint, different origin with explicitly supplied token: OK.
	code, resp = doServiceReq(t, h, cookie, "POST", "/api/services/test",
		fmt.Sprintf(`{"id":%d,"url":%q,"auth":{"token":"secret-token-xyz"}}`, created.ID, ha1.URL))
	if code != 200 || !strings.Contains(resp, `"ok":true`) {
		t.Fatalf("cross-origin test with fresh token want ok=true: %d %s", code, resp)
	}

	// Partial credentials are never merged with stored ones across an
	// origin change (qB username-only move must not retain password).
	qbCreate := fmt.Sprintf(`{"type":"qb","name":"下载","url":%q,
		"auth":{"username":"u1","password":"p1-secret"},"config":{}}`, ha1.URL)
	code, resp = doServiceReq(t, h, cookie, "POST", "/api/services", qbCreate)
	if code != 200 {
		t.Fatalf("qb create: %d %s", code, resp)
	}
	var qb integrationView
	json.Unmarshal([]byte(resp), &qb)
	qbPut := func(url, auth string) (int, string) {
		body := fmt.Sprintf(`{"type":"qb","name":"下载","url":%q,"auth":%s,"config":{}}`, url, auth)
		return doServiceReq(t, h, cookie, "PUT", fmt.Sprintf("/api/services/%d", qb.ID), body)
	}
	if code, resp := qbPut(ha2.URL, `{"username":"u2"}`); code != 400 {
		t.Fatalf("partial-credential origin move want 400: %d %s", code, resp)
	}
	if code, resp := qbPut(ha1.URL, `{"username":"u2"}`); code != 200 {
		t.Fatalf("partial-credential same-origin edit want 200: %d %s", code, resp)
	}
	if code, resp := qbPut(ha2.URL, `{}`); code != 200 || strings.Contains(resp, `"hasAuth":true`) {
		t.Fatalf("qb origin move blank auth want cleared: %d %s", code, resp)
	}
}

func TestMagpieOriginBinding(t *testing.T) {
	_, h, cookie := newServiceTestServer(t, true)
	var hits atomic.Int32
	up1 := mockHA(t, &hits)
	up2 := mockHA(t, &hits)
	put := func(url, key string) map[string]any {
		t.Helper()
		code, resp := doServiceReq(t, h, cookie, "PUT", "/api/magpie/config",
			fmt.Sprintf(`{"url":%q,"key":%q}`, url, key))
		if code != 200 {
			t.Fatalf("magpie put %s: %d %s", url, code, resp)
		}
		var out map[string]any
		json.Unmarshal([]byte(resp), &out)
		return out
	}
	if out := put(up1.URL, "gateway-key"); out["hasKey"] != true {
		t.Fatalf("initial hasKey = %v", out)
	}
	if out := put(up1.URL+"/sub", ""); out["hasKey"] != true {
		t.Fatalf("same-origin blank key must keep: %v", out)
	}
	if out := put(up2.URL, ""); out["hasKey"] != false {
		t.Fatalf("origin move blank key must clear: %v", out)
	}
	if out := put(up2.URL, "gateway-key-2"); out["hasKey"] != true {
		t.Fatalf("fresh key on new origin: %v", out)
	}
	if out := put("", ""); out["hasKey"] != false {
		t.Fatalf("clearing URL clears key: %v", out)
	}
}

func TestQweatherHostOriginBinding(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, err := secret.NewBox("test-master-passphrase-long")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(New(st, box, "").Handler())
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
	put := func(body string) map[string]any {
		t.Helper()
		code, out := doJSON(t, http.MethodPut, ts.URL+"/api/settings", cookie, body)
		if code != 200 {
			t.Fatalf("settings put %s: %d %v", body, code, out)
		}
		return out
	}
	out := put(`{"weatherProvider":"qweather","qweatherHost":"abc.re.qweatherapi.com",
		"qweatherKey":"qw-secret","gaodeKey":"gaode-secret"}`)
	if out["hasQweatherKey"] != true || out["hasGaodeKey"] != true {
		t.Fatalf("initial keys: %v", out)
	}
	// Same host, blank keys: both kept.
	out = put(`{"weatherProvider":"qweather","qweatherHost":"abc.re.qweatherapi.com"}`)
	if out["hasQweatherKey"] != true || out["hasGaodeKey"] != true {
		t.Fatalf("same-host blank keys must keep: %v", out)
	}
	// Host change, blank qweather key: qweather key cleared, gaode
	// key (hardcoded origin) untouched.
	out = put(`{"weatherProvider":"qweather","qweatherHost":"evil.example.com"}`)
	if out["hasQweatherKey"] != false {
		t.Fatalf("host change must clear qweather key: %v", out)
	}
	if out["hasGaodeKey"] != true {
		t.Fatalf("gaode key must survive qweather host change: %v", out)
	}
	// Fresh key with the new host works.
	out = put(`{"weatherProvider":"qweather","qweatherHost":"evil.example.com","qweatherKey":"qw2"}`)
	if out["hasQweatherKey"] != true {
		t.Fatalf("fresh key on new host: %v", out)
	}
}

func TestParseConfigDropsUnknownFields(t *testing.T) {
	normalized, cfg, err := parseConfig(json.RawMessage(
		`{"entities":[{"entityId":"sensor.x","label":"温度","token":"leak-nested"}],
		  "apiKey":"leak-top","password":"leak-pw","skipTlsVerify":true}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"leak-nested", "leak-top", "leak-pw", "apiKey", "password", "token"} {
		if strings.Contains(normalized, leak) {
			t.Errorf("normalized config %s contains %q", normalized, leak)
		}
	}
	if !cfg.SkipTLSVerify || len(cfg.Entities) != 1 || cfg.Entities[0].Label != "温度" {
		t.Errorf("known fields lost: %+v (%s)", cfg, normalized)
	}
	// End to end: a credential smuggled into config is neither stored
	// nor echoed by create/list.
	_, h, cookie := newServiceTestServer(t, true)
	var hits atomic.Int32
	ha := mockHA(t, &hits)
	body := fmt.Sprintf(`{"type":"ha","name":"家里","url":%q,
		"auth":{"token":"secret-token-xyz"},
		"config":{"entities":[{"entityId":"sensor.s0"}],"apiKey":"smuggled-secret"}}`, ha.URL)
	code, resp := doServiceReq(t, h, cookie, "POST", "/api/services", body)
	if code != 200 || strings.Contains(resp, "smuggled-secret") {
		t.Fatalf("create echoes smuggled config secret: %d %s", code, resp)
	}
	code, resp = doServiceReq(t, h, cookie, "GET", "/api/services", "")
	if code != 200 || strings.Contains(resp, "smuggled-secret") {
		t.Fatalf("list echoes smuggled config secret: %d %s", code, resp)
	}
}

func TestCardURLAndIconValidation(t *testing.T) {
	badURLs := []string{
		"javascript:alert(1)", "data:text/html,<script>1</script>",
		"//evil.example.com/x", "ftp://example.com/x", "file:///etc/passwd",
		"http://user:pass@example.com/", "https://user@example.com/",
		"example.com/no-scheme", "/relative/path", "http://",
		"http://example.com/a b", strings.Repeat("http://e.co/", 300),
	}
	for _, field := range []string{"lan", "wan", "custom"} {
		for _, bad := range badURLs {
			req := cardRequest{GroupID: 1, Name: "x"}
			switch field {
			case "lan":
				req.LanURL = bad
			case "wan":
				req.WanURL = bad
			case "custom":
				req.CustomURL = bad
			}
			if _, err := validateCardInput(req); err == nil {
				t.Errorf("%sUrl %q accepted, want rejection", field, bad)
			}
		}
	}
	for _, good := range []string{"", "http://192.168.1.10:5000", "https://example.com/x?y=1#z"} {
		if _, err := validateCardInput(cardRequest{GroupID: 1, Name: "x", LanURL: good}); err != nil {
			t.Errorf("lanUrl %q rejected: %v", good, err)
		}
	}

	badIcons := []struct{ icon, style string }{
		{"javascript:alert(1)", "image"},
		{"data:image/svg+xml,<svg onload=1>", "online"},
		{"/etc/passwd", "image"},
		{"//evil.example.com/i.png", "image"},
		{"http://user:pass@example.com/i.png", "image"},
		{"/api/../secret", "image"},
	}
	for _, c := range badIcons {
		if err := validateCardIcon(c.icon, c.style); err == nil {
			t.Errorf("card icon %q (%s) accepted", c.icon, c.style)
		}
	}
	goodIcons := []struct{ icon, style string }{
		{"", "online"},
		{"/api/site-icon?url=http%3A%2F%2F192.168.1.10%3A5000", "online"},
		{"/api/card-icon/abc.png", "image"},
		{"/api/iconify/icon?name=mdi%3Ahome", "online"},
		{"https://cdn.example.com/i.png", "image"},
		{"🐳", "text"},
		{"🐳", ""},
	}
	for _, c := range goodIcons {
		if err := validateCardIcon(c.icon, c.style); err != nil {
			t.Errorf("card icon %q (%s) rejected: %v", c.icon, c.style, err)
		}
	}

	// Group/logo icons: panel paths restricted to upload/Iconify.
	for _, bad := range []string{"/api/site-icon?url=x", "/api/backup/export", "/foo.png", "//evil/i.png"} {
		if _, _, err := validatePanelIcon(bad, "image"); err == nil {
			t.Errorf("panel icon %q accepted", bad)
		}
	}
	for _, good := range []string{"/api/card-icon/abc.png", "/api/iconify/icon?name=mdi%3Ahome", "https://cdn.example.com/i.png"} {
		if _, _, err := validatePanelIcon(good, "image"); err != nil {
			t.Errorf("panel icon %q rejected: %v", good, err)
		}
	}

	// Wallpaper URL: same rules in settings and backup import.
	for _, bad := range []string{"javascript:alert(1)", "ftp://x/y.jpg", "http://user:pass@x/y.jpg"} {
		if err := validateWallpaperURL(bad); err == nil {
			t.Errorf("wallpaperUrl %q accepted", bad)
		}
		if _, err := validateBackupSettings(backupSettings{WallpaperURL: &bad}); err == nil {
			t.Errorf("backup wallpaperUrl %q accepted", bad)
		}
	}
	good := "https://example.com/wall.jpg"
	if err := validateWallpaperURL(good); err != nil {
		t.Errorf("wallpaperUrl %q rejected: %v", good, err)
	}
	if _, err := validateBackupSettings(backupSettings{WallpaperURL: &good}); err != nil {
		t.Errorf("backup wallpaperUrl %q rejected: %v", good, err)
	}
}

func TestCSRFContentTypeAndSecurityHeaders(t *testing.T) {
	ts, cookie := testServer(t)
	auth := map[string]string{"Cookie": cookie}

	// Cross-site Origin on a cookie-authenticated write: rejected.
	evil := map[string]string{"Cookie": cookie, "Origin": "https://evil.example.com"}
	if code, out := doReq(t, "POST", ts.URL+"/api/groups", `{"name":"evil"}`, evil); code != 403 {
		t.Fatalf("cross-origin POST want 403, got %d %v", code, out)
	}
	// Matching Origin: allowed.
	same := map[string]string{"Cookie": cookie, "Origin": ts.URL}
	if code, out := doReq(t, "POST", ts.URL+"/api/groups", `{"name":"same-origin"}`, same); code != 200 {
		t.Fatalf("same-origin POST want 200, got %d %v", code, out)
	}
	// Referer fallback when Origin absent.
	evilRef := map[string]string{"Cookie": cookie, "Referer": "https://evil.example.com/page"}
	if code, _ := doReq(t, "POST", ts.URL+"/api/groups", `{"name":"evil2"}`, evilRef); code != 403 {
		t.Fatalf("cross-site Referer POST want 403, got %d", code)
	}
	// Neither header (non-browser client): allowed.
	if code, out := doReq(t, "POST", ts.URL+"/api/groups", `{"name":"curl"}`, auth); code != 200 {
		t.Fatalf("no-origin POST want 200, got %d %v", code, out)
	}
	// Bearer-token requests are exempt from the Origin check.
	writeTok, _ := createToken(t, ts, cookie, "write")
	bearerEvil := map[string]string{
		"Authorization": "Bearer " + writeTok, "Origin": "https://evil.example.com",
	}
	if code, out := doReq(t, "POST", ts.URL+"/api/groups", `{"name":"token"}`, bearerEvil); code != 200 {
		t.Fatalf("bearer cross-origin POST want 200, got %d %v", code, out)
	}
	// Non-JSON Content-Type on a JSON endpoint: rejected (simple
	// cross-site requests cannot set application/json).
	req, _ := http.NewRequest("POST", ts.URL+"/api/groups", strings.NewReader(`{"name":"ct"}`))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Cookie", cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain JSON endpoint want 415, got %d", resp.StatusCode)
	}

	// Security headers on API and SPA responses.
	for _, path := range []string{"/api/auth/status", "/"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		h := resp.Header
		if h.Get("X-Frame-Options") != "DENY" ||
			h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Referrer-Policy") != "same-origin" ||
			!strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("%s headers = %v", path, h)
		}
	}

	// Logout requires auth; after logout the session is gone.
	if code, _ := doReq(t, "POST", ts.URL+"/api/auth/logout", "", nil); code != 401 {
		t.Fatalf("unauthenticated logout want 401, got %d", code)
	}
	if code, _ := doReq(t, "POST", ts.URL+"/api/auth/logout", "", auth); code != 200 {
		t.Fatalf("authenticated logout want 200, got %d", code)
	}
	if code, _ := doReq(t, "POST", ts.URL+"/api/auth/logout", "", auth); code != 401 {
		t.Fatalf("second logout want 401, got %d", code)
	}
}

func TestSecureCookiePasswordMinAndLegacyLogin(t *testing.T) {
	newHandler := func(t *testing.T) (*store.Store, http.Handler) {
		t.Helper()
		st, err := store.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		return st, New(st, nil, "").Handler()
	}
	setup := func(h http.Handler, password, forwardedProto string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/auth/setup",
			strings.NewReader(fmt.Sprintf(`{"password":%q}`, password)))
		req.Host = "panel.example.com"
		req.Header.Set("Content-Type", "application/json")
		if forwardedProto != "" {
			req.Header.Set("X-Forwarded-Proto", forwardedProto)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Behind an HTTPS proxy the session cookie is Secure.
	_, h := newHandler(t)
	rec := setup(h, "long-enough-password", "https")
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Set-Cookie"), "; Secure") {
		t.Fatalf("https setup: %d cookie=%q", rec.Code, rec.Header().Get("Set-Cookie"))
	}
	// Plain HTTP LAN: no Secure flag (would break login).
	_, h = newHandler(t)
	rec = setup(h, "long-enough-password", "")
	if rec.Code != 200 || strings.Contains(rec.Header().Get("Set-Cookie"), "; Secure") {
		t.Fatalf("http setup: %d cookie=%q", rec.Code, rec.Header().Get("Set-Cookie"))
	}
	// New passwords need >= 10 characters.
	_, h = newHandler(t)
	if rec := setup(h, "123456789", ""); rec.Code != 400 {
		t.Fatalf("9-char setup password want 400, got %d", rec.Code)
	}
	if rec := setup(h, "1234567890", ""); rec.Code != 200 {
		t.Fatalf("10-char setup password want 200, got %d", rec.Code)
	}
	// Existing shorter passwords still log in (min length gates only
	// setup/change).
	st, h := newHandler(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("short1"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetMeta(passwordMeta, string(hash)); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"password":"short1"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("legacy short-password login want 200, got %d %s", rec.Code, rec.Body)
	}
}

func TestSetupConcurrentOnlyOneWins(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ts := httptest.NewServer(New(st, nil, "").Handler())
	t.Cleanup(ts.Close)

	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i, pw := range []string{"password-one-1", "password-two-2"} {
		wg.Add(1)
		go func(i int, pw string) {
			defer wg.Done()
			resp, err := http.Post(ts.URL+"/api/auth/setup", "application/json",
				strings.NewReader(fmt.Sprintf(`{"password":%q}`, pw)))
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
			codes[i] = resp.StatusCode
		}(i, pw)
	}
	wg.Wait()
	sort.Ints(codes)
	if codes[0] != 200 || codes[1] != 409 {
		t.Fatalf("concurrent setup codes = %v, want [200 409]", codes)
	}
}

func TestServeCachedImageSVGHeaders(t *testing.T) {
	dir := t.TempDir()
	body := []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>`)
	if err := os.WriteFile(filepath.Join(dir, "icon.svg"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	meta := mediaMeta{ContentType: "image/svg+xml", File: "icon.svg"}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/site-icon?url=x", nil)
	if !serveCachedImage(rec, req, dir, meta, "private, max-age=60", false) {
		t.Fatal("serveCachedImage returned false")
	}
	h := rec.Header()
	if h.Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
		t.Errorf("CSP = %q", h.Get("Content-Security-Policy"))
	}
	if h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("nosniff = %q", h.Get("X-Content-Type-Options"))
	}
	if h.Get("Content-Type") != "image/svg+xml" {
		t.Errorf("content type = %q", h.Get("Content-Type"))
	}
}

func TestLoginFailuresBounded(t *testing.T) {
	srv := &Server{loginFailures: map[string][]time.Time{}}
	stale := time.Now().Add(-2 * time.Minute)
	for i := 0; i < 9000; i++ {
		srv.loginFailures[fmt.Sprintf("10.0.%d.%d", i/256, i%256)] = []time.Time{stale}
	}
	srv.recordLoginFailure("1.2.3.4")
	if len(srv.loginFailures) > 2 {
		t.Fatalf("stale entries not swept: %d remain", len(srv.loginFailures))
	}
	// At the cap with all-fresh entries, a new IP evicts the oldest.
	fresh := time.Now()
	for i := 0; i < maxLoginFailureIPs; i++ {
		srv.loginFailures[fmt.Sprintf("172.16.%d.%d", i/256, i%256)] = []time.Time{fresh}
	}
	srv.recordLoginFailure("5.6.7.8")
	if len(srv.loginFailures) > maxLoginFailureIPs {
		t.Fatalf("login failure map exceeds cap: %d", len(srv.loginFailures))
	}
	if _, ok := srv.loginFailures["5.6.7.8"]; !ok {
		t.Fatal("new failure IP not recorded at cap")
	}
}
