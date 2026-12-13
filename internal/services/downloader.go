package services

import (
	"context"
	"fmt"
	"time"
)

// Downloader summary/detail shared by qBittorrent and Transmission.
//
// Summary rides in Result.Extra["downloader"] on the status cards;
// Detail backs GET /api/services/{id}/downloader. Torrent State is a
// stable enum the frontend maps to labels:
// downloading|seeding|paused|queued|checking|stalled|error|completed.

// DownloaderSummary is the Extra["downloader"] payload. FreeSpaceBytes
// is -1 when the upstream does not report it.
type DownloaderSummary struct {
	Kind           string `json:"kind"` // qb | transmission
	Version        string `json:"version"`
	DlSpeed        int64  `json:"dlSpeed"`
	UpSpeed        int64  `json:"upSpeed"`
	ActiveTorrents int    `json:"activeTorrents"`
	TotalTorrents  int    `json:"totalTorrents"`
	FreeSpaceBytes int64  `json:"freeSpaceBytes"`
}

// downloaderResult builds the status-card Result (4 stat cells +
// summary extra) from a summary.
func downloaderResult(sum DownloaderSummary) Result {
	return Result{
		Online: true,
		Stats: []Stat{
			{Label: "下载速度", Value: formatSpeed(sum.DlSpeed)},
			{Label: "上传速度", Value: formatSpeed(sum.UpSpeed)},
			{Label: "活动种子", Value: fmt.Sprintf("%d", sum.ActiveTorrents)},
			{Label: "可用空间", Value: formatBytes(sum.FreeSpaceBytes)},
		},
		Extra: map[string]any{"downloader": sum},
	}
}

// TorrentInfo is one torrent row of the detail payload. Progress is
// 0..1; ETASeconds is -1 when unknown/infinite; AddedAt is RFC3339
// ("" when unknown).
type TorrentInfo struct {
	Name       string  `json:"name"`
	State      string  `json:"state"`
	Progress   float64 `json:"progress"`
	DlSpeed    int64   `json:"dlSpeed"`
	UpSpeed    int64   `json:"upSpeed"`
	SizeBytes  int64   `json:"sizeBytes"`
	LeftBytes  int64   `json:"leftBytes"`
	ETASeconds int64   `json:"etaSeconds"`
	Ratio      float64 `json:"ratio"`
	Category   string  `json:"category"`
	AddedAt    string  `json:"addedAt"`
}

// DownloaderCounts tallies the full torrent list (before the 500-row
// cap): Completed counts progress>=1, Paused only unfinished paused,
// Error by mapped state.
type DownloaderCounts struct {
	Total      int `json:"total"`
	Unfinished int `json:"unfinished"`
	Completed  int `json:"completed"`
	Paused     int `json:"paused"`
	Error      int `json:"error"`
}

// DownloaderDetail is the GET /api/services/{id}/downloader payload.
// ID/Type/Name/UpdatedAt are filled by the API handler. DHT is the
// DHT node count for qBittorrent and -1 (unknown) for Transmission,
// which only exposes an enabled flag. ConnectionStatus is qB's
// transfer/info value ("connected"/"firewalled"/"disconnected") and
// "" for Transmission. FreeSpaceBytes is -1 when unknown.
type DownloaderDetail struct {
	ID               int64            `json:"id"`
	Type             string           `json:"type"`
	Name             string           `json:"name"`
	Online           bool             `json:"online"`
	Error            string           `json:"error"`
	Version          string           `json:"version"`
	UpdatedAt        string           `json:"updatedAt"`
	DlSpeed          int64            `json:"dlSpeed"`
	UpSpeed          int64            `json:"upSpeed"`
	TotalDownloaded  int64            `json:"totalDownloaded"`
	TotalUploaded    int64            `json:"totalUploaded"`
	FreeSpaceBytes   int64            `json:"freeSpaceBytes"`
	ConnectionStatus string           `json:"connectionStatus"`
	DHT              int64            `json:"dht"`
	Counts           DownloaderCounts `json:"counts"`
	Torrents         []TorrentInfo    `json:"torrents"`
}

const maxDetailTorrents = 500

func offlineDetail(err error) DownloaderDetail {
	return DownloaderDetail{
		Online: false, Error: err.Error(),
		FreeSpaceBytes: -1, DHT: -1, Torrents: []TorrentInfo{},
	}
}

// finishDetail computes counts over the full list and caps rows.
func finishDetail(d DownloaderDetail) DownloaderDetail {
	d.Counts = DownloaderCounts{Total: len(d.Torrents)}
	for _, t := range d.Torrents {
		if t.Progress >= 1 {
			d.Counts.Completed++
		} else {
			d.Counts.Unfinished++
			if t.State == "paused" {
				d.Counts.Paused++
			}
		}
		if t.State == "error" {
			d.Counts.Error++
		}
	}
	if len(d.Torrents) > maxDetailTorrents {
		d.Torrents = d.Torrents[:maxDetailTorrents]
	}
	if d.Torrents == nil {
		d.Torrents = []TorrentInfo{}
	}
	return d
}

// FetchDownloaderDetail dispatches to the per-type detail adapter.
// Like Fetch it never returns an error: failures are Online=false.
func FetchDownloaderDetail(ctx context.Context, typ, baseURL string, auth Auth, cfg Config) DownloaderDetail {
	base, err := ValidateBaseURL(baseURL)
	if err != nil {
		return offlineDetail(err)
	}
	switch typ {
	case TypeQB:
		return fetchQBDetail(ctx, base, auth, cfg)
	case TypeTransmission:
		return fetchTransmissionDetail(ctx, base, auth, cfg)
	default:
		return offlineDetail(fmt.Errorf("类型 %q 不是下载器", typ))
	}
}

func unixToRFC3339(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return time.Unix(sec, 0).UTC().Format(time.RFC3339)
}

func clampProgress(p float64) float64 {
	if p < 0 {
		return 0
	}
	if p > 1 {
		return 1
	}
	return p
}
