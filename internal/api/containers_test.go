package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
	"github.com/liuziyi16/leopanel/internal/widgets"
)

// containersTestServer builds a bare Server with a fake clock and an
// injectable fetch; no HTTP/store needed for cache semantics.
func containersTestServer(fetch func(ctx context.Context, socket string) ([]widgets.Container, error)) (*Server, *time.Time) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	srv := &Server{dockerSocket: "/nonexistent/docker.sock", containersFetch: fetch}
	srv.nowFunc = func() time.Time { return now }
	return srv, &now
}

func waitFlightDone(t *testing.T, srv *Server) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		srv.containersMu.Lock()
		flight := srv.containersFlight
		srv.containersMu.Unlock()
		if flight == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("containers flight never finished")
		}
		time.Sleep(time.Millisecond)
	}
}

func namesOf(containers []widgets.Container) string {
	names := make([]string, len(containers))
	for i, c := range containers {
		names[i] = c.Name
	}
	return strings.Join(names, ",")
}

// Cold cache blocks, fresh cache answers, expired cache serves stale
// immediately while exactly one background refresh runs.
func TestContainersSWRStaleWhileRevalidate(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	release := make(chan struct{})
	srv, now := containersTestServer(func(context.Context, string) ([]widgets.Container, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			return []widgets.Container{{Name: "old", State: "running"}}, nil
		}
		<-release // background refresh hangs until the test lets go
		return []widgets.Container{{Name: "new", State: "running"}}, nil
	})
	ctx := context.Background()

	res := srv.listContainersSWR(ctx)
	if res.err != nil || res.stale || namesOf(res.containers) != "old" || res.fetchedAt.IsZero() {
		t.Fatalf("cold fetch: %+v", res)
	}
	res = srv.listContainersSWR(ctx)
	if res.stale {
		t.Fatalf("fresh cache must not be stale: %+v", res)
	}

	*now = now.Add(containersCacheTTL + time.Second)
	// Stale answer must not wait for the blocked refresh, and
	// repeated stale reads must not fan out more fetches.
	for i := 0; i < 3; i++ {
		res = srv.listContainersSWR(ctx)
		if !res.stale || namesOf(res.containers) != "old" {
			t.Fatalf("stale read %d: %+v", i, res)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		n := calls
		mu.Unlock()
		if n == 2 {
			break
		}
		if n > 2 || time.Now().After(deadline) {
			t.Fatalf("singleflight: want 2 fetch calls, got %d", n)
		}
		time.Sleep(time.Millisecond)
	}

	close(release)
	waitFlightDone(t, srv)
	res = srv.listContainersSWR(ctx)
	if res.stale || namesOf(res.containers) != "new" {
		t.Fatalf("after refresh: %+v", res)
	}
}

// A failed background refresh keeps serving the last success as
// stale (never available:false / empty), throttles retries, and
// recovers once a later refresh succeeds.
func TestContainersSWRRefreshFailureKeepsStale(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	srv, now := containersTestServer(func(context.Context, string) ([]widgets.Container, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		switch calls {
		case 1:
			return []widgets.Container{{Name: "app", State: "running"}}, nil
		case 2:
			return nil, errors.New("socket gone")
		default:
			return []widgets.Container{{Name: "app", State: "exited"}}, nil
		}
	})
	ctx := context.Background()
	if res := srv.listContainersSWR(ctx); res.err != nil {
		t.Fatalf("cold: %+v", res)
	}

	*now = now.Add(containersCacheTTL + time.Second)
	res := srv.listContainersSWR(ctx) // triggers failing refresh
	if !res.stale || namesOf(res.containers) != "app" {
		t.Fatalf("stale trigger: %+v", res)
	}
	waitFlightDone(t, srv)

	res = srv.listContainersSWR(ctx)
	if res.err != nil || !res.stale || len(res.containers) != 1 ||
		res.refreshErr == nil {
		t.Fatalf("stale after failed refresh must keep data + refreshErr: %+v", res)
	}
	mu.Lock()
	if calls != 2 {
		t.Fatalf("retry throttle: want 2 calls, got %d", calls)
	}
	mu.Unlock()

	*now = now.Add(containersErrorCacheTTL + time.Second)
	res = srv.listContainersSWR(ctx) // throttle over: refresh again
	if !res.stale {
		t.Fatalf("stale before recovery refresh: %+v", res)
	}
	waitFlightDone(t, srv)
	res = srv.listContainersSWR(ctx)
	if res.stale || res.containers[0].State != "exited" {
		t.Fatalf("recovered: %+v", res)
	}
}

// Authoritative readers wait for the refresh on an expired cache and
// surface its failure instead of stale data.
func TestContainersFreshWaitsAndErrors(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	release := make(chan struct{})
	srv, now := containersTestServer(func(context.Context, string) ([]widgets.Container, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		switch n {
		case 1:
			return []widgets.Container{{Name: "old"}}, nil
		case 2:
			<-release
			return []widgets.Container{{Name: "new"}}, nil
		default:
			return nil, errors.New("socket gone")
		}
	})
	ctx := context.Background()
	if res := srv.listContainersFresh(ctx); res.err != nil {
		t.Fatalf("cold fresh: %+v", res)
	}

	*now = now.Add(containersCacheTTL + time.Second)
	done := make(chan containersResult, 1)
	go func() { done <- srv.listContainersFresh(ctx) }()
	select {
	case res := <-done:
		t.Fatalf("fresh read returned before refresh finished: %+v", res)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	res := <-done
	if res.err != nil || res.stale || namesOf(res.containers) != "new" {
		t.Fatalf("fresh after wait: %+v", res)
	}

	*now = now.Add(containersCacheTTL + time.Second)
	res = srv.listContainersFresh(ctx)
	if res.err == nil {
		t.Fatalf("fresh read must error on refresh failure, got %+v", res)
	}
	// ...while stale readers still get the last success.
	if res := srv.listContainersSWR(ctx); res.err != nil || !res.stale ||
		namesOf(res.containers) != "new" {
		t.Fatalf("stale after fresh failure: %+v", res)
	}
}

// Invalidate (container action) during a background refresh: the
// pre-action flight must neither refill the cache nor satisfy the
// next reader — it waits, then fetches post-action state.
func TestContainersInvalidateDuringFlight(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	release := make(chan struct{})
	srv, now := containersTestServer(func(context.Context, string) ([]widgets.Container, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		switch n {
		case 1:
			return []widgets.Container{{Name: "app", State: "running"}}, nil
		case 2:
			<-release // refresh started before the action
			return []widgets.Container{{Name: "app", State: "running"}}, nil
		default:
			return []widgets.Container{{Name: "app", State: "exited"}}, nil
		}
	})
	ctx := context.Background()
	if res := srv.listContainersSWR(ctx); res.err != nil {
		t.Fatalf("cold: %+v", res)
	}
	*now = now.Add(containersCacheTTL + time.Second)
	if res := srv.listContainersSWR(ctx); !res.stale {
		t.Fatalf("stale trigger: %+v", res)
	}

	srv.invalidateContainersCache() // action happened mid-refresh
	done := make(chan containersResult, 1)
	go func() { done <- srv.listContainersSWR(ctx) }()
	select {
	case res := <-done:
		t.Fatalf("post-action read served pre-action flight: %+v", res)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	res := <-done
	if res.err != nil || res.stale || res.containers[0].State != "exited" {
		t.Fatalf("post-action read must fetch new state: %+v", res)
	}
	mu.Lock()
	if calls != 3 {
		t.Fatalf("want refetch after invalidate, calls=%d", calls)
	}
	mu.Unlock()
}

// Handler JSON: stale/fetchedAt present, containers never null —
// neither on cold error nor on an empty successful list.
func TestHandleListContainersJSON(t *testing.T) {
	srv, now := containersTestServer(func(context.Context, string) ([]widgets.Container, error) {
		return nil, errors.New("no socket")
	})
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv.st = st
	get := func() (map[string]any, string) {
		rec := httptest.NewRecorder()
		srv.handleListContainers(rec, httptest.NewRequest("GET", "/api/containers", nil))
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode: %v (%s)", err, rec.Body.String())
		}
		return out, rec.Body.String()
	}

	out, raw := get()
	if out["available"] != false || out["stale"] != false || out["fetchedAt"] != "" ||
		!strings.Contains(raw, `"containers":[]`) {
		t.Fatalf("cold error JSON: %s", raw)
	}

	// Empty success, then expire: stale with fetchedAt, still [].
	srv.containersFetch = func(context.Context, string) ([]widgets.Container, error) {
		return nil, nil
	}
	*now = now.Add(containersErrorCacheTTL + time.Second)
	out, raw = get()
	if out["available"] != true || out["stale"] != false ||
		!strings.Contains(raw, `"containers":[]`) {
		t.Fatalf("empty success JSON: %s", raw)
	}
	*now = now.Add(containersCacheTTL + time.Second)
	srv.containersFetch = func(context.Context, string) ([]widgets.Container, error) {
		return nil, errors.New("socket gone")
	}
	out, raw = get() // stale trigger (refresh will fail in background)
	if out["available"] != true || out["stale"] != true || out["fetchedAt"] == "" ||
		!strings.Contains(raw, `"containers":[]`) {
		t.Fatalf("stale JSON: %s", raw)
	}
	waitFlightDone(t, srv)
	out, raw = get()
	if out["available"] != true || out["stale"] != true || out["refreshError"] == nil {
		t.Fatalf("stale+refreshError JSON: %s", raw)
	}
}
