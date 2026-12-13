package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// mockTransmission serves the RPC endpoint with the real 409 session
// handshake and optional Basic auth enforcement.
func mockTransmission(t *testing.T, wantUser, wantPass string, handshakes *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/transmission/rpc" {
			http.NotFound(w, r)
			return
		}
		if wantUser != "" {
			u, p, ok := r.BasicAuth()
			if !ok || u != wantUser || p != wantPass {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
		}
		if r.Header.Get("X-Transmission-Session-Id") != "sess-123" {
			handshakes.Add(1)
			w.Header().Set("X-Transmission-Session-Id", "sess-123")
			w.WriteHeader(http.StatusConflict)
			fmt.Fprint(w, "<h1>409: Conflict</h1>")
			return
		}
		var req struct {
			Method    string          `json:"method"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch req.Method {
		case "session-stats":
			fmt.Fprint(w, `{"result":"success","arguments":{
				"downloadSpeed":2097152,"uploadSpeed":1024,
				"activeTorrentCount":2,"torrentCount":4,
				"cumulative-stats":{"downloadedBytes":1000000,"uploadedBytes":500000}}}`)
		case "session-get":
			fmt.Fprint(w, `{"result":"success","arguments":{
				"version":"4.0.6","download-dir":"/downloads","dht-enabled":true}}`)
		case "free-space":
			if !strings.Contains(string(req.Arguments), "/downloads") {
				t.Errorf("free-space arguments = %s", req.Arguments)
			}
			fmt.Fprint(w, `{"result":"success","arguments":{
				"path":"/downloads","size-bytes":53687091200}}`)
		case "torrent-get":
			fmt.Fprint(w, `{"result":"success","arguments":{"torrents":[
				{"name":"done.iso","status":6,"percentDone":1,"rateDownload":0,
				 "rateUpload":2048,"totalSize":1000,"leftUntilDone":0,"eta":-2,
				 "uploadRatio":1.5,"labels":["linux"],"addedDate":1700000000,
				 "error":0,"isStalled":false},
				{"name":"half.mkv","status":4,"percentDone":0.5,"rateDownload":4096,
				 "rateUpload":0,"totalSize":2000,"leftUntilDone":1000,"eta":300,
				 "uploadRatio":0.1,"labels":[],"addedDate":1700001000,
				 "error":0,"isStalled":false},
				{"name":"stopped.zip","status":0,"percentDone":0.2,"rateDownload":0,
				 "rateUpload":0,"totalSize":500,"leftUntilDone":400,"eta":-1,
				 "uploadRatio":0,"addedDate":1700002000,"error":0,"isStalled":false},
				{"name":"broken","status":4,"percentDone":0.1,"rateDownload":0,
				 "rateUpload":0,"totalSize":100,"leftUntilDone":90,"eta":-1,
				 "uploadRatio":0,"addedDate":1700003000,"error":3,"isStalled":true}
			]}}`)
		default:
			fmt.Fprintf(w, `{"result":"method name not recognized"}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFetchTransmissionWithHandshakeAndAuth(t *testing.T) {
	var handshakes atomic.Int32
	srv := mockTransmission(t, "truser", "trpass", &handshakes)

	res := Fetch(context.Background(), TypeTransmission, srv.URL,
		Auth{Username: "truser", Password: "trpass"}, Config{})
	if !res.Online {
		t.Fatalf("expected online, got %q", res.Error)
	}
	if handshakes.Load() != 1 {
		t.Errorf("handshakes = %d, want exactly 1 per client", handshakes.Load())
	}
	want := []Stat{
		{Label: "下载速度", Value: "2.0 MB/s"},
		{Label: "上传速度", Value: "1.0 KB/s"},
		{Label: "活动种子", Value: "2"},
		{Label: "可用空间", Value: "50.0 GB"},
	}
	for i := range want {
		if res.Stats[i] != want[i] {
			t.Errorf("stat[%d] = %+v, want %+v", i, res.Stats[i], want[i])
		}
	}
	sum, ok := res.Extra["downloader"].(DownloaderSummary)
	if !ok || sum.Kind != "transmission" || sum.Version != "4.0.6" ||
		sum.ActiveTorrents != 2 || sum.TotalTorrents != 4 ||
		sum.FreeSpaceBytes != 53687091200 {
		t.Errorf("summary = %+v", res.Extra["downloader"])
	}

	bad := Fetch(context.Background(), TypeTransmission, srv.URL,
		Auth{Username: "truser", Password: "wrong"}, Config{})
	if bad.Online || !strings.Contains(bad.Error, "认证失败") {
		t.Errorf("bad password: %+v", bad)
	}
}

func TestFetchTransmissionNoAuthAndEndpointSuffix(t *testing.T) {
	var handshakes atomic.Int32
	srv := mockTransmission(t, "", "", &handshakes)
	// No credentials at all is valid; base already ending in
	// /transmission/rpc must not be doubled.
	res := Fetch(context.Background(), TypeTransmission,
		srv.URL+"/transmission/rpc", Auth{}, Config{})
	if !res.Online {
		t.Fatalf("no-auth fetch: %q", res.Error)
	}
	if err := RequireAuth(TypeTransmission, Auth{}); err != nil {
		t.Errorf("empty auth should pass: %v", err)
	}
	if err := RequireAuth(TypeTransmission, Auth{Username: "u"}); err == nil {
		t.Error("username without password should fail")
	}
	if err := RequireAuth(TypeTransmission, Auth{Password: "p"}); err == nil {
		t.Error("password without username should fail")
	}
	if !ValidType(TypeTransmission) || !IsDownloaderType(TypeTransmission) {
		t.Error("transmission must be a valid downloader type")
	}
}

func TestTransmissionDetail(t *testing.T) {
	var handshakes atomic.Int32
	srv := mockTransmission(t, "", "", &handshakes)
	d := FetchDownloaderDetail(context.Background(), TypeTransmission, srv.URL, Auth{}, Config{})
	if !d.Online {
		t.Fatalf("detail offline: %q", d.Error)
	}
	if d.Version != "4.0.6" || d.DlSpeed != 2097152 || d.UpSpeed != 1024 ||
		d.TotalDownloaded != 1000000 || d.TotalUploaded != 500000 ||
		d.FreeSpaceBytes != 53687091200 || d.DHT != -1 || d.ConnectionStatus != "" {
		t.Errorf("detail head = %+v", d)
	}
	if d.Counts != (DownloaderCounts{Total: 4, Unfinished: 3, Completed: 1, Paused: 1, Error: 1}) {
		t.Errorf("counts = %+v", d.Counts)
	}
	// Sorted by addedDate desc: broken, stopped.zip, half.mkv, done.iso.
	states := []string{}
	for _, tor := range d.Torrents {
		states = append(states, tor.Name+":"+tor.State)
	}
	want := "broken:error,stopped.zip:paused,half.mkv:downloading,done.iso:seeding"
	if strings.Join(states, ",") != want {
		t.Errorf("torrents = %v, want %s", states, want)
	}
	done := d.Torrents[3]
	if done.Category != "linux" || done.ETASeconds != -1 || done.Ratio != 1.5 ||
		done.AddedAt != "2023-11-14T22:13:20Z" {
		t.Errorf("done torrent = %+v", done)
	}
}

func TestQBDetail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "key42" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v2/transfer/info":
			fmt.Fprint(w, `{"dl_info_speed":100,"up_info_speed":200,
				"dl_info_data":12345,"up_info_data":6789,
				"free_space_on_disk":999,"connection_status":"connected",
				"dht_nodes":321}`)
		case "/api/v2/torrents/info":
			fmt.Fprint(w, `[
				{"name":"a","state":"downloading","progress":0.25,"dlspeed":10,
				 "upspeed":1,"size":400,"amount_left":300,"eta":30,"ratio":0.5,
				 "category":"movies","added_on":1700000000},
				{"name":"b","state":"pausedUP","progress":1,"dlspeed":0,"upspeed":0,
				 "size":100,"amount_left":0,"eta":8640000,"ratio":2,
				 "category":"","added_on":1700000100},
				{"name":"c","state":"stalledDL","progress":0.9,"dlspeed":0,
				 "upspeed":0,"size":100,"amount_left":10,"eta":8640000,"ratio":0,
				 "category":"","added_on":1700000200},
				{"name":"d","state":"error","progress":0,"dlspeed":0,"upspeed":0,
				 "size":100,"amount_left":100,"eta":8640000,"ratio":0,
				 "category":"","added_on":1700000300},
				{"name":"e","state":"queuedDL","progress":0,"dlspeed":0,"upspeed":0,
				 "size":100,"amount_left":100,"eta":8640000,"ratio":0,
				 "category":"","added_on":1700000400}
			]`)
		case "/api/v2/app/version":
			fmt.Fprint(w, "v5.0.4")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	d := FetchDownloaderDetail(context.Background(), TypeQB, srv.URL, Auth{APIKey: "key42"}, Config{})
	if !d.Online {
		t.Fatalf("detail offline: %q", d.Error)
	}
	if d.Version != "v5.0.4" || d.TotalDownloaded != 12345 ||
		d.TotalUploaded != 6789 || d.FreeSpaceBytes != 999 ||
		d.ConnectionStatus != "connected" || d.DHT != 321 {
		t.Errorf("detail head = %+v", d)
	}
	if d.Counts != (DownloaderCounts{Total: 5, Unfinished: 4, Completed: 1, Paused: 0, Error: 1}) {
		t.Errorf("counts = %+v", d.Counts)
	}
	states := map[string]string{}
	for _, tor := range d.Torrents {
		states[tor.Name] = tor.State
	}
	want := map[string]string{
		"a": "downloading", "b": "completed", "c": "stalled",
		"d": "error", "e": "queued",
	}
	for name, state := range want {
		if states[name] != state {
			t.Errorf("torrent %s state = %q, want %q", name, states[name], state)
		}
	}
	if d.Torrents[1].ETASeconds != -1 {
		t.Errorf("eta sentinel not mapped: %+v", d.Torrents[1])
	}

	// Non-downloader type is an offline detail, not a panic.
	off := FetchDownloaderDetail(context.Background(), TypeHA, srv.URL, Auth{}, Config{})
	if off.Online || off.Error == "" || off.Torrents == nil {
		t.Errorf("ha detail = %+v", off)
	}
}
