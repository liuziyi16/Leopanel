package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
)

// Manual dead-link check: unlike the homepage health dots (one probe
// target per card, container-bound and opted-out cards excluded),
// this audits every configured address of every selected card
// separately — LAN, WAN and custom — including container-bound
// cards. It runs on demand even when the global health switch is
// off (the response reports the switch state), reuses probeCard /
// parseFetchURL semantics (<500 = ok, credentialed/metadata URLs are
// never probed) and caps concurrency like the health batch.

type deadLinkResult struct {
	CardID     int64  `json:"cardId"`
	CardName   string `json:"cardName"`
	GroupID    int64  `json:"groupId"`
	Kind       string `json:"kind"` // lan | other | other2 | …（其他地址序号）
	URL        string `json:"url"`
	Status     string `json:"status"` // ok | down | invalid
	StatusCode int    `json:"statusCode"`
	ResponseMs int64  `json:"responseMs"`
	CheckedAt  string `json:"checkedAt"`
	Error      string `json:"error"`
}

type deadLinkJob struct {
	index  int
	card   store.Card
	kind   string
	rawURL string
}

// handleDeadLinksCheck: POST /api/cards/deadlinks/check
// {cardIds?, kinds?} — empty cardIds = all cards, empty kinds = all
// three address kinds. Results keep card order, then lan/wan/custom.
func (s *Server) handleDeadLinksCheck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CardIDs []int64  `json:"cardIds"`
		Kinds   []string `json:"kinds"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	wantKind := map[string]bool{"lan": true, "other": true}
	if len(req.Kinds) > 0 {
		wantKind = map[string]bool{}
		for _, kind := range req.Kinds {
			kind = strings.TrimSpace(kind)
			if kind == "wan" || kind == "custom" {
				kind = "other" // 旧调用兼容
			}
			if kind != "lan" && kind != "other" {
				writeError(w, http.StatusBadRequest, "kinds 只能是 lan / other")
				return
			}
			wantKind[kind] = true
		}
	}
	var wantCard map[int64]bool
	if len(req.CardIDs) > 0 {
		wantCard = map[int64]bool{}
		for _, id := range req.CardIDs {
			wantCard[id] = true
		}
	}

	cards, err := s.st.ListCards()
	if err != nil {
		storeError(w, err)
		return
	}
	var jobs []deadLinkJob
	for _, c := range cards {
		if wantCard != nil && !wantCard[c.ID] {
			continue
		}
		addrs := []struct{ kind, raw string }{{"lan", c.LanURL}}
		for i, u := range c.OtherURLs {
			kind := "other"
			if i > 0 {
				kind = "other" + strconv.Itoa(i+1)
			}
			addrs = append(addrs, struct{ kind, raw string }{kind, u})
		}
		for i, u := range c.LabelUrls {
			addrs = append(addrs, struct{ kind, raw string }{"label" + strconv.Itoa(i+1), u})
		}
		for _, addr := range addrs {
			group := "other"
			if addr.kind == "lan" {
				group = "lan"
			}
			if !wantKind[group] || strings.TrimSpace(addr.raw) == "" {
				continue
			}
			jobs = append(jobs, deadLinkJob{
				index: len(jobs), card: c, kind: addr.kind,
				rawURL: strings.TrimSpace(addr.raw),
			})
		}
	}

	checkedAt := s.now().UTC().Format(time.RFC3339)
	results := make([]deadLinkResult, len(jobs))

	// Generous overall budget, scaled with the job count: each probe
	// is bounded by healthProbeTimeout (HEAD + possible GET fallback).
	budget := 60 * time.Second
	if scaled := time.Duration((len(jobs)+healthConcurrency-1)/healthConcurrency) *
		(2*healthProbeTimeout + time.Second); scaled > budget {
		budget = scaled
	}
	if budget > 5*time.Minute {
		budget = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(r.Context(), budget)
	defer cancel()

	sem := make(chan struct{}, healthConcurrency)
	var wg sync.WaitGroup
	for _, job := range jobs {
		wg.Add(1)
		go func(job deadLinkJob) {
			defer wg.Done()
			result := deadLinkResult{
				CardID: job.card.ID, CardName: job.card.Name,
				GroupID: job.card.GroupID, Kind: job.kind,
				URL: job.rawURL, CheckedAt: checkedAt,
			}
			target, err := parseFetchURL(job.rawURL)
			if err != nil {
				// Invalid / credentialed / metadata URL: report
				// without probing.
				result.Status = "invalid"
				result.Error = err.Error()
				results[job.index] = result
				return
			}
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				result.Status = "down"
				result.Error = "检查超时（整体预算耗尽）"
				result.CheckedAt = s.now().UTC().Format(time.RFC3339)
				results[job.index] = result
				return
			}
			h := s.probeCard(ctx, job.card.ID, target)
			result.Status = h.Status // ok | down
			result.StatusCode = h.StatusCode
			result.ResponseMs = h.ResponseMs
			result.CheckedAt = h.CheckedAt
			result.Error = h.Error
			results[job.index] = result
		}(job)
	}
	wg.Wait()

	writeJSON(w, http.StatusOK, map[string]any{
		"checkedAt":          checkedAt,
		"healthCheckEnabled": s.cardHealthCheckEnabled(),
		"results":            results,
	})
}
