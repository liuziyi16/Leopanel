package widgets

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// TMDBConfig is the resolved media-recommendations configuration.
// ProxyURL may embed credentials: it must never be logged or echoed
// to clients (the api layer stores it encrypted and only reports
// hasProxy + a redacted host).
type TMDBConfig struct {
	Key          string
	BaseURL      string // normalized, includes the /3 path unless custom
	ImageBaseURL string // normalized poster base, includes /t/p unless custom
	ProxyURL     string // "" = direct connection
}

// DefaultTMDBBaseURL is used when the user has not configured one.
const DefaultTMDBBaseURL = defaultTMDBBaseURL

// DefaultTMDBImageBaseURL is the poster CDN base (path /t/p included;
// the size segment and poster path are appended by the proxy).
const DefaultTMDBImageBaseURL = "https://image.tmdb.org/t/p"

// tmdbPosterPathRe matches TMDB poster_path values exactly:
// "/<alphanumeric_- name>.<image ext>". Anything else (traversal,
// nested paths, query strings) is rejected so the poster proxy can
// never be turned into an open fetch endpoint.
var tmdbPosterPathRe = regexp.MustCompile(`^/[A-Za-z0-9_-]+\.(?:jpg|jpeg|png|webp)$`)

// ValidTMDBPosterPath reports whether p is a well-formed TMDB
// poster_path.
func ValidTMDBPosterPath(p string) bool { return tmdbPosterPathRe.MatchString(p) }

// ValidTMDBPosterSize reports whether size is a TMDB image size.
func ValidTMDBPosterSize(size string) bool {
	switch size {
	case "w92", "w154", "w185", "w342", "w500", "w780", "original":
		return true
	}
	return false
}

// NormalizeTMDBImageBaseURL validates a user-supplied poster base.
// "" returns "" (caller applies the default). A bare host gets
// https:// prepended; a missing path gets "/t/p" appended, so
// "image.tmdb.org" and "https://image.tmdb.org/t/p" both work; a
// custom path (self-hosted mirror/reverse proxy) is kept as-is.
// Same admin-only trust level as NormalizeTMDBBaseURL.
func NormalizeTMDBImageBaseURL(raw string) (string, error) {
	return normalizeTMDBURL(raw, "/t/p", "图片地址")
}

// NormalizeTMDBBaseURL validates a user-supplied TMDB API base.
// "" returns "" (caller applies the default). A bare host
// ("api.tmdb.org") gets https:// prepended; a missing path gets the
// TMDB v3 "/3" suffix, so both "https://api.tmdb.org" and
// "https://api.tmdb.org/3" work. Credentials, query and fragment are
// rejected. Note this is admin-configured server-side fetch target
// (SSRF surface is the panel owner's own choice, same trust level as
// service-integration URLs); it is never taken from card/widget data.
func NormalizeTMDBBaseURL(raw string) (string, error) {
	return normalizeTMDBURL(raw, "/3", "API 地址")
}

func normalizeTMDBURL(raw, defaultPath, label string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	if len(v) > 2048 || strings.ContainsAny(v, " \t\r\n") {
		return "", fmt.Errorf("TMDB %s格式不合法", label)
	}
	if !strings.Contains(v, "://") {
		v = "https://" + v
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("TMDB %s须为 http(s)://主机[:端口][/路径]，不含账号/查询串", label)
	}
	if err := validHostPort(u.Host); err != nil {
		return "", fmt.Errorf("TMDB %s主机/端口不合法", label)
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	if u.Path == "" {
		u.Path = defaultPath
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
