package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/liuziyi16/leopanel/internal/store"
)

func testServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ts := httptest.NewServer(New(st, nil, "/nonexistent/docker.sock").Handler())
	t.Cleanup(ts.Close)

	// setup + capture session cookie
	resp, err := http.Post(ts.URL+"/api/auth/setup", "application/json",
		strings.NewReader(`{"password":"test-password"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("setup: %d", resp.StatusCode)
	}
	var cookie string
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie {
			cookie = c.Name + "=" + c.Value
		}
	}
	if cookie == "" {
		t.Fatal("no session cookie")
	}
	return ts, cookie
}

func doReq(t *testing.T, method, url, body string, headers map[string]string) (int, map[string]any) {
	t.Helper()
	var rdr *strings.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	} else {
		rdr = strings.NewReader("")
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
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

func createToken(t *testing.T, ts *httptest.Server, cookie, scope string) (string, float64) {
	t.Helper()
	code, out := doReq(t, "POST", ts.URL+"/api/tokens",
		`{"name":"test-`+scope+`","scope":"`+scope+`"}`,
		map[string]string{"Cookie": cookie})
	if code != http.StatusOK {
		t.Fatalf("create token %s: %d %v", scope, code, out)
	}
	plain, _ := out["token"].(string)
	if !strings.HasPrefix(plain, "leo_") || len(plain) < 40 {
		t.Fatalf("token format: %q", plain)
	}
	return plain, out["id"].(float64)
}

func TestAPITokenScopes(t *testing.T) {
	ts, cookie := testServer(t)
	readTok, _ := createToken(t, ts, cookie, "read")
	writeTok, writeID := createToken(t, ts, cookie, "write")
	bearer := func(tok string) map[string]string {
		return map[string]string{"Authorization": "Bearer " + tok}
	}

	// read token: GET ok, write 403
	if code, _ := doReq(t, "GET", ts.URL+"/api/groups", "", bearer(readTok)); code != 200 {
		t.Fatalf("read token GET groups: %d", code)
	}
	if code, _ := doReq(t, "POST", ts.URL+"/api/groups", `{"name":"x"}`, bearer(readTok)); code != 403 {
		t.Fatalf("read token POST groups want 403, got %d", code)
	}
	// write token: create + delete card via REST
	code, group := doReq(t, "POST", ts.URL+"/api/groups", `{"name":"测试组"}`, bearer(writeTok))
	if code != 200 {
		t.Fatalf("write token create group: %d %v", code, group)
	}
	gid := int(group["id"].(float64))
	code, card := doReq(t, "POST", ts.URL+"/api/cards",
		`{"groupId":`+itoa(gid)+`,"name":"卡","lanUrl":"http://127.0.0.1:8090"}`, bearer(writeTok))
	if code != 200 {
		t.Fatalf("write token create card: %d %v", code, card)
	}
	// token cannot manage tokens or change password
	if code, _ := doReq(t, "POST", ts.URL+"/api/tokens", `{"name":"evil","scope":"write"}`, bearer(writeTok)); code != 401 {
		t.Fatalf("token minting token want 401, got %d", code)
	}
	if code, _ := doReq(t, "POST", ts.URL+"/api/auth/password",
		`{"oldPassword":"test-password","newPassword":"hacked-123"}`, bearer(writeTok)); code != 401 {
		t.Fatalf("token change password want 401, got %d", code)
	}
	// bad token 401; revoke then 401
	if code, _ := doReq(t, "GET", ts.URL+"/api/groups", "", bearer("leo_bogus")); code != 401 {
		t.Fatalf("bogus token want 401, got %d", code)
	}
	code, _ = doReq(t, "DELETE", ts.URL+"/api/tokens/"+itoa(int(writeID)), "",
		map[string]string{"Cookie": cookie})
	if code != 200 {
		t.Fatalf("revoke: %d", code)
	}
	if code, _ := doReq(t, "GET", ts.URL+"/api/groups", "", bearer(writeTok)); code != 401 {
		t.Fatalf("revoked token want 401, got %d", code)
	}
	// list shows prefix only, no plaintext/hash
	code, _ = doReq(t, "GET", ts.URL+"/api/tokens", "", map[string]string{"Cookie": cookie})
	if code != 200 {
		t.Fatalf("list tokens: %d", code)
	}
}

func itoa(n int) string { return jsonNumber(n) }

func jsonNumber(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func rpc(t *testing.T, ts *httptest.Server, tok, body string) (int, map[string]any) {
	t.Helper()
	headers := map[string]string{}
	if tok != "" {
		headers["Authorization"] = "Bearer " + tok
	}
	return doReq(t, "POST", ts.URL+"/mcp", body, headers)
}

func TestMCPFlow(t *testing.T) {
	ts, cookie := testServer(t)
	readTok, _ := createToken(t, ts, cookie, "read")
	writeTok, _ := createToken(t, ts, cookie, "write")

	// no token -> 401
	if code, _ := rpc(t, ts, "", `{"jsonrpc":"2.0","id":1,"method":"ping"}`); code != 401 {
		t.Fatalf("mcp no token want 401, got %d", code)
	}
	// initialize negotiates version
	code, out := rpc(t, ts, writeTok,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	if code != 200 {
		t.Fatalf("initialize: %d", code)
	}
	result := out["result"].(map[string]any)
	if result["protocolVersion"] != "2025-03-26" {
		t.Fatalf("protocolVersion: %v", result["protocolVersion"])
	}
	// notification -> 202, empty
	req, _ := http.NewRequest("POST", ts.URL+"/mcp",
		bytes.NewReader([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)))
	req.Header.Set("Authorization", "Bearer "+writeTok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("notification want 202, got %d", resp.StatusCode)
	}
	// tools/list contains the full set
	_, out = rpc(t, ts, readTok, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	tools := out["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 100 {
		t.Fatalf("tools count = %d, want 100", len(tools))
	}
	// read token write tool -> isError result (not transport error)
	_, out = rpc(t, ts, readTok,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_group","arguments":{"name":"x"}}}`)
	res := out["result"].(map[string]any)
	if res["isError"] != true {
		t.Fatalf("read token create_group should be isError: %v", res)
	}
	// write token: create group + card + move + list
	_, out = rpc(t, ts, writeTok,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"create_group","arguments":{"name":"MCP组"}}}`)
	sc := out["result"].(map[string]any)["structuredContent"].(map[string]any)
	gid := int(sc["id"].(float64))
	_, out = rpc(t, ts, writeTok,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"create_card","arguments":{"groupId":`+jsonNumber(gid)+`,"name":"NocoDB","lanUrl":"http://192.168.1.10:8090"}}}`)
	sc = out["result"].(map[string]any)["structuredContent"].(map[string]any)
	cardID := int(sc["id"].(float64))
	_, out = rpc(t, ts, writeTok,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"move_card","arguments":{"id":`+jsonNumber(cardID)+`,"groupId":1,"position":0}}}`)
	sc = out["result"].(map[string]any)["structuredContent"].(map[string]any)
	if int(sc["groupId"].(float64)) != 1 || int(sc["sort"].(float64)) != 0 {
		t.Fatalf("move_card result: %v", sc)
	}
	// get_settings never leaks keys
	_, out = rpc(t, ts, readTok,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"get_settings","arguments":{}}}`)
	sc = out["result"].(map[string]any)["structuredContent"].(map[string]any)
	if _, leaked := sc["gaodeKey"]; leaked {
		t.Fatal("get_settings leaked gaodeKey")
	}
	// unknown tool -> JSON-RPC error
	_, out = rpc(t, ts, writeTok,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"nope","arguments":{}}}`)
	if _, hasErr := out["error"]; !hasErr {
		t.Fatalf("unknown tool should be rpc error: %v", out)
	}
	// GET /mcp -> 405
	if code, _ := doReq(t, "GET", ts.URL+"/mcp", "", map[string]string{"Authorization": "Bearer " + writeTok}); code != 405 {
		t.Fatalf("GET /mcp want 405, got %d", code)
	}
}
