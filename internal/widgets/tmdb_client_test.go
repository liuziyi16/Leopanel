package widgets

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNormalizeTMDBBaseURL(t *testing.T) {
	cases := map[string]string{
		"":                              "",
		"api.tmdb.org":                  "https://api.tmdb.org/3",
		"https://api.tmdb.org":          "https://api.tmdb.org/3",
		"https://api.tmdb.org/":         "https://api.tmdb.org/3",
		"https://api.tmdb.org/3":        "https://api.tmdb.org/3",
		"https://api.tmdb.org/3/":       "https://api.tmdb.org/3",
		"http://192.168.1.2:8080/tmdb":  "http://192.168.1.2:8080/tmdb",
		"https://api.themoviedb.org/3 ": "https://api.themoviedb.org/3",
	}
	for in, want := range cases {
		got, err := NormalizeTMDBBaseURL(in)
		if err != nil || got != want {
			t.Errorf("NormalizeTMDBBaseURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{
		"ftp://api.tmdb.org", "https://user:pass@api.tmdb.org",
		"https://api.tmdb.org/3?x=1", "https://api.tmdb.org:99999",
		"https://", "api tmdb.org",
	} {
		if _, err := NormalizeTMDBBaseURL(bad); err == nil {
			t.Errorf("NormalizeTMDBBaseURL(%q) should fail", bad)
		}
	}
}

func TestValidateAndRedactProxy(t *testing.T) {
	for in, want := range map[string]string{
		"":                                 "",
		"127.0.0.1:7890":                   "http://127.0.0.1:7890",
		"socks5://user:pass@10.0.0.2:1080": "socks5://user:pass@10.0.0.2:1080",
		"http://proxy.local:8080/":         "http://proxy.local:8080",
	} {
		got, err := ValidateProxyURL(in)
		if err != nil || got != want {
			t.Errorf("ValidateProxyURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"ftp://x:21", "http://x:8080/path", "http://x:99999", "http://"} {
		if _, err := ValidateProxyURL(bad); err == nil {
			t.Errorf("ValidateProxyURL(%q) should fail", bad)
		}
	}
	if got := RedactedProxy("socks5://user:secret@10.0.0.2:1080"); got != "socks5://10.0.0.2:1080" {
		t.Errorf("RedactedProxy = %q", got)
	}
}

// End-to-end: widget fetch goes through an HTTP proxy when configured.
func TestMediaFetchViaProxyAndCustomBase(t *testing.T) {
	var hits atomic.Int32
	upstream := mockTMDB(t, &hits, 0)
	defer upstream.Close()
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		// Absolute-form request URI proves proxying; forward to upstream.
		req, err := http.NewRequest(r.Method, upstream.URL+r.URL.Path+"?"+r.URL.RawQuery, nil)
		if err != nil {
			w.WriteHeader(502)
			return
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			w.WriteHeader(502)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		fmt.Fprint(w, `{"results":[{"id":101,"title":"热门电影","release_date":"2026-11-01","vote_average":8.2,"vote_count":900,"poster_path":"/m.jpg"}]}`)
	}))
	defer proxy.Close()

	deps := &Deps{
		Now:              func() time.Time { return time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local) },
		MediaSourceBases: noKeylessSources(),
		TMDBConfig: func() (TMDBConfig, error) {
			return TMDBConfig{Key: "k", BaseURL: upstream.URL, ProxyURL: proxy.URL}, nil
		},
	}
	w := mediaRecommendationsWidget()
	out, err := w.Fetch(context.Background(), deps, map[string]any{})
	if err != nil {
		t.Fatalf("fetch via proxy: %v", err)
	}
	md := out.(mediaData)
	if !md.Configured || len(md.Movies) == 0 {
		t.Fatalf("unexpected data: %+v", md)
	}
	if proxied.Load() == 0 {
		t.Error("requests did not go through the proxy")
	}
	if strings.Contains(fmt.Sprint(md), proxy.URL) {
		t.Error("proxy URL leaked into widget data")
	}
}

func TestNormalizeTMDBImageBaseURLAndPosterWhitelist(t *testing.T) {
	cases := map[string]string{
		"":                            "",
		"image.tmdb.org":              "https://image.tmdb.org/t/p",
		"https://image.tmdb.org":      "https://image.tmdb.org/t/p",
		"https://image.tmdb.org/t/p/": "https://image.tmdb.org/t/p",
		"http://192.168.1.2:8080/img": "http://192.168.1.2:8080/img",
	}
	for in, want := range cases {
		got, err := NormalizeTMDBImageBaseURL(in)
		if err != nil || got != want {
			t.Errorf("NormalizeTMDBImageBaseURL(%q) = %q err=%v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"ftp://image.tmdb.org", "https://user:pass@image.tmdb.org"} {
		if _, err := NormalizeTMDBImageBaseURL(bad); err == nil {
			t.Errorf("NormalizeTMDBImageBaseURL(%q) should fail", bad)
		}
	}
	if !ValidTMDBPosterPath("/9gk7adHYeDvHkCSEqAvQNLV5Uge.jpg") ||
		ValidTMDBPosterPath("/../x.jpg") || ValidTMDBPosterPath("/a/b.jpg") ||
		ValidTMDBPosterPath("x.jpg") || ValidTMDBPosterPath("/x.gif") {
		t.Error("poster path whitelist wrong")
	}
	if !ValidTMDBPosterSize("w342") || ValidTMDBPosterSize("w9999") {
		t.Error("poster size whitelist wrong")
	}
}
