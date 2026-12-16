package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// mcpCall invokes one tool and returns structuredContent, failing on
// transport errors. isError results come back as (nil, true).
func mcpCall(t *testing.T, ts *httptest.Server, tok, name, args string) (map[string]any, bool) {
	t.Helper()
	_, out := rpc(t, ts, tok,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+
			`","arguments":`+args+`}}`)
	res, ok := out["result"].(map[string]any)
	if !ok {
		t.Fatalf("%s: no result: %v", name, out)
	}
	if res["isError"] == true {
		return nil, true
	}
	sc, _ := res["structuredContent"].(map[string]any)
	return sc, false
}

func TestMCPAlignTools(t *testing.T) {
	ts, cookie := testServer(t)
	readTok, _ := createToken(t, ts, cookie, "read")
	writeTok, _ := createToken(t, ts, cookie, "write")

	// Read token: new read tools work, new write tools are rejected.
	if _, isErr := mcpCall(t, ts, readTok, "list_widget_catalog", `{}`); isErr {
		t.Fatal("read token list_widget_catalog should work")
	}
	if _, isErr := mcpCall(t, ts, readTok, "get_outbound", `{}`); isErr {
		t.Fatal("read token get_outbound should work")
	}
	for _, name := range []string{"create_widget", "update_settings", "update_outbound",
		"create_service", "container_action", "check_outbound", "delete_todo"} {
		if _, isErr := mcpCall(t, ts, readTok, name, `{"id":1}`); !isErr {
			t.Fatalf("read token %s should be rejected", name)
		}
	}

	// Widget instance CRUD incl. the 4x2 wide size.
	sc, isErr := mcpCall(t, ts, writeTok, "create_widget",
		`{"widgetId":"github-trending","size":"4x2","params":{"period":"month"}}`)
	if isErr || sc["size"] != "4x2" {
		t.Fatalf("create_widget 4x2: %v %v", sc, isErr)
	}
	wid := int(sc["id"].(float64))
	sc, isErr = mcpCall(t, ts, writeTok, "update_widget",
		`{"id":`+jsonNumber(wid)+`,"size":"2x2","enabled":false}`)
	if isErr || sc["size"] != "2x2" || sc["enabled"] != false {
		t.Fatalf("update_widget: %v %v", sc, isErr)
	}
	if _, isErr = mcpCall(t, ts, writeTok, "update_widget",
		`{"id":`+jsonNumber(wid)+`,"size":"9x9"}`); !isErr {
		t.Fatal("update_widget bad size should error")
	}
	if _, isErr = mcpCall(t, ts, writeTok, "delete_widget",
		`{"id":`+jsonNumber(wid)+`}`); isErr {
		t.Fatal("delete_widget should work")
	}

	// Settings + outbound routing through the REST handlers.
	sc, isErr = mcpCall(t, ts, writeTok, "update_settings",
		`{"theme":"dark","cardHealthCheck":false,"layoutDensity":"compact"}`)
	if isErr || sc["theme"] != "dark" || sc["cardHealthCheck"] != false {
		t.Fatalf("update_settings: %v %v", sc, isErr)
	}
	if _, leaked := sc["gaodeKey"]; leaked {
		t.Fatal("update_settings leaked gaodeKey")
	}
	sc, isErr = mcpCall(t, ts, writeTok, "update_outbound",
		`{"routes":{"github":true},"addresses":{"tmdbApiBaseUrl":"https://api.tmdb.org"}}`)
	if isErr {
		t.Fatalf("update_outbound: %v", sc)
	}
	if routes, _ := sc["routes"].(map[string]any); routes["github"] != true {
		t.Fatalf("update_outbound routes: %v", sc["routes"])
	}
	if _, isErr = mcpCall(t, ts, writeTok, "update_outbound",
		`{"routes":{"nope":true}}`); !isErr {
		t.Fatal("update_outbound unknown category should error")
	}

	// Service config CRUD; credentials never echoed.
	sc, isErr = mcpCall(t, ts, writeTok, "create_service",
		`{"type":"transmission","name":"TR","url":"http://127.0.0.1:9091"}`)
	if isErr || sc["hasAuth"] != false {
		t.Fatalf("create_service: %v %v", sc, isErr)
	}
	sid := int(sc["id"].(float64))
	raw, _ := json.Marshal(sc)
	if strings.Contains(string(raw), "password") {
		t.Fatalf("create_service leaked auth: %s", raw)
	}
	sc, isErr = mcpCall(t, ts, readTok, "list_services", `{}`)
	if isErr || len(sc["integrations"].([]any)) != 1 {
		t.Fatalf("list_services: %v %v", sc, isErr)
	}
	if _, isErr = mcpCall(t, ts, writeTok, "delete_service",
		`{"id":`+jsonNumber(sid)+`}`); isErr {
		t.Fatal("delete_service should work")
	}

	// Todo list + trash/restore/purge lifecycle.
	sc, isErr = mcpCall(t, ts, writeTok, "create_todo_list", `{"name":"MCP清单"}`)
	if isErr {
		t.Fatalf("create_todo_list: %v", sc)
	}
	lid := int(sc["id"].(float64))
	sc, isErr = mcpCall(t, ts, writeTok, "create_todo",
		`{"title":"待删","listId":`+jsonNumber(lid)+`}`)
	if isErr {
		t.Fatalf("create_todo: %v", sc)
	}
	tid := int(sc["id"].(float64))
	if _, isErr = mcpCall(t, ts, writeTok, "delete_todo",
		`{"id":`+jsonNumber(tid)+`}`); isErr {
		t.Fatal("delete_todo should work")
	}
	if _, isErr = mcpCall(t, ts, writeTok, "restore_todo",
		`{"id":`+jsonNumber(tid)+`}`); isErr {
		t.Fatal("restore_todo should work")
	}
	if _, isErr = mcpCall(t, ts, writeTok, "delete_todo",
		`{"id":`+jsonNumber(tid)+`}`); isErr {
		t.Fatal("delete_todo again should work")
	}
	if _, isErr = mcpCall(t, ts, writeTok, "purge_todo",
		`{"id":`+jsonNumber(tid)+`}`); isErr {
		t.Fatal("purge_todo should work")
	}
	if _, isErr = mcpCall(t, ts, writeTok, "delete_todo_list",
		`{"id":`+jsonNumber(lid)+`}`); isErr {
		t.Fatal("delete_todo_list should work")
	}

	// Card usage + health reads; container action gated by the
	// session-only switch (off by default in tests).
	if _, isErr = mcpCall(t, ts, readTok, "get_card_usage", `{}`); isErr {
		t.Fatal("get_card_usage should work")
	}
	sc, isErr = mcpCall(t, ts, readTok, "get_cards_health", `{}`)
	if isErr || sc["enabled"] != false {
		t.Fatalf("get_cards_health (switch off above): %v %v", sc, isErr)
	}
	if _, isErr = mcpCall(t, ts, writeTok, "container_action",
		`{"id":"abc123","action":"restart"}`); !isErr {
		t.Fatal("container_action with control off should error")
	}
	sc, isErr = mcpCall(t, ts, readTok, "list_containers", `{}`)
	if isErr || sc["available"] != false {
		t.Fatalf("list_containers (no socket): %v %v", sc, isErr)
	}
}
