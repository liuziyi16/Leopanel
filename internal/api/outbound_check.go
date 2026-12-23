package api

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/liuziyi16/leopanel/internal/outbound"
	"github.com/liuziyi16/leopanel/internal/weather"
	"github.com/liuziyi16/leopanel/internal/widgets"
)

// Connection status per outbound item (Jackie, 2026-12-15): opening
// settings auto-checks, one click re-checks, and the check follows
// the item's current proxy toggle — including unsaved toggles/proxy/
// address edits sent in the request — so direct vs proxy can be
// compared before saving. All items run concurrently with a short
// timeout; aggregate items (cards/services/certs/probes) fan out
// with bounded concurrency and report x/y reachable.

type outboundStatus struct {
	Status    string `json:"status"` // ok | error | unconfigured | unknown
	LatencyMs int64  `json:"latencyMs,omitempty"`
	Message   string `json:"message,omitempty"`
	CheckedAt string `json:"checkedAt"`
	ViaProxy  bool   `json:"viaProxy"`
}

type outboundCheckRequest struct {
	ProxyURL  *string           `json:"proxyUrl"` // unsaved proxy; blank = saved
	Routes    map[string]bool   `json:"routes"`   // unsaved toggles; nil = saved
	Addresses map[string]string `json:"addresses"`
}

const outboundCheckTimeout = 4 * time.Second

func (s *Server) handleCheckOutbound(w http.ResponseWriter, r *http.Request) {
	var req outboundCheckRequest
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	routes := s.proxyRoutes()
	for k, v := range req.Routes {
		if outbound.Known(k) {
			routes[k] = v
		}
	}
	proxyRaw, _ := s.globalProxy()
	if req.ProxyURL != nil && strings.TrimSpace(*req.ProxyURL) != "" {
		normalized, err := widgets.ValidateProxyURL(*req.ProxyURL)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		proxyRaw = normalized
	}
	var proxyURL *url.URL
	if proxyRaw != "" {
		proxyURL, _ = url.Parse(proxyRaw)
	}
	proxyFor := func(category string) *url.URL {
		if routes[category] {
			return proxyURL
		}
		return nil
	}
	addresses := map[string]string{}
	for k, v := range req.Addresses {
		addresses[k] = strings.TrimSpace(v)
	}
	statuses := s.checkOutbound(r.Context(), proxyFor, addresses)
	writeJSON(w, http.StatusOK, map[string]any{"statuses": statuses})
}

func (s *Server) checkClient(proxy *url.URL, insecure bool) *http.Client {
	tr := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		TLSHandshakeTimeout: 3 * time.Second,
	}
	if insecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // reachability only, LAN self-signed
	}
	outbound.Apply(tr, proxy)
	return &http.Client{
		Timeout:   outboundCheckTimeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

// probeHTTP GETs (or HEADs) rawURL; any HTTP response below 500 is
// reachable. Returns status code.
func probeHTTP(ctx context.Context, client *http.Client, method, rawURL string, headers map[string]string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return 0, fmt.Errorf("地址无效")
	}
	req.Header.Set("User-Agent", "Leopanel/0.1 outbound-check")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, friendlyCheckError(err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 32<<10))
	return resp.StatusCode, nil
}

func friendlyCheckError(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline exceeded"):
		return fmt.Errorf("连接超时")
	case strings.Contains(msg, "connection refused"):
		return fmt.Errorf("连接被拒绝")
	case strings.Contains(msg, "no such host"):
		return fmt.Errorf("域名解析失败")
	case strings.Contains(msg, "certificate"):
		return fmt.Errorf("TLS 证书校验失败")
	case strings.Contains(msg, "proxy") || strings.Contains(msg, "CONNECT") || strings.Contains(msg, "SOCKS"):
		return fmt.Errorf("经代理连接失败")
	}
	var ue *url.Error
	if ok := errorAs(err, &ue); ok && ue.Err != nil {
		return fmt.Errorf("连接失败：%v", ue.Err)
	}
	return fmt.Errorf("连接失败")
}

func errorAs(err error, target **url.Error) bool {
	for err != nil {
		if ue, ok := err.(*url.Error); ok {
			*target = ue
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func (s *Server) checkOutbound(ctx context.Context, proxyFor func(string) *url.URL, addresses map[string]string) map[string]outboundStatus {
	checkedAt := time.Now().UTC().Format(time.RFC3339)
	results := map[string]outboundStatus{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	run := func(key string, fn func() outboundStatus) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st := fn()
			st.CheckedAt = checkedAt
			st.ViaProxy = proxyFor(key) != nil
			mu.Lock()
			results[key] = st
			mu.Unlock()
		}()
	}
	single := func(key, rawURL string, headers map[string]string, insecure bool) func() outboundStatus {
		return func() outboundStatus {
			start := time.Now()
			cctx, cancel := context.WithTimeout(ctx, outboundCheckTimeout)
			defer cancel()
			code, err := probeHTTP(cctx, s.checkClient(proxyFor(key), insecure), http.MethodGet, rawURL, headers)
			latency := time.Since(start).Milliseconds()
			if err != nil {
				return outboundStatus{Status: "error", LatencyMs: latency, Message: err.Error()}
			}
			if code >= 500 {
				return outboundStatus{Status: "error", LatencyMs: latency, Message: fmt.Sprintf("上游返回 %d", code)}
			}
			return outboundStatus{Status: "ok", LatencyMs: latency, Message: fmt.Sprintf("HTTP %d", code)}
		}
	}
	unconfigured := func(msg string) func() outboundStatus {
		return func() outboundStatus { return outboundStatus{Status: "unconfigured", Message: msg} }
	}

	// TMDB API (with key when configured; 401 = reachable, key issue)
	tmdbBase := addresses["tmdbApiBaseUrl"]
	if _, present := addresses["tmdbApiBaseUrl"]; !present {
		tmdbBase, _ = s.st.Setting(setTMDBApiBaseURL)
	}
	if n, err := widgets.NormalizeTMDBBaseURL(tmdbBase); err == nil {
		tmdbBase = n
	}
	if tmdbBase == "" {
		tmdbBase = widgets.DefaultTMDBBaseURL
	}
	tmdbHeaders := map[string]string{}
	tmdbURL := tmdbBase + "/configuration"
	if key, err := s.tmdbKey(); err == nil && key != "" {
		if strings.Count(key, ".") == 2 {
			tmdbHeaders["Authorization"] = "Bearer " + key
		} else {
			tmdbURL += "?api_key=" + url.QueryEscape(key)
		}
	}
	run(outbound.TMDBAPI, single(outbound.TMDBAPI, tmdbURL, tmdbHeaders, false))

	tmdbImage := addresses["tmdbImageBaseUrl"]
	if _, present := addresses["tmdbImageBaseUrl"]; !present {
		tmdbImage, _ = s.st.Setting(setTMDBImageBaseURL)
	}
	if n, err := widgets.NormalizeTMDBImageBaseURL(tmdbImage); err == nil {
		tmdbImage = n
	}
	if tmdbImage == "" {
		tmdbImage = widgets.DefaultTMDBImageBaseURL
	}
	// A bogus poster path 404s on a reachable CDN — reachability is the point.
	run(outbound.TMDBImage, single(outbound.TMDBImage, tmdbImage+"/w92/leopanel-check.jpg", nil, false))

	// Domestic media sources: Tencent/CCTV exercise their real
	// fetch paths (POST / business errcode); the other keyless
	// sources keep representative endpoint probes.
	run(outbound.MediaCN, func() outboundStatus {
		start := time.Now()
		client := s.checkClient(proxyFor(outbound.MediaCN), false)
		type mediaProbe struct {
			label string
			run   func(context.Context) error
		}
		probes := []mediaProbe{
			{"腾讯视频", func(cctx context.Context) error {
				_, err := widgets.ProbeMediaSource(cctx, client, "tencent")
				return err
			}},
			{"CCTV", func(cctx context.Context) error {
				_, err := widgets.ProbeMediaSource(cctx, client, "cctv")
				return err
			}},
		}
		for _, target := range []struct{ label, url string }{
			{"哔哩哔哩", "https://api.bilibili.com/pgc/season/index/result?season_type=2&page=1&pagesize=1&type=1"},
			{"爱奇艺", "https://pcw-api.iqiyi.com/search/recommend/list?channel_id=1&data_type=1&mode=11&page_id=1&ret_num=1"},
			{"芒果TV", "https://pianku.api.mgtv.com/rider/list/pcweb/v3?channelId=3&page=1&pc=1"},
			{"咪咕", "https://jadeite.migu.cn/search/v3/category?contDisplayType=1000&pageSize=1"},
		} {
			target := target
			probes = append(probes, mediaProbe{target.label, func(cctx context.Context) error {
				code, err := probeHTTP(cctx, client, http.MethodGet, target.url, nil)
				if err != nil {
					return err
				}
				if code >= 500 {
					return fmt.Errorf("上游返回 %d", code)
				}
				return nil
			}})
		}
		okCount := 0
		var firstErr string
		var mu2 sync.Mutex
		var wg2 sync.WaitGroup
		for _, item := range probes {
			wg2.Add(1)
			go func(item mediaProbe) {
				defer wg2.Done()
				cctx, cancel := context.WithTimeout(ctx, outboundCheckTimeout)
				defer cancel()
				err := item.run(cctx)
				mu2.Lock()
				if err == nil {
					okCount++
				} else if firstErr == "" {
					firstErr = item.label + "：" + err.Error()
				}
				mu2.Unlock()
			}(item)
		}
		wg2.Wait()
		return aggregateStatus(okCount, len(probes), time.Since(start).Milliseconds(), firstErr)
	})
	run(outbound.MediaBangumi, single(outbound.MediaBangumi, "https://api.bgm.tv/calendar", nil, false))

	run(outbound.MoviePilot, func() outboundStatus {
		return s.checkMoviePilot(ctx, proxyFor(outbound.MoviePilot))
	})

	run(outbound.WeatherOpenMeteo, single(outbound.WeatherOpenMeteo,
		"https://api.open-meteo.com/v1/forecast?latitude=39.9&longitude=116.4&current=temperature_2m", nil, false))

	wcfg := s.weatherConfig()
	gaodeURL := "https://restapi.amap.com/v3/weather/weatherInfo?city=110000&extensions=base"
	if wcfg.GaodeKey != "" {
		gaodeURL += "&key=" + url.QueryEscape(wcfg.GaodeKey)
	}
	run(outbound.WeatherGaode, single(outbound.WeatherGaode, gaodeURL, nil, false))

	qhost := addresses["qweatherHost"]
	if _, present := addresses["qweatherHost"]; !present {
		qhost = wcfg.QweatherHost
	}
	if host, err := weather.NormalizeQweatherHost(qhost); err == nil && host != "" {
		headers := map[string]string{}
		if wcfg.QweatherKey != "" {
			headers["X-QW-Api-Key"] = wcfg.QweatherKey
		}
		run(outbound.WeatherQweather, single(outbound.WeatherQweather,
			"https://"+host+"/v7/weather/now?location=101010100", headers, false))
	} else {
		run(outbound.WeatherQweather, unconfigured("未配置和风 Host"))
	}

	run(outbound.GitHub, single(outbound.GitHub, "https://api.github.com/rate_limit",
		map[string]string{"Accept": "application/vnd.github+json"}, false))
	run(outbound.Iconify, single(outbound.Iconify, s.iconifyBase()+"/search?query=home&limit=1", nil, false))

	wp := s.wallpaperConfig()
	switch wp.Source {
	case "bing":
		base := s.bingBaseURL
		if base == "" {
			base = "https://cn.bing.com"
		}
		run(outbound.Wallpaper, single(outbound.Wallpaper,
			strings.TrimRight(base, "/")+"/HPImageArchive.aspx?format=js&idx=0&n=1&mkt=zh-CN", nil, false))
	case "random":
		u := s.randomImageURL
		if u == "" {
			u = "https://picsum.photos/1920/1080"
		}
		run(outbound.Wallpaper, single(outbound.Wallpaper, u, nil, false))
	case "custom":
		if wp.URL == "" {
			run(outbound.Wallpaper, unconfigured("未配置自定义壁纸地址"))
		} else {
			run(outbound.Wallpaper, single(outbound.Wallpaper, wp.URL, nil, false))
		}
	default:
		run(outbound.Wallpaper, unconfigured("壁纸已关闭"))
	}

	// Cards: aggregate reachability of probeable card addresses.
	run(outbound.Cards, func() outboundStatus {
		cards, err := s.st.ListCards()
		if err != nil {
			return outboundStatus{Status: "error", Message: "读取卡片失败"}
		}
		var targets []string
		for _, c := range cards {
			if u := cardProbeURL(c); u != nil {
				targets = append(targets, u.String())
			}
		}
		return s.aggregateHTTP(ctx, proxyFor(outbound.Cards), targets, "暂无可探活的卡片地址")
	})

	run(outbound.Services, func() outboundStatus {
		list, err := s.st.ListIntegrations()
		if err != nil || len(list) == 0 {
			return outboundStatus{Status: "unconfigured", Message: "未配置服务集成"}
		}
		targets := make([]string, 0, len(list))
		for _, in := range list {
			targets = append(targets, in.URL)
		}
		return s.aggregateHTTP(ctx, proxyFor(outbound.Services), targets, "未配置服务集成")
	})

	magpieURL := s.settingOr(setMagpieURL, "")
	if magpieURL == "" {
		run(outbound.Magpie, unconfigured("未配置 magpie 地址"))
	} else {
		headers := map[string]string{}
		if key, err := s.decryptSetting(setMagpieKeyEnc, "magpie Gateway Key"); err == nil && key != "" {
			headers["Authorization"] = "Bearer " + key
		}
		run(outbound.Magpie, single(outbound.Magpie,
			strings.TrimSuffix(magpieURL, "/")+"/v1/magpie/usage?period=today", headers, false))
	}

	run(outbound.Certs, func() outboundStatus {
		list, err := s.st.ListCerts()
		if err != nil || len(list) == 0 {
			return outboundStatus{Status: "unconfigured", Message: "未配置证书监控"}
		}
		start := time.Now()
		okCount := 0
		var firstErr string
		var mu2 sync.Mutex
		var wg2 sync.WaitGroup
		sem := make(chan struct{}, 8)
		for _, c := range list {
			wg2.Add(1)
			go func(domain string, port int) {
				defer wg2.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				cctx, cancel := context.WithTimeout(ctx, outboundCheckTimeout)
				defer cancel()
				addr := net.JoinHostPort(domain, strconv.Itoa(port))
				var raw net.Conn
				var err error
				if proxy := proxyFor(outbound.Certs); proxy != nil {
					raw, err = outbound.DialViaProxy(cctx, proxy, addr)
				} else {
					var d net.Dialer
					raw, err = d.DialContext(cctx, "tcp", addr)
				}
				if err == nil {
					tlsConn := tls.Client(raw, &tls.Config{ServerName: domain, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}) //nolint:gosec // reachability + cert presence
					err = tlsConn.HandshakeContext(cctx)
					tlsConn.Close()
				}
				mu2.Lock()
				if err == nil {
					okCount++
				} else if firstErr == "" {
					firstErr = domain + "：" + friendlyCheckError(err).Error()
				}
				mu2.Unlock()
			}(c.Domain, c.Port)
		}
		wg2.Wait()
		return aggregateStatus(okCount, len(list), time.Since(start).Milliseconds(), firstErr)
	})

	run(outbound.Probe, func() outboundStatus {
		instances, err := s.st.ListWidgetInstances()
		if err != nil {
			return outboundStatus{Status: "unconfigured", Message: "无探活小组件"}
		}
		var targets []string
		var tcpTargets []string
		for _, inst := range instances {
			switch inst.WidgetID {
			case "health-check":
				if u, ok := inst.Params["url"].(string); ok && strings.TrimSpace(u) != "" {
					targets = append(targets, u)
				}
			case "briefing-link":
				// 与 widget 探活一致：优先内网地址，未填依次回落外网、自定义
				found := ""
				for _, key := range []string{"url", "urlWan", "urlCustom"} {
					if u, ok := inst.Params[key].(string); ok && strings.TrimSpace(u) != "" {
						found = u
						break
					}
				}
				if found == "" {
					if list, ok := inst.Params["otherUrls"].([]any); ok {
						for _, item := range list {
							if u, ok := item.(string); ok && strings.TrimSpace(u) != "" {
								found = u
								break
							}
						}
					}
				}
				if found != "" {
					targets = append(targets, found)
				}
			case "device-online":
				host, _ := inst.Params["host"].(string)
				port := 445
				if p, ok := inst.Params["port"].(float64); ok && p > 0 {
					port = int(p)
				}
				if strings.TrimSpace(host) != "" {
					tcpTargets = append(tcpTargets, net.JoinHostPort(host, strconv.Itoa(port)))
				}
			}
		}
		if len(targets) == 0 && len(tcpTargets) == 0 {
			return outboundStatus{Status: "unconfigured", Message: "无探活小组件"}
		}
		start := time.Now()
		okCount, total := 0, len(targets)+len(tcpTargets)
		var firstErr string
		var mu2 sync.Mutex
		var wg2 sync.WaitGroup
		sem := make(chan struct{}, 8)
		client := s.checkClient(proxyFor(outbound.Probe), true)
		for _, target := range targets {
			wg2.Add(1)
			go func(target string) {
				defer wg2.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				cctx, cancel := context.WithTimeout(ctx, outboundCheckTimeout)
				defer cancel()
				code, err := probeHTTP(cctx, client, http.MethodHead, target, nil)
				if err == nil && (code == http.StatusMethodNotAllowed || code == http.StatusNotImplemented) {
					code, err = probeHTTP(cctx, client, http.MethodGet, target, nil)
				}
				mu2.Lock()
				if err == nil && code < 500 {
					okCount++
				} else if firstErr == "" {
					if err != nil {
						firstErr = err.Error()
					} else {
						firstErr = fmt.Sprintf("HTTP %d", code)
					}
				}
				mu2.Unlock()
			}(target)
		}
		for _, target := range tcpTargets {
			wg2.Add(1)
			go func(target string) {
				defer wg2.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				cctx, cancel := context.WithTimeout(ctx, outboundCheckTimeout)
				defer cancel()
				var conn net.Conn
				var err error
				if proxy := proxyFor(outbound.Probe); proxy != nil {
					conn, err = outbound.DialViaProxy(cctx, proxy, target)
				} else {
					var d net.Dialer
					conn, err = d.DialContext(cctx, "tcp", target)
				}
				mu2.Lock()
				if err == nil {
					okCount++
					conn.Close()
				} else if firstErr == "" {
					firstErr = friendlyCheckError(err).Error()
				}
				mu2.Unlock()
			}(target)
		}
		wg2.Wait()
		return aggregateStatus(okCount, total, time.Since(start).Milliseconds(), firstErr)
	})

	// Non-server items.
	wg.Add(1)
	go func() {
		defer wg.Done()
		socket := s.dockerSocket
		if socket == "" {
			socket = "/var/run/docker.sock"
		}
		st := outboundStatus{Status: "ok", Message: "socket 可访问", CheckedAt: checkedAt}
		if _, err := os.Stat(socket); err != nil {
			st = outboundStatus{Status: "error", Message: "socket 不存在或不可访问", CheckedAt: checkedAt}
		}
		mu.Lock()
		results["docker"] = st
		results["browser"] = outboundStatus{Status: "unknown", Message: "浏览器直连，不检测", CheckedAt: checkedAt}
		mu.Unlock()
	}()

	wg.Wait()
	return results
}

func aggregateStatus(okCount, total int, latencyMs int64, firstErr string) outboundStatus {
	if total == 0 {
		return outboundStatus{Status: "unconfigured", Message: "未配置"}
	}
	if okCount == total {
		return outboundStatus{Status: "ok", LatencyMs: latencyMs,
			Message: fmt.Sprintf("%d/%d 可达", okCount, total)}
	}
	msg := fmt.Sprintf("%d/%d 可达", okCount, total)
	if firstErr != "" {
		msg += "；" + firstErr
	}
	return outboundStatus{Status: "error", LatencyMs: latencyMs, Message: msg}
}

// aggregateHTTP probes targets concurrently (cap 8, HEAD then GET).
func (s *Server) aggregateHTTP(ctx context.Context, proxy *url.URL, targets []string, emptyMsg string) outboundStatus {
	if len(targets) == 0 {
		return outboundStatus{Status: "unconfigured", Message: emptyMsg}
	}
	start := time.Now()
	client := s.checkClient(proxy, true)
	okCount := 0
	var firstErr string
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, target := range targets {
		wg.Add(1)
		go func(target string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			cctx, cancel := context.WithTimeout(ctx, outboundCheckTimeout)
			defer cancel()
			code, err := probeHTTP(cctx, client, http.MethodHead, target, nil)
			if err == nil && (code == http.StatusMethodNotAllowed || code == http.StatusNotImplemented) {
				code, err = probeHTTP(cctx, client, http.MethodGet, target, nil)
			}
			mu.Lock()
			if err == nil && code < 500 {
				okCount++
			} else if firstErr == "" {
				if err != nil {
					firstErr = err.Error()
				} else {
					firstErr = fmt.Sprintf("HTTP %d", code)
				}
			}
			mu.Unlock()
		}(target)
	}
	wg.Wait()
	return aggregateStatus(okCount, len(targets), time.Since(start).Milliseconds(), firstErr)
}
