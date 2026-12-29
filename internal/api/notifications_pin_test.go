package api

import (
	"fmt"
	"testing"
)

// Summary: read pinned rows stay listed, unreadTotal is not
// inflated, latest never duplicates pinned, cap + pinnedMore work,
// and mark-all-read leaves pinned rows on the homepage surface.
func TestNotificationSummaryPinnedResident(t *testing.T) {
	ts, cookie := testServer(t)
	writeTok, _ := createToken(t, ts, cookie, "write")
	readTok, _ := createToken(t, ts, cookie, "read")

	send := func(title string) int64 {
		code, out := doReq(t, "POST", ts.URL+"/api/notifications",
			fmt.Sprintf(`{"source":"Svc","title":%q}`, title), bearer(writeTok))
		if code != 200 {
			t.Fatalf("send %s: %d %v", title, code, out)
		}
		return int64(out["notification"].(map[string]any)["id"].(float64))
	}
	// 7 item-pinned rows: summary caps at 5 with pinnedMore=2.
	pinnedIDs := []int64{}
	for i := 0; i < 7; i++ {
		pinnedIDs = append(pinnedIDs, send(fmt.Sprintf("置顶%d", i)))
	}
	idsJSON := ""
	for i, id := range pinnedIDs {
		if i > 0 {
			idsJSON += ","
		}
		idsJSON += fmt.Sprint(id)
	}
	// Historical shape {ids,pinned} = item pin, batch allowed.
	if code, out := doReq(t, "POST", ts.URL+"/api/notifications/pin",
		fmt.Sprintf(`{"ids":[%s],"pinned":true}`, idsJSON), bearer(writeTok)); code != 200 ||
		out["scope"] != "item" || out["count"].(float64) != 7 || out["replaced"] != nil {
		t.Fatalf("batch item pin: %d %v", code, out)
	}
	plainID := send("普通未读")

	// Mark everything read: pinned rows must remain, unread drops to 0.
	if code, _ := doReq(t, "POST", ts.URL+"/api/notifications/read",
		`{"all":true}`, bearer(writeTok)); code != 200 {
		t.Fatalf("mark all read: %d", code)
	}
	_, summary := doReq(t, "GET", ts.URL+"/api/notifications/summary", "", bearer(readTok))
	if summary["unreadTotal"].(float64) != 0 {
		t.Fatalf("read pinned must not inflate unread: %v", summary)
	}
	if summary["pinnedTotal"].(float64) != 7 || summary["pinnedMore"].(float64) != 2 {
		t.Fatalf("pinned cap/more: %v", summary)
	}
	pinned, ok := summary["pinned"].([]any)
	if !ok || len(pinned) != 5 {
		t.Fatalf("pinned must be 5 rows, not null: %v", summary["pinned"])
	}
	for _, raw := range pinned {
		if raw.(map[string]any)["read"] != true {
			t.Fatalf("read pinned must stay listed: %v", raw)
		}
	}
	if latest, ok := summary["latest"].([]any); !ok || len(latest) != 0 {
		t.Fatalf("latest must be [] after all-read: %v", summary["latest"])
	}
	// New plain unread appears in latest only; pinned unchanged.
	plain2 := send("又一条普通未读")
	_ = plainID
	_, summary = doReq(t, "GET", ts.URL+"/api/notifications/summary", "", bearer(readTok))
	latest := summary["latest"].([]any)
	if summary["unreadTotal"].(float64) != 1 || len(latest) != 1 ||
		int64(latest[0].(map[string]any)["id"].(float64)) != plain2 {
		t.Fatalf("latest after new plain: %v", summary)
	}
	// List pinnedTotal uses the same definition as summary.
	_, list := doReq(t, "GET", ts.URL+"/api/notifications?pinned=1", "", bearer(readTok))
	if list["pinnedTotal"].(float64) != 7 || list["total"].(float64) != 7 {
		t.Fatalf("list pinned filter/total: %v", list)
	}
}

// Pin scope API + auth tiers + MCP parity.
func TestNotificationPinScopeAuthAndMCP(t *testing.T) {
	ts, cookie := testServer(t)
	readTok, _ := createToken(t, ts, cookie, "read")
	writeTok, _ := createToken(t, ts, cookie, "write")
	notifyTok, _ := createToken(t, ts, cookie, "notify")

	send := func(title string) int64 {
		code, out := doReq(t, "POST", ts.URL+"/api/notifications",
			fmt.Sprintf(`{"source":"Svc","title":%q}`, title), bearer(writeTok))
		if code != 200 {
			t.Fatalf("send %s: %d %v", title, code, out)
		}
		return int64(out["notification"].(map[string]any)["id"].(float64))
	}
	a := send("第一条")
	b := send("第二条")

	// Auth: unauth 401, read/notify 403 for both scopes.
	for _, body := range []string{
		fmt.Sprintf(`{"ids":[%d],"pinned":true}`, a),
		fmt.Sprintf(`{"ids":[%d],"pinned":true,"scope":"category"}`, a),
	} {
		if code, _ := doReq(t, "POST", ts.URL+"/api/notifications/pin", body, nil); code != 401 {
			t.Fatalf("unauth pin want 401, got %d", code)
		}
		if code, _ := doReq(t, "POST", ts.URL+"/api/notifications/pin", body, bearer(readTok)); code != 403 {
			t.Fatalf("read pin want 403, got %d", code)
		}
		if code, _ := doReq(t, "POST", ts.URL+"/api/notifications/pin", body, bearer(notifyTok)); code != 403 {
			t.Fatalf("notify pin want 403, got %d", code)
		}
	}
	// Validation: category scope is single-id, unknown scope rejected.
	if code, _ := doReq(t, "POST", ts.URL+"/api/notifications/pin",
		fmt.Sprintf(`{"ids":[%d,%d],"pinned":true,"scope":"category"}`, a, b), bearer(writeTok)); code != 400 {
		t.Fatalf("batch category pin want 400, got %d", code)
	}
	if code, _ := doReq(t, "POST", ts.URL+"/api/notifications/pin",
		fmt.Sprintf(`{"ids":[%d],"pinned":true,"scope":"source"}`, a), bearer(writeTok)); code != 400 {
		t.Fatalf("bad scope want 400, got %d", code)
	}
	if code, _ := doReq(t, "POST", ts.URL+"/api/notifications/pin",
		`{"ids":[99999],"pinned":true,"scope":"category"}`, bearer(writeTok)); code != 404 {
		t.Fatalf("unknown category pin want 404, got %d", code)
	}

	// Category-pin a, then b displaces it and reports replaced=a.
	if code, out := doReq(t, "POST", ts.URL+"/api/notifications/pin",
		fmt.Sprintf(`{"ids":[%d],"pinned":true,"scope":"category"}`, a), bearer(writeTok)); code != 200 ||
		out["scope"] != "category" || out["replaced"] != nil {
		t.Fatalf("category pin a: %d %v", code, out)
	}
	code, out := doReq(t, "POST", fmt.Sprintf("%s/api/notifications/%d/pin", ts.URL, b),
		`{"pinned":true,"scope":"category"}`, bearer(writeTok))
	if code != 200 {
		t.Fatalf("category pin b: %d %v", code, out)
	}
	replaced, ok := out["replaced"].(map[string]any)
	if !ok || int64(replaced["id"].(float64)) != a || replaced["title"] != "第一条" {
		t.Fatalf("replaced must be a: %v", out)
	}
	// A new external message auto-takes the external category slot.
	c := send("第三条自动顶替")
	_, summary := doReq(t, "GET", ts.URL+"/api/notifications/summary", "", bearer(readTok))
	pinned := summary["pinned"].([]any)
	if len(pinned) != 1 || int64(pinned[0].(map[string]any)["id"].(float64)) != c ||
		pinned[0].(map[string]any)["categoryPinned"] != true {
		t.Fatalf("auto succession in summary: %v", summary)
	}

	// MCP: read token denied, write token category-unpin works,
	// summary tool returns the same pinned structure.
	if _, isErr := mcpCall(t, ts, readTok, "pin_notifications",
		fmt.Sprintf(`{"ids":[%d],"pinned":false,"scope":"category"}`, c)); !isErr {
		t.Fatal("read token MCP pin must be denied")
	}
	sc, isErr := mcpCall(t, ts, writeTok, "pin_notifications",
		fmt.Sprintf(`{"ids":[%d],"pinned":false,"scope":"category"}`, c))
	if isErr || sc["count"].(float64) != 1 || sc["scope"] != "category" {
		t.Fatalf("MCP category unpin: %v isErr=%v", sc, isErr)
	}
	sc, isErr = mcpCall(t, ts, readTok, "get_notification_summary", `{}`)
	if isErr {
		t.Fatalf("MCP summary: %v", sc)
	}
	if _, ok := sc["pinned"].([]any); !ok {
		t.Fatalf("MCP summary pinned must be array: %v", sc)
	}
	if sc["pinnedTotal"].(float64) != 0 || sc["pinnedMore"].(float64) != 0 {
		t.Fatalf("MCP summary pinned counts: %v", sc)
	}
	// MCP item pin via historical shape (no scope).
	sc, isErr = mcpCall(t, ts, writeTok, "pin_notifications",
		fmt.Sprintf(`{"ids":[%d],"pinned":true}`, a))
	if isErr || sc["scope"] != "item" || sc["count"].(float64) != 1 {
		t.Fatalf("MCP item pin: %v isErr=%v", sc, isErr)
	}
}
