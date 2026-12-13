package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func uploadIcon(t *testing.T, tsURL, cookie string, body []byte, filename string) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(body)
	mw.Close()
	req, err := http.NewRequest(http.MethodPost, tsURL+"/api/card-icon/upload", &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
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

func TestCardIconUploadGalleryServe(t *testing.T) {
	_, ts, cookie, _ := mediaTestServer(t)

	// Unauthenticated upload is rejected.
	if code, _ := uploadIcon(t, ts.URL, "", testPNG(t), "a.png"); code != 401 {
		t.Fatalf("unauth upload want 401, got %d", code)
	}
	// Non-image payload rejected by sniffing, whatever the name says.
	if code, out := uploadIcon(t, ts.URL, cookie,
		[]byte("<html>not an image</html>"), "evil.png"); code != 400 {
		t.Fatalf("non-image want 400, got %d %v", code, out)
	}
	// Oversize (>1MB) rejected even with a valid PNG header.
	big := append(testPNG(t), make([]byte, (1<<20)+10)...)
	if code, out := uploadIcon(t, ts.URL, cookie, big, "big.png"); code != 400 {
		t.Fatalf("oversize want 400, got %d %v", code, out)
	}

	code, out := uploadIcon(t, ts.URL, cookie, testPNG(t), "my icon.png")
	if code != 200 {
		t.Fatalf("upload: %d %v", code, out)
	}
	iconURL, _ := out["iconUrl"].(string)
	if !strings.HasPrefix(iconURL, "/api/card-icon/") ||
		!strings.HasSuffix(iconURL, ".png") {
		t.Fatalf("iconUrl = %q", iconURL)
	}
	// Same bytes again -> same content-addressed URL.
	if _, out2 := uploadIcon(t, ts.URL, cookie, testPNG(t), "again.png"); out2["iconUrl"] != iconURL {
		t.Fatalf("dedupe: %v vs %v", out2["iconUrl"], iconURL)
	}
	// SVG accepted.
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect width="4" height="4"/></svg>`)
	code, out = uploadIcon(t, ts.URL, cookie, svg, "icon.svg")
	if code != 200 || !strings.HasSuffix(out["iconUrl"].(string), ".svg") {
		t.Fatalf("svg upload: %d %v", code, out)
	}
	svgURL := out["iconUrl"].(string)

	// Gallery: newest first (svg after png).
	code, body, _ := getWithCookie(t, ts.URL+"/api/card-icons", cookie)
	if code != 200 {
		t.Fatalf("gallery: %d %s", code, body)
	}
	var gallery struct {
		Icons []cardIconEntry `json:"icons"`
	}
	if err := json.Unmarshal(body, &gallery); err != nil {
		t.Fatal(err)
	}
	if len(gallery.Icons) != 2 || gallery.Icons[0].URL != svgURL ||
		gallery.Icons[1].URL != iconURL {
		t.Fatalf("gallery = %+v", gallery.Icons)
	}

	// Serve: content type + immutable cache headers.
	code, body, header := getWithCookie(t, ts.URL+iconURL, cookie)
	if code != 200 || !bytes.Equal(body, testPNG(t)) {
		t.Fatalf("serve png: %d", code)
	}
	if header.Get("Content-Type") != "image/png" ||
		!strings.Contains(header.Get("Cache-Control"), "immutable") {
		t.Fatalf("serve headers: %v", header)
	}
	// SVG served sandboxed.
	_, _, header = getWithCookie(t, ts.URL+svgURL, cookie)
	if header.Get("Content-Type") != "image/svg+xml" ||
		!strings.Contains(header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("svg headers: %v", header)
	}
	// Unknown / malformed names 404.
	for _, path := range []string{
		"/api/card-icon/nope.png",
		"/api/card-icon/" + strings.Repeat("a", 64) + ".png", // well-formed, missing
		"/api/card-icon/" + strings.Repeat("a", 64) + ".exe",
	} {
		if code, _, _ := getWithCookie(t, ts.URL+path, cookie); code != 404 {
			t.Errorf("GET %s want 404, got %d", path, code)
		}
	}
}

func TestCardIconServeTraversal(t *testing.T) {
	srv, _, _, _ := mediaTestServer(t)
	// Call the handler directly: the mux would normalize these paths,
	// but the handler itself must refuse anything but a bare
	// content-addressed filename.
	for _, name := range []string{
		"../leopanel.db", "..%2fleopanel.db", "a/b.png",
		strings.Repeat("a", 64) + ".png/extra", "", ".png",
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/card-icon/x", nil)
		req.SetPathValue("name", name)
		rec := httptest.NewRecorder()
		srv.handleServeCardIcon(rec, req)
		if rec.Code != 404 {
			t.Errorf("name %q want 404, got %d", name, rec.Code)
		}
	}
}

func TestGroupPartialUpdateAndCardValidation(t *testing.T) {
	ts, cookie := testServer(t)
	hdr := map[string]string{"Cookie": cookie}

	// Seeded group id=1: collapse only.
	code, out := doReq(t, "PUT", ts.URL+"/api/groups/1", `{"collapsed":true}`, hdr)
	if code != 200 || out["collapsed"] != true || out["name"] == "" {
		t.Fatalf("collapse: %d %v", code, out)
	}
	// Legacy rename-only caller keeps working, collapsed preserved.
	code, out = doReq(t, "PUT", ts.URL+"/api/groups/1", `{"name":"常用"}`, hdr)
	if code != 200 || out["name"] != "常用" || out["collapsed"] != true {
		t.Fatalf("rename: %d %v", code, out)
	}
	// Empty body / blank name rejected.
	if code, _ := doReq(t, "PUT", ts.URL+"/api/groups/1", `{}`, hdr); code != 400 {
		t.Fatalf("empty update want 400, got %d", code)
	}
	if code, _ := doReq(t, "PUT", ts.URL+"/api/groups/1", `{"name":"  "}`, hdr); code != 400 {
		t.Fatalf("blank name want 400, got %d", code)
	}

	// Card with new fields round-trips.
	code, out = doReq(t, "POST", ts.URL+"/api/cards",
		`{"groupId":1,"name":"NocoDB","lanUrl":"http://192.168.1.10:8090",
		  "containerName":"nocodb","size":"2x2","iconStyle":"image",
		  "customUrl":"https://example.com/nocodb"}`, hdr)
	if code != 200 || out["containerName"] != "nocodb" || out["size"] != "2x2" ||
		out["iconStyle"] != "image" || out["customUrl"] != "https://example.com/nocodb" {
		t.Fatalf("create card: %d %v", code, out)
	}
	// Defaults: size 1x2, empty extras.
	code, out = doReq(t, "POST", ts.URL+"/api/cards",
		`{"groupId":1,"name":"默认卡"}`, hdr)
	if code != 200 || out["size"] != "1x2" || out["iconStyle"] != "" ||
		out["containerName"] != "" || out["customUrl"] != "" {
		t.Fatalf("default card: %d %v", code, out)
	}
	// Invalid enums rejected.
	for _, body := range []string{
		`{"groupId":1,"name":"x","size":"3x3"}`,
		`{"groupId":1,"name":"x","iconStyle":"emoji"}`,
		`{"groupId":1,"name":"x","containerName":"` + strings.Repeat("a", 129) + `"}`,
	} {
		if code, out := doReq(t, "POST", ts.URL+"/api/cards", body, hdr); code != 400 {
			t.Errorf("invalid card %s want 400, got %d %v", body, code, out)
		}
	}
}
