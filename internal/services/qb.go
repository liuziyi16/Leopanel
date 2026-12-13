package services

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// qBittorrent torrent states, grouped for the active count.
var (
	qbDownloadingStates = map[string]bool{
		"downloading": true, "metaDL": true, "stalledDL": true,
		"queuedDL": true, "forcedDL": true, "checkingDL": true,
		"allocating": true,
	}
	qbSeedingStates = map[string]bool{
		"uploading": true, "stalledUP": true, "queuedUP": true,
		"forcedUP": true, "checkingUP": true,
	}
)

// qbClient is an authenticated qBittorrent Web API client: either an
// API Key header, or a username/password login session cookie.
type qbClient struct {
	c       *http.Client
	base    string
	headers map[string]string
}

func newQBClient(ctx context.Context, base string, auth Auth, cfg Config) (*qbClient, error) {
	headers := map[string]string{}
	var jar http.CookieJar
	if auth.APIKey != "" {
		headers["X-Api-Key"] = auth.APIKey
	} else {
		if auth.Username == "" || auth.Password == "" {
			return nil, fmt.Errorf("qBittorrent 需要 API Key 或账号密码")
		}
		jar = newJar()
		form := url.Values{"username": {auth.Username}, "password": {auth.Password}}
		// Login returns 200 "Ok." or 403 on bad credentials / IP ban;
		// the SID cookie lands in the jar for the following calls.
		err := doJSON(ctx, client(base, cfg.SkipTLSVerify, jar), http.MethodPost,
			base+"/api/v2/auth/login", map[string]string{"Referer": base},
			strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", nil)
		if err != nil {
			return nil, fmt.Errorf("qBittorrent 登录失败: %w", err)
		}
		headers["Referer"] = base
	}
	return &qbClient{c: client(base, cfg.SkipTLSVerify, jar), base: base, headers: headers}, nil
}

func (q *qbClient) get(ctx context.Context, path string, out any) error {
	return doJSON(ctx, q.c, http.MethodGet, q.base+path, q.headers, nil, "", out)
}

// getText reads a plain-text endpoint (app/version answers "v5.0.0").
func (q *qbClient) getText(ctx context.Context, path string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.base+path, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Leopanel/0.1")
	for k, v := range q.headers {
		req.Header.Set(k, v)
	}
	resp, err := q.c.Do(req)
	if err != nil {
		return "", friendlyNetError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return "", fmt.Errorf("上游返回 %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(body)), nil
}

// version is best-effort: a failed version probe never fails a fetch.
func (q *qbClient) version(ctx context.Context) string {
	v, err := q.getText(ctx, "/api/v2/app/version")
	if err != nil {
		return ""
	}
	return v
}

type qbTransfer struct {
	DlSpeed          int64  `json:"dl_info_speed"`
	UpSpeed          int64  `json:"up_info_speed"`
	DlData           int64  `json:"dl_info_data"`
	UpData           int64  `json:"up_info_data"`
	FreeSpace        *int64 `json:"free_space_on_disk"`
	ConnectionStatus string `json:"connection_status"`
	DHTNodes         int64  `json:"dht_nodes"`
}

func (t qbTransfer) freeSpace() int64 {
	if t.FreeSpace == nil {
		return -1
	}
	return *t.FreeSpace
}

// fetchQB reads transfer speeds/free space + torrent counts.
func fetchQB(ctx context.Context, base string, auth Auth, cfg Config) Result {
	q, err := newQBClient(ctx, base, auth, cfg)
	if err != nil {
		return offline(err)
	}
	var transfer qbTransfer
	if err := q.get(ctx, "/api/v2/transfer/info", &transfer); err != nil {
		return offline(err)
	}
	var torrents []struct {
		State string `json:"state"`
	}
	if err := q.get(ctx, "/api/v2/torrents/info", &torrents); err != nil {
		return offline(err)
	}
	active := 0
	for _, t := range torrents {
		if qbDownloadingStates[t.State] || qbSeedingStates[t.State] {
			active++
		}
	}
	return downloaderResult(DownloaderSummary{
		Kind:           TypeQB,
		Version:        q.version(ctx),
		DlSpeed:        transfer.DlSpeed,
		UpSpeed:        transfer.UpSpeed,
		ActiveTorrents: active,
		TotalTorrents:  len(torrents),
		FreeSpaceBytes: transfer.freeSpace(),
	})
}

type qbTorrent struct {
	Name       string  `json:"name"`
	State      string  `json:"state"`
	Progress   float64 `json:"progress"`
	DlSpeed    int64   `json:"dlspeed"`
	UpSpeed    int64   `json:"upspeed"`
	Size       int64   `json:"size"`
	AmountLeft int64   `json:"amount_left"`
	ETA        int64   `json:"eta"`
	Ratio      float64 `json:"ratio"`
	Category   string  `json:"category"`
	AddedOn    int64   `json:"added_on"`
}

// mapQBState converts a qB state to the stable detail enum. Paused
// (qB ≥5: stopped) complete torrents report "completed".
func mapQBState(state string, progress float64) string {
	switch state {
	case "downloading", "forcedDL", "metaDL", "allocating":
		return "downloading"
	case "uploading", "forcedUP":
		return "seeding"
	case "stalledDL", "stalledUP":
		return "stalled"
	case "queuedDL", "queuedUP":
		return "queued"
	case "checkingDL", "checkingUP", "checkingResumeData", "moving":
		return "checking"
	case "pausedDL", "pausedUP", "stoppedDL", "stoppedUP":
		if progress >= 1 {
			return "completed"
		}
		return "paused"
	case "error", "missingFiles":
		return "error"
	default:
		if progress >= 1 {
			return "completed"
		}
		return "downloading"
	}
}

func fetchQBDetail(ctx context.Context, base string, auth Auth, cfg Config) DownloaderDetail {
	q, err := newQBClient(ctx, base, auth, cfg)
	if err != nil {
		return offlineDetail(err)
	}
	var transfer qbTransfer
	if err := q.get(ctx, "/api/v2/transfer/info", &transfer); err != nil {
		return offlineDetail(err)
	}
	var torrents []qbTorrent
	if err := q.get(ctx, "/api/v2/torrents/info?sort=added_on&reverse=true", &torrents); err != nil {
		return offlineDetail(err)
	}
	detail := DownloaderDetail{
		Online:           true,
		Version:          q.version(ctx),
		DlSpeed:          transfer.DlSpeed,
		UpSpeed:          transfer.UpSpeed,
		TotalDownloaded:  transfer.DlData,
		TotalUploaded:    transfer.UpData,
		FreeSpaceBytes:   transfer.freeSpace(),
		ConnectionStatus: transfer.ConnectionStatus,
		DHT:              transfer.DHTNodes,
		Torrents:         make([]TorrentInfo, 0, len(torrents)),
	}
	for _, t := range torrents {
		eta := t.ETA
		if eta >= 8640000 { // qB's infinity sentinel
			eta = -1
		}
		progress := clampProgress(t.Progress)
		detail.Torrents = append(detail.Torrents, TorrentInfo{
			Name:       t.Name,
			State:      mapQBState(t.State, progress),
			Progress:   progress,
			DlSpeed:    t.DlSpeed,
			UpSpeed:    t.UpSpeed,
			SizeBytes:  t.Size,
			LeftBytes:  t.AmountLeft,
			ETASeconds: eta,
			Ratio:      t.Ratio,
			Category:   t.Category,
			AddedAt:    unixToRFC3339(t.AddedOn),
		})
	}
	return finishDetail(detail)
}
