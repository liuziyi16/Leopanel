package widgets

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// TMDBConfig is the resolved media-recommendations configuration.
// ProxyURL may embed credentials: it must never be logged or echoed
// to clients (the api layer stores it encrypted and only reports
// hasProxy + a redacted host).
type TMDBConfig struct {
	Key      string
	BaseURL  string // normalized, includes the /3 path unless custom
	ProxyURL string // "" = direct connection
}

// DefaultTMDBBaseURL is used when the user has not configured one.
const DefaultTMDBBaseURL = defaultTMDBBaseURL

// NormalizeTMDBBaseURL validates a user-supplied TMDB API base.
// "" returns "" (caller applies the default). A bare host
// ("api.tmdb.org") gets https:// prepended; a missing path gets the
// TMDB v3 "/3" suffix, so both "https://api.tmdb.org" and
// "https://api.tmdb.org/3" work. Credentials, query and fragment are
// rejected. Note this is admin-configured server-side fetch target
// (SSRF surface is the panel owner's own choice, same trust level as
// service-integration URLs); it is never taken from card/widget data.
func NormalizeTMDBBaseURL(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	if len(v) > 2048 || strings.ContainsAny(v, " \t\r\n") {
		return "", fmt.Errorf("TMDB API 地址格式不合法")
	}
	if !strings.Contains(v, "://") {
		v = "https://" + v
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("TMDB API 地址须为 http(s)://主机[:端口][/路径]，不含账号/查询串")
	}
	if err := validHostPort(u.Host); err != nil {
		return "", fmt.Errorf("TMDB API 地址主机/端口不合法")
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	if u.Path == "" {
		u.Path = "/3"
	}
	return u.String(), nil
}

// ValidateProxyURL validates an optional proxy address:
// http://, https://, socks5:// or socks5h:// with host[:port] and
// optional user:pass@ credentials; no path/query/fragment.
// Returns the normalized URL ("" stays "").
func ValidateProxyURL(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	if len(v) > 2048 || strings.ContainsAny(v, " \t\r\n") {
		return "", fmt.Errorf("代理地址格式不合法")
	}
	if !strings.Contains(v, "://") {
		v = "http://" + v
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("代理地址须为 协议://[账号:密码@]主机:端口")
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return "", fmt.Errorf("代理协议只支持 http / https / socks5 / socks5h")
	}
	if err := validHostPort(u.Host); err != nil {
		return "", fmt.Errorf("代理地址主机/端口不合法")
	}
	u.Path = ""
	return u.String(), nil
}

func validHostPort(hostport string) error {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		// No port (or bare IPv6 without brackets handled by url.Parse
		// Hostname check below); treat whole thing as host.
		host = strings.Trim(hostport, "[]")
		port = ""
	}
	if host == "" {
		return fmt.Errorf("empty host")
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("bad port")
		}
	}
	return nil
}

// RedactedProxy renders scheme://host:port for display, dropping any
// credentials. "" in, "" out; unparsable values render as "已设置".
func RedactedProxy(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "已设置"
	}
	return u.Scheme + "://" + u.Host
}

// NewTMDBHTTPClient builds the TMDB fetch client. With a proxy set,
// requests go through it (Go's transport natively supports http,
// https and socks5 proxy URLs). TLS verification stays on.
func NewTMDBHTTPClient(proxyURL string) (*http.Client, error) {
	transport := &http.Transport{
		Proxy:               nil, // direct unless explicitly configured
		DialContext:         (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		TLSHandshakeTimeout: 5 * time.Second,
	}
	if strings.TrimSpace(proxyURL) != "" {
		normalized, err := ValidateProxyURL(proxyURL)
		if err != nil {
			return nil, err
		}
		u, err := url.Parse(normalized)
		if err != nil {
			return nil, fmt.Errorf("代理地址格式不合法")
		}
		transport.Proxy = http.ProxyURL(u)
	}
	return &http.Client{Timeout: 10 * time.Second, Transport: transport}, nil
}
