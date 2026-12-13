package githubmon

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const trendingPayload = `{"total_count":1,"items":[{
	"full_name":"octo/hello","description":"hi","stargazers_count":123,
	"forks_count":7,"language":"Go","html_url":"https://github.com/octo/hello",
	"created_at":"2026-12-10T01:02:03Z","topics":["cli","panel"],
	"owner":{"avatar_url":"https://avatars.example/octo.png"}
}]}`

func TestTrendingQueryParseCacheAndParams(t *testing.T) {
	var hits atomic.Int32
	var gotQuery atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotQuery.Store(r.URL.Query().Encode())
		fmt.Fprint(w, trendingPayload)
	}))
	defer srv.Close()

	c := New(nil)
	c.baseURL = srv.URL
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }

	res := c.TrendingQuery(context.Background(), "week", "Go", false)
	if res.Error != "" || res.Period != "week" || res.Language != "Go" {
		t.Fatalf("res = %+v", res)
	}
	if res.UpdatedAt != "2026-12-13T12:00:00Z" {
		t.Errorf("updatedAt = %q", res.UpdatedAt)
	}
	if len(res.Items) != 1 {
		t.Fatalf("items = %+v", res.Items)
	}
	it := res.Items[0]
	if it.FullName != "octo/hello" || it.Stars != 123 || it.Forks != 7 ||
		it.Language != "Go" || it.URL != "https://github.com/octo/hello" ||
		it.AvatarURL != "https://avatars.example/octo.png" ||
		it.CreatedAt != "2026-12-10T01:02:03Z" ||
		len(it.Topics) != 2 || it.Topics[0] != "cli" {
		t.Errorf("item = %+v", it)
	}
	q := gotQuery.Load().(string)
	for _, want := range []string{"created%3A%3E2026-12-06", "language%3AGo",
		"sort=stars", "order=desc", "per_page=30"} {
		if !strings.Contains(q, want) {
			t.Errorf("query %q missing %q", q, want)
		}
	}

	// Within 30min: cache, no upstream hit — even with refresh inside
	// the 60s minimum fetch gap.
	c.TrendingQuery(context.Background(), "week", "Go", false)
	now = now.Add(30 * time.Second)
	c.TrendingQuery(context.Background(), "week", "Go", true)
	if hits.Load() != 1 {
		t.Fatalf("hits = %d, want 1 (cache + rate guard)", hits.Load())
	}
	// Refresh after the gap bypasses the 30min cache.
	now = now.Add(31 * time.Second)
	c.TrendingQuery(context.Background(), "week", "Go", true)
	if hits.Load() != 2 {
		t.Fatalf("hits = %d, want 2 after refresh past gap", hits.Load())
	}
	// Different period/language is a different cache key.
	c.TrendingQuery(context.Background(), "month", "", false)
	if hits.Load() != 3 {
		t.Fatalf("hits = %d, want 3 for month key", hits.Load())
	}
	q = gotQuery.Load().(string)
	if !strings.Contains(q, "created%3A%3E2026-11-13") || strings.Contains(q, "language") {
		t.Errorf("month query = %q", q)
	}
	// Invalid period normalizes to month (same key, cached).
	res = c.TrendingQuery(context.Background(), "year", "", false)
	if res.Period != "month" || hits.Load() != 3 {
		t.Errorf("invalid period: %+v hits=%d", res, hits.Load())
	}
}

func TestTrendingStaleOnUpstreamFailure(t *testing.T) {
	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"message":"API rate limit exceeded"}`)
			return
		}
		fmt.Fprint(w, trendingPayload)
	}))
	defer srv.Close()

	c := New(nil)
	c.baseURL = srv.URL
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }

	res := c.TrendingQuery(context.Background(), "month", "Rust", false)
	if len(res.Items) != 1 || res.Error != "" {
		t.Fatalf("first = %+v", res)
	}

	// Cache expires, upstream now 403s: stale items + error field.
	fail.Store(true)
	now = now.Add(31 * time.Minute)
	res = c.TrendingQuery(context.Background(), "month", "Rust", false)
	if len(res.Items) != 1 || !strings.Contains(res.Error, "403") {
		t.Fatalf("stale = %+v", res)
	}
	if res.UpdatedAt != "2026-12-13T12:00:00Z" {
		t.Errorf("stale updatedAt = %q", res.UpdatedAt)
	}

	// No cache at all + failure: empty items + error, still renderable.
	res = c.TrendingQuery(context.Background(), "week", "Rust", false)
	if len(res.Items) != 0 || res.Items == nil || res.Error == "" ||
		res.UpdatedAt != "" {
		t.Fatalf("empty+error = %+v", res)
	}
}

func TestSanitizeLanguage(t *testing.T) {
	cases := map[string]string{
		"Go":               "Go",
		"C++":              "C++",
		"C#":               "C#",
		"Objective-C":      "Objective-C",
		"Jupyter Notebook": "Jupyter Notebook",
		"Go\" stars:>100":  "Go stars100",
		"  TypeScript  ":   "TypeScript",
		"'; DROP":          "DROP",
		"":                 "",
	}
	for in, want := range cases {
		if got := SanitizeLanguage(in); got != want {
			t.Errorf("SanitizeLanguage(%q) = %q, want %q", in, got, want)
		}
	}
}
