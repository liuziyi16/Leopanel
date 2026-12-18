package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// MagpieUsage is the proxied magpie payload: usage summaries for
// today/7d/30d/all plus the quota cards array, passed through as raw JSON so the
// frontend renders whatever fields magpie returns.
type MagpieUsage struct {
	OK        bool                       `json:"ok"`
	Error     string                     `json:"error,omitempty"`
	FetchedAt string                     `json:"fetchedAt"`
	Usage     map[string]json.RawMessage `json:"usage"`
	Quotas    json.RawMessage            `json:"quotas"`
}

// FetchMagpie calls GET {url}/v1/magpie/usage?period=today|7d|30d|all and
// GET {url}/v1/magpie/quotas/cards with the Gateway Key as Bearer.
// Partial success is reported with ok=true plus an error note.
func FetchMagpie(ctx context.Context, baseURL, gatewayKey string) MagpieUsage {
	out := MagpieUsage{
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
		Usage:     map[string]json.RawMessage{},
		Quotas:    json.RawMessage("[]"),
	}
	base, err := ValidateBaseURL(baseURL)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	headers := map[string]string{}
	if gatewayKey != "" {
		headers["Authorization"] = "Bearer " + gatewayKey
	}
	c := clientCat(base, false, nil, "magpie")
	// Periods + quotas are independent: fetch concurrently instead
	// of five sequential round trips (each up to the 5s client
	// timeout when magpie is down).
	type fetchResult struct {
		period string // "" = quotas
		raw    json.RawMessage
		err    error
	}
	results := make(chan fetchResult, 5)
	var wg sync.WaitGroup
	for _, period := range []string{"today", "7d", "30d", "all"} {
		wg.Add(1)
		go func(period string) {
			defer wg.Done()
			var raw json.RawMessage
			err := doJSON(ctx, c, http.MethodGet,
				base+"/v1/magpie/usage?period="+period, headers, nil, "", &raw)
			results <- fetchResult{period: period, raw: raw, err: err}
		}(period)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		var raw json.RawMessage
		err := doJSON(ctx, c, http.MethodGet, base+"/v1/magpie/quotas/cards",
			headers, nil, "", &raw)
		results <- fetchResult{raw: raw, err: err}
	}()
	wg.Wait()
	close(results)
	var errs []string
	for res := range results {
		if res.err != nil {
			if res.period == "" {
				errs = append(errs, fmt.Sprintf("quotas: %v", res.err))
			} else {
				errs = append(errs, fmt.Sprintf("usage(%s): %v", res.period, res.err))
			}
			continue
		}
		if res.period == "" {
			out.Quotas = normalizeQuotas(res.raw)
		} else {
			out.Usage[res.period] = normalizeUsagePeriod(res.raw)
		}
	}
	out.OK = len(out.Usage) > 0 || string(out.Quotas) != "[]"
	if len(errs) > 0 {
		out.Error = strings.Join(errs, "; ")
		if !out.OK {
			out.Error = "magpie 请求失败: " + out.Error
		}
	}
	return out
}

// normalizeQuotas passes a JSON array through untouched; an object with
// a "cards" array is unwrapped, anything else is wrapped in an array.
// The result is always a JSON array, never null: the frontend reads
// quotas.length, and {"cards":null} used to pass the raw "null"
// through verbatim (len > 0), white-screening like the ports bug.
func normalizeQuotas(raw json.RawMessage) json.RawMessage {
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "[") {
		return raw
	}
	var obj struct {
		Cards json.RawMessage `json:"cards"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil && len(obj.Cards) > 0 {
		// Only a real array unwraps; cards:null / cards:{...} /
		// cards:"x" are not the array the contract promises.
		if strings.HasPrefix(strings.TrimSpace(string(obj.Cards)), "[") {
			return obj.Cards
		}
		return json.RawMessage("[]")
	}
	if trimmed == "" || trimmed == "null" {
		return json.RawMessage("[]")
	}
	return json.RawMessage("[" + trimmed + "]")
}

// normalizeUsagePeriod keeps a period summary an object: an upstream
// 200 with body "null" would otherwise surface as
// "usage":{"today":null} and break frontend field reads. Other
// payloads pass through untouched (raw passthrough by design).
func normalizeUsagePeriod(raw json.RawMessage) json.RawMessage {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return json.RawMessage("{}")
	}
	return raw
}
