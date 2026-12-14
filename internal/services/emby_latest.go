package services

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// Emby recently-added ("最近入库").
//
// Primary path is Emby's Latest endpoint, which is user-scoped
// (GET /emby/Users/{userId}/Items/Latest), so we first resolve a user
// via GET /emby/Users. If that fails (restricted API key, no users),
// fall back to a plain Items query sorted by DateCreated descending —
// same result for a single-library home server.
//
// Posters are proxied through Leopanel (FetchEmbyPoster): the Emby API
// key must never appear in a browser-visible image URL.

const maxLatestItems = 12

type LatestItem struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Type        string `json:"type"` // Movie | Series | Episode | …
	Year        int    `json:"year,omitempty"`
	DateCreated string `json:"dateCreated"` // RFC3339 as reported by Emby
	HasPoster   bool   `json:"hasPoster"`
}

type embyItem struct {
	ID          string            `json:"Id"`
	Name        string            `json:"Name"`
	Type        string            `json:"Type"`
	SeriesName  string            `json:"SeriesName"`
	Year        int               `json:"ProductionYear"`
	DateCreated string            `json:"DateCreated"`
	ImageTags   map[string]string `json:"ImageTags"`
	SeriesID    string            `json:"SeriesId"`
	ParentID    string            `json:"ParentId"`
}

func toLatestItems(items []embyItem) []LatestItem {
	out := []LatestItem{}
	for _, it := range items {
		title := it.Name
		if it.SeriesName != "" && it.Type == "Episode" {
			title = it.SeriesName + " · " + title
		}
		_, hasPoster := it.ImageTags["Primary"]
		out = append(out, LatestItem{
			ID: it.ID, Title: title, Type: it.Type, Year: it.Year,
			DateCreated: it.DateCreated, HasPoster: hasPoster,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].DateCreated > out[j].DateCreated
	})
	if len(out) > maxLatestItems {
		out = out[:maxLatestItems]
	}
	return out
}

// FetchEmbyLatest returns the most recently added movies/series.
// Failures degrade to an empty list + error string at the card layer.
func FetchEmbyLatest(ctx context.Context, base string, auth Auth) ([]LatestItem, error) {
	if firstNonEmpty(auth.APIKey, auth.Token) == "" {
		return nil, fmt.Errorf("Emby 需要 API Key")
	}
	headers := embyHeaders(auth)
	c := client(base, false, nil)

	// Latest endpoint (user-scoped).
	var users []struct {
		ID string `json:"Id"`
	}
	if err := doJSON(ctx, c, http.MethodGet, base+"/emby/Users",
		headers, nil, "", &users); err == nil && len(users) > 0 && users[0].ID != "" {
		q := url.Values{}
		q.Set("Limit", fmt.Sprint(maxLatestItems))
		q.Set("Fields", "DateCreated,ProductionYear")
		q.Set("IncludeItemTypes", "Movie,Series")
		var items []embyItem
		latestURL := base + "/emby/Users/" + url.PathEscape(users[0].ID) +
			"/Items/Latest?" + q.Encode()
		if err := doJSON(ctx, c, http.MethodGet, latestURL,
			headers, nil, "", &items); err == nil {
			return toLatestItems(items), nil
		}
	}

	// Fallback: Items sorted by creation date.
	q := url.Values{}
	q.Set("SortBy", "DateCreated")
	q.Set("SortOrder", "Descending")
	q.Set("Recursive", "true")
	q.Set("IncludeItemTypes", "Movie,Series")
	q.Set("Limit", fmt.Sprint(maxLatestItems))
	q.Set("Fields", "DateCreated,ProductionYear")
	var resp struct {
		Items []embyItem `json:"Items"`
	}
	if err := doJSON(ctx, c, http.MethodGet,
		base+"/emby/Items?"+q.Encode(), headers, nil, "", &resp); err != nil {
		return nil, err
	}
	return toLatestItems(resp.Items), nil
}

const maxPosterBytes = 2 << 20

// FetchEmbyPoster downloads one item's Primary image server-side so the
// browser only ever talks to Leopanel. Returns body + content type.
func FetchEmbyPoster(ctx context.Context, baseURL string, auth Auth, itemID string) ([]byte, string, error) {
	base, err := ValidateBaseURL(baseURL)
	if err != nil {
		return nil, "", err
	}
	if firstNonEmpty(auth.APIKey, auth.Token) == "" {
		return nil, "", fmt.Errorf("Emby 需要 API Key")
	}
	itemID = strings.TrimSpace(itemID)
	if itemID == "" || strings.ContainsAny(itemID, "/?#\\") {
		return nil, "", fmt.Errorf("条目 ID 不合法")
	}
	rawURL := base + "/emby/Items/" + url.PathEscape(itemID) +
		"/Images/Primary?maxWidth=342&quality=85"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "Leopanel/0.1")
	for k, v := range embyHeaders(auth) {
		req.Header.Set(k, v)
	}
	resp, err := client(base, false, nil).Do(req)
	if err != nil {
		return nil, "", friendlyNetError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil, "", fmt.Errorf("海报获取失败（上游返回 %d）", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPosterBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(body) > maxPosterBytes {
		return nil, "", fmt.Errorf("海报过大")
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "image/") {
		ct = http.DetectContentType(body)
	}
	if !strings.HasPrefix(ct, "image/") {
		return nil, "", fmt.Errorf("上游返回的不是图片")
	}
	return body, ct, nil
}
