package widgets

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
)

// Concurrent Data calls for one instance coalesce into one fetch, and
// a caller cancelling does not poison the cache.
func TestEngineSingleflightAndCancel(t *testing.T) {
	var fetches atomic.Int32
	w := &Widget{
		ID: "slow", Name: "slow", RefreshSec: 60,
		Fetch: func(ctx context.Context, deps *Deps, params map[string]any) (any, error) {
			fetches.Add(1)
			select {
			case <-time.After(150 * time.Millisecond):
				return map[string]any{"ok": true}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	engine := NewEngineWithRegistry(NewRegistry(w), &Deps{})
	inst := store.WidgetInstance{ID: 1, WidgetID: "slow", Params: map[string]any{}}

	// One caller cancels immediately; others still get the result.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if res := engine.Data(ctx, inst, false); res.Ok {
		t.Fatalf("cancelled caller res = %+v", res)
	}
	var wg sync.WaitGroup
	results := make([]Result, 4)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = engine.Data(context.Background(), inst, false)
		}(i)
	}
	wg.Wait()
	for i, res := range results {
		if !res.Ok {
			t.Fatalf("result %d = %+v", i, res)
		}
	}
	if got := fetches.Load(); got != 1 {
		t.Fatalf("fetches = %d, want 1 (singleflight + detached)", got)
	}
}

func TestProbeURLRejectsUserinfo(t *testing.T) {
	if _, err := normalizeProbeURL("http://user:pass@nas.local:8090/"); err == nil {
		t.Fatal("probe URL with userinfo accepted")
	}
	if _, err := normalizeProbeURL("nas.local:8090/health"); err != nil {
		t.Fatalf("plain probe URL rejected: %v", err)
	}
}
