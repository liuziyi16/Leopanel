package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
)

const bookmarkSample = `<!DOCTYPE NETSCAPE-Bookmark-file-1>
<META HTTP-EQUIV="Content-Type" CONTENT="text/html; charset=UTF-8">
<TITLE>Bookmarks</TITLE>
<H1>Bookmarks</H1>
<DL><p>
    <DT><H3 ADD_DATE="1700000000">书签栏</H3>
    <DL><p>
        <DT><A HREF="https://example.com/" ADD_DATE="1700000001">Example &amp; Co</A>
        <DT><H3>开发</H3>
        <DL><p>
            <DT><A HREF="https://go.dev/doc">Go 文档</A>
            <DT><A HREF="javascript:alert(1)">坏链接</A>
            <DT><H3>前端</H3>
            <DL><p>
                <DT><A HREF="https://vuejs.org/">Vue</A>
            </DL><p>
        </DL><p>
        <DT><A HREF="place:folder=1">Firefox 占位</A>
    </DL><p>
    <DT><A HREF="http://192.168.1.10:8090">NAS</A>
    <DT><A HREF="ftp://files.example.com/x">FTP</A>
</DL><p>
`

// TestParseBookmarks: nesting, entities, invalid schemes, root links.
func TestParseBookmarks(t *testing.T) {
	parsed := parseBookmarks([]byte(bookmarkSample))
	if parsed.TotalLinks != 4 || parsed.InvalidLinks != 3 || parsed.TotalFolders != 3 {
		t.Fatalf("totals links=%d invalid=%d folders=%d",
			parsed.TotalLinks, parsed.InvalidLinks, parsed.TotalFolders)
	}
	if len(parsed.Root.Links) != 1 || parsed.Root.Links[0].Title != "NAS" {
		t.Errorf("root links = %+v", parsed.Root.Links)
	}
	bar := parsed.Root.Children[0]
	if bar.Name != "书签栏" || bar.Path != "书签栏" ||
		len(bar.Links) != 1 || bar.Links[0].Title != "Example & Co" {
		t.Errorf("书签栏 = %+v links=%+v", bar, bar.Links)
	}
	dev := bar.Children[0]
	if dev.Path != "书签栏 / 开发" || len(dev.Links) != 1 {
		t.Errorf("开发 = %+v", dev)
	}
	front := dev.Children[0]
	if front.Path != "书签栏 / 开发 / 前端" || len(front.Links) != 1 ||
		front.Links[0].URL != "https://vuejs.org/" {
		t.Errorf("前端 = %+v links=%+v", front, front.Links)
	}

	preview := bookmarkPreview(parsed)
	folders := preview["folders"].([]bookmarkFolderView)
	if len(folders) != 4 || folders[0].Path != "" || folders[0].Name != "根目录" ||
		folders[0].Count != 1 || folders[3].Path != "书签栏 / 开发 / 前端" {
		t.Errorf("flat folders = %+v", folders)
	}
	tree := preview["tree"].([]bookmarkTreeNode)
	if len(tree) != 2 || tree[0].Name != "根目录" ||
		tree[1].Children[0].Children[0].Name != "前端" ||
		tree[1].Children[0].Children[0].Children == nil {
		t.Errorf("tree = %+v", tree)
	}

	// Malformed input degrades gracefully.
	broken := parseBookmarks([]byte(`<DL><DT><A HREF="https://a.example.com">A<DT><H3>空夹`))
	if broken.TotalLinks != 1 || broken.TotalFolders != 1 {
		t.Errorf("broken parse = %+v", broken)
	}
	if got := parseBookmarks([]byte("not html at all")); got.TotalLinks != 0 {
		t.Errorf("garbage parse = %+v", got)
	}
}

func postBookmark(t *testing.T, url, cookie, htmlBody string, fields map[string]string) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", "bookmarks.html")
	if err != nil {
		t.Fatal(err)
	}
	part.Write([]byte(htmlBody))
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	mw.Close()
	req, err := http.NewRequest("POST", url, &buf)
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

// TestBookmarksPreviewImport: session-only, compact import with
// dedupe + group reuse, then card mode without dedupe.
func TestBookmarksPreviewImport(t *testing.T) {
	ts, cookie := testServer(t)
	auth := map[string]string{"Cookie": cookie}

	if code, _ := postBookmark(t, ts.URL+"/api/bookmarks/preview", "", bookmarkSample, nil); code != 401 {
		t.Fatalf("preview unauth want 401, got %d", code)
	}
	writeTok, _ := createToken(t, ts, cookie, "write")
	req, _ := http.NewRequest("POST", ts.URL+"/api/bookmarks/import", strings.NewReader(""))
	req.Header.Set("Authorization", "Bearer "+writeTok)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 401 {
		t.Fatalf("import with token want 401, got %v %v", resp, err)
	} else {
		resp.Body.Close()
	}

	code, preview := postBookmark(t, ts.URL+"/api/bookmarks/preview", cookie, bookmarkSample, nil)
	if code != 200 || preview["totalLinks"] != float64(4) ||
		preview["totalFolders"] != float64(3) || preview["invalidLinks"] != float64(3) {
		t.Fatalf("preview = %d %v", code, preview)
	}

	// Pre-existing card + compact group: dedupe hits the card,
	// import reuses the group.
	_, groups := doReqList(t, ts.URL+"/api/groups", auth)
	gid := int64(groups[0]["id"].(float64))
	if code, out := doReq(t, "POST", ts.URL+"/api/cards",
		`{"groupId":`+itoa(int(gid))+`,"name":"已有 Vue","lanUrl":"https://vuejs.org"}`,
		auth); code != 200 {
		t.Fatalf("seed card: %d %v", code, out)
	}
	if code, out := doReq(t, "POST", ts.URL+"/api/groups",
		`{"name":"书签栏 / 开发","displayMode":"compact"}`, auth); code != 200 {
		t.Fatalf("seed group: %d %v", code, out)
	}

	code, imported := postBookmark(t, ts.URL+"/api/bookmarks/import", cookie, bookmarkSample,
		map[string]string{"mode": "compact", "dedupe": "true"})
	if code != 200 {
		t.Fatalf("import: %d %v", code, imported)
	}
	// 4 valid links, Vue deduped against the existing card
	// (trailing-slash normalized) -> 3 cards; groups: 导入书签 +
	// 书签栏 created, 书签栏/开发 reused, and 书签栏/开发/前端
	// gets no group (its only link was deduped away).
	if imported["cardsCreated"] != float64(3) ||
		imported["skippedDuplicates"] != float64(1) ||
		imported["skippedInvalid"] != float64(3) ||
		imported["totalLinks"] != float64(4) ||
		imported["groupsCreated"] != float64(2) {
		t.Fatalf("import result = %v", imported)
	}

	_, groups = doReqList(t, ts.URL+"/api/groups", auth)
	byName := map[string]map[string]any{}
	for _, g := range groups {
		byName[g["name"].(string)] = g
	}
	for _, name := range []string{"导入书签", "书签栏", "书签栏 / 开发"} {
		g, ok := byName[name]
		if !ok || g["displayMode"] != "compact" {
			t.Errorf("group %q = %v", name, g)
		}
	}
	if _, exists := byName["书签栏 / 开发 / 前端"]; exists {
		t.Errorf("fully-deduped folder should not create a group")
	}
	_, cards := doReqList(t, ts.URL+"/api/cards", auth)
	var nas map[string]any
	for _, c := range cards {
		if c["name"] == "NAS" {
			nas = c
		}
	}
	if nas == nil || nas["lanUrl"] != "http://192.168.1.10:8090" ||
		nas["icon"] != "" || nas["iconStyle"] != "online" || nas["size"] != "1x2" {
		t.Errorf("imported NAS card = %v", nas)
	}

	// Re-import with dedupe: everything is a duplicate now.
	code, again := postBookmark(t, ts.URL+"/api/bookmarks/import", cookie, bookmarkSample,
		map[string]string{"mode": "compact", "dedupe": "true"})
	if code != 200 || again["cardsCreated"] != float64(0) ||
		again["skippedDuplicates"] != float64(4) || again["groupsCreated"] != float64(0) {
		t.Fatalf("re-import = %d %v", code, again)
	}

	// Card mode + dedupe off: duplicates allowed, separate card groups.
	code, cardMode := postBookmark(t, ts.URL+"/api/bookmarks/import", cookie, bookmarkSample,
		map[string]string{"mode": "card", "dedupe": "false"})
	if code != 200 || cardMode["cardsCreated"] != float64(4) ||
		cardMode["groupsCreated"] != float64(4) {
		t.Fatalf("card-mode import = %d %v", code, cardMode)
	}

	// Bad mode/dedupe rejected.
	if code, _ := postBookmark(t, ts.URL+"/api/bookmarks/import", cookie, bookmarkSample,
		map[string]string{"mode": "grid"}); code != 400 {
		t.Errorf("bad mode want 400, got %d", code)
	}
	if code, _ := postBookmark(t, ts.URL+"/api/bookmarks/import", cookie, bookmarkSample,
		map[string]string{"dedupe": "maybe"}); code != 400 {
		t.Errorf("bad dedupe want 400, got %d", code)
	}
}
