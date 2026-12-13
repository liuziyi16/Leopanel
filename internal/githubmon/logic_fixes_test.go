package githubmon

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
)

// Latest = newest stable, skipping a newer prerelease.
func TestPickLatestReleaseSkipsPrerelease(t *testing.T) {
	releases := []store.Release{
		{Tag: "v2.0.0-beta", Prerelease: true},
		{Tag: "v1.9.0"},
		{Tag: "v1.8.0"},
	}
	if got := pickLatestRelease(releases); got == nil || got.Tag != "v1.9.0" {
		t.Fatalf("latest = %+v, want v1.9.0", got)
	}
	onlyPre := []store.Release{{Tag: "v0.1-beta", Prerelease: true}}
	if got := pickLatestRelease(onlyPre); got == nil || got.Tag != "v0.1-beta" {
		t.Fatalf("prerelease-only latest = %+v", got)
	}
	if got := pickLatestRelease(nil); got != nil {
		t.Fatalf("empty latest = %+v", got)
	}
}

// Trending fetch for one key does not block another key (lock is not
// held across the network).
func TestTrendingFetchOutsideLock(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			<-release // first fetch hangs
		}
		fmt.Fprint(w, `{"items":[]}`)
	}))
	defer srv.Close()
	c := &Client{http: &http.Client{Timeout: 5 * time.Second},
		baseURL: srv.URL, trending: map[string]*trendingEntry{}}

	done := make(chan TrendingResult, 1)
	go func() { done <- c.TrendingQuery(context.Background(), "week", "", false) }()
	// Give the first fetch a moment to start and hang.
	time.Sleep(100 * time.Millisecond)
	second := make(chan TrendingResult, 1)
	go func() { second <- c.TrendingQuery(context.Background(), "month", "", false) }()
	select {
	case <-second:
	case <-time.After(2 * time.Second):
		t.Fatal("second trending query blocked behind first fetch (lock held across network)")
	}
	close(release)
	<-done
}
