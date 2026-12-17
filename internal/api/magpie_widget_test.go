package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// Regression: the magpie widget must resolve through the same
// cache/fetch path as the console usage tab. Previously it only read
// the persisted snapshot (written when the console fetched), so the
// widget lagged behind / disagreed with the console.
func TestMagpieWidgetMatchesConsole(t *testing.T) {
	srv, h, cookie := newServiceTestServer(t, true)
	var hits atomic.Int32
	magpie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/v1/magpie/quotas/cards" {
			fmt.Fprint(w, `[]`)
		} else {
			fmt.Fprint(w, `{"input":100,"output":10,"cache_read":1000,"cache_write":5}`)
		}
	}))
	defer magpie.Close()
	code, resp := doServiceReq(t, h, cookie, "PUT", "/api/magpie/config",
		fmt.Sprintf(`{"url":%q,"key":"gw-secret"}`, magpie.URL))
	if code != 200 {
		t.Fatalf("put config: %d %s", code, resp)
	}

	// Widget first, console never opened: must still fetch fresh data.
	data, err := srv.magpieWidgetData(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(data)
	if !strings.Contains(string(raw), `"configured":true`) ||
		!strings.Contains(string(raw), `"cache_read":1000`) ||
		strings.Contains(string(raw), `"stale":true`) {
		t.Fatalf("widget data = %s", raw)
	}
	hitsAfterWidget := hits.Load()
	if hitsAfterWidget == 0 {
		t.Fatal("widget did not fetch upstream")
	}

	// Console then reads the same cached payload: identical numbers,
	// no extra upstream round trips.
	code, resp = doServiceReq(t, h, cookie, "GET", "/api/magpie/usage", "")
	if code != 200 || !strings.Contains(resp, `"cache_read":1000`) {
		t.Fatalf("console usage: %d %s", code, resp)
	}
	if hits.Load() != hitsAfterWidget {
		t.Fatalf("console refetched instead of sharing cache: %d -> %d",
			hitsAfterWidget, hits.Load())
	}
}
