package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/liuziyi16/leopanel/internal/services"
	"github.com/liuziyi16/leopanel/internal/store"
	"github.com/liuziyi16/leopanel/internal/widgets"
)

// Batch cap + notifications never execute tools.
func TestMCPBatchCapAndNotificationNoExecute(t *testing.T) {
	ts, cookie := testServer(t)
	writeTok, _ := createToken(t, ts, cookie, "write")
	auth := map[string]string{"Authorization": "Bearer " + writeTok}

	// 21 requests: rejected wholesale.
	var batch strings.Builder
	batch.WriteString("[")
	for i := 0; i < 21; i++ {
		if i > 0 {
			batch.WriteString(",")
		}
		fmt.Fprintf(&batch, `{"jsonrpc":"2.0","id":%d,"method":"ping"}`, i)
	}
	batch.WriteString("]")
	code, out := doReq(t, "POST", ts.URL+"/mcp", batch.String(), auth)
	if code != 200 || out["error"] == nil {
		t.Fatalf("oversized batch = %d %v, want RPC error", code, out)
	}

	// tools/call without id (notification-shaped) must not execute:
	// no group may be created.
	_, before := doReq(t, "GET", ts.URL+"/api/groups", "", map[string]string{"Cookie": cookie})
	_ = before
	code, _ = doReq(t, "POST", ts.URL+"/mcp",
		`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"create_group","arguments":{"name":"不应创建"}}}`,
		auth)
	if code != http.StatusAccepted {
		t.Fatalf("notification status = %d, want 202", code)
	}
	_, groups := doReqList(t, ts.URL+"/api/groups", map[string]string{"Cookie": cookie})
	for _, g := range groups {
		if g["name"] == "不应创建" {
			t.Fatal("notification tools/call executed create_group")
		}
	}
}

// All-skipped wizard batch with a new group name leaves no orphan group.
func TestWizardNoOrphanGroup(t *testing.T) {
	ts, cookie := wizardTestServer(t, func(ctx context.Context, socket string) ([]widgets.Container, error) {
		return []widgets.Container{{Name: "jellyfin"}}, nil
	})
	auth := map[string]string{"Cookie": cookie}
	_, before := doReqList(t, ts.URL+"/api/groups", auth)
	code, out := doReq(t, "POST", ts.URL+"/api/docker/wizard/create", `{
		"newGroupName":"空组","items":[
			{"containerName":"ghost","name":"","iconStyle":"online"}
		]}`, auth)
	if code != 200 {
		t.Fatalf("wizard create = %d %v", code, out)
	}
	if created := out["created"].([]any); len(created) != 0 {
		t.Fatalf("created = %v, want none", created)
	}
	_, after := doReqList(t, ts.URL+"/api/groups", auth)
	if len(after) != len(before) {
		t.Fatalf("groups before=%d after=%d: orphan group created", len(before), len(after))
	}
	// Empty items likewise.
	code, _ = doReq(t, "POST", ts.URL+"/api/docker/wizard/create",
		`{"newGroupName":"空组2","items":[]}`, auth)
	if code != 200 {
		t.Fatalf("empty wizard = %d", code)
	}
	_, after = doReqList(t, ts.URL+"/api/groups", auth)
	if len(after) != len(before) {
		t.Fatal("empty batch created an orphan group")
	}
}

// HA split cards carry unique keys/chunk indices.
func TestHASplitCardKeys(t *testing.T) {
	stats := make([]services.Stat, 9)
	for i := range stats {
		stats[i] = services.Stat{Label: fmt.Sprintf("e%d", i), Value: "1"}
	}
	cards := cardsFor(store.Integration{ID: 7, Type: services.TypeHA, Name: "HA"},
		services.Result{Online: true, Stats: stats})
	if len(cards) != 3 {
		t.Fatalf("cards = %d, want 3", len(cards))
	}
	seen := map[string]bool{}
	for i, c := range cards {
		if c.Key == "" || seen[c.Key] {
			t.Fatalf("card %d key %q not unique", i, c.Key)
		}
		seen[c.Key] = true
		if c.Chunk != i {
			t.Fatalf("card %d chunk = %d", i, c.Chunk)
		}
	}
}

// Site-icon candidate discovery is capped.
func TestIconCandidateCap(t *testing.T) {
	var html strings.Builder
	for i := 0; i < 50; i++ {
		fmt.Fprintf(&html, `<link rel="icon" href="/icon%d.png">`, i)
	}
	page, _ := url.Parse("http://nas.local:8090/")
	cands := discoverIconCandidates(page, []byte(html.String()))
	if len(cands) > 8 {
		t.Fatalf("candidates = %d, want <= 8", len(cands))
	}
}
