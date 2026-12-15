package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liuziyi16/leopanel/internal/store"
)

// TestGroupIconAndBranding covers group icon/hide-title and site
// title/logo end to end: defaults, round-trips, validation, the public
// manifest/branding endpoints, backup export/import and MCP tools.
func TestGroupIconAndBranding(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := New(st, nil, "/nonexistent/docker.sock")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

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
	auth := map[string]string{"Cookie": cookie}

	// Defaults preserve the historical look.
	code, out := doReq(t, "GET", ts.URL+"/api/settings", "", auth)
	if code != 200 || out["siteTitle"] != "Leopanel" || out["siteLogo"] != "" {
		t.Fatalf("default settings: %d %v", code, out)
	}
	code, out = doReq(t, "GET", ts.URL+"/api/auth/status", "", nil)
	if code != 200 || out["siteTitle"] != "Leopanel" {
		t.Fatalf("auth status branding: %d %v", code, out)
	}
	// Seeded group has no icon and shows its title.
	code, groups := doReqList(t, ts.URL+"/api/groups", auth)
	if code != 200 || len(groups) != 1 || groups[0]["icon"] != "" ||
		groups[0]["hideTitle"] != false {
		t.Fatalf("default groups: %d %v", code, groups)
	}
	groupID := int64(groups[0]["id"].(float64))

	// Group icon + hide title round-trip (partial PUT keeps the name).
	code, out = doReq(t, "PUT", ts.URL+"/api/groups/1",
		`{"icon":"🐳","iconStyle":"text","hideTitle":true}`, auth)
	if code != 200 || out["icon"] != "🐳" || out["iconStyle"] != "text" ||
		out["hideTitle"] != true || out["name"] == "" {
		t.Fatalf("group icon update: %d %v", code, out)
	}
	_ = groupID
	// Invalid icon pair is rejected.
	code, _ = doReq(t, "PUT", ts.URL+"/api/groups/1",
		`{"icon":"javascript:alert(1)","iconStyle":"image"}`, auth)
	if code != 400 {
		t.Fatalf("invalid group icon: %d", code)
	}
	// Clearing the icon also clears the style.
	code, out = doReq(t, "PUT", ts.URL+"/api/groups/1", `{"icon":""}`, auth)
	if code != 200 || out["icon"] != "" || out["iconStyle"] != "" {
		t.Fatalf("clear group icon: %d %v", code, out)
	}
	code, out = doReq(t, "PUT", ts.URL+"/api/groups/1",
		`{"icon":"/api/iconify/icon?name=mdi%3Ahome","iconStyle":"online"}`, auth)
	if code != 200 || out["iconStyle"] != "online" || out["hideTitle"] != true {
		t.Fatalf("iconify group icon: %d %v", code, out)
	}

	// Site title/logo round-trip; omitted fields preserve current values.
	putSettings := func(body string) (int, map[string]any) {
		return doReq(t, "PUT", ts.URL+"/api/settings", body, auth)
	}
	base := `"weatherCity":"北京","weatherProvider":"openmeteo","theme":"system","lanCidrs":""`
	code, out = putSettings(`{` + base + `,"siteTitle":"我的面板","siteLogo":"🦁","siteLogoStyle":"text"}`)
	if code != 200 || out["siteTitle"] != "我的面板" || out["siteLogo"] != "🦁" {
		t.Fatalf("set branding: %d %v", code, out)
	}
	code, out = putSettings(`{` + base + `}`)
	if code != 200 || out["siteTitle"] != "我的面板" || out["siteLogo"] != "🦁" {
		t.Fatalf("partial settings must preserve branding: %d %v", code, out)
	}
	code, _ = putSettings(`{` + base + `,"siteLogo":"//evil.example/x.png","siteLogoStyle":"image"}`)
	if code != 400 {
		t.Fatalf("invalid logo: %d", code)
	}
	// Empty title resets to the default.
	code, out = putSettings(`{` + base + `,"siteTitle":""}`)
	if code != 200 || out["siteTitle"] != "Leopanel" {
		t.Fatalf("reset title: %d %v", code, out)
	}

	// Uploaded-image logo: public branding endpoint + dynamic manifest.
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3}
	sum := sha256.Sum256(png)
	name := hex.EncodeToString(sum[:]) + ".png"
	if err := os.MkdirAll(srv.cardIconUploadsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srv.cardIconUploadsDir(), name), png, 0o644); err != nil {
		t.Fatal(err)
	}
	code, out = putSettings(`{` + base + `,"siteTitle":"Leo Home","siteLogo":"/api/card-icon/` + name + `","siteLogoStyle":"image"}`)
	if code != 200 {
		t.Fatalf("set image logo: %d %v", code, out)
	}
	logoResp, err := http.Get(ts.URL + "/api/branding/logo") // no cookie
	if err != nil {
		t.Fatal(err)
	}
	logoBody, _ := io.ReadAll(logoResp.Body)
	logoResp.Body.Close()
	if logoResp.StatusCode != 200 || string(logoBody) != string(png) ||
		logoResp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("public logo: %d %q %v", logoResp.StatusCode, logoBody, logoResp.Header)
	}
	code, manifest := doReq(t, "GET", ts.URL+"/manifest.webmanifest", "", nil)
	icons, _ := manifest["icons"].([]any)
	if code != 200 || manifest["name"] != "Leo Home" || len(icons) == 0 ||
		icons[0].(map[string]any)["src"] != "/api/branding/logo" {
		t.Fatalf("manifest: %d %v", code, manifest)
	}

	// Backup export carries group icon + branding; import restores them.
	code, backup := doReq(t, "GET", ts.URL+"/api/backup/export", "", auth)
	bGroups, _ := backup["groups"].([]any)
	bSettings, _ := backup["settings"].(map[string]any)
	if code != 200 || len(bGroups) != 1 ||
		bGroups[0].(map[string]any)["iconStyle"] != "online" ||
		bGroups[0].(map[string]any)["hideTitle"] != true ||
		bSettings["siteTitle"] != "Leo Home" ||
		bSettings["siteLogo"] != "/api/card-icon/"+name {
		t.Fatalf("backup export: %d %v", code, backup)
	}
	if _, out := putSettings(`{` + base + `,"siteTitle":"改掉","siteLogo":""}`); out["siteTitle"] != "改掉" {
		t.Fatalf("pre-import change: %v", out)
	}
	backupJSON, _ := json.Marshal(backup)
	code, out = doReq(t, "POST", ts.URL+"/api/backup/import",
		`{"mode":"replace","data":`+string(backupJSON)+`}`, auth)
	if code != 200 {
		t.Fatalf("backup import: %d %v", code, out)
	}
	code, out = doReq(t, "GET", ts.URL+"/api/settings", "", auth)
	if code != 200 || out["siteTitle"] != "Leo Home" || out["siteLogo"] != "/api/card-icon/"+name {
		t.Fatalf("settings after import: %d %v", code, out)
	}
	_, groups = doReqList(t, ts.URL+"/api/groups", auth)
	if len(groups) != 1 || groups[0]["hideTitle"] != true ||
		groups[0]["iconStyle"] != "online" {
		t.Fatalf("groups after import: %v", groups)
	}

	// MCP update_group / list_groups / get_settings see the new fields.
	tok, _ := createToken(t, ts, cookie, "write")
	code, rpcOut := rpc(t, ts, tok,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"update_group","arguments":{"id":`+
			jsonNumber(int(groups[0]["id"].(float64)))+`,"icon":"🏠","iconStyle":"text","hideTitle":false}}}`)
	if code != 200 || rpcOut["error"] != nil {
		t.Fatalf("mcp update_group: %d %v", code, rpcOut)
	}
	_, groups = doReqList(t, ts.URL+"/api/groups", auth)
	if groups[0]["icon"] != "🏠" || groups[0]["hideTitle"] != false {
		t.Fatalf("group after mcp update: %v", groups)
	}
}

func doReqList(t *testing.T, url string, headers map[string]string) (int, []map[string]any) {
	t.Helper()
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out []map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// TestFaviconMatchesSiteLogo: /favicon.svg is dynamic — paw by
// default, the custom emoji when a text logo is configured.
func TestFaviconMatchesSiteLogo(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := New(st, nil, "/nonexistent/docker.sock")
	h := srv.Handler()
	get := func() (int, string, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/favicon.svg", nil))
		return rec.Code, rec.Header().Get("Content-Type"), rec.Body.String()
	}
	code, ct, body := get()
	if code != 200 || ct != "image/svg+xml" || !strings.Contains(body, "linearGradient") {
		t.Fatalf("default favicon: %d %s %s", code, ct, body)
	}
	if err := st.SetSetting(setSiteLogo, "🐬"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(setSiteLogoStyle, "text"); err != nil {
		t.Fatal(err)
	}
	code, ct, body = get()
	if code != 200 || ct != "image/svg+xml" || !strings.Contains(body, "🐬") {
		t.Fatalf("emoji favicon: %d %s %s", code, ct, body)
	}
}

// TestBrandingIconPNGEndpoints: PNG/ICO icon paths follow the custom
// logo via the browser-rendered upload; paw fallback otherwise.
func TestBrandingIconPNGEndpoints(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := New(st, nil, "/nonexistent/docker.sock")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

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
	if err := st.SetSetting(setSiteLogo, "🐬"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(setSiteLogoStyle, "text"); err != nil {
		t.Fatal(err)
	}

	get := func(path string) (int, string, []byte) {
		r, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		body, _ := io.ReadAll(r.Body)
		return r.StatusCode, r.Header.Get("Content-Type"), body
	}
	// Before upload: paw fallback PNG.
	code, ct, paw := get("/apple-touch-icon.png")
	if code != 200 || ct != "image/png" || len(paw) == 0 {
		t.Fatalf("paw fallback: %d %s %d bytes", code, ct, len(paw))
	}

	// A distinct 512 PNG (solid teal) stands in for the browser render.
	custom := solidPNG(t, 512)
	upload := func(query string, auth bool) int {
		req, _ := http.NewRequest("POST", ts.URL+"/api/branding/icon-png"+query,
			strings.NewReader(string(custom)))
		req.Header.Set("Content-Type", "image/png")
		if auth {
			req.Header.Set("Cookie", cookie)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		io.Copy(io.Discard, r.Body)
		return r.StatusCode
	}
	if code := upload("?logo=🐬&style=text", false); code != 401 {
		t.Fatalf("unauth upload: %d", code)
	}
	if code := upload("?logo=🦁&style=text", true); code != 409 {
		t.Fatalf("stale logo upload: %d", code)
	}
	if code := upload("?logo=🐬&style=text", true); code != 200 {
		t.Fatalf("upload: %d", code)
	}
	for _, path := range []string{
		"/apple-touch-icon.png", "/apple-touch-icon-precomposed.png",
		"/favicon.png", "/icons/icon-192.png", "/icons/icon-512.png",
	} {
		code, ct, body := get(path)
		if code != 200 || ct != "image/png" || string(body) != string(custom) {
			t.Fatalf("%s: %d %s custom=%v", path, code, ct, string(body) == string(custom))
		}
	}
	code, ct, ico := get("/favicon.ico")
	if code != 200 || ct != "image/x-icon" || !strings.Contains(string(ico), string(custom)) {
		t.Fatalf("ico: %d %s", code, ct)
	}
	// Manifest carries maskable entry.
	_, _, manifest := get("/manifest.webmanifest")
	if !strings.Contains(string(manifest), `"maskable"`) {
		t.Fatalf("manifest missing maskable: %s", manifest)
	}
	// Logo change invalidates the stored rendering -> paw again.
	if err := st.SetSetting(setSiteLogo, "🦁"); err != nil {
		t.Fatal(err)
	}
	_, _, body := get("/apple-touch-icon.png")
	if string(body) == string(custom) {
		t.Fatal("stale custom icon served after logo change")
	}
}

func solidPNG(t *testing.T, size int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.SetRGBA(x, y, color.RGBA{0, 128, 128, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
