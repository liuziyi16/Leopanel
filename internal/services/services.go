// Package services proxies third-party home services (Home Assistant,
// qBittorrent, Emby) and the magpie usage API. The browser never talks
// to them directly: credentials stay server-side, requests only go to
// the user-configured base URL (scheme checked, redirects capped at 3
// and never cross-host), and every fetch times out after 5s.
package services

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"
)

const (
	TypeHA           = "ha"
	TypeQB           = "qb"
	TypeEmby         = "emby"
	TypeTransmission = "transmission"

	MaxIntegrations = 8
	MaxHAEntities   = 16

	fetchTimeout = 5 * time.Second
	maxRedirects = 3
	maxBodyBytes = 4 << 20
)

// Auth is the decrypted credential set for one integration. Which fields
// apply depends on type: HA uses Token, Emby uses APIKey, qB uses either
// APIKey or Username+Password. It is stored as one encrypted JSON blob
// and never returned to clients.
type Auth struct {
	Token    string `json:"token,omitempty"`
	APIKey   string `json:"apiKey,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

// UnmarshalJSON also accepts api_key / key spellings from the frontend.
func (a *Auth) UnmarshalJSON(data []byte) error {
	var raw map[string]string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	a.Token = strings.TrimSpace(raw["token"])
	a.APIKey = strings.TrimSpace(firstNonEmpty(raw["apiKey"], raw["api_key"], raw["key"]))
	a.Username = strings.TrimSpace(raw["username"])
	a.Password = raw["password"] // passwords may legitimately contain spaces
	return nil
}

// Empty reports whether no credential field is set.
func (a Auth) Empty() bool {
	return a.Token == "" && a.APIKey == "" && a.Username == "" && a.Password == ""
}

// Merge overlays non-empty fields of next onto a (edit form: blank = keep).
func (a Auth) Merge(next Auth) Auth {
	if next.Token != "" {
		a.Token = next.Token
	}
	if next.APIKey != "" {
		a.APIKey = next.APIKey
	}
	if next.Username != "" {
		a.Username = next.Username
	}
	if next.Password != "" {
		a.Password = next.Password
	}
	return a
}

// EntityConfig is one HA entity shown on a card.
type EntityConfig struct {
	EntityID string `json:"entityId"`
	Label    string `json:"label,omitempty"`
	Unit     string `json:"unit,omitempty"`
}

// Config is the non-secret per-integration configuration.
type Config struct {
	Entities       []EntityConfig `json:"entities,omitempty"`       // HA
	SkipTLSVerify  bool           `json:"skipTlsVerify,omitempty"`  // qB (self-signed)
	ShowNowPlaying *bool          `json:"showNowPlaying,omitempty"` // Emby, default true
}

// Stat is one cell of a service card (value above, label below).
type Stat struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// NowPlaying is one active Emby playback session. Progress is 0..1.
type NowPlaying struct {
	User     string  `json:"user"`
	Title    string  `json:"title"`
	Progress float64 `json:"progress"`
	Paused   bool    `json:"-"`
	ItemID   string  `json:"-"`
}

// Result is the outcome of one status fetch. On failure Online=false
// and Error explains why; Stats/Extra are empty but non-nil.
type Result struct {
	Online bool
	Error  string
	Stats  []Stat
	Extra  map[string]any
}

func offline(err error) Result {
	return Result{Online: false, Error: err.Error(), Stats: []Stat{}, Extra: map[string]any{}}
}

// ValidType reports whether typ is a supported integration type.
func ValidType(typ string) bool {
	return typ == TypeHA || typ == TypeQB || typ == TypeEmby ||
		typ == TypeTransmission
}

// IsDownloaderType reports whether typ is a torrent downloader
// (qBittorrent / Transmission) with a detail endpoint.
func IsDownloaderType(typ string) bool {
	return typ == TypeQB || typ == TypeTransmission
}

// ValidateBaseURL checks a user-configured service URL: http/https only,
// a host is required, embedded credentials are rejected. Returns the
// normalized URL without a trailing slash.
func ValidateBaseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("服务地址不合法")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("服务地址只支持 http/https")
	}
	if u.User != nil {
		return "", fmt.Errorf("服务地址不要包含账号密码，凭据请填在凭据字段")
	}
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimSuffix(u.String(), "/"), nil
}

// client builds an HTTP client pinned to base's host: at most 3
// redirects, never to a different host (SSRF guard), 5s timeout.
func client(base string, skipTLSVerify bool, jar http.CookieJar) *http.Client {
	baseURL, _ := url.Parse(base)
	tr := &http.Transport{}
	if skipTLSVerify {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // user opt-in for self-signed qB
	}
	return &http.Client{
		Timeout:   fetchTimeout,
		Transport: tr,
		Jar:       jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("重定向次数过多")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("重定向到不支持的协议")
			}
			if baseURL != nil && !strings.EqualFold(req.URL.Host, baseURL.Host) {
				return fmt.Errorf("重定向到其他主机，已拒绝")
			}
			return nil
		},
	}
}

func newJar() http.CookieJar {
	jar, _ := cookiejar.New(nil)
	return jar
}

// doJSON performs one request and decodes a JSON body into out (out may
// be nil to discard). Non-2xx becomes a descriptive error.
func doJSON(ctx context.Context, c *http.Client, method, rawURL string,
	headers map[string]string, body io.Reader, contentType string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Leopanel/0.1")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		return friendlyNetError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return fmt.Errorf("认证失败（上游返回 %d），请检查凭据", resp.StatusCode)
		default:
			return fmt.Errorf("上游返回 %d", resp.StatusCode)
		}
	}
	if out == nil {
		io.Copy(io.Discard, io.LimitReader(resp.Body, maxBodyBytes))
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBodyBytes)).Decode(out); err != nil {
		return fmt.Errorf("上游响应不是合法 JSON")
	}
	return nil
}

func friendlyNetError(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline exceeded"):
		return fmt.Errorf("连接超时（5s）")
	case strings.Contains(msg, "connection refused"):
		return fmt.Errorf("连接被拒绝，服务可能未启动或端口不对")
	case strings.Contains(msg, "no such host"):
		return fmt.Errorf("域名解析失败")
	case strings.Contains(msg, "certificate"):
		return fmt.Errorf("TLS 证书校验失败（自签证书可在配置中开启跳过校验）")
	}
	// Strip the URL (may sit next to credentials in headers, not in URL,
	// but keep errors short) — url.Error wraps as `Get "url": ...`.
	if ue, ok := err.(*url.Error); ok {
		return fmt.Errorf("连接失败: %v", ue.Err)
	}
	return fmt.Errorf("连接失败: %v", err)
}

// Fetch dispatches to the per-type adapter. It never returns an error:
// failures come back as Result{Online:false, Error:...} so one offline
// service does not fail the whole status response.
func Fetch(ctx context.Context, typ, baseURL string, auth Auth, cfg Config) Result {
	base, err := ValidateBaseURL(baseURL)
	if err != nil {
		return offline(err)
	}
	switch typ {
	case TypeHA:
		return fetchHA(ctx, base, auth, cfg)
	case TypeQB:
		return fetchQB(ctx, base, auth, cfg)
	case TypeTransmission:
		return fetchTransmission(ctx, base, auth, cfg)
	case TypeEmby:
		return fetchEmby(ctx, base, auth, cfg)
	default:
		return offline(fmt.Errorf("未知集成类型 %q", typ))
	}
}

// RequireAuth validates that the credentials a type needs are present.
func RequireAuth(typ string, auth Auth) error {
	switch typ {
	case TypeHA:
		if auth.Token == "" && auth.APIKey == "" {
			return fmt.Errorf("Home Assistant 需要长效访问令牌")
		}
	case TypeEmby:
		if auth.APIKey == "" && auth.Token == "" {
			return fmt.Errorf("Emby 需要 API Key")
		}
	case TypeQB:
		if auth.APIKey == "" && (auth.Username == "" || auth.Password == "") {
			return fmt.Errorf("qBittorrent 需要 API Key 或账号密码")
		}
	case TypeTransmission:
		// Credentials are optional (many LAN installs run without
		// RPC auth), but half a pair is always a mistake.
		if (auth.Username == "") != (auth.Password == "") {
			return fmt.Errorf("Transmission 账号密码需同时填写或同时留空")
		}
	}
	return nil
}

// ValidateConfig checks non-secret config limits.
func ValidateConfig(typ string, cfg Config) error {
	if typ == TypeHA {
		if len(cfg.Entities) > MaxHAEntities {
			return fmt.Errorf("HA 实体最多 %d 个", MaxHAEntities)
		}
		for _, e := range cfg.Entities {
			if strings.TrimSpace(e.EntityID) == "" {
				return fmt.Errorf("HA 实体 ID 不能为空")
			}
		}
	}
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// formatSpeed renders bytes/sec compactly, e.g. "1.2 MB/s".
func formatSpeed(bps int64) string {
	switch {
	case bps < 1024:
		return fmt.Sprintf("%d B/s", bps)
	case bps < 1024*1024:
		return fmt.Sprintf("%.1f KB/s", float64(bps)/1024)
	case bps < 1024*1024*1024:
		return fmt.Sprintf("%.1f MB/s", float64(bps)/(1024*1024))
	default:
		return fmt.Sprintf("%.2f GB/s", float64(bps)/(1024*1024*1024))
	}
}

// formatBytes renders a byte count compactly, e.g. "512.3 GB".
func formatBytes(n int64) string {
	if n < 0 {
		return "—"
	}
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}
