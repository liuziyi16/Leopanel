package services

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// qBittorrent torrent states, grouped for the four stat cells.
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

// fetchQB authenticates (API Key header, or username/password login for
// a session cookie) and reads transfer speeds + torrent counts.
func fetchQB(ctx context.Context, base string, auth Auth, cfg Config) Result {
	headers := map[string]string{}
	var jar http.CookieJar
	if auth.APIKey != "" {
		headers["X-Api-Key"] = auth.APIKey
	} else {
		if auth.Username == "" || auth.Password == "" {
			return offline(fmt.Errorf("qBittorrent 需要 API Key 或账号密码"))
		}
		jar = newJar()
		form := url.Values{"username": {auth.Username}, "password": {auth.Password}}
		// Login returns 200 "Ok." or 403 on bad credentials / IP ban;
		// the SID cookie lands in the jar for the following calls.
		err := doJSON(ctx, client(base, cfg.SkipTLSVerify, jar), http.MethodPost,
			base+"/api/v2/auth/login", map[string]string{"Referer": base},
			strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", nil)
		if err != nil {
			return offline(fmt.Errorf("qBittorrent 登录失败: %w", err))
		}
		headers["Referer"] = base
	}
	c := client(base, cfg.SkipTLSVerify, jar)

	var transfer struct {
		DlSpeed int64 `json:"dl_info_speed"`
		UpSpeed int64 `json:"up_info_speed"`
	}
	if err := doJSON(ctx, c, http.MethodGet, base+"/api/v2/transfer/info",
		headers, nil, "", &transfer); err != nil {
		return offline(err)
	}
	var torrents []struct {
		State string `json:"state"`
	}
	if err := doJSON(ctx, c, http.MethodGet, base+"/api/v2/torrents/info",
		headers, nil, "", &torrents); err != nil {
		return offline(err)
	}
	downloading, seeding := 0, 0
	for _, t := range torrents {
		switch {
		case qbDownloadingStates[t.State]:
			downloading++
		case qbSeedingStates[t.State]:
			seeding++
		}
	}
	return Result{
		Online: true,
		Stats: []Stat{
			{Label: "下载中", Value: fmt.Sprintf("%d", downloading)},
			{Label: "下载速率", Value: formatSpeed(transfer.DlSpeed)},
			{Label: "做种", Value: fmt.Sprintf("%d", seeding)},
			{Label: "上传速率", Value: formatSpeed(transfer.UpSpeed)},
		},
		Extra: map[string]any{},
	}
}
