package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
)

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 234, G: 88, B: 12, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// mediaTestServer builds a Server with injectable upstream endpoints and a
// logged-in session cookie, without going through New's defaults.
func mediaTestServer(t *testing.T) (*Server, *httptest.Server, string, string) {
	t.Helper()
	dataDir := t.TempDir()
	st, err := store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := New(st, nil, "/nonexistent/docker.sock")
	ts := httptest.NewServer(srv.Handler())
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
	if cookie == "" {
		t.Fatal("no session cookie")
	}
	return srv, ts, cookie, dataDir
}

func getWithCookie(t *testing.T, url, cookie string) (int, []byte, http.Header) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Cookie", cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body := make([]byte, 0, 4096)
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		body = append(body, buf[:n]...)
		if err != nil {
			break
		}
	}
	return resp.StatusCode, body, resp.Header
}

func TestWallpaperBingCacheAndFallback(t *testing.T) {
	pngBytes := testPNG(t)
	bingHits, imageHits := 0, 0
	failUpstream := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failUpstream {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/HPImageArchive.aspx"):
			bingHits++
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"images": []map[string]any{{
					"url": "/th?id=OHR.Test_1920x1080.jpg", "title": "测试壁纸",
					"copyright": "© Test",
				}},
			})
		case strings.HasPrefix(r.URL.Path, "/th"):
			imageHits++
			w.Header().Set("Content-Type", "image/png")
			w.Write(pngBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	srv, ts, cookie, dataDir := mediaTestServer(t)
	srv.bingBaseURL = upstream.URL
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.Local)
	srv.nowFunc = func() time.Time { return now }

	// Default settings: bing + daily.
	code, body, header := getWithCookie(t, ts.URL+"/api/wallpaper", cookie)
	if code != 200 || !bytes.Equal(body, pngBytes) {
		t.Fatalf("wallpaper first fetch: code=%d body=%d bytes", code, len(body))
	}
	if header.Get("Content-Type") != "image/png" {
		t.Fatalf("content type = %q", header.Get("Content-Type"))
	}
	if _, err := os.Stat(filepath.Join(dataDir, "wallpaper", "current.png")); err != nil {
		t.Fatalf("cache file missing: %v", err)
	}
	// Same day: served from cache, no new upstream hits.
	code, _, _ = getWithCookie(t, ts.URL+"/api/wallpaper", cookie)
	if code != 200 || bingHits != 1 || imageHits != 1 {
		t.Fatalf("cache hit expected: code=%d bing=%d image=%d", code, bingHits, imageHits)
	}
	// Next day + upstream down: stale cache still served, never blank.
	now = now.Add(25 * time.Hour)
	failUpstream = true
	code, body, header = getWithCookie(t, ts.URL+"/api/wallpaper", cookie)
	if code != 200 || !bytes.Equal(body, pngBytes) || header.Get("X-Leopanel-Stale") != "1" {
		t.Fatalf("stale fallback: code=%d stale=%q", code, header.Get("X-Leopanel-Stale"))
	}
	// Unauthenticated is refused.
	resp, err := http.Get(ts.URL + "/api/wallpaper")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated wallpaper want 401, got %d", resp.StatusCode)
	}
}

func TestWallpaperOffAndSettingsValidation(t *testing.T) {
	_, ts, cookie, _ := mediaTestServer(t)
	put := func(body string) int {
		req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/settings", strings.NewReader(body))
		req.Header.Set("Cookie", cookie)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := put(`{"wallpaperSource":"off"}`); code != 200 {
		t.Fatalf("put off: %d", code)
	}
	if code, _, _ := getWithCookie(t, ts.URL+"/api/wallpaper", cookie); code != 404 {
		t.Fatalf("wallpaper off want 404, got %d", code)
	}
	if code := put(`{"wallpaperSource":"bogus"}`); code != 400 {
		t.Fatalf("bad source want 400, got %d", code)
	}
	if code := put(`{"wallpaperBlur":99}`); code != 400 {
		t.Fatalf("bad blur want 400, got %d", code)
	}
	if code := put(`{"wallpaperSource":"custom","wallpaperUrl":""}`); code != 400 {
		t.Fatalf("custom without url want 400, got %d", code)
	}
	if code := put(`{"wallpaperSource":"custom","wallpaperUrl":"ftp://x/y.jpg"}`); code != 400 {
		t.Fatalf("custom ftp want 400, got %d", code)
	}
	// Omitted wallpaper fields preserve current values.
	if code := put(`{"wallpaperSource":"random","wallpaperBlur":6,"wallpaperDim":30}`); code != 200 {
		t.Fatalf("put random: %d", code)
	}
	if code := put(`{"theme":"dark"}`); code != 200 {
		t.Fatalf("partial put: %d", code)
	}
	code, body, _ := getWithCookie(t, ts.URL+"/api/settings", cookie)
	if code != 200 {
		t.Fatalf("get settings: %d", code)
	}
	var view settingsView
	if err := json.Unmarshal(body, &view); err != nil {
		t.Fatal(err)
	}
	if view.WallpaperSource != "random" || view.WallpaperBlur != 6 || view.WallpaperDim != 30 {
		t.Fatalf("wallpaper settings not preserved: %+v", view)
	}
}

func TestSiteIconDiscoveryCacheAndFallback(t *testing.T) {
	pngBytes := testPNG(t)
	pageHits, iconHits := 0, 0
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			pageHits++
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(`<html><head>
				<link rel="icon" sizes="16x16" href="/small.png">
				<link rel="apple-touch-icon" sizes="180x180" href="/touch.png">
				<link rel="stylesheet" href="/style.css">
			</head><body>hi</body></html>`))
		case "/touch.png":
			iconHits++
			// Mislabelled on purpose: magic-byte sniffing must save us.
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write(pngBytes)
		case "/small.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte("not really a png"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer site.Close()

	_, ts, cookie, dataDir := mediaTestServer(t)
	iconURL := ts.URL + "/api/site-icon?url=" + url.QueryEscape(site.URL+"/")
	code, body, header := getWithCookie(t, iconURL, cookie)
	if code != 200 || !bytes.Equal(body, pngBytes) {
		t.Fatalf("site icon: code=%d body=%d bytes", code, len(body))
	}
	if header.Get("Content-Type") != "image/png" {
		t.Fatalf("icon content type = %q", header.Get("Content-Type"))
	}
	entries, err := os.ReadDir(filepath.Join(dataDir, "icons"))
	if err != nil || len(entries) != 2 { // image + meta json
		t.Fatalf("icon cache entries = %v, err=%v", entries, err)
	}
	// Second request: cache, no upstream hits.
	code, _, _ = getWithCookie(t, iconURL, cookie)
	if code != 200 || pageHits != 1 || iconHits != 1 {
		t.Fatalf("icon cache hit expected: code=%d page=%d icon=%d", code, pageHits, iconHits)
	}

	// POST fetch forces refresh and returns the stable icon URL.
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/site-icon/fetch",
		strings.NewReader(`{"url":"`+site.URL+`/"}`))
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != 200 || !strings.HasPrefix(out["iconUrl"].(string), "/api/site-icon?url=") {
		t.Fatalf("fetch icon: %d %v", resp.StatusCode, out)
	}
	if pageHits != 2 {
		t.Fatalf("force fetch should re-hit upstream, pageHits=%d", pageHits)
	}

	// Bad schemes / metadata endpoint are refused.
	for _, bad := range []string{"ftp://example.com/", "http://169.254.169.254/latest/meta-data"} {
		code, _, _ := getWithCookie(t,
			ts.URL+"/api/site-icon?url="+url.QueryEscape(bad), cookie)
		if code != 400 {
			t.Fatalf("bad icon url %q want 400, got %d", bad, code)
		}
	}
}

func TestDiscoverIconCandidatesOrdering(t *testing.T) {
	page, _ := url.Parse("http://192.168.1.10:8090/index.html")
	html := []byte(`<link rel="shortcut icon" href="/favicon.ico">
		<link rel="icon" type="image/svg+xml" href="/icon.svg">
		<link rel="apple-touch-icon" sizes="180x180" href="touch.png">`)
	candidates := discoverIconCandidates(page, html)
	if len(candidates) < 3 {
		t.Fatalf("candidates = %+v", candidates)
	}
	if !strings.HasSuffix(candidates[0].URL, "/touch.png") {
		t.Fatalf("apple-touch-icon should rank first: %+v", candidates)
	}
	found := false
	for _, c := range candidates {
		if c.URL == "http://192.168.1.10:8090/favicon.ico" {
			found = true
		}
	}
	if !found {
		t.Fatalf("conventional favicon missing: %+v", candidates)
	}
}
