package api

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

func bearer(tok string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + tok}
}

func TestImportantDatesCRUDAndAuth(t *testing.T) {
	ts, cookie := testServer(t)
	readTok, _ := createToken(t, ts, cookie, "read")
	writeTok, _ := createToken(t, ts, cookie, "write")
	now := time.Now()
	todayRule := fmt.Sprintf(`{"title":"今天纪念日","who":"我和媳妇儿","type":"anniversary",`+
		`"kind":"solar","month":%d,"day":%d,"tip":"记得拍照留念","remindDaysBefore":7}`,
		int(now.Month()), now.Day())

	// Unauthenticated -> 401; read token can read but not write.
	if code, _ := doReq(t, "GET", ts.URL+"/api/important-dates", "", nil); code != 401 {
		t.Fatalf("unauth GET want 401, got %d", code)
	}
	if code, _ := doReq(t, "POST", ts.URL+"/api/important-dates", todayRule, bearer(readTok)); code != 403 {
		t.Fatalf("read token POST want 403, got %d", code)
	}
	if code, _ := doReq(t, "POST", ts.URL+"/api/important-dates/import",
		`{"items":[`+todayRule+`]}`, bearer(readTok)); code != 403 {
		t.Fatalf("read token import want 403, got %d", code)
	}

	// Create (201) with computed fields.
	code, item := doReq(t, "POST", ts.URL+"/api/important-dates", todayRule, bearer(writeTok))
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, item)
	}
	if item["kind"] != "solar" || item["who"] != "我和媳妇儿" || item["tip"] != "记得拍照留念" ||
		item["isToday"] != true || item["daysRemaining"].(float64) != 0 ||
		item["nextDate"] != now.Format("2006-01-02") || item["lunarMonth"] != nil {
		t.Fatalf("created item: %v", item)
	}
	id := int(item["id"].(float64))

	// Validation errors -> 400.
	for _, body := range []string{
		`{"title":"x","kind":"lunar","lunarMonth":13,"lunarDay":1}`,
		`{"title":"x","kind":"nth_weekday","month":5,"weekday":7,"nth":2}`,
		`{"title":"x","kind":"jieqi","jieqiName":"不存在"}`,
		`{"title":"x","kind":"solar","recurrence":"none","month":1,"day":1}`,
		`{"kind":"chuxi"}`,
		`{"title":"x","kind":"solar","month":1,"day":1,"remindDaysBefore":999}`,
	} {
		if code, out := doReq(t, "POST", ts.URL+"/api/important-dates", body, bearer(writeTok)); code != 400 {
			t.Fatalf("invalid %s want 400, got %d %v", body, code, out)
		}
	}

	// List + upcoming via read token.
	code, list := doReqList(t, ts.URL+"/api/important-dates", bearer(readTok))
	if code != 200 || len(list) != 1 || list[0]["title"] != "今天纪念日" {
		t.Fatalf("list: %d %v", code, list)
	}
	code, upcoming := doReqList(t, ts.URL+"/api/important-dates/upcoming?days=0", bearer(readTok))
	if code != 200 || len(upcoming) != 1 {
		t.Fatalf("upcoming days=0: %d %v", code, upcoming)
	}
	if code, _ := doReq(t, "GET", ts.URL+"/api/important-dates/upcoming?days=-1", "", bearer(readTok)); code != 400 {
		t.Fatalf("upcoming days=-1 want 400, got %d", code)
	}

	// Alerts include the in-window entry with who/tip.
	code, alerts := doReq(t, "GET", ts.URL+"/api/alerts", "", bearer(readTok))
	if code != 200 {
		t.Fatalf("alerts: %d", code)
	}
	dates, _ := alerts["importantDates"].([]any)
	if len(dates) != 1 {
		t.Fatalf("alerts importantDates: %v", alerts)
	}
	first := dates[0].(map[string]any)
	if first["who"] != "我和媳妇儿" || first["tip"] != "记得拍照留念" {
		t.Fatalf("alert item missing who/tip: %v", first)
	}
	if _, ok := alerts["certExpiring"]; !ok {
		t.Fatalf("alerts lost certExpiring: %v", alerts)
	}

	// Partial PUT: change only remindDaysBefore; read token forbidden.
	url := fmt.Sprintf("%s/api/important-dates/%d", ts.URL, id)
	if code, _ := doReq(t, "PUT", url, `{"remindDaysBefore":3}`, bearer(readTok)); code != 403 {
		t.Fatalf("read token PUT want 403, got %d", code)
	}
	code, updated := doReq(t, "PUT", url, `{"remindDaysBefore":3}`, bearer(writeTok))
	if code != 200 || updated["remindDaysBefore"].(float64) != 3 || updated["title"] != "今天纪念日" {
		t.Fatalf("put: %d %v", code, updated)
	}
	if code, _ := doReq(t, "PUT", ts.URL+"/api/important-dates/99999",
		`{"remindDaysBefore":3}`, bearer(writeTok)); code != 404 {
		t.Fatalf("put missing want 404, got %d", code)
	}

	// Bulk import: dedupe + per-item errors, then idempotent re-import.
	batch := `{"items":[
		{"title":"中秋节","type":"festival","kind":"lunar","lunarMonth":8,"lunarDay":15},
		{"title":"母亲节","type":"festival","kind":"nth_weekday","month":5,"weekday":6,"nth":2},
		{"title":"中秋节","type":"festival","kind":"lunar","lunarMonth":8,"lunarDay":15},
		{"title":"坏","kind":"jieqi","jieqiName":"不存在"}
	]}`
	code, imp := doReq(t, "POST", ts.URL+"/api/important-dates/import", batch, bearer(writeTok))
	if code != 200 || imp["created"].(float64) != 2 || imp["skipped"].(float64) != 2 ||
		len(imp["errors"].([]any)) != 1 {
		t.Fatalf("import: %d %v", code, imp)
	}
	code, imp = doReq(t, "POST", ts.URL+"/api/important-dates/import", batch, bearer(writeTok))
	if code != 200 || imp["created"].(float64) != 0 || imp["skipped"].(float64) != 4 {
		t.Fatalf("re-import: %d %v", code, imp)
	}

	// Delete: read token 403, write token ok, again 404.
	if code, _ := doReq(t, "DELETE", url, "", bearer(readTok)); code != 403 {
		t.Fatalf("read token DELETE want 403, got %d", code)
	}
	if code, _ := doReq(t, "DELETE", url, "", bearer(writeTok)); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := doReq(t, "DELETE", url, "", bearer(writeTok)); code != 404 {
		t.Fatalf("re-delete want 404, got %d", code)
	}
}

func TestImportantDatesMCP(t *testing.T) {
	ts, cookie := testServer(t)
	readTok, _ := createToken(t, ts, cookie, "read")
	writeTok, _ := createToken(t, ts, cookie, "write")
	call := func(tok, name, args string) map[string]any {
		t.Helper()
		_, out := rpc(t, ts, tok, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+
			name+`","arguments":`+args+`}}`)
		res, _ := out["result"].(map[string]any)
		if res == nil {
			t.Fatalf("mcp %s: %v", name, out)
		}
		return res
	}

	// Read-only token: write tools rejected, read tools fine.
	for _, name := range []string{"create_important_date", "update_important_date",
		"delete_important_date", "import_important_dates"} {
		args := `{"title":"中秋节","kind":"lunar","lunarMonth":8,"lunarDay":15}`
		if name == "import_important_dates" {
			args = `{"items":[` + args + `]}`
		}
		if name == "update_important_date" || name == "delete_important_date" {
			args = `{"id":1}`
		}
		if res := call(readTok, name, args); res["isError"] != true {
			t.Fatalf("read token %s should be isError: %v", name, res)
		}
	}
	if res := call(readTok, "list_important_dates", `{}`); res["isError"] == true {
		t.Fatalf("read token list: %v", res)
	}

	// Write token: import a knowledge-base style batch, then list.
	res := call(writeTok, "import_important_dates", `{"items":[
		{"title":"中秋节","type":"festival","kind":"lunar","lunarMonth":8,"lunarDay":15,"tip":"吃月饼"},
		{"title":"母亲节","type":"festival","kind":"nth_weekday","month":5,"weekday":6,"nth":2},
		{"title":"除夕","type":"festival","kind":"chuxi"},
		{"title":"清明","type":"festival","kind":"jieqi","jieqiName":"清明"}
	]}`)
	sc, _ := res["structuredContent"].(map[string]any)
	if res["isError"] == true || sc["created"].(float64) != 4 {
		t.Fatalf("mcp import: %v", res)
	}
	res = call(readTok, "get_upcoming_important_dates", `{"days":365}`)
	sc, _ = res["structuredContent"].(map[string]any)
	items, _ := sc["items"].([]any)
	if len(items) != 4 {
		t.Fatalf("mcp upcoming items: %v", sc)
	}
	for _, raw := range items {
		item := raw.(map[string]any)
		if item["nextDate"] == nil || item["daysRemaining"] == nil {
			t.Fatalf("mcp item missing computed fields: %v", item)
		}
	}
	// Re-import via MCP dedupes.
	res = call(writeTok, "import_important_dates",
		`{"items":[{"title":"除夕","type":"festival","kind":"chuxi"}]}`)
	sc, _ = res["structuredContent"].(map[string]any)
	if sc["created"].(float64) != 0 || sc["skipped"].(float64) != 1 {
		t.Fatalf("mcp re-import: %v", sc)
	}
}

func TestImportantDatesBackupAPI(t *testing.T) {
	ts, cookie := testServer(t)
	session := map[string]string{"Cookie": cookie}
	code, _ := doReq(t, "POST", ts.URL+"/api/important-dates/import",
		`{"items":[{"title":"妈妈生日","who":"妈妈","type":"birthday","kind":"lunar",`+
			`"lunarMonth":8,"lunarDay":15,"tip":"订蛋糕"}]}`, session)
	if code != 200 {
		t.Fatalf("seed import: %d", code)
	}

	code, backup := doReq(t, "GET", ts.URL+"/api/backup/export", "", session)
	if code != 200 {
		t.Fatalf("export: %d", code)
	}
	dates, _ := backup["importantDates"].([]any)
	if len(dates) != 1 {
		t.Fatalf("export importantDates: %v", backup["importantDates"])
	}
	d0 := dates[0].(map[string]any)
	if d0["kind"] != "lunar" || d0["who"] != "妈妈" || d0["tip"] != "订蛋糕" {
		t.Fatalf("exported date: %v", d0)
	}

	// Merge-import the same file: deduped.
	body := mustJSON(t, map[string]any{"mode": "merge", "data": backup})
	code, out := doReq(t, "POST", ts.URL+"/api/backup/import", body, session)
	if code != 200 || out["importantDates"].(float64) != 0 {
		t.Fatalf("merge import: %d %v", code, out)
	}

	// Old backup without the field imports fine and keeps dates,
	// even in replace mode.
	delete(backup, "importantDates")
	body = mustJSON(t, map[string]any{"mode": "replace", "data": backup})
	code, out = doReq(t, "POST", ts.URL+"/api/backup/import", body, session)
	if code != 200 {
		t.Fatalf("old backup import: %d %v", code, out)
	}
	_, list := doReqList(t, ts.URL+"/api/important-dates", session)
	if len(list) != 1 {
		t.Fatalf("old backup wiped dates: %v", list)
	}

	// Invalid rule in backup -> 400, nothing written.
	backup["importantDates"] = []any{map[string]any{
		"title": "坏", "kind": "nth_weekday", "month": 5, "weekday": 9, "nth": 2,
	}}
	body = mustJSON(t, map[string]any{"mode": "merge", "data": backup})
	if code, out := doReq(t, "POST", ts.URL+"/api/backup/import", body, session); code != 400 {
		t.Fatalf("invalid backup date want 400, got %d %v", code, out)
	}
}
