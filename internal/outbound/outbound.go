// Package outbound is the registry of server-initiated external
// requests and the per-category proxy routing (Jackie, 2026-12-15:
// settings page lists every external address and lets the user pick
// which ones go through the proxy server). One global proxy (the
// former TMDB-only proxy, migrated) plus a route toggle per category.
// Browser-direct traffic (opening cards, search engines) cannot be
// proxied here and is labelled as such in the settings UI.
package outbound

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Category keys (persisted in the proxyRoutes setting; do not rename).
const (
	TMDBAPI          = "tmdb-api"
	TMDBImage        = "tmdb-image"
	MediaCN          = "media-cn"      // 国内影视源（腾讯/B站/爱奇艺/芒果/咪咕/CCTV 数据+海报）
	MediaBangumi     = "media-bangumi" // Bangumi 每日放送数据+海报
	MoviePilot       = "moviepilot"    // MoviePilot 订阅 API + 海报（多为内网，默认直连）
	WeatherOpenMeteo = "weather-openmeteo"
	WeatherGaode     = "weather-gaode"
	WeatherQweather  = "weather-qweather"
	GitHub           = "github"
	Iconify          = "iconify"
	Wallpaper        = "wallpaper"
	Cards            = "cards"    // card health dots, dead-link check, site icons/meta
	Services         = "services" // HA / qBittorrent / Transmission / Emby integrations
	Magpie           = "magpie"
	Certs            = "certs" // TLS certificate monitoring dials
	Probe            = "probe" // health-check / port-check widgets
)

// Categories in display order.
var Categories = []string{
	TMDBAPI, TMDBImage, MediaCN, MediaBangumi, MoviePilot,
	WeatherOpenMeteo, WeatherGaode, WeatherQweather,
	GitHub, Iconify, Wallpaper, Cards, Services, Magpie, Certs, Probe,
}

// DefaultRoutes: TMDB defaulted to proxied when a proxy exists (that
// was the pre-existing behaviour of the TMDB-only proxy); Bangumi
// follows TMDB (bgm.tv is often unreachable direct from CN networks);
// domestic media sources and everything else default to direct.
func DefaultRoutes() map[string]bool {
	return map[string]bool{TMDBAPI: true, TMDBImage: true, MediaBangumi: true}
}

func Known(category string) bool {
	for _, c := range Categories {
		if c == category {
			return true
		}
	}
	return false
}

// ProxyFor resolves the proxy URL for a category; nil = direct.
// Implemented by the api layer from settings; injected into the
// weather/github/services/certs/widgets packages.
type ProxyFor func(category string) *url.URL

// Apply sets tr.Proxy from proxy (nil proxy = explicitly direct, so
// HTTP_PROXY env vars never silently reroute panel traffic).
func Apply(tr *http.Transport, proxy *url.URL) *http.Transport {
	if proxy == nil {
		tr.Proxy = nil
	} else {
		tr.Proxy = http.ProxyURL(proxy)
	}
	return tr
}

// Client clones base (or builds a default transport) with the
// category proxy applied. Test-injected clients bypass this.
func Client(timeout time.Duration, proxy *url.URL) *http.Client {
	tr := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		TLSHandshakeTimeout: 5 * time.Second,
	}
	return &http.Client{Timeout: timeout, Transport: Apply(tr, proxy)}
}

// DialViaProxy opens a TCP connection to addr ("host:port") through
// an http/https (CONNECT) or socks5/socks5h proxy. Used by the cert
// monitor and port-check widget, which dial raw TLS/TCP rather than
// HTTP. Credentials come from the proxy URL and are never logged.
func DialViaProxy(ctx context.Context, proxy *url.URL, addr string) (net.Conn, error) {
	if proxy == nil {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", addr)
	}
	proxyAddr := proxy.Host
	if proxy.Port() == "" {
		port := "1080"
		if proxy.Scheme == "http" || proxy.Scheme == "https" {
			port = "8080"
		}
		proxyAddr = net.JoinHostPort(proxy.Hostname(), port)
	}
	d := &net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("连接代理失败: %w", err)
	}
	deadline := time.Now().Add(8 * time.Second)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	conn.SetDeadline(deadline)
	switch proxy.Scheme {
	case "socks5", "socks5h":
		err = socks5Handshake(conn, proxy, addr)
	case "https":
		tlsConn := tls.Client(conn, &tls.Config{ServerName: proxy.Hostname(), MinVersion: tls.VersionTLS12})
		if err = tlsConn.HandshakeContext(ctx); err == nil {
			conn = tlsConn
			err = connectHandshake(conn, proxy, addr)
		}
	case "http":
		err = connectHandshake(conn, proxy, addr)
	default:
		err = fmt.Errorf("不支持的代理协议 %q", proxy.Scheme)
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return conn, nil
}

func connectHandshake(conn net.Conn, proxy *url.URL, addr string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n", addr, addr)
	if proxy.User != nil {
		pw, _ := proxy.User.Password()
		cred := base64.StdEncoding.EncodeToString([]byte(proxy.User.Username() + ":" + pw))
		fmt.Fprintf(&b, "Proxy-Authorization: Basic %s\r\n", cred)
	}
	b.WriteString("\r\n")
	if _, err := conn.Write([]byte(b.String())); err != nil {
		return err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return fmt.Errorf("代理 CONNECT 失败: %w", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("代理 CONNECT 返回 %d", resp.StatusCode)
	}
	if br.Buffered() > 0 {
		return fmt.Errorf("代理 CONNECT 后有意外数据")
	}
	return nil
}

func socks5Handshake(conn net.Conn, proxy *url.URL, addr string) error {
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("目标端口不合法")
	}
	methods := []byte{0x00}
	if proxy.User != nil {
		methods = append(methods, 0x02)
	}
	if _, err := conn.Write(append([]byte{0x05, byte(len(methods))}, methods...)); err != nil {
		return err
	}
	buf := make([]byte, 512)
	if _, err := readFull(conn, buf[:2]); err != nil {
		return err
	}
	if buf[0] != 0x05 || buf[1] == 0xff {
		return fmt.Errorf("代理拒绝 SOCKS5 认证方式")
	}
	if buf[1] == 0x02 {
		if proxy.User == nil {
			return fmt.Errorf("代理要求账号密码")
		}
		pw, _ := proxy.User.Password()
		user := proxy.User.Username()
		if len(user) > 255 || len(pw) > 255 {
			return fmt.Errorf("代理账号密码过长")
		}
		req := []byte{0x01, byte(len(user))}
		req = append(req, user...)
		req = append(req, byte(len(pw)))
		req = append(req, pw...)
		if _, err := conn.Write(req); err != nil {
			return err
		}
		if _, err := readFull(conn, buf[:2]); err != nil {
			return err
		}
		if buf[1] != 0x00 {
			return fmt.Errorf("代理账号密码认证失败")
		}
	}
	req := []byte{0x05, 0x01, 0x00}
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, 0x01)
			req = append(req, ip4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return fmt.Errorf("目标主机名过长")
		}
		req = append(req, 0x03, byte(len(host)))
		req = append(req, host...)
	}
	req = append(req, byte(port>>8), byte(port))
	if _, err := conn.Write(req); err != nil {
		return err
	}
	if _, err := readFull(conn, buf[:4]); err != nil {
		return err
	}
	if buf[0] != 0x05 || buf[1] != 0x00 {
		return fmt.Errorf("代理 SOCKS5 连接失败（代码 %d）", buf[1])
	}
	// Consume bound address.
	var addrLen int
	switch buf[3] {
	case 0x01:
		addrLen = 4
	case 0x04:
		addrLen = 16
	case 0x03:
		if _, err := readFull(conn, buf[:1]); err != nil {
			return err
		}
		addrLen = int(buf[0])
	default:
		return fmt.Errorf("代理 SOCKS5 响应不合法")
	}
	_, err = readFull(conn, buf[:addrLen+2])
	return err
}

func readFull(conn net.Conn, buf []byte) (int, error) {
	n := 0
	for n < len(buf) {
		m, err := conn.Read(buf[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}
