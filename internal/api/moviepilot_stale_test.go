package api

import (
	"context"
	"strings"
	"testing"
	"time"
)

// After a successful fetch, MP going unreachable must serve the last
// good active+history payload stale instead of blanking the widget.
func TestMoviePilotWidgetStaleOnOutage(t *testing.T) {
	srv, h, cookie := newServiceTestServer(t, true)
	mock, mp := newMockMoviePilot(t, false)
	seedMoviePilotSubs(mock, mp.URL)
	mock.history = map[string][]map[string]any{
		"电影":  {{"id": 11, "name": "完成电影", "year": "2025", "type": "电影", "date": "2026-12-10 08:00:00"}},
		"电视剧": {{"id": 12, "name": "完成剧集", "year": "2024", "type": "电视剧", "date": "2026-12-12 08:00:00"}},
	}
	mock.historyN = map[string]int{"电影": 1, "电视剧": 1}
	configureMoviePilot(t, h, cookie, mp.URL)

	data, err := srv.moviePilotWidgetData(context.Background(), 0, "all")
	if err != nil {
		t.Fatal(err)
	}
	m := data.(map[string]any)
	if m["ok"] != true || len(m["items"].([]moviePilotItem)) == 0 {
		t.Fatalf("initial widget data: %v", m)
	}

	// MP dies; expire history TTL so it refetches and must go stale.
	mp.Close()
	srv.mpHistoryMu.Lock()
	srv.mpHistoryCache.at = time.Now().Add(-time.Hour)
	srv.mpHistoryMu.Unlock()

	data, err = srv.moviePilotWidgetData(context.Background(), 0, "all")
	if err != nil {
		t.Fatal(err)
	}
	m = data.(map[string]any)
	if m["ok"] != true || len(m["items"].([]moviePilotItem)) == 0 {
		t.Fatalf("stale active not served: %v", m)
	}
	if e, _ := m["error"].(string); !strings.Contains(e, "显示上次数据") {
		t.Fatalf("stale note missing: %v", m["error"])
	}
	hist := m["history"].(map[string]any)
	if len(hist["items"].([]moviePilotItem)) != 2 {
		t.Fatalf("stale history not served: %v", hist)
	}
}
