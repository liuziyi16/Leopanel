package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
	"github.com/liuziyi16/leopanel/internal/widgets"
)

func TestContainersCache(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := New(st, nil, "/nonexistent/docker.sock")
	if err := st.CreateSession("test-session", time.Hour); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	srv.nowFunc = func() time.Time { return now }
	var hits atomic.Int32
	var fail atomic.Bool
	srv.containersFetch = func(ctx context.Context, socket string) ([]widgets.Container, error) {
		hits.Add(1)
		if fail.Load() {
			return nil, errors.New("docker.sock 不可用")
		}
		return []widgets.Container{{Name: "nocodb", State: "running"}}, nil
	}
	h := srv.Handler()
	cookie := &http.Cookie{Name: sessionCookie, Value: "test-session"}
	get := func() (int, string) {
		req := httptest.NewRequest(http.MethodGet, "/api/containers", nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}

	code, body := get()
	if code != 200 || !strings.Contains(body, `"available":true`) ||
		!strings.Contains(body, "nocodb") {
		t.Fatalf("first: %d %s", code, body)
	}
	now = now.Add(4 * time.Second) // within 5s TTL
	get()
	if hits.Load() != 1 {
		t.Fatalf("hits = %d, want 1 (cached)", hits.Load())
	}
	now = now.Add(2 * time.Second) // past TTL: stale now, refresh behind
	code, body = get()
	if code != 200 || !strings.Contains(body, `"stale":true`) ||
		!strings.Contains(body, "nocodb") {
		t.Fatalf("stale response: %d %s", code, body)
	}
	waitFlightDone(t, srv)
	if hits.Load() != 2 {
		t.Fatalf("hits = %d, want 2 after TTL refresh", hits.Load())
	}
	// A failed refresh keeps serving the last success as stale
	// (never flips to available:false), throttled for 2s.
	fail.Store(true)
	now = now.Add(6 * time.Second)
	get() // triggers the failing refresh
	waitFlightDone(t, srv)
	code, body = get()
	if code != 200 || !strings.Contains(body, `"available":true`) ||
		!strings.Contains(body, `"stale":true`) ||
		!strings.Contains(body, "refreshError") {
		t.Fatalf("stale-on-error response: %d %s", code, body)
	}
	if hits.Load() != 3 {
		t.Fatalf("hits = %d, want 3 (refresh throttled)", hits.Load())
	}
	now = now.Add(3 * time.Second)
	get()
	waitFlightDone(t, srv)
	if hits.Load() != 4 {
		t.Fatalf("hits = %d, want 4 after error TTL", hits.Load())
	}
}

func TestDownloaderDetailEndpoint(t *testing.T) {
	_, h, cookie := newServiceTestServer(t, true)

	// Transmission mock with 409 handshake.
	tr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "u1" || p != "p1-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("X-Transmission-Session-Id") != "s1" {
			w.Header().Set("X-Transmission-Session-Id", "s1")
			w.WriteHeader(http.StatusConflict)
			return
		}
		var req struct {
			Method string `json:"method"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "session-stats":
			fmt.Fprint(w, `{"result":"success","arguments":{"downloadSpeed":10,
				"uploadSpeed":20,"activeTorrentCount":1,"torrentCount":1,
				"cumulative-stats":{"downloadedBytes":100,"uploadedBytes":50}}}`)
		case "session-get":
			fmt.Fprint(w, `{"result":"success","arguments":{"version":"4.0.6",
				"download-dir":"/dl","dht-enabled":true}}`)
		case "free-space":
			fmt.Fprint(w, `{"result":"success","arguments":{"path":"/dl","size-bytes":1234}}`)
		case "torrent-get":
			fmt.Fprint(w, `{"result":"success","arguments":{"torrents":[
				{"name":"x.iso","status":4,"percentDone":0.5,"rateDownload":10,
				 "rateUpload":0,"totalSize":200,"leftUntilDone":100,"eta":10,
				 "uploadRatio":0,"addedDate":1700000000,"error":0,"isStalled":false}]}}`)
		}
	}))
	defer tr.Close()

	code, resp := doServiceReq(t, h, cookie, "POST", "/api/services",
		fmt.Sprintf(`{"type":"transmission","name":"TR","url":%q,
			"auth":{"username":"u1","password":"p1-secret"}}`, tr.URL))
	if code != 200 || strings.Contains(resp, "p1-secret") {
		t.Fatalf("create transmission: %d %s", code, resp)
	}
	var created integrationView
	if err := json.Unmarshal([]byte(resp), &created); err != nil {
		t.Fatal(err)
	}

	code, resp = doServiceReq(t, h, cookie, "GET",
		fmt.Sprintf("/api/services/%d/downloader", created.ID), "")
	if code != 200 || strings.Contains(resp, "p1-secret") {
		t.Fatalf("detail: %d %s", code, resp)
	}
	var detail struct {
		ID             int64  `json:"id"`
		Type           string `json:"type"`
		Name           string `json:"name"`
		Online         bool   `json:"online"`
		Version        string `json:"version"`
		UpdatedAt      string `json:"updatedAt"`
		FreeSpaceBytes int64  `json:"freeSpaceBytes"`
		Counts         struct {
			Total      int `json:"total"`
			Unfinished int `json:"unfinished"`
		} `json:"counts"`
		Torrents []struct {
			Name     string  `json:"name"`
			State    string  `json:"state"`
			Progress float64 `json:"progress"`
		} `json:"torrents"`
	}
	if err := json.Unmarshal([]byte(resp), &detail); err != nil {
		t.Fatal(err)
	}
	if !detail.Online || detail.Type != "transmission" || detail.Name != "TR" ||
		detail.Version != "4.0.6" || detail.UpdatedAt == "" ||
		detail.FreeSpaceBytes != 1234 || detail.Counts.Total != 1 ||
		detail.Counts.Unfinished != 1 || len(detail.Torrents) != 1 ||
		detail.Torrents[0].State != "downloading" {
		t.Fatalf("detail = %s", resp)
	}

	// Half credentials rejected at create; unknown type message lists
	// transmission.
	code, resp = doServiceReq(t, h, cookie, "POST", "/api/services",
		fmt.Sprintf(`{"type":"transmission","name":"TR2","url":%q,
			"auth":{"username":"only-user"}}`, tr.URL))
	if code != 400 {
		t.Fatalf("half creds want 400, got %d %s", code, resp)
	}
	code, resp = doServiceReq(t, h, cookie, "POST", "/api/services",
		`{"type":"aria2","name":"X","url":"http://127.0.0.1:6800","auth":{}}`)
	if code != 400 || !strings.Contains(resp, "transmission") {
		t.Fatalf("bad type: %d %s", code, resp)
	}

	// Non-downloader integration -> 400.
	ha := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[]`)
	}))
	defer ha.Close()
	code, resp = doServiceReq(t, h, cookie, "POST", "/api/services",
		fmt.Sprintf(`{"type":"ha","name":"HA","url":%q,"auth":{"token":"t"}}`, ha.URL))
	if code != 200 {
		t.Fatalf("create ha: %d %s", code, resp)
	}
	json.Unmarshal([]byte(resp), &created)
	code, _ = doServiceReq(t, h, cookie, "GET",
		fmt.Sprintf("/api/services/%d/downloader", created.ID), "")
	if code != 400 {
		t.Fatalf("ha downloader want 400, got %d", code)
	}
	// Missing integration -> 404.
	code, _ = doServiceReq(t, h, cookie, "GET", "/api/services/9999/downloader", "")
	if code != 404 {
		t.Fatalf("missing want 404, got %d", code)
	}
}
