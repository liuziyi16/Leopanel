package weather

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// failTransport mimics a real transport failure: *url.Error embedding
// the full request URL, query string (and any key in it) included.
type failTransport struct{}

func (failTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return nil, &url.Error{
		Op:  "Get",
		URL: req.URL.String(),
		Err: errors.New("dial tcp 203.0.113.1:443: connect: connection refused"),
	}
}

func failingService() *Service {
	return &Service{
		http:  &http.Client{Transport: failTransport{}},
		cache: map[string]cacheEntry{},
	}
}

// The Gaode key rides in the query string; upstream errors surface in
// /api/weather and the MCP weather tool, so they must never contain it.
func TestGaodeErrorDoesNotLeakKey(t *testing.T) {
	const key = "GAODE-SECRET-KEY-12345"
	_, err := failingService().Get(context.Background(), Config{
		City: "北京", Provider: "gaode", GaodeKey: key,
	})
	if err == nil {
		t.Fatal("expected error from failing transport")
	}
	if strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "key=") ||
		strings.Contains(err.Error(), "restapi.amap.com") {
		t.Fatalf("weather error leaks key/URL: %v", err)
	}
}

func TestQweatherErrorDoesNotLeakKey(t *testing.T) {
	const key = "QWEATHER-SECRET-KEY-67890"
	_, err := failingService().Get(context.Background(), Config{
		City: "北京", Provider: "qweather",
		QweatherKey: key, QweatherHost: "abc.re.qweatherapi.com",
	})
	if err == nil {
		t.Fatal("expected error from failing transport")
	}
	if strings.Contains(err.Error(), key) {
		t.Fatalf("weather error leaks key: %v", err)
	}
}
