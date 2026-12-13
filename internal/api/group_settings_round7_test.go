package api

import (
	"strconv"
	"strings"
	"testing"
)

// TestGroupDisplayModeAPI: REST create/update validation + defaults,
// MCP create/update_group displayMode.
func TestGroupDisplayModeAPI(t *testing.T) {
	ts, cookie := testServer(t)
	auth := map[string]string{"Cookie": cookie}

	code, g := doReq(t, "POST", ts.URL+"/api/groups",
		`{"name":"书签组","displayMode":"compact"}`, auth)
	if code != 200 || g["displayMode"] != "compact" {
		t.Fatalf("create compact: %d %v", code, g)
	}
	gid := itoa(int(g["id"].(float64)))

	code, g = doReq(t, "POST", ts.URL+"/api/groups", `{"name":"默认组"}`, auth)
	if code != 200 || g["displayMode"] != "card" {
		t.Fatalf("create default: %d %v", code, g)
	}
	if code, out := doReq(t, "POST", ts.URL+"/api/groups",
		`{"name":"坏组","displayMode":"grid"}`, auth); code != 400 {
		t.Fatalf("create invalid mode want 400, got %d %v", code, out)
	}

	code, g = doReq(t, "PUT", ts.URL+"/api/groups/"+gid,
		`{"displayMode":"card"}`, auth)
	if code != 200 || g["displayMode"] != "card" || g["name"] != "书签组" {
		t.Fatalf("update mode: %d %v", code, g)
	}
	if code, out := doReq(t, "PUT", ts.URL+"/api/groups/"+gid,
		`{"displayMode":"wide"}`, auth); code != 400 {
		t.Fatalf("update invalid mode want 400, got %d %v", code, out)
	}
	// Seeded group reports card.
	_, groups := doReqList(t, ts.URL+"/api/groups", auth)
	if groups[0]["displayMode"] != "card" {
		t.Errorf("seeded group displayMode = %v", groups[0])
	}

	// MCP round-trip.
	writeTok, _ := createToken(t, ts, cookie, "write")
	call := func(id int, name, args string) map[string]any {
		t.Helper()
		code, out := rpc(t, ts, writeTok,
			`{"jsonrpc":"2.0","id":`+strconv.Itoa(id)+
				`,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`)
		if code != 200 {
			t.Fatalf("%s: %d %v", name, code, out)
		}
		return out
	}
	created := call(1, "create_group", `{"name":"MCP书签","displayMode":"compact"}`)
	if !strings.Contains(mustJSON(t, created), `"displayMode":"compact"`) {
		t.Fatalf("MCP create_group displayMode: %v", created)
	}
	sc := created["result"].(map[string]any)["structuredContent"].(map[string]any)
	mcpID := itoa(int(sc["id"].(float64)))
	updated := call(2, "update_group", `{"id":`+mcpID+`,"displayMode":"card"}`)
	if !strings.Contains(mustJSON(t, updated), `"displayMode":"card"`) {
		t.Fatalf("MCP update_group displayMode: %v", updated)
	}
	bad := call(3, "create_group", `{"name":"MCP坏组","displayMode":"grid"}`)
	if bad["result"].(map[string]any)["isError"] != true {
		t.Fatalf("MCP invalid displayMode should error: %v", bad)
	}
	settings := call(4, "get_settings", `{}`)
	if raw := mustJSON(t, settings); !strings.Contains(raw, `"layoutDensity":"standard"`) ||
		!strings.Contains(raw, `"calendarWeekStart":"monday"`) {
		t.Fatalf("MCP get_settings new fields: %s", raw)
	}
}

// TestLayoutDensityWeekStartSettings: defaults, PUT validation,
// partial-update preservation.
func TestLayoutDensityWeekStartSettings(t *testing.T) {
	ts, cookie := testServer(t)
	auth := map[string]string{"Cookie": cookie}

	code, out := doReq(t, "GET", ts.URL+"/api/settings", "", auth)
	if code != 200 || out["layoutDensity"] != "standard" ||
		out["calendarWeekStart"] != "monday" {
		t.Fatalf("default settings: %d %v", code, out)
	}
	code, out = doReq(t, "PUT", ts.URL+"/api/settings",
		`{"layoutDensity":"compact","calendarWeekStart":"sunday"}`, auth)
	if code != 200 || out["layoutDensity"] != "compact" ||
		out["calendarWeekStart"] != "sunday" {
		t.Fatalf("put settings: %d %v", code, out)
	}
	// Omitted fields keep current values.
	code, out = doReq(t, "PUT", ts.URL+"/api/settings",
		`{"layoutDensity":"loose"}`, auth)
	if code != 200 || out["layoutDensity"] != "loose" ||
		out["calendarWeekStart"] != "sunday" {
		t.Fatalf("partial put: %d %v", code, out)
	}
	if code, out := doReq(t, "PUT", ts.URL+"/api/settings",
		`{"layoutDensity":"dense"}`, auth); code != 400 {
		t.Fatalf("invalid density want 400, got %d %v", code, out)
	}
	if code, out := doReq(t, "PUT", ts.URL+"/api/settings",
		`{"calendarWeekStart":"wednesday"}`, auth); code != 400 {
		t.Fatalf("invalid weekStart want 400, got %d %v", code, out)
	}
	// Failed PUTs did not clobber stored values.
	_, out = doReq(t, "GET", ts.URL+"/api/settings", "", auth)
	if out["layoutDensity"] != "loose" || out["calendarWeekStart"] != "sunday" {
		t.Fatalf("settings after invalid puts: %v", out)
	}
}

// TestBackupDisplayModeAndSettings: export carries displayMode +
// new settings; old backups (no displayMode) import as card;
// invalid values rejected.
func TestBackupDisplayModeAndSettings(t *testing.T) {
	ts, cookie := testServer(t)
	auth := map[string]string{"Cookie": cookie}

	if code, out := doReq(t, "POST", ts.URL+"/api/groups",
		`{"name":"紧凑组","displayMode":"compact"}`, auth); code != 200 {
		t.Fatalf("create group: %d %v", code, out)
	}
	if code, out := doReq(t, "PUT", ts.URL+"/api/settings",
		`{"layoutDensity":"compact","calendarWeekStart":"sunday"}`, auth); code != 200 {
		t.Fatalf("put settings: %d %v", code, out)
	}

	code, backup := doReq(t, "GET", ts.URL+"/api/backup/export", "", auth)
	if code != 200 {
		t.Fatalf("export: %d %v", code, backup)
	}
	settings := backup["settings"].(map[string]any)
	if settings["layoutDensity"] != "compact" ||
		settings["calendarWeekStart"] != "sunday" {
		t.Errorf("exported settings = %v", settings)
	}
	foundCompact := false
	for _, raw := range backup["groups"].([]any) {
		g := raw.(map[string]any)
		if g["name"] == "紧凑组" && g["displayMode"] == "compact" {
			foundCompact = true
		}
	}
	if !foundCompact {
		t.Errorf("exported groups missing compact displayMode: %v", backup["groups"])
	}

	// Old backup: no displayMode, no new settings -> card + keep settings.
	oldBackup := `{"mode":"merge","data":{"app":"leopanel","version":1,
		"groups":[{"id":1,"name":"旧备份组","sort":0}],
		"cards":[],"widgets":[],"settings":{}}}`
	if code, out := doReq(t, "POST", ts.URL+"/api/backup/import", oldBackup, auth); code != 200 {
		t.Fatalf("old backup import: %d %v", code, out)
	}
	_, groups := doReqList(t, ts.URL+"/api/groups", auth)
	for _, g := range groups {
		if g["name"] == "旧备份组" && g["displayMode"] != "card" {
			t.Errorf("old backup group displayMode = %v", g)
		}
	}

	// Compact round-trip through import.
	compactBackup := `{"mode":"merge","data":{"app":"leopanel","version":1,
		"groups":[{"id":1,"name":"导入紧凑","sort":0,"displayMode":"compact"}],
		"cards":[],"widgets":[],
		"settings":{"layoutDensity":"loose","calendarWeekStart":"monday"}}}`
	if code, out := doReq(t, "POST", ts.URL+"/api/backup/import", compactBackup, auth); code != 200 {
		t.Fatalf("compact backup import: %d %v", code, out)
	}
	_, groups = doReqList(t, ts.URL+"/api/groups", auth)
	foundCompact = false
	for _, g := range groups {
		if g["name"] == "导入紧凑" && g["displayMode"] == "compact" {
			foundCompact = true
		}
	}
	if !foundCompact {
		t.Errorf("imported compact group missing: %v", groups)
	}
	_, out := doReq(t, "GET", ts.URL+"/api/settings", "", auth)
	if out["layoutDensity"] != "loose" || out["calendarWeekStart"] != "monday" {
		t.Errorf("settings after backup import = %v", out)
	}

	// Invalid displayMode / settings in backup rejected.
	badMode := `{"mode":"merge","data":{"app":"leopanel","version":1,
		"groups":[{"id":1,"name":"x","sort":0,"displayMode":"grid"}],
		"cards":[],"widgets":[],"settings":{}}}`
	if code, out := doReq(t, "POST", ts.URL+"/api/backup/import", badMode, auth); code != 400 {
		t.Errorf("bad displayMode backup want 400, got %d %v", code, out)
	}
	badSetting := `{"mode":"merge","data":{"app":"leopanel","version":1,
		"groups":[],"cards":[],"widgets":[],
		"settings":{"layoutDensity":"dense"}}}`
	if code, out := doReq(t, "POST", ts.URL+"/api/backup/import", badSetting, auth); code != 400 {
		t.Errorf("bad layoutDensity backup want 400, got %d %v", code, out)
	}
	badWeek := `{"mode":"merge","data":{"app":"leopanel","version":1,
		"groups":[],"cards":[],"widgets":[],
		"settings":{"calendarWeekStart":"friday"}}}`
	if code, out := doReq(t, "POST", ts.URL+"/api/backup/import", badWeek, auth); code != 400 {
		t.Errorf("bad calendarWeekStart backup want 400, got %d %v", code, out)
	}
}
