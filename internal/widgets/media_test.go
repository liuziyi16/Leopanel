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

// mockTMDB records auth + query per discover call and returns one
// item per category (distinguished by path/genre filter).
func mockTMDB(t *testing.T, hits *atomic.Int32, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		q := r.URL.Query()
		if q.Get("language") != "zh-CN" {
			t.Errorf("language = %q", q.Get("language"))
		}
		switch {
		case r.URL.Path == "/3/discover/movie":
			if q.Get("vote_average.gte") == "" || q.Get("primary_release_date.gte") == "" {
				t.Errorf("movie query missing recency/rating floor: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"results":[{"id":101,"title":"热门电影","release_date":"2026-11-01",
				"vote_average":8.26,"vote_count":900,"poster_path":"/m.jpg"}]}`)
		case r.URL.Path == "/3/discover/tv" && strings.Contains(q.Get("with_genres"), "10764"):
			fmt.Fprint(w, `{"results":[{"id":303,"name":"热门综艺","first_air_date":"2026-10-01",
				"vote_average":7.5,"vote_count":120,"poster_path":"/v.jpg"}]}`)
		case r.URL.Path == "/3/discover/tv":
			if !strings.Contains(q.Get("without_genres"), "10764") {
				t.Errorf("tv query should exclude variety genres: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"results":[{"id":202,"name":"热门剧集","first_air_date":"2026-09-01",
				"vote_average":8.8,"vote_count":500,"poster_path":"/t.jpg"}]}`)
		default:
			t.Errorf("unexpected TMDB path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// noKeylessSources disables every keyless source so TMDB-focused
// tests never touch the real platforms.
func noKeylessSources() map[string]string {
	m := map[string]string{}
	for _, def := range mediaSourceDefs {
		m[def.id] = ""
	}
	return m
}

func mediaDeps(srv *httptest.Server, key string) *Deps {
	return &Deps{
		TMDBBaseURL:      srv.URL,
		TMDBKey:          func() (string, error) { return key, nil },
		MediaSourceBases: noKeylessSources(),
		Now:              func() time.Time { return time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local) },
	}
}

func TestMediaRecommendationsNoKey(t *testing.T) {
	var hits atomic.Int32
	srv := mockTMDB(t, &hits, 0)
	w := mediaRecommendationsWidget()
	data, err := w.Fetch(context.Background(), mediaDeps(srv, ""), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	md := data.(mediaData)
	// No TMDB key + keyless sources disabled: unconfigured, and the
	// note says domestic sources need no config / TMDB is optional.
	if md.Configured || !strings.Contains(md.Note, "TMDB") || len(md.Sources) != 0 {
		t.Errorf("no-key data = %+v, want configured=false + prompt", md)
	}
	if hits.Load() != 0 {
		t.Errorf("TMDB must not be called without a key, hits=%d", hits.Load())
	}
}

func TestMediaRecommendationsDailyCacheAndTabs(t *testing.T) {
	var hits atomic.Int32
	srv := mockTMDB(t, &hits, 0)
	w := mediaRecommendationsWidget()
	deps := mediaDeps(srv, "v3key123")
	params := map[string]any{"language": "zh-CN", "limit": int64(12)}

	data, err := w.Fetch(context.Background(), deps, params)
	if err != nil {
		t.Fatal(err)
	}
	md := data.(mediaData)
	if !md.Configured || len(md.Movies) != 1 || len(md.TV) != 1 || len(md.Variety) != 1 {
		t.Fatalf("data = %+v", md)
	}
	if md.Movies[0].Title != "热门电影" || md.Movies[0].Year != "2026" ||
		md.Movies[0].Rating != 8.3 ||
		md.Movies[0].PosterURL != "/api/media/poster?size=w342&path=%2Fm.jpg" ||
		md.Movies[0].URL != "https://www.themoviedb.org/movie/101" {
		t.Errorf("movie = %+v", md.Movies[0])
	}
	if md.Variety[0].Title != "热门综艺" || md.TV[0].Title != "热门剧集" {
		t.Errorf("tv/variety = %+v / %+v", md.TV, md.Variety)
	}
	// Sources: 聚合 first (mirrors top-level), then TMDB.
	if len(md.Sources) != 2 || md.Sources[0].ID != "aggregate" ||
		md.Sources[1].ID != "tmdb" || md.Movies[0].Source != "TMDB" {
		t.Errorf("sources = %+v", md.Sources)
	}
	if hits.Load() != 3 {
		t.Fatalf("hits = %d, want 3 discover calls", hits.Load())
	}

	// Same day + same config: daily cache, no new upstream calls.
	if _, err := w.Fetch(context.Background(), deps, params); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 3 {
		t.Errorf("daily cache miss: hits = %d", hits.Load())
	}

	// Key change busts the cache (new fingerprint).
	deps2 := mediaDeps(srv, "otherkey")
	if _, err := w.Fetch(context.Background(), deps2, params); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 6 {
		t.Errorf("key change should refetch: hits = %d", hits.Load())
	}
}

func TestMediaRecommendationsBearerTokenAndBadKey(t *testing.T) {
	var sawBearer atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer aaa.bbb.ccc" &&
			r.URL.Query().Get("api_key") == "" {
			sawBearer.Store(true)
		}
		fmt.Fprint(w, `{"results":[]}`)
	}))
	defer srv.Close()
	w := mediaRecommendationsWidget()
	if _, err := w.Fetch(context.Background(), mediaDeps(srv, "aaa.bbb.ccc"),
		map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if !sawBearer.Load() {
		t.Error("JWT key should use Authorization: Bearer, not api_key query")
	}

	var hits atomic.Int32
	bad := mockTMDB(t, &hits, http.StatusUnauthorized)
	w2 := mediaRecommendationsWidget()
	_, err := w2.Fetch(context.Background(), mediaDeps(bad, "wrong"),
		map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "TMDB") ||
		strings.Contains(err.Error(), "wrong") {
		t.Errorf("bad key err = %v, want TMDB message without the key", err)
	}
}

func TestMediaWidgetInCatalog(t *testing.T) {
	reg := DefaultRegistry()
	w, ok := reg.Get("media-recommendations")
	if !ok || w.DefaultSize != "2x2" || w.RefreshSec != 86400 {
		t.Errorf("catalog widget = %+v ok=%v", w, ok)
	}
}
