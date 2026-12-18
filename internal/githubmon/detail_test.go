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

func TestRepoDetailParseCacheAndReleasePick(t *testing.T) {
	var repoHits, relHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/octo/hello":
			repoHits.Add(1)
			fmt.Fprint(w, `{"full_name":"octo/hello","description":"hi there",
				"stargazers_count":1234,"forks_count":56,"language":"Go",
				"topics":["cli"],"html_url":"https://github.com/octo/hello",
				"homepage":"https://example.com","created_at":"2026-12-10T01:02:03Z",
				"updated_at":"2026-12-16T01:02:03Z","pushed_at":"2026-12-16T02:02:03Z",
				"open_issues_count":3,"license":{"spdx_id":"MIT","name":"MIT License"},
				"owner":{"avatar_url":"https://avatars.example/octo.png"}}`)
		case "/repos/octo/hello/releases":
			relHits.Add(1)
			// Newer prerelease must not shadow the newest stable.
			fmt.Fprint(w, `[
				{"tag_name":"v2.0.0-beta","name":"beta","html_url":"https://github.com/octo/hello/releases/v2",
				 "published_at":"2026-12-15T00:00:00Z","prerelease":true,"body":"beta notes"},
				{"tag_name":"v1.2.0","name":"Stable","html_url":"https://github.com/octo/hello/releases/v1",
				 "published_at":"2026-12-14T00:00:00Z","prerelease":false,"body":"stable notes"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(nil)
	c.baseURL = srv.URL
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }

	d := c.RepoDetail(context.Background(), "octo/hello")
	if d.Error != "" || d.FullName != "octo/hello" || d.Stars != 1234 || d.Forks != 56 ||
		d.Language != "Go" || d.License != "MIT" || d.OpenIssues != 3 ||
		d.PushedAt != "2026-12-16T02:02:03Z" || len(d.Topics) != 1 {
		t.Fatalf("detail = %+v", d)
	}
	if d.Release == nil || d.Release.Tag != "v1.2.0" || d.Release.Notes != "stable notes" {
		t.Fatalf("release = %+v", d.Release)
	}
	// Case-insensitive cache key, no second upstream round.
	c.RepoDetail(context.Background(), "Octo/Hello")
	if repoHits.Load() != 1 || relHits.Load() != 1 {
		t.Fatalf("hits repo=%d rel=%d, want 1/1 (cache)", repoHits.Load(), relHits.Load())
	}
	now = now.Add(31 * time.Minute)
	c.RepoDetail(context.Background(), "octo/hello")
	if repoHits.Load() != 2 {
		t.Fatalf("repo hits = %d, want 2 after TTL", repoHits.Load())
	}
}

func TestRepoDetailNoReleaseAndStaleOnError(t *testing.T) {
	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusBadGateway)
			fmt.Fprint(w, `{"message":"boom"}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/releases") {
			fmt.Fprint(w, `[]`)
			return
		}
		fmt.Fprint(w, `{"full_name":"octo/empty","html_url":"https://github.com/octo/empty"}`)
	}))
	defer srv.Close()

	c := New(nil)
	c.baseURL = srv.URL
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }

	d := c.RepoDetail(context.Background(), "octo/empty")
	if d.Error != "" || d.Release != nil || d.Topics == nil {
		t.Fatalf("detail = %+v", d)
	}
	// Past TTL with upstream down: stale cache + error, not blank.
	fail.Store(true)
	now = now.Add(31 * time.Minute)
	d = c.RepoDetail(context.Background(), "octo/empty")
	if d.FullName != "octo/empty" || d.Error == "" {
		t.Fatalf("stale detail = %+v", d)
	}
	// Never-cached failure: error payload with the requested name.
	d = c.RepoDetail(context.Background(), "octo/never")
	if d.FullName != "octo/never" || d.Error == "" {
		t.Fatalf("error detail = %+v", d)
	}
}
