package api

import (
	"context"
	"crypto/tls"
	"errors"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
)

// Card health dots + add-card metadata autofill.
//
// Health: the backend (on the NAS) periodically probes each
// non-container-bound card's configured address so the homepage can
// show a green/red dot with response time. Targets are exactly the
// URLs the user configured on their own cards — private/LAN addresses
// are the point — but the shared validateFetchURL guard still blocks
// credentialed URLs and cloud metadata endpoints, redirects are
// re-validated, concurrency is capped, results are cached ~60s and
// self-signed LAN certificates are tolerated (same stance as the
// favicon fetch; the certs module owns validity reporting).
//
// Site meta: one user-triggered fetch of a page's <title> + meta
// description to prefill the card editor, same guards/client.

const (
	healthCacheTTL     = 50 * time.Second // < 60s frontend poll, else TTL stacking doubles age
	healthProbeTimeout = 3 * time.Second
	healthBatchBudget  = 10 * time.Second
	// healthWaitBudget caps how long one request waits for fresh
	// probes. The homepage fires this on first paint alongside a
	// dozen other requests over HTTP/1.1's ~6 connections: waiting
	// the full batch budget for a few down/slow cards would queue
	// card icons behind it. Probes keep running detached and land
	// in the cache; unfinished cards report their previous/unknown
	// value and turn fresh on the next 60s poll.
	healthWaitBudget  = 1200 * time.Millisecond
	healthConcurrency = 8
	maxSiteMetaBytes  = 256 << 10
)

type cardHealth struct {
	CardID     int64  `json:"cardId"`
	Status     string `json:"status"` // ok | down | unknown
	StatusCode int    `json:"statusCode,omitempty"`
	ResponseMs int64  `json:"responseMs"`
	CheckedAt  string `json:"checkedAt,omitempty"` // RFC3339, '' = never
	Error      string `json:"error,omitempty"`
}

type healthCacheEntry struct {
	url    string
	health cardHealth
	at     time.Time
}

// healthHTTPClient is injectable for tests via Server.healthClient.
func (s *Server) healthHTTPClient() *http.Client {
	if s.healthClient != nil {
		return s.healthClient
	}
	return &http.Client{
		Transport: s.applyProxy("cards", &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // LAN services, see file header
			DialContext:     (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
		}),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("重定向次数过多")
			}
			return validateFetchURL(req.URL)
		},
	}
}

// cardProbeURL picks the address to probe: the backend sits on the
// LAN, so the LAN address is the meaningful target, then WAN, then
// the custom address. Returns nil when nothing probeable is set.
func cardProbeURL(c store.Card) *url.URL {
	for _, raw := range c.AllURLs() {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		if u, err := parseFetchURL(raw); err == nil {
			return u
		}
		return nil // configured but invalid/credentialed: do not probe
	}
	return nil
}

// probeCard does HEAD, falling back to GET when the server rejects
// HEAD (405/501). Any HTTP response below 500 counts as up —
// 401/403/404 still prove the service answers (login walls are
// normal for homelab apps); the status code rides along for display.
func (s *Server) probeCard(ctx context.Context, cardID int64, target *url.URL) cardHealth {
	client := s.healthHTTPClient()
	start := time.Now()
	do := func(method string) (int, error) {
		reqCtx, cancel := context.WithTimeout(ctx, healthProbeTimeout)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, method, target.String(), nil)
		if err != nil {
			return 0, err
		}
		req.Header.Set("User-Agent", "Leopanel/1.0 health-check")
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		io.Copy(io.Discard, io.LimitReader(resp.Body, 32<<10))
		resp.Body.Close()
		return resp.StatusCode, nil
	}
	code, err := do(http.MethodHead)
	if err == nil && (code == http.StatusMethodNotAllowed || code == http.StatusNotImplemented) {
		code, err = do(http.MethodGet)
	}
	h := cardHealth{
		CardID:     cardID,
		ResponseMs: time.Since(start).Milliseconds(),
		CheckedAt:  s.now().UTC().Format(time.RFC3339),
	}
	if err != nil {
		h.Status = "down"
		h.Error = err.Error()
		return h
	}
	h.StatusCode = code
	if code >= 500 {
		h.Status = "down"
	} else {
		h.Status = "ok"
	}
	return h
}

// handleCardsHealth: GET /api/cards/health — batch status for every
// probeable card (not container-bound: those already show the
// container dot; not opted out; has an http(s) address). Stale
// entries are refreshed synchronously within a bounded budget;
// anything unfinished keeps its previous (or unknown) value and the
// probe still lands in the cache for the next poll.
func (s *Server) handleCardsHealth(w http.ResponseWriter, r *http.Request) {
	if !s.cardHealthCheckEnabled() {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false, "items": []cardHealth{}})
		return
	}
	cards, err := s.st.ListCards()
	if err != nil {
		storeError(w, err)
		return
	}
	type job struct {
		card store.Card
		url  *url.URL
	}
	var jobs []job
	for _, c := range cards {
		if c.HealthCheckOff || strings.TrimSpace(c.ContainerName) != "" {
			continue
		}
		if u := cardProbeURL(c); u != nil {
			jobs = append(jobs, job{c, u})
		}
	}

	now := s.now()
	s.healthMu.Lock()
	if s.healthCache == nil {
		s.healthCache = map[int64]healthCacheEntry{}
	}
	// Drop entries for cards that no longer exist (or no longer
	// probe) so the cache stays bounded by the live card set.
	{
		live := make(map[int64]bool, len(jobs))
		for _, j := range jobs {
			live[j.card.ID] = true
		}
		for id := range s.healthCache {
			if !live[id] {
				delete(s.healthCache, id)
			}
		}
	}
	if s.healthInflight == nil {
		s.healthInflight = map[int64]bool{}
	}
	results := make(map[int64]cardHealth, len(jobs))
	var stale []job
	for _, j := range jobs {
		if e, ok := s.healthCache[j.card.ID]; ok && e.url == j.url.String() {
			results[j.card.ID] = e.health
			if now.Sub(e.at) < healthCacheTTL {
				continue
			}
		} else {
			results[j.card.ID] = cardHealth{CardID: j.card.ID, Status: "unknown"}
		}
		// Per-card singleflight: another request is already probing
		// this card; serve the stale/unknown value instead of
		// duplicating the probe.
		if s.healthInflight[j.card.ID] {
			continue
		}
		s.healthInflight[j.card.ID] = true
		stale = append(stale, j)
	}
	s.healthMu.Unlock()

	if len(stale) > 0 {
		// Probes run detached from the request: a client disconnect
		// must not cancel them into bogus "down" results that then
		// sit in the cache for a minute. The handler still stops
		// waiting when its own context ends; probes finish in the
		// background and land in the cache for the next poll.
		probeCtx, cancel := context.WithTimeout(
			context.WithoutCancel(r.Context()), healthBatchBudget)
		// No defer cancel: probes outlive an early handler return.
		// cancel runs when the batch goroutine finishes.
		sem := make(chan struct{}, healthConcurrency)
		var wg sync.WaitGroup
		done := make(chan struct{})
		for _, j := range stale {
			wg.Add(1)
			go func(j job) {
				defer wg.Done()
				defer func() {
					s.healthMu.Lock()
					delete(s.healthInflight, j.card.ID)
					s.healthMu.Unlock()
				}()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-probeCtx.Done():
					return
				}
				h := s.probeCard(probeCtx, j.card.ID, j.url)
				if probeCtx.Err() != nil {
					return // budget exhausted mid-probe: not a verdict
				}
				s.healthMu.Lock()
				s.healthCache[j.card.ID] = healthCacheEntry{url: j.url.String(), health: h, at: s.now()}
				s.healthMu.Unlock()
			}(j)
		}
		go func() { wg.Wait(); cancel(); close(done) }()
		wait := time.NewTimer(healthWaitBudget)
		select {
		case <-done:
		case <-r.Context().Done():
		case <-probeCtx.Done():
		case <-wait.C:
		}
		wait.Stop()
		// Re-read: probes that finished within the budget are fresh.
		s.healthMu.Lock()
		for _, j := range stale {
			if e, ok := s.healthCache[j.card.ID]; ok && e.url == j.url.String() {
				results[j.card.ID] = e.health
			}
		}
		s.healthMu.Unlock()
	}

	items := make([]cardHealth, 0, len(jobs))
	for _, j := range jobs {
		items = append(items, results[j.card.ID])
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "items": items})
}

// --- site metadata autofill ---

var (
	titleTagPattern = regexp.MustCompile(`(?is)<title\b[^>]*>(.*?)</title>`)
	metaTagPattern  = regexp.MustCompile(`(?is)<meta\b[^>]*>`)
	tagStripPattern = regexp.MustCompile(`(?s)<[^>]*>`)
	spacePattern    = regexp.MustCompile(`\s+`)
)

func cleanMetaText(raw string, maxRunes int) string {
	text := html.UnescapeString(tagStripPattern.ReplaceAllString(raw, " "))
	text = strings.TrimSpace(spacePattern.ReplaceAllString(text, " "))
	if runes := []rune(text); len(runes) > maxRunes {
		text = strings.TrimSpace(string(runes[:maxRunes]))
	}
	return text
}

// parseSiteMeta extracts <title> (og:title fallback) and the meta
// description (og:description fallback) from an HTML head/body blob.
func parseSiteMeta(body []byte) (title, description string) {
	if m := titleTagPattern.FindSubmatch(body); m != nil {
		title = cleanMetaText(string(m[1]), 120)
	}
	var ogTitle, ogDesc string
	for _, tag := range metaTagPattern.FindAll(body, -1) {
		attrs := map[string]string{}
		for _, m := range attrPattern.FindAllSubmatch(tag, -1) {
			value := string(m[2])
			if value == "" {
				value = string(m[3])
			}
			if value == "" {
				value = string(m[4])
			}
			attrs[strings.ToLower(string(m[1]))] = value
		}
		content := cleanMetaText(attrs["content"], 200)
		if content == "" {
			continue
		}
		switch {
		case strings.EqualFold(attrs["name"], "description") && description == "":
			description = content
		case strings.EqualFold(attrs["property"], "og:description") && ogDesc == "":
			ogDesc = content
		case strings.EqualFold(attrs["property"], "og:title") && ogTitle == "":
			ogTitle = cleanMetaText(attrs["content"], 120)
		}
	}
	if title == "" {
		title = ogTitle
	}
	if description == "" {
		description = ogDesc
	}
	return title, description
}

// handleSiteMeta: POST /api/site-meta {url} → {title, description,
// finalUrl}. Any HTTP status is parsed (login pages still carry a
// title); only transport failures are errors. Body is size-capped.
func (s *Server) handleSiteMeta(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	target, err := parseFetchURL(req.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		writeError(w, http.StatusBadRequest, "地址无效")
		return
	}
	httpReq.Header.Set("User-Agent", "Leopanel/1.0 (+https://github.com/liuziyi16/Leopanel)")
	httpReq.Header.Set("Accept", "text/html,application/xhtml+xml")
	resp, err := s.iconHTTPClient().Do(httpReq)
	if err != nil {
		writeError(w, http.StatusBadGateway, "获取页面信息失败: "+err.Error())
		return
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSiteMetaBytes))
	if err != nil {
		writeError(w, http.StatusBadGateway, "获取页面信息失败: "+err.Error())
		return
	}
	title, description := parseSiteMeta(body)
	finalURL := target.String()
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"title":       title,
		"description": description,
		"finalUrl":    finalURL,
		"statusCode":  resp.StatusCode,
	})
}
