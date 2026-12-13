package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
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
	c := client(base, false, nil)
	var errs []string
	for _, period := range []string{"today", "7d", "30d", "all"} {
		var raw json.RawMessage
		if err := doJSON(ctx, c, http.MethodGet,
			base+"/v1/magpie/usage?period="+period, headers, nil, "", &raw); err != nil {
			errs = append(errs, fmt.Sprintf("usage(%s): %v", period, err))
			continue
		}
		out.Usage[period] = raw
	}
	var quotasRaw json.RawMessage
	if err := doJSON(ctx, c, http.MethodGet, base+"/v1/magpie/quotas/cards",
		headers, nil, "", &quotasRaw); err != nil {
		errs = append(errs, fmt.Sprintf("quotas: %v", err))
	} else {
		out.Quotas = normalizeQuotas(quotasRaw)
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
func normalizeQuotas(raw json.RawMessage) json.RawMessage {
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "[") {
		return raw
	}
	var obj struct {
		Cards json.RawMessage `json:"cards"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil && len(obj.Cards) > 0 {
		return obj.Cards
	}
	if trimmed == "" || trimmed == "null" {
		return json.RawMessage("[]")
	}
	return json.RawMessage("[" + trimmed + "]")
}
