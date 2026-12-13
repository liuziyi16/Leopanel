// Package githubmon polls GitHub Releases for watched repos and serves
// the trending discovery list. Unauthenticated (60 req/h is plenty for a
// 4-hour poll of a personal watchlist); no token support in MVP.
package githubmon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
)

const userAgent = "Leopanel/0.1 (+https://github.com/liuziyi16/Leopanel)"

var fullNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*[A-Za-z0-9]/[A-Za-z0-9._-]+$|^[A-Za-z0-9]/[A-Za-z0-9._-]+$`)

// ValidFullName reports whether s looks like "owner/repo".
func ValidFullName(s string) bool { return fullNameRe.MatchString(s) }

type Client struct {
	http *http.Client
	st   *store.Store

	mu         sync.Mutex
	trending   []TrendingRepo
	trendingAt time.Time
}

func New(st *store.Store) *Client {
	return &Client{
		http: &http.Client{Timeout: 10 * time.Second},
		st:   st,
	}
}

type ghRelease struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
	Body        string `json:"body"`
}

// RefreshRepo fetches and stores one repo's latest releases.
func (c *Client) RefreshRepo(ctx context.Context, repo store.GithubRepo) {
	snap := store.GithubRepo{ID: repo.ID}
	releases, err := c.fetchReleases(ctx, repo.FullName)
	if err != nil {
		snap.LastError = err.Error() // Releases nil => keep old snapshot
		c.st.SaveGithubSnapshot(snap)
		return
	}
	snap.Releases = releases
	if len(releases) > 0 {
		latest := releases[0]
		snap.LatestTag = latest.Tag
		snap.LatestName = latest.Name
		snap.LatestURL = latest.URL
		snap.LatestAt = latest.PublishedAt
	}
	c.st.SaveGithubSnapshot(snap)
}

// RefreshAll polls every enabled repo with bounded concurrency.
func (c *Client) RefreshAll(ctx context.Context) {
	repos, err := c.st.ListGithubRepos()
	if err != nil {
		return
	}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, r := range repos {
		if !r.Enabled {
			continue
		}
		wg.Add(1)
		go func(r store.GithubRepo) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			c.RefreshRepo(ctx, r)
		}(r)
	}
	wg.Wait()
}

func (c *Client) fetchReleases(ctx context.Context, fullName string) ([]store.Release, error) {
	// per_page=10 then filter drafts, keep 5 published.
	u := "https://api.github.com/repos/" + fullName + "/releases?per_page=10"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API %d: %s", resp.StatusCode, apiMessage(body))
	}
	var raw []ghRelease
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	out := []store.Release{}
	for _, r := range raw {
		if r.Draft {
			continue
		}
		out = append(out, store.Release{
			Tag:         r.TagName,
			Name:        r.Name,
			URL:         r.HTMLURL,
			PublishedAt: r.PublishedAt,
			Prerelease:  r.Prerelease,
			Body:        truncateRunes(r.Body, 8000),
		})
		if len(out) == 5 {
			break
		}
	}
	return out, nil
}

func apiMessage(body []byte) string {
	var m struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &m) == nil && m.Message != "" {
		return m.Message
	}
	return strings.TrimSpace(truncateRunes(string(body), 200))
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// TrendingRepo is one entry of the discovery list.
type TrendingRepo struct {
	FullName    string `json:"fullName"`
	Description string `json:"description"`
	Stars       int    `json:"stars"`
	Language    string `json:"language"`
	URL         string `json:"url"`
}

// Trending returns repos created in the last 30 days sorted by stars,
// cached 24h. On failure it returns the stale cache if any, else [].
func (c *Client) Trending(ctx context.Context) []TrendingRepo {
	c.mu.Lock()
	if c.trending != nil && time.Since(c.trendingAt) < 24*time.Hour {
		defer c.mu.Unlock()
		return c.trending
	}
	stale := c.trending
	c.mu.Unlock()

	since := time.Now().UTC().AddDate(0, 0, -30).Format("2006-01-02")
	q := url.Values{
		"q":        {"created:>" + since},
		"sort":     {"stars"},
		"order":    {"desc"},
		"per_page": {"10"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://api.github.com/search/repositories?"+q.Encode(), nil)
	if err != nil {
		return orEmpty(stale)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.http.Do(req)
	if err != nil {
		return orEmpty(stale)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, resp.Body)
		return orEmpty(stale)
	}
	var payload struct {
		Items []struct {
			FullName    string `json:"full_name"`
			Description string `json:"description"`
			Stars       int    `json:"stargazers_count"`
			Language    string `json:"language"`
			HTMLURL     string `json:"html_url"`
		} `json:"items"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
		return orEmpty(stale)
	}
	out := []TrendingRepo{}
	for _, it := range payload.Items {
		out = append(out, TrendingRepo{
			FullName: it.FullName, Description: it.Description,
			Stars: it.Stars, Language: it.Language, URL: it.HTMLURL,
		})
	}
	c.mu.Lock()
	c.trending, c.trendingAt = out, time.Now()
	c.mu.Unlock()
	return out
}

func orEmpty(v []TrendingRepo) []TrendingRepo {
	if v == nil {
		return []TrendingRepo{}
	}
	return v
}
