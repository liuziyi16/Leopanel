package githubmon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// RepoDetail is the GET /api/github/repo payload: repository metadata
// plus its latest release, for the trending detail popup. Monitored
// is filled in by the API layer (store lookup), not here.
type RepoDetail struct {
	FullName    string         `json:"fullName"`
	Description string         `json:"description"`
	Stars       int            `json:"stars"`
	Forks       int            `json:"forks"`
	Language    string         `json:"language"`
	Topics      []string       `json:"topics"`
	URL         string         `json:"url"`
	Homepage    string         `json:"homepage,omitempty"`
	AvatarURL   string         `json:"avatarUrl"`
	CreatedAt   string         `json:"createdAt"`
	UpdatedAt   string         `json:"updatedAt"`
	PushedAt    string         `json:"pushedAt"`
	OpenIssues  int            `json:"openIssues"`
	License     string         `json:"license,omitempty"`
	Archived    bool           `json:"archived,omitempty"`
	Monitored   bool           `json:"monitored"`
	Release     *DetailRelease `json:"release,omitempty"`
	// Error is set when upstream failed and the payload is the stale
	// cache (or empty); the popup still renders what it has.
	Error string `json:"error,omitempty"`
}

type DetailRelease struct {
	Tag         string `json:"tag"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	PublishedAt string `json:"publishedAt"`
	Prerelease  bool   `json:"prerelease"`
	Notes       string `json:"notes,omitempty"`
}

type detailEntry struct {
	detail    *RepoDetail
	fetchedAt time.Time
	flight    chan struct{}
}

const detailCacheTTL = 30 * time.Minute

// RepoDetail returns cached (30min) repo metadata + latest release.
// Two upstream calls (repo + releases) run in parallel; the release
// call failing only drops the release section, repo failing serves
// the stale cache with Error set when available.
func (c *Client) RepoDetail(ctx context.Context, fullName string) RepoDetail {
	key := strings.ToLower(fullName)
	for {
		now := c.nowTime()
		c.mu.Lock()
		if c.details == nil {
			c.details = map[string]*detailEntry{}
		}
		entry := c.details[key]
		if entry == nil {
			// Bound the cache (one entry per repo ever viewed):
			// evict the stalest idle entries past the cap.
			for len(c.details) >= 256 {
				oldestKey, oldestAt := "", time.Time{}
				for k, e := range c.details {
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
				delete(c.details, oldestKey)
			}
			entry = &detailEntry{}
			c.details[key] = entry
		}
		if entry.detail != nil && now.Sub(entry.fetchedAt) < detailCacheTTL {
			d := *entry.detail
			c.mu.Unlock()
			return d
		}
		if entry.flight != nil {
			flight := entry.flight
			c.mu.Unlock()
			select {
			case <-flight:
				continue
			case <-ctx.Done():
				c.mu.Lock()
				d := RepoDetail{FullName: fullName, Topics: []string{}, Error: ctx.Err().Error()}
				if entry.detail != nil {
					d = *entry.detail
					d.Error = ctx.Err().Error()
				}
				c.mu.Unlock()
				return d
			}
		}
		flight := make(chan struct{})
		entry.flight = flight
		c.mu.Unlock()

		detail, err := c.fetchRepoDetail(ctx, fullName)

		c.mu.Lock()
		entry.flight = nil
		close(flight)
		if err != nil {
			if entry.detail != nil {
				d := *entry.detail
				d.Error = err.Error()
				c.mu.Unlock()
				return d
			}
			c.mu.Unlock()
			return RepoDetail{FullName: fullName, Topics: []string{}, Error: err.Error()}
		}
		entry.detail = detail
		entry.fetchedAt = c.nowTime()
		d := *detail
		c.mu.Unlock()
		return d
	}
}

func (c *Client) fetchRepoDetail(ctx context.Context, fullName string) (*RepoDetail, error) {
	type repoRes struct {
		detail *RepoDetail
		err    error
	}
	repoCh := make(chan repoRes, 1)
	relCh := make(chan *DetailRelease, 1)
	go func() {
		d, err := c.fetchRepo(ctx, fullName)
		repoCh <- repoRes{d, err}
	}()
	go func() { relCh <- c.fetchLatestRelease(ctx, fullName) }()
	rr := <-repoCh
	rel := <-relCh
	if rr.err != nil {
		return nil, rr.err
	}
	rr.detail.Release = rel
	return rr.detail, nil
}

func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base()+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("GitHub 请求失败: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub API %d: %s", resp.StatusCode, apiMessage(body))
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("GitHub 响应解析失败")
	}
	return nil
}

func (c *Client) fetchRepo(ctx context.Context, fullName string) (*RepoDetail, error) {
	var raw struct {
		FullName    string   `json:"full_name"`
		Description string   `json:"description"`
		Stars       int      `json:"stargazers_count"`
		Forks       int      `json:"forks_count"`
		Language    string   `json:"language"`
		Topics      []string `json:"topics"`
		HTMLURL     string   `json:"html_url"`
		Homepage    string   `json:"homepage"`
		CreatedAt   string   `json:"created_at"`
		UpdatedAt   string   `json:"updated_at"`
		PushedAt    string   `json:"pushed_at"`
		OpenIssues  int      `json:"open_issues_count"`
		Archived    bool     `json:"archived"`
		License     *struct {
			SPDXID string `json:"spdx_id"`
			Name   string `json:"name"`
		} `json:"license"`
		Owner struct {
			AvatarURL string `json:"avatar_url"`
		} `json:"owner"`
	}
	if err := c.getJSON(ctx, "/repos/"+fullName, &raw); err != nil {
		return nil, err
	}
	topics := raw.Topics
	if topics == nil {
		topics = []string{}
	}
	d := &RepoDetail{
		FullName: raw.FullName, Description: raw.Description,
		Stars: raw.Stars, Forks: raw.Forks, Language: raw.Language,
		Topics: topics, URL: raw.HTMLURL, Homepage: raw.Homepage,
		AvatarURL: raw.Owner.AvatarURL, CreatedAt: raw.CreatedAt,
		UpdatedAt: raw.UpdatedAt, PushedAt: raw.PushedAt,
		OpenIssues: raw.OpenIssues, Archived: raw.Archived,
	}
	if d.FullName == "" {
		d.FullName = fullName
	}
	if raw.License != nil {
		d.License = raw.License.SPDXID
		if d.License == "" || d.License == "NOASSERTION" {
			d.License = raw.License.Name
		}
	}
	return d, nil
}

// fetchLatestRelease mirrors pickLatestRelease semantics: newest
// stable, else newest prerelease; nil when none / on failure.
func (c *Client) fetchLatestRelease(ctx context.Context, fullName string) *DetailRelease {
	var raw []ghRelease
	if err := c.getJSON(ctx, "/repos/"+fullName+"/releases?per_page=10", &raw); err != nil {
		return nil
	}
	var first *ghRelease
	for i := range raw {
		if raw[i].Draft {
			continue
		}
		if first == nil {
			first = &raw[i]
		}
		if !raw[i].Prerelease {
			first = &raw[i]
			break
		}
	}
	if first == nil {
		return nil
	}
	return &DetailRelease{
		Tag: first.TagName, Name: first.Name, URL: first.HTMLURL,
		PublishedAt: first.PublishedAt, Prerelease: first.Prerelease,
		Notes: truncateRunes(strings.TrimSpace(first.Body), 1200),
	}
}
