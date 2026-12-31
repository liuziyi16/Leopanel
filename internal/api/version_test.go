package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

// GET /api/version is public and returns only {version, commit};
// dev builds (no SetBuildInfo) report version "dev", commit "".
func TestVersionEndpoint(t *testing.T) {
	srv, ts, _, _ := mediaTestServer(t)

	code, body, header := getWithCookie(t, ts.URL+"/api/version", "")
	if code != http.StatusOK {
		t.Fatalf("unauthenticated /api/version want 200, got %d %s", code, body)
	}
	if header.Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", header.Get("Cache-Control"))
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out["version"] != "dev" || out["commit"] != "" {
		t.Fatalf("dev version payload: %v", out)
	}

	srv.SetBuildInfo("sha-abc1234", "abc1234deadbeefcafe")
	code, body, _ = getWithCookie(t, ts.URL+"/api/version", "")
	if code != http.StatusOK {
		t.Fatalf("version after SetBuildInfo: %d", code)
	}
	out = nil
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out["version"] != "sha-abc1234" || out["commit"] != "abc1234deadbeefcafe" {
		t.Fatalf("injected version payload: %v", out)
	}

	// Empty injected version normalizes back to dev.
	srv.SetBuildInfo("", "")
	if got := srv.versionInfo()["version"]; got != "dev" {
		t.Fatalf("empty version normalized to %v, want dev", got)
	}
}

// get_version is a read tool: a read-only token can call it, and the
// MCP initialize serverInfo carries the same version.
func TestMCPGetVersionReadOnly(t *testing.T) {
	srv, ts, cookie, _ := mediaTestServer(t)
	srv.SetBuildInfo("sha-abc1234", "abc1234deadbeefcafe")
	readTok, _ := createToken(t, ts, cookie, "read")

	_, out := rpc(t, ts, readTok,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_version","arguments":{}}}`)
	res := out["result"].(map[string]any)
	if res["isError"] == true {
		t.Fatalf("read token get_version should succeed: %v", res)
	}
	sc := res["structuredContent"].(map[string]any)
	if sc["version"] != "sha-abc1234" || sc["commit"] != "abc1234deadbeefcafe" {
		t.Fatalf("get_version result: %v", sc)
	}

	_, out = rpc(t, ts, readTok,
		`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	info := out["result"].(map[string]any)["serverInfo"].(map[string]any)
	if info["name"] != "leopanel" || info["version"] != "sha-abc1234" {
		t.Fatalf("serverInfo: %v", info)
	}
}
