package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNotificationsSendAuthAndDedupe(t *testing.T) {
	ts, cookie := testServer(t)
	readTok, _ := createToken(t, ts, cookie, "read")
	writeTok, _ := createToken(t, ts, cookie, "write")
	notifyTok, _ := createToken(t, ts, cookie, "notify")

	body := `{"source":"MoviePilot","title":"订阅完成","body":"某剧已入库","level":"info","dedupeKey":"sub-1"}`

	// Unauthenticated 401; read token cannot send.
	if code, _ := doReq(t, "POST", ts.URL+"/api/notifications", body, nil); code != 401 {
		t.Fatalf("unauth send want 401, got %d", code)
	}
	if code, _ := doReq(t, "POST", ts.URL+"/api/notifications", body, bearer(readTok)); code != 403 {
		t.Fatalf("read token send want 403, got %d", code)
	}
	// notify token can send but nothing else.
	code, out := doReq(t, "POST", ts.URL+"/api/notifications", body, bearer(notifyTok))
	if code != 200 || out["created"] != true {
		t.Fatalf("notify send: %d %v", code, out)
	}
	if code, _ := doReq(t, "GET", ts.URL+"/api/notifications", "", bearer(notifyTok)); code != 403 {
		t.Fatalf("notify token list want 403, got %d", code)
	}
	if code, _ := doReq(t, "GET", ts.URL+"/api/cards", "", bearer(notifyTok)); code != 403 {
		t.Fatalf("notify token cards want 403, got %d", code)
	}
	// Same dedupeKey again: not created, still one row.
	code, out = doReq(t, "POST", ts.URL+"/api/notifications", body, bearer(writeTok))
	if code != 200 || out["created"] != false {
		t.Fatalf("dedupe resend: %d %v", code, out)
	}
	code, list := doReq(t, "GET", ts.URL+"/api/notifications?category=external", "", bearer(readTok))
	if code != 200 || list["total"].(float64) != 1 || list["unreadTotal"].(float64) != 1 {
		t.Fatalf("list after dedupe: %d %v", code, list)
	}
	items := list["items"].([]any)
	first := items[0].(map[string]any)
	if first["category"] != "external" || first["source"] != "MoviePilot" || first["read"] != false {
		t.Fatalf("item shape: %v", first)
	}

	// Validation: empty title, bad level, loopback image, credential URL.
	for _, bad := range []string{
		`{"source":"x","title":""}`,
		`{"source":"x","title":"t","level":"fatal"}`,
		`{"source":"x","title":"t","imageUrl":"http://127.0.0.1:8090/a.png"}`,
		`{"source":"x","title":"t","imageUrl":"http://169.254.169.254/latest"}`,
		`{"source":"x","title":"t","link":"javascript:alert(1)"}`,
		`{"source":"x","title":"t","imageUrl":"http://user:pass@192.168.1.10/a.png"}`,
	} {
		if code, out := doReq(t, "POST", ts.URL+"/api/notifications", bad, bearer(notifyTok)); code != 400 {
			t.Fatalf("invalid %s want 400, got %d %v", bad, code, out)
		}
	}
	// LAN image URL is allowed and rewritten to the proxy path.
	code, out = doReq(t, "POST", ts.URL+"/api/notifications",
		`{"source":"Emby","title":"新入库","imageUrl":"http://192.168.1.10:8096/poster.jpg"}`,
		bearer(notifyTok))
	if code != 200 {
		t.Fatalf("lan image send: %d %v", code, out)
	}
	n := out["notification"].(map[string]any)
	wantImg := fmt.Sprintf("/api/notifications/%d/image", int(n["id"].(float64)))
	if n["imageUrl"] != wantImg {
		t.Fatalf("imageUrl not proxied: %v want %s", n["imageUrl"], wantImg)
	}
}

func TestNotificationsBatchFilterAndSummary(t *testing.T) {
	ts, cookie := testServer(t)
	writeTok, _ := createToken(t, ts, cookie, "write")
	readTok, _ := createToken(t, ts, cookie, "read")

	ids := []int{}
	for i, src := range []string{"A服务", "A服务", "B服务"} {
		code, out := doReq(t, "POST", ts.URL+"/api/notifications",
			fmt.Sprintf(`{"source":%q,"title":"消息%d","body":"正文%d"}`, src, i, i),
			bearer(writeTok))
		if code != 200 {
			t.Fatalf("send %d: %d %v", i, code, out)
		}
		ids = append(ids, int(out["notification"].(map[string]any)["id"].(float64)))
	}

	// Source filter + search.
	code, list := doReq(t, "GET", ts.URL+"/api/notifications?source=A%E6%9C%8D%E5%8A%A1", "", bearer(readTok))
	if code != 200 || list["total"].(float64) != 2 {
		t.Fatalf("source filter: %d %v", code, list)
	}
	code, list = doReq(t, "GET", ts.URL+"/api/notifications?q=B%E6%9C%8D%E5%8A%A1", "", bearer(readTok))
	if code != 200 || list["total"].(float64) != 1 {
		t.Fatalf("search filter: %d %v", code, list)
	}
	// Categories/sources counts present, non-null.
	if cats, ok := list["categories"].([]any); !ok || len(cats) != 1 {
		t.Fatalf("categories: %v", list["categories"])
	}
	if srcs, ok := list["sources"].([]any); !ok || len(srcs) != 2 {
		t.Fatalf("sources: %v", list["sources"])
	}

	// Batch read two, summary unread drops to 1.
	code, out := doReq(t, "POST", ts.URL+"/api/notifications/read",
		fmt.Sprintf(`{"ids":[%d,%d]}`, ids[0], ids[1]), bearer(writeTok))
	if code != 200 || out["count"].(float64) != 2 {
		t.Fatalf("batch read: %d %v", code, out)
	}
	code, summary := doReq(t, "GET", ts.URL+"/api/notifications/summary", "", bearer(readTok))
	if code != 200 || summary["unreadTotal"].(float64) != 1 {
		t.Fatalf("summary: %d %v", code, summary)
	}
	if latest, ok := summary["latest"].([]any); !ok || len(latest) != 1 {
		t.Fatalf("summary latest: %v", summary["latest"])
	}
	// Unread-only list.
	code, list = doReq(t, "GET", ts.URL+"/api/notifications?unread=1", "", bearer(readTok))
	if code != 200 || list["total"].(float64) != 1 {
		t.Fatalf("unread list: %d %v", code, list)
	}
	// Read token cannot batch-operate.
	if code, _ := doReq(t, "POST", ts.URL+"/api/notifications/delete",
		fmt.Sprintf(`{"ids":[%d]}`, ids[2]), bearer(readTok)); code != 403 {
		t.Fatalf("read token delete want 403, got %d", code)
	}
	// Batch delete + all-read.
	code, out = doReq(t, "POST", ts.URL+"/api/notifications/delete",
		fmt.Sprintf(`{"ids":[%d]}`, ids[2]), bearer(writeTok))
	if code != 200 || out["count"].(float64) != 1 {
		t.Fatalf("batch delete: %d %v", code, out)
	}
	code, out = doReq(t, "POST", ts.URL+"/api/notifications/read",
		`{"all":true}`, bearer(writeTok))
	if code != 200 {
		t.Fatalf("all read: %d %v", code, out)
	}
	code, summary = doReq(t, "GET", ts.URL+"/api/notifications/summary", "", bearer(readTok))
	if code != 200 || summary["unreadTotal"].(float64) != 0 {
		t.Fatalf("summary after all-read: %d %v", code, summary)
	}
	if latest, ok := summary["latest"].([]any); !ok || len(latest) != 0 {
		t.Fatalf("latest must be [] not null: %v", summary["latest"])
	}
}

// System generation: an important date inside its remind window
// materializes exactly one notification no matter how often the
// summary is polled, and marking it read does not resurrect it.
func TestNotificationsSystemGenerationNoDuplicates(t *testing.T) {
	ts, cookie := testServer(t)
	writeTok, _ := createToken(t, ts, cookie, "write")
	now := time.Now()
	rule := fmt.Sprintf(`{"title":"今天纪念日","type":"anniversary","kind":"solar",`+
		`"month":%d,"day":%d,"remindDaysBefore":7}`, int(now.Month()), now.Day())
	if code, out := doReq(t, "POST", ts.URL+"/api/important-dates", rule, bearer(writeTok)); code != 201 {
		t.Fatalf("create date: %d %v", code, out)
	}
	for i := 0; i < 3; i++ {
		code, summary := doReq(t, "GET", ts.URL+"/api/notifications/summary", "", bearer(writeTok))
		if code != 200 || summary["unreadTotal"].(float64) != 1 {
			t.Fatalf("poll %d summary: %d %v", i, code, summary)
		}
	}
	code, list := doReq(t, "GET", ts.URL+"/api/notifications?category=important-date", "", bearer(writeTok))
	if code != 200 || list["total"].(float64) != 1 {
		t.Fatalf("generated list: %d %v", code, list)
	}
	item := list["items"].([]any)[0].(map[string]any)
	if item["source"] != "重要日期" || item["level"] != "warn" {
		t.Fatalf("generated item: %v", item)
	}
	id := int(item["id"].(float64))
	if code, _ := doReq(t, "POST", fmt.Sprintf("%s/api/notifications/%d/read", ts.URL, id), "", bearer(writeTok)); code != 200 {
		t.Fatalf("mark read: %d", code)
	}
	code, summary := doReq(t, "GET", ts.URL+"/api/notifications/summary", "", bearer(writeTok))
	if code != 200 || summary["unreadTotal"].(float64) != 0 {
		t.Fatalf("read must not resurrect: %d %v", code, summary)
	}
}

func TestNotificationImageProxy(t *testing.T) {
	// 1x1 PNG
	png := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/not-image" {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html>nope</html>"))
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(png)
	}))
	defer imgSrv.Close()

	ts, cookie := testServer(t)
	writeTok, _ := createToken(t, ts, cookie, "write")

	// Note: imgSrv is 127.0.0.1, which send-validation rejects; insert
	// via a LAN-shaped URL is impossible in tests, so verify the
	// rejection here and proxy behavior through validate+sniff units.
	if code, _ := doReq(t, "POST", ts.URL+"/api/notifications",
		fmt.Sprintf(`{"source":"x","title":"t","imageUrl":%q}`, imgSrv.URL+"/a.png"),
		bearer(writeTok)); code != 400 {
		t.Fatalf("loopback image want 400, got %d", code)
	}
	if err := validateNotificationURL("http://192.168.110.33:8096/poster.jpg"); err != nil {
		t.Fatalf("LAN image should validate: %v", err)
	}
	if err := validateNotificationURL("https://example.com/a.png"); err != nil {
		t.Fatalf("public image should validate: %v", err)
	}
	// Missing image -> 404; unknown id -> 404.
	code, out := doReq(t, "POST", ts.URL+"/api/notifications",
		`{"source":"x","title":"无图"}`, bearer(writeTok))
	if code != 200 {
		t.Fatalf("send: %d %v", code, out)
	}
	id := int(out["notification"].(map[string]any)["id"].(float64))
	if code, _ := doReq(t, "GET", fmt.Sprintf("%s/api/notifications/%d/image", ts.URL, id), "", bearer(writeTok)); code != 404 {
		t.Fatalf("no-image want 404, got %d", code)
	}
	if code, _ := doReq(t, "GET", ts.URL+"/api/notifications/99999/image", "", bearer(writeTok)); code != 404 {
		t.Fatalf("unknown id want 404, got %d", code)
	}
}

func TestNotificationsMutePinManualArchive(t *testing.T) {
	ts, cookie := testServer(t)
	writeTok, _ := createToken(t, ts, cookie, "write")
	session := map[string]string{"Cookie": cookie}

	// danger auto-pins; manual send is session-only and may pick category.
	if code, _ := doReq(t, "POST", ts.URL+"/api/notifications/manual",
		`{"category":"system","title":"伪造"}`, bearer(writeTok)); code != 403 {
		t.Fatalf("token manual send want 403, got %d", code)
	}
	code, out := doReq(t, "POST", ts.URL+"/api/notifications/manual",
		`{"category":"system","source":"手动发送","title":"测试重要","level":"danger"}`, session)
	if code != 200 {
		t.Fatalf("manual send: %d %v", code, out)
	}
	manual := out["notification"].(map[string]any)
	if manual["category"] != "system" || manual["pinned"] != true {
		t.Fatalf("manual danger must auto-pin: %v", manual)
	}
	manualID := int(manual["id"].(float64))

	// External message, then mute its source: summary drops it.
	code, out = doReq(t, "POST", ts.URL+"/api/notifications",
		`{"source":"吵闹服务","title":"刷屏"}`, bearer(writeTok))
	if code != 200 {
		t.Fatalf("external send: %d %v", code, out)
	}
	code, summary := doReq(t, "GET", ts.URL+"/api/notifications/summary", "", bearer(writeTok))
	if code != 200 || summary["unreadTotal"].(float64) != 2 {
		t.Fatalf("summary before mute: %d %v", code, summary)
	}
	code, out = doReq(t, "POST", ts.URL+"/api/notifications/mutes",
		`{"kind":"source","value":"吵闹服务","muted":true}`, bearer(writeTok))
	if code != 200 {
		t.Fatalf("set mute: %d %v", code, out)
	}
	code, summary = doReq(t, "GET", ts.URL+"/api/notifications/summary", "", bearer(writeTok))
	if code != 200 || summary["unreadTotal"].(float64) != 1 {
		t.Fatalf("summary after mute (muted excluded): %d %v", code, summary)
	}
	if latest := summary["latest"].([]any); len(latest) != 0 {
		t.Fatalf("summary latest must skip muted and pinned: %v", latest)
	}
	if pinned := summary["pinned"].([]any); len(pinned) != 1 ||
		pinned[0].(map[string]any)["id"].(float64) != float64(manualID) {
		t.Fatalf("summary pinned must hold the danger row: %v", pinned)
	}
	// Muted row still listable with muted flag; bad mute rejected.
	code, list := doReq(t, "GET", ts.URL+"/api/notifications?category=external", "", bearer(writeTok))
	if code != 200 || list["total"].(float64) != 1 ||
		list["items"].([]any)[0].(map[string]any)["muted"] != true {
		t.Fatalf("muted listable: %d %v", code, list)
	}
	if code, _ := doReq(t, "POST", ts.URL+"/api/notifications/mutes",
		`{"kind":"category","value":"nope","muted":true}`, bearer(writeTok)); code != 400 {
		t.Fatalf("bad mute category want 400, got %d", code)
	}

	// Unpin + archive flow: read -> archive -> month list -> delete month.
	if code, _ := doReq(t, "POST", fmt.Sprintf("%s/api/notifications/%d/pin", ts.URL, manualID),
		`{"pinned":false}`, bearer(writeTok)); code != 200 {
		t.Fatalf("unpin: %d", code)
	}
	doReq(t, "POST", fmt.Sprintf("%s/api/notifications/%d/read", ts.URL, manualID), "", bearer(writeTok))
	code, out = doReq(t, "POST", ts.URL+"/api/notifications/archive", `{}`, bearer(writeTok))
	if code != 200 || out["count"].(float64) != 1 {
		t.Fatalf("archive read: %d %v", code, out)
	}
	month := time.Now().UTC().Format("2006-01")
	code, list = doReq(t, "GET", ts.URL+"/api/notifications?archived=1&month="+month, "", bearer(writeTok))
	if code != 200 || list["total"].(float64) != 1 {
		t.Fatalf("archive list: %d %v", code, list)
	}
	if months, ok := list["archiveMonths"].([]any); !ok || len(months) != 1 {
		t.Fatalf("archiveMonths: %v", list["archiveMonths"])
	}
	// Inbox no longer contains it; unread muted row untouched.
	code, list = doReq(t, "GET", ts.URL+"/api/notifications", "", bearer(writeTok))
	if code != 200 || list["total"].(float64) != 1 {
		t.Fatalf("inbox after archive: %d %v", code, list)
	}
	code, out = doReq(t, "POST", ts.URL+"/api/notifications/archive/delete-month",
		fmt.Sprintf(`{"month":%q}`, month), bearer(writeTok))
	if code != 200 || out["count"].(float64) != 1 {
		t.Fatalf("delete month: %d %v", code, out)
	}
}

func TestNotificationsMarkUnreadAuthAndArchiveRestore(t *testing.T) {
	ts, cookie := testServer(t)
	readTok, _ := createToken(t, ts, cookie, "read")
	writeTok, _ := createToken(t, ts, cookie, "write")
	notifyTok, _ := createToken(t, ts, cookie, "notify")

	send := func(title, level string) int64 {
		code, out := doReq(t, "POST", ts.URL+"/api/notifications",
			fmt.Sprintf(`{"source":"Svc","title":%q,"level":%q}`, title, level),
			bearer(writeTok))
		if code != 200 {
			t.Fatalf("send %s: %d %v", title, code, out)
		}
		return int64(out["notification"].(map[string]any)["id"].(float64))
	}
	pinnedID := send("置顶旧消息", "danger") // auto-pinned
	plainID := send("普通新消息", "info")

	// Auth mirrors mark read: unauth 401, read/notify token 403.
	if code, _ := doReq(t, "POST", fmt.Sprintf("%s/api/notifications/%d/unread", ts.URL, pinnedID), "", nil); code != 401 {
		t.Fatalf("unauth unread want 401, got %d", code)
	}
	if code, _ := doReq(t, "POST", fmt.Sprintf("%s/api/notifications/%d/unread", ts.URL, pinnedID), "", bearer(readTok)); code != 403 {
		t.Fatalf("read token unread want 403, got %d", code)
	}
	if code, _ := doReq(t, "POST", ts.URL+"/api/notifications/unread",
		fmt.Sprintf(`{"ids":[%d]}`, pinnedID), bearer(notifyTok)); code != 403 {
		t.Fatalf("notify token batch unread want 403, got %d", code)
	}
	if code, _ := doReq(t, "POST", ts.URL+"/api/notifications/unread", `{"ids":[]}`, bearer(writeTok)); code != 400 {
		t.Fatalf("empty ids want 400, got %d", code)
	}

	// Read the pinned one: archive exempts it, and the summary keeps
	// it in pinned (read) while latest shows only the plain unread;
	// unreadTotal does not count the read pinned row.
	doReq(t, "POST", fmt.Sprintf("%s/api/notifications/%d/read", ts.URL, pinnedID), "", bearer(writeTok))
	if code, out := doReq(t, "POST", ts.URL+"/api/notifications/archive", `{}`, bearer(writeTok)); code != 200 || out["count"].(float64) != 0 {
		t.Fatalf("archive must exempt pinned: %d %v", code, out)
	}
	_, summary := doReq(t, "GET", ts.URL+"/api/notifications/summary", "", bearer(readTok))
	latest := summary["latest"].([]any)
	pinnedList := summary["pinned"].([]any)
	if summary["unreadTotal"].(float64) != 1 || summary["pinnedTotal"].(float64) != 1 ||
		len(latest) != 1 || int64(latest[0].(map[string]any)["id"].(float64)) != plainID ||
		len(pinnedList) != 1 || int64(pinnedList[0].(map[string]any)["id"].(float64)) != pinnedID ||
		pinnedList[0].(map[string]any)["read"] != true {
		t.Fatalf("summary with read pinned: %v", summary)
	}

	// Restore archived pinned single: back in inbox unread and leads
	// the summary ahead of the newer plain unread.
	code, out := doReq(t, "POST", fmt.Sprintf("%s/api/notifications/%d/unread", ts.URL, pinnedID), "", bearer(writeTok))
	if code != 200 || out["count"].(float64) != 1 {
		t.Fatalf("restore archived: %d %v", code, out)
	}
	_, summary = doReq(t, "GET", ts.URL+"/api/notifications/summary", "", bearer(readTok))
	latest = summary["latest"].([]any)
	pinnedList = summary["pinned"].([]any)
	if summary["unreadTotal"].(float64) != 2 || len(latest) != 1 ||
		int64(latest[0].(map[string]any)["id"].(float64)) != plainID ||
		len(pinnedList) != 1 ||
		int64(pinnedList[0].(map[string]any)["id"].(float64)) != pinnedID ||
		pinnedList[0].(map[string]any)["pinned"] != true ||
		pinnedList[0].(map[string]any)["read"] != false {
		t.Fatalf("summary after restore (pinned separate, no dup): %v", summary)
	}
	_, list := doReq(t, "GET", ts.URL+"/api/notifications?archived=1", "", bearer(writeTok))
	if list["total"].(float64) != 0 {
		t.Fatalf("archive must be empty after restore: %v", list)
	}
	// Already unread: count 0, no recount.
	if code, out := doReq(t, "POST", fmt.Sprintf("%s/api/notifications/%d/unread", ts.URL, pinnedID), "", bearer(writeTok)); code != 200 || out["count"].(float64) != 0 {
		t.Fatalf("already unread: %d %v", code, out)
	}

	// Batch restore via REST, then MCP parity (write ok, read denied).
	doReq(t, "POST", ts.URL+"/api/notifications/read", `{"all":true}`, bearer(writeTok))
	if code, out := doReq(t, "POST", ts.URL+"/api/notifications/unread",
		fmt.Sprintf(`{"ids":[%d,%d]}`, pinnedID, plainID), bearer(writeTok)); code != 200 || out["count"].(float64) != 2 {
		t.Fatalf("batch unread: %d %v", code, out)
	}
	doReq(t, "POST", ts.URL+"/api/notifications/read", `{"all":true}`, bearer(writeTok))
	if _, isErr := mcpCall(t, ts, readTok, "mark_notifications_unread",
		fmt.Sprintf(`{"ids":[%d]}`, pinnedID)); !isErr {
		t.Fatal("read token MCP mark_notifications_unread must be denied")
	}
	sc, isErr := mcpCall(t, ts, writeTok, "mark_notifications_unread",
		fmt.Sprintf(`{"ids":[%d]}`, pinnedID))
	if isErr || sc["count"].(float64) != 1 {
		t.Fatalf("MCP mark_notifications_unread: %v isErr=%v", sc, isErr)
	}
	_, summary = doReq(t, "GET", ts.URL+"/api/notifications/summary", "", bearer(readTok))
	if summary["unreadTotal"].(float64) != 1 {
		t.Fatalf("summary after MCP restore: %v", summary)
	}
}
