package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
)

// Transmission RPC client. Endpoint is <base>/transmission/rpc unless
// the configured base already ends with it. Auth is optional HTTP
// Basic (username+password both or neither, checked in RequireAuth).
// Every call may first need the 409 X-Transmission-Session-Id
// handshake: the daemon answers 409 with a session id header, and the
// request is retried once carrying it.
type trClient struct {
	c         *http.Client
	endpoint  string
	username  string
	password  string
	sessionID string
}

func transmissionEndpoint(base string) string {
	if strings.HasSuffix(base, "/transmission/rpc") {
		return base
	}
	return base + "/transmission/rpc"
}

func newTRClient(base string, auth Auth, cfg Config) *trClient {
	return &trClient{
		c:        client(base, cfg.SkipTLSVerify, nil),
		endpoint: transmissionEndpoint(base),
		username: auth.Username,
		password: auth.Password,
	}
}

// rpc performs one RPC method call and decodes arguments into out
// (out may be nil). The session-id handshake is retried once.
func (t *trClient) rpc(ctx context.Context, method string, arguments any, out any) error {
	payload := map[string]any{"method": method}
	if arguments != nil {
		payload["arguments"] = arguments
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost,
			t.endpoint, bytes.NewReader(raw))
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "Leopanel/0.1")
		req.Header.Set("Content-Type", "application/json")
		if t.username != "" {
			req.SetBasicAuth(t.username, t.password)
		}
		if t.sessionID != "" {
			req.Header.Set("X-Transmission-Session-Id", t.sessionID)
		}
		resp, err := t.c.Do(req)
		if err != nil {
			return friendlyNetError(err)
		}
		if resp.StatusCode == http.StatusConflict {
			// Session handshake: adopt the id and retry once.
			sid := resp.Header.Get("X-Transmission-Session-Id")
			io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			resp.Body.Close()
			if sid == "" || attempt == 1 {
				return fmt.Errorf("Transmission 会话握手失败（409）")
			}
			t.sessionID = sid
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
		resp.Body.Close()
		if err != nil {
			return err
		}
		switch {
		case resp.StatusCode == http.StatusUnauthorized ||
			resp.StatusCode == http.StatusForbidden:
			return fmt.Errorf("认证失败（上游返回 %d），请检查凭据", resp.StatusCode)
		case resp.StatusCode < 200 || resp.StatusCode >= 300:
			return fmt.Errorf("上游返回 %d", resp.StatusCode)
		}
		var envelope struct {
			Result    string          `json:"result"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil {
			return fmt.Errorf("上游响应不是合法 JSON")
		}
		if envelope.Result != "success" {
			return fmt.Errorf("Transmission RPC 失败: %s", envelope.Result)
		}
		if out != nil && len(envelope.Arguments) > 0 {
			if err := json.Unmarshal(envelope.Arguments, out); err != nil {
				return fmt.Errorf("上游响应不是合法 JSON")
			}
		}
		return nil
	}
	return fmt.Errorf("Transmission 会话握手失败（409）")
}

type trSessionStats struct {
	DownloadSpeed      int64 `json:"downloadSpeed"`
	UploadSpeed        int64 `json:"uploadSpeed"`
	ActiveTorrentCount int   `json:"activeTorrentCount"`
	TorrentCount       int   `json:"torrentCount"`
	Cumulative         struct {
		DownloadedBytes int64 `json:"downloadedBytes"`
		UploadedBytes   int64 `json:"uploadedBytes"`
	} `json:"cumulative-stats"`
}

type trSession struct {
	Version     string `json:"version"`
	DownloadDir string `json:"download-dir"`
	DHTEnabled  bool   `json:"dht-enabled"`
}

// sessionAndFreeSpace fetches version/download-dir and the free space
// of the download dir, both best-effort (-1 / "" when unavailable).
func (t *trClient) sessionAndFreeSpace(ctx context.Context) (trSession, int64) {
	var sess trSession
	if err := t.rpc(ctx, "session-get", nil, &sess); err != nil {
		return sess, -1
	}
	if sess.DownloadDir == "" {
		return sess, -1
	}
	var free struct {
		SizeBytes *int64 `json:"size-bytes"`
	}
	if err := t.rpc(ctx, "free-space",
		map[string]any{"path": sess.DownloadDir}, &free); err != nil ||
		free.SizeBytes == nil {
		return sess, -1
	}
	return sess, *free.SizeBytes
}

func fetchTransmission(ctx context.Context, base string, auth Auth, cfg Config) Result {
	t := newTRClient(base, auth, cfg)
	var stats trSessionStats
	if err := t.rpc(ctx, "session-stats", nil, &stats); err != nil {
		return offline(err)
	}
	sess, free := t.sessionAndFreeSpace(ctx)
	return downloaderResult(DownloaderSummary{
		Kind:           TypeTransmission,
		Version:        sess.Version,
		DlSpeed:        stats.DownloadSpeed,
		UpSpeed:        stats.UploadSpeed,
		ActiveTorrents: stats.ActiveTorrentCount,
		TotalTorrents:  stats.TorrentCount,
		FreeSpaceBytes: free,
	})
}

type trTorrent struct {
	Name          string   `json:"name"`
	Status        int      `json:"status"`
	PercentDone   float64  `json:"percentDone"`
	RateDownload  int64    `json:"rateDownload"`
	RateUpload    int64    `json:"rateUpload"`
	TotalSize     int64    `json:"totalSize"`
	LeftUntilDone int64    `json:"leftUntilDone"`
	ETA           int64    `json:"eta"`
	UploadRatio   float64  `json:"uploadRatio"`
	Labels        []string `json:"labels"`
	AddedDate     int64    `json:"addedDate"`
	Error         int      `json:"error"`
	IsStalled     bool     `json:"isStalled"`
}

// mapTRState converts a Transmission status code to the stable enum:
// 0 stopped, 1 queued-check, 2 checking, 3 queued-download,
// 4 downloading, 5 queued-seed, 6 seeding.
func mapTRState(t trTorrent) string {
	if t.Error != 0 {
		return "error"
	}
	switch t.Status {
	case 0:
		if t.PercentDone >= 1 {
			return "completed"
		}
		return "paused"
	case 1, 3, 5:
		return "queued"
	case 2:
		return "checking"
	case 4:
		if t.IsStalled {
			return "stalled"
		}
		return "downloading"
	case 6:
		if t.IsStalled {
			return "stalled"
		}
		return "seeding"
	default:
		if t.PercentDone >= 1 {
			return "completed"
		}
		return "downloading"
	}
}

func fetchTransmissionDetail(ctx context.Context, base string, auth Auth, cfg Config) DownloaderDetail {
	t := newTRClient(base, auth, cfg)
	var stats trSessionStats
	if err := t.rpc(ctx, "session-stats", nil, &stats); err != nil {
		return offlineDetail(err)
	}
	sess, free := t.sessionAndFreeSpace(ctx)
	var list struct {
		Torrents []trTorrent `json:"torrents"`
	}
	err := t.rpc(ctx, "torrent-get", map[string]any{
		"fields": []string{
			"name", "status", "percentDone", "rateDownload", "rateUpload",
			"totalSize", "leftUntilDone", "eta", "uploadRatio", "labels",
			"addedDate", "error", "isStalled",
		},
	}, &list)
	if err != nil {
		return offlineDetail(err)
	}
	sort.SliceStable(list.Torrents, func(i, j int) bool {
		return list.Torrents[i].AddedDate > list.Torrents[j].AddedDate
	})
	detail := DownloaderDetail{
		Online:          true,
		Version:         sess.Version,
		DlSpeed:         stats.DownloadSpeed,
		UpSpeed:         stats.UploadSpeed,
		TotalDownloaded: stats.Cumulative.DownloadedBytes,
		TotalUploaded:   stats.Cumulative.UploadedBytes,
		FreeSpaceBytes:  free,
		// Transmission exposes no connection status and only a DHT
		// enabled flag, not a node count.
		ConnectionStatus: "",
		DHT:              -1,
		Torrents:         make([]TorrentInfo, 0, len(list.Torrents)),
	}
	for _, tor := range list.Torrents {
		eta := tor.ETA
		if eta < 0 { // -1 unknown, -2 not applicable
			eta = -1
		}
		category := ""
		if len(tor.Labels) > 0 {
			category = tor.Labels[0]
		}
		detail.Torrents = append(detail.Torrents, TorrentInfo{
			Name:       tor.Name,
			State:      mapTRState(tor),
			Progress:   clampProgress(tor.PercentDone),
			DlSpeed:    tor.RateDownload,
			UpSpeed:    tor.RateUpload,
			SizeBytes:  tor.TotalSize,
			LeftBytes:  tor.LeftUntilDone,
			ETASeconds: eta,
			Ratio:      tor.UploadRatio,
			Category:   category,
			AddedAt:    unixToRFC3339(tor.AddedDate),
		})
	}
	return finishDetail(detail)
}
