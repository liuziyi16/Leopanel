package weather

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResp(body string, code int) *http.Response {
	return &http.Response{
		StatusCode: code,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

// Fallback results cache briefly; rotating the provider key changes
// the cache key so the new key is tried immediately.
func TestWeatherFallbackShortTTLAndKeyRotation(t *testing.T) {
	var gaodeCalls atomic.Int32
	svc := New()
	svc.http = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.Contains(r.URL.Host, "amap.com"):
			gaodeCalls.Add(1)
			return jsonResp(`{"status":"0"}`, http.StatusInternalServerError), nil
		case strings.Contains(r.URL.Host, "geocoding-api"):
			return jsonResp(`{"results":[{"name":"北京","latitude":39.9,"longitude":116.4}]}`, 200), nil
		default:
			return jsonResp(`{"timezone":"Asia/Shanghai","current":{"temperature_2m":5},"daily":{},"hourly":{}}`, 200), nil
		}
	})}
	cfg := Config{City: "北京", Provider: "gaode", GaodeKey: "bad-key"}
	res, err := svc.Get(context.Background(), cfg)
	if err != nil || res.Provider != "openmeteo" {
		t.Fatalf("fallback res = %+v err=%v", res, err)
	}
	entry, ok := svc.cache[weatherCacheKey(cfg)]
	if !ok {
		t.Fatal("fallback result not cached")
	}
	if ttl := time.Until(entry.expires); ttl > 2*time.Minute {
		t.Fatalf("fallback TTL = %v, want short (~1m)", ttl)
	}
	// Same key: served from cache, no new Gaode attempt.
	if _, err := svc.Get(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if gaodeCalls.Load() != 1 {
		t.Fatalf("gaode calls = %d, want 1 (cached)", gaodeCalls.Load())
	}
	// Rotated key: different cache key, provider retried at once.
	cfg.GaodeKey = "new-key"
	if _, err := svc.Get(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if gaodeCalls.Load() != 2 {
		t.Fatalf("gaode calls after key rotation = %d, want 2", gaodeCalls.Load())
	}
}
