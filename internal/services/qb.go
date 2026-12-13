package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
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

// qbSession is a cached login session for one (base, username,
// password) triple. qBittorrent bans the client IP after repeated
// failed logins, and the status poller runs every 30s — logging in
// on every fetch both wastes that budget and, with a wrong password,
// gets the panel banned. So the SID cookie jar is cached and reused,
// re-login happens only after a 403 from an API call, and login
// failures are negative-cached with exponential backoff.
type qbSession struct {
	mu        sync.Mutex
	jar       http.CookieJar
	gen       int // bumped on every successful (re)login
	failUntil time.Time
	failCount int
	failErr   error
}

var (
	qbSessionsMu sync.Mutex
	qbSessions   = map[string]*qbSession{}
)

func qbSessionFor(base string, auth Auth, skipTLS bool) *qbSession {
	sum := sha256.Sum256([]byte(base + "|" + auth.Username + "|" + auth.Password))
	key := hex.EncodeToString(sum[:])
	if skipTLS {
		key += "|insecure"
	}
	qbSessionsMu.Lock()
	defer qbSessionsMu.Unlock()
	if sess, ok := qbSessions[key]; ok {
		return sess
	}
	if len(qbSessions) >= 32 {
		// Bound the map (credential rotations leave stale entries).
		qbSessions = map[string]*qbSession{}
	}
	sess := &qbSession{}
	qbSessions[key] = sess
	return sess
}

// loginLocked performs the login POST. Caller holds sess.mu. qB
// answers 200 "Ok." on success and 200 "Fails." (or 403 when the IP
// is already banned) on bad credentials — the body must be checked,
// a 200 alone does not mean the SID cookie is valid.
func (sess *qbSession) loginLocked(ctx context.Context, base string, auth Auth, cfg Config) error {
	if now := time.Now(); now.Before(sess.failUntil) && sess.failErr != nil {
		return sess.failErr // negative cache: do not hammer / get banned
	}
	jar := newJar()
	form := url.Values{"username": {auth.Username}, "password": {auth.Password}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		base+"/api/v2/auth/login", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Leopanel/0.1")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", base)
	resp, err := client(base, cfg.SkipTLSVerify, jar).Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err() // caller cancelled: not a credential failure
		}
		return sess.recordFailure(friendlyNetError(err), false)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	text := strings.TrimSpace(string(body))
	if resp.StatusCode == http.StatusForbidden || strings.EqualFold(text, "Fails.") {
		return sess.recordFailure(
			fmt.Errorf("认证失败（qBittorrent 拒绝登录，可能凭据错误或 IP 已被临时封禁）"), true)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return sess.recordFailure(fmt.Errorf("上游返回 %d", resp.StatusCode), false)
	}
	if text != "" && !strings.EqualFold(text, "Ok.") {
		return sess.recordFailure(
			fmt.Errorf("qBittorrent 登录响应异常: %q", text), true)
	}
	sess.jar = jar
	sess.gen++
	sess.failCount = 0
	sess.failUntil = time.Time{}
	sess.failErr = nil
	return nil
}

// recordFailure negative-caches a login failure with backoff:
// auth failures back off harder (30s doubling to 10min — every extra
// attempt risks an IP ban), transient ones briefly (10s doubling to
// 1min). Context cancellation is not recorded: the caller went away,
// the credentials may be fine.
func (sess *qbSession) recordFailure(err error, authFailure bool) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	sess.failCount++
	backoff := 10 * time.Second
	maxBackoff := time.Minute
	if authFailure {
		backoff = 30 * time.Second
		maxBackoff = 10 * time.Minute
	}
	for i := 1; i < sess.failCount && backoff < maxBackoff; i++ {
		backoff *= 2
	}
	if backoff > maxBackoff {
		backoff = maxBackoff
	}
	sess.failUntil = time.Now().Add(backoff)
	sess.failErr = err
	return err
}

// ensureJar returns a jar with a live session, logging in only when
// there is none yet. gen identifies the login generation used.
func (sess *qbSession) ensureJar(ctx context.Context, base string, auth Auth, cfg Config) (http.CookieJar, int, error) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.jar == nil {
		if err := sess.loginLocked(ctx, base, auth, cfg); err != nil {
			return nil, 0, err
		}
	}
	return sess.jar, sess.gen, nil
}

// relogin forces a fresh login after a 403, unless another goroutine
// already refreshed the session past gen (then just reuse theirs).
func (sess *qbSession) relogin(ctx context.Context, base string, auth Auth, cfg Config, gen int) (http.CookieJar, int, error) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.gen != gen && sess.jar != nil {
		return sess.jar, sess.gen, nil
	}
	sess.jar = nil
	if err := sess.loginLocked(ctx, base, auth, cfg); err != nil {
		return nil, 0, err
	}
	return sess.jar, sess.gen, nil
}

// qbClient is an authenticated qBittorrent Web API client: either an
// API Key header, or a username/password login session cookie.
type qbClient struct {
	base    string
	headers map[string]string
	cfg     Config
	auth    Auth
	session *qbSession // nil in API-key mode
}

func newQBClient(ctx context.Context, base string, auth Auth, cfg Config) (*qbClient, error) {
	if auth.APIKey != "" {
		return &qbClient{base: base, cfg: cfg, auth: auth,
			headers: map[string]string{"X-Api-Key": auth.APIKey}}, nil
	}
	if auth.Username == "" || auth.Password == "" {
		return nil, fmt.Errorf("qBittorrent 需要 API Key 或账号密码")
	}
	sess := qbSessionFor(base, auth, cfg.SkipTLSVerify)
	if _, _, err := sess.ensureJar(ctx, base, auth, cfg); err != nil {
		return nil, fmt.Errorf("qBittorrent 登录失败: %w", err)
	}
	return &qbClient{base: base, cfg: cfg, auth: auth, session: sess,
		headers: map[string]string{"Referer": base}}, nil
}

// do runs one API call, re-logging in once and retrying when the
// cached session turns out to be expired (403).
func (q *qbClient) do(ctx context.Context, call func(c *http.Client) error) error {
	if q.session == nil {
		return call(client(q.base, q.cfg.SkipTLSVerify, nil))
	}
	jar, gen, err := q.session.ensureJar(ctx, q.base, q.auth, q.cfg)
	if err != nil {
		return fmt.Errorf("qBittorrent 登录失败: %w", err)
	}
	err = call(client(q.base, q.cfg.SkipTLSVerify, jar))
	if statusCodeOf(err) != http.StatusForbidden {
		return err
	}
	jar, _, err = q.session.relogin(ctx, q.base, q.auth, q.cfg, gen)
	if err != nil {
		return fmt.Errorf("qBittorrent 登录失败: %w", err)
	}
	return call(client(q.base, q.cfg.SkipTLSVerify, jar))
}

func (q *qbClient) get(ctx context.Context, path string, out any) error {
	return q.do(ctx, func(c *http.Client) error {
		return doJSON(ctx, c, http.MethodGet, q.base+path, q.headers, nil, "", out)
	})
}

// getText reads a plain-text endpoint (app/version answers "v5.0.0").
func (q *qbClient) getText(ctx context.Context, path string) (string, error) {
	var out string
	err := q.do(ctx, func(c *http.Client) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.base+path, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "Leopanel/0.1")
		for k, v := range q.headers {
			req.Header.Set(k, v)
		}
		resp, err := c.Do(req)
		if err != nil {
			return friendlyNetError(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			return &httpStatusError{Code: resp.StatusCode,
				Msg: fmt.Sprintf("上游返回 %d", resp.StatusCode)}
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if err != nil {
			return err
		}
		out = strings.TrimSpace(string(body))
		return nil
	})
	return out, err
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
