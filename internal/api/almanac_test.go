package api

import "testing"

func TestAlmanacEndpointAndMCP(t *testing.T) {
	ts, cookie := testServer(t)
	readTok, _ := createToken(t, ts, cookie, "read")

	if code, _ := doReq(t, "GET", ts.URL+"/api/almanac?year=2026", "", nil); code != 401 {
		t.Fatalf("unauth GET want 401, got %d", code)
	}
	code, out := doReq(t, "GET", ts.URL+"/api/almanac?year=2026", "", bearer(readTok))
	if code != 200 || out["year"].(float64) != 2026 {
		t.Fatalf("almanac 2026: %d %v", code, out)
	}
	marks, _ := out["marks"].([]any)
	found := false
	for _, raw := range marks {
		m, _ := raw.(map[string]any)
		if m["name"] == "冬至" && m["date"] == "2026-12-22" && m["kind"] == "jieqi" {
			found = true
		}
	}
	if !found {
		t.Fatalf("冬至 2026-12-22 mark missing in %d marks", len(marks))
	}
	for _, bad := range []string{"year=abc", "year=1800", "year=2200"} {
		if code, _ := doReq(t, "GET", ts.URL+"/api/almanac?"+bad, "", bearer(readTok)); code != 400 {
			t.Fatalf("%s want 400, got %d", bad, code)
		}
	}
	// MCP parity: read-only token can call get_almanac.
	sc, isErr := mcpCall(t, ts, readTok, "get_almanac", `{"year":2027}`)
	if isErr || sc["year"].(float64) != 2027 {
		t.Fatalf("get_almanac via read token: %v isErr=%v", sc, isErr)
	}
}
