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
	// ProxyFor resolves proxy routing (outbound category "github").
	ProxyFor func(category string) *url.URL
	http     *http.Client
	st       *store.Store

	// Injectable for tests; zero values use production defaults.
	baseURL string
	now     func() time.Time

	mu       sync.Mutex
	trending map[string]*trendingEntry
	details  map[string]*detailEntry
	// lastRefresh throttles manual RefreshAll (unauthenticated GitHub
	// is 60 req/h; the button must not burn it). Guarded by mu.
	lastRefresh time.Time
}

func New(st *store.Store) *Client {
	return &Client{
		http:     &http.Client{Timeout: 10 * time.Second},
		st:       st,
		trending: map[string]*trendingEntry{},
	}
}

func (c *Client) httpClient() *http.Client {
	if c.ProxyFor != nil {
		if proxy := c.ProxyFor("github"); proxy != nil {
			return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
		}
	}
	return c.http
}

func (c *Client) base() string {
	if c.baseURL != "" {
		return strings.TrimSuffix(c.baseURL, "/")
	}
	return "https://api.github.com"
}

func (c *Client) nowTime() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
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
	// "Latest" follows /releases/latest semantics: the newest stable
	// release, not a prerelease that happens to be newer. Only when
	// a repo has nothing but prereleases does the newest of those
	// count, so prerelease-only projects still show something.
	latest := pickLatestRelease(releases)
	if latest != nil {
		snap.LatestTag = latest.Tag
		snap.LatestName = latest.Name
		snap.LatestURL = latest.URL
		snap.LatestAt = latest.PublishedAt
	}
	c.st.SaveGithubSnapshot(snap)
}

func pickLatestRelease(releases []store.Release) *store.Release {
	for i := range releases {
		if !releases[i].Prerelease {
			return &releases[i]
		}
	}
	if len(releases) > 0 {
		return &releases[0]
	}
	return nil
}

// RefreshAll polls every enabled repo with bounded concurrency.
// Manual refreshes are throttled to one round per minute; the
// 4-hourly poller is unaffected in practice. Returns false when
// throttled so callers don't report a refresh that never ran.
func (c *Client) RefreshAll(ctx context.Context) bool {
	c.mu.Lock()
	if !c.lastRefresh.IsZero() && c.nowTime().Sub(c.lastRefresh) < time.Minute {
		c.mu.Unlock()
		return false
	}
	c.lastRefresh = c.nowTime()
	c.mu.Unlock()
	repos, err := c.st.ListGithubRepos()
	if err != nil {
		return false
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
	return true
}

// ReleaseRetention is how many published releases are kept per repo.
// The window doubles as the lag-count horizon (see Lag), so it is far
// wider than the handful the UI lists; bodies are only kept for the
// newest few to bound snapshot size.
const ReleaseRetention = 50

const releaseBodyRetention = 5

func (c *Client) fetchReleases(ctx context.Context, fullName string) ([]store.Release, error) {
	out := []store.Release{}
	// Paginate until the retention window fills (drafts/prereleases
	// eat slots); 3 pages bounds unauthenticated rate-limit burn.
	for page := 1; page <= 3 && len(out) < ReleaseRetention; page++ {
		u := fmt.Sprintf("%s/repos/%s/releases?per_page=100&page=%d", c.base(), fullName, page)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", userAgent)
		req.Header.Set("Accept", "application/vnd.github+json")
		resp, err := c.httpClient().Do(req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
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
		for _, r := range raw {
			if r.Draft {
				continue
			}
			rel := store.Release{
				Tag:         r.TagName,
				Name:        r.Name,
				URL:         r.HTMLURL,
				PublishedAt: r.PublishedAt,
				Prerelease:  r.Prerelease,
			}
			if len(out) < releaseBodyRetention {
				rel.Body = truncateRunes(r.Body, 8000)
			}
			out = append(out, rel)
			if len(out) == ReleaseRetention {
				break
			}
		}
		if len(raw) < 100 {
			break // last page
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
	FullName    string   `json:"fullName"`
	Description string   `json:"description"`
	Stars       int      `json:"stars"`
	Forks       int      `json:"forks"`
	Language    string   `json:"language"`
	URL         string   `json:"url"`
	AvatarURL   string   `json:"avatarUrl"`
	CreatedAt   string   `json:"createdAt"`
	Topics      []string `json:"topics"`
}

// TrendingResult is the GET /api/github/trending payload. On upstream
// failure Error is set and Items carries the stale cache when available
// (UpdatedAt then shows when that cache was fetched; "" if never).
type TrendingResult struct {
	Items     []TrendingRepo `json:"items"`
	UpdatedAt string         `json:"updatedAt"`
	Period    string         `json:"period"`
	Language  string         `json:"language"`
	Error     string         `json:"error,omitempty"`
}

type trendingEntry struct {
	items       []TrendingRepo
	fetchedAt   time.Time // last successful fetch
	lastAttempt time.Time // last upstream attempt (rate-limit guard)
	lastError   string
	flight      chan struct{} // non-nil while a fetch for this key runs
}

const (
	trendingCacheTTL    = 30 * time.Minute
	trendingMinFetchGap = 60 * time.Second
	trendingPerPage     = "30"
)

// SanitizeLanguage strips everything outside a safe charset so the
// value can be embedded in a GitHub search qualifier. Language names
// like "C++", "C#", "Objective-C" and "Jupyter Notebook" survive.
func SanitizeLanguage(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '+', r == '#', r == '.', r == '-', r == ' ':
			b.WriteRune(r)
		}
	}
	lang := strings.Join(strings.Fields(b.String()), " ")
	if len(lang) > 40 {
		lang = strings.TrimSpace(lang[:40])
	}
	return lang
}

// Trending is the legacy month/all-languages list (kept for compat).
func (c *Client) Trending(ctx context.Context) []TrendingRepo {
	return c.TrendingQuery(ctx, "month", "", false).Items
}

// TrendingQuery returns repos created in the last 7d (period=week) or
// 30d (period=month, default), sorted by stars desc, optionally
// filtered by language. Results are cached 30min per period+language;
// refresh bypasses the cache but upstream fetches for one key are at
// least 60s apart (GitHub unauthenticated search is 10 req/min).
// Upstream failure returns the stale cache with Error set, else empty
// Items with Error — callers always get a renderable payload.
func (c *Client) TrendingQuery(ctx context.Context, period, language string, refresh bool) TrendingResult {
	days := 30
	if period == "week" {
		days = 7
	} else {
		period = "month"
	}
	language = SanitizeLanguage(language)
	key := period + "|" + strings.ToLower(language)

	for {
		now := c.nowTime()
		c.mu.Lock()
		if c.trending == nil {
			c.trending = map[string]*trendingEntry{}
		}
		entry := c.trending[key]
		if entry == nil {
			// Bound the cache (period×language keys): evict the
			// stalest idle entries past the cap.
			for len(c.trending) >= 128 {
				oldestKey, oldestAt := "", time.Time{}
				for k, e := range c.trending {
					if e.flight != nil {
						continue
					}
					if oldestKey == "" || e.fetchedAt.Before(oldestAt) {
						oldestKey, oldestAt = k, e.fetchedAt
					}
				}
				if oldestKey == "" {
					break
				}
				delete(c.trending, oldestKey)
			}
			entry = &trendingEntry{}
			c.trending[key] = entry
		}
		result := func() TrendingResult {
			res := TrendingResult{
				Items:    entry.items,
				Period:   period,
				Language: language,
			}
			if res.Items == nil {
				res.Items = []TrendingRepo{}
			}
			if !entry.fetchedAt.IsZero() {
				res.UpdatedAt = entry.fetchedAt.UTC().Format(time.RFC3339)
			}
			return res
		}
		fresh := entry.items != nil && now.Sub(entry.fetchedAt) < trendingCacheTTL
		if fresh && !refresh {
			res := result()
			c.mu.Unlock()
			return res
		}
		if entry.flight != nil {
			// Another goroutine is fetching this key: wait for it
			// instead of holding the global lock across the network
			// (which blocked every other period/language too).
			flight := entry.flight
			c.mu.Unlock()
			select {
			case <-flight:
				refresh = false
				continue
			case <-ctx.Done():
				c.mu.Lock()
				res := result()
				res.Error = ctx.Err().Error()
				c.mu.Unlock()
				return res
			}
		}
		if !entry.lastAttempt.IsZero() && now.Sub(entry.lastAttempt) < trendingMinFetchGap {
			// Too soon for another upstream fetch: serve what we have.
			res := result()
			if !fresh && entry.lastError != "" {
				res.Error = entry.lastError
			}
			c.mu.Unlock()
			return res
		}
		entry.lastAttempt = now
		flight := make(chan struct{})
		entry.flight = flight
		c.mu.Unlock()

		items, err := c.fetchTrending(ctx, days, language)

		c.mu.Lock()
		entry.flight = nil
		if err != nil {
			// A cancelled caller is not an upstream verdict: do not
			// record it as the key's error for the next minute.
			if ctx.Err() == nil {
				entry.lastError = err.Error()
			}
			res := result()
			res.Error = err.Error()
			close(flight)
			c.mu.Unlock()
			return res
		}
		entry.items = items
		entry.fetchedAt = c.nowTime()
		entry.lastError = ""
		res := result()
		close(flight)
		c.mu.Unlock()
		return res
	}
}

func (c *Client) fetchTrending(ctx context.Context, days int, language string) ([]TrendingRepo, error) {
	since := c.nowTime().UTC().AddDate(0, 0, -days).Format("2006-01-02")
	query := "created:>" + since
	if language != "" {
		if strings.Contains(language, " ") {
			query += ` language:"` + language + `"`
		} else {
			query += " language:" + language
		}
	}
	q := url.Values{
		"q":        {query},
		"sort":     {"stars"},
		"order":    {"desc"},
		"per_page": {trendingPerPage},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.base()+"/search/repositories?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("GitHub 请求失败: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API %d: %s", resp.StatusCode, apiMessage(body))
	}
	var payload struct {
		Items []struct {
			FullName    string   `json:"full_name"`
			Description string   `json:"description"`
			Stars       int      `json:"stargazers_count"`
			Forks       int      `json:"forks_count"`
			Language    string   `json:"language"`
			HTMLURL     string   `json:"html_url"`
			CreatedAt   string   `json:"created_at"`
			Topics      []string `json:"topics"`
			Owner       struct {
				AvatarURL string `json:"avatar_url"`
			} `json:"owner"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("GitHub 响应解析失败")
	}
	out := []TrendingRepo{}
	for _, it := range payload.Items {
		topics := it.Topics
		if topics == nil {
			topics = []string{}
		}
		out = append(out, TrendingRepo{
			FullName: it.FullName, Description: it.Description,
			Stars: it.Stars, Forks: it.Forks, Language: it.Language,
			URL: it.HTMLURL, AvatarURL: it.Owner.AvatarURL,
			CreatedAt: it.CreatedAt, Topics: topics,
		})
	}
	return out, nil
}
