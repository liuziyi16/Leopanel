package widgets

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"
)

// Probe widgets report "service down" as data (ok:false inside data), not
// as an envelope error: the fetch itself succeeded, the target did not.

type healthCheckData struct {
	Name       string `json:"name"`
	URL        string `json:"url"`
	OK         bool   `json:"ok"`
	StatusCode int    `json:"statusCode"`
	LatencyMs  int64  `json:"latencyMs"`
	Error      string `json:"error,omitempty"`
	Note       string `json:"note"`
}

func healthCheckWidget() *Widget {
	return &Widget{
		ID:   "health-check",
		Name: "服务健康检查",
		Description: "HTTP 探活：只要有 HTTP 响应即视为存活（404 也算，如 sidecar 根路径）。" +
			"记账同步状态合并于此：NocoDB 与 sidecar 各加一个实例即可。默认地址为 NAS 主机名，可改。",
		RefreshSec:  30,
		DefaultSize: "1x1",
		ParamsSchema: []ParamSchema{
			{Key: "name", Label: "名称", Type: "text", Default: "NocoDB"},
			{Key: "url", Label: "探活地址", Type: "url", Default: "http://ds923plus:8090/api/v1/health"},
		},
		Fetch: func(ctx context.Context, deps *Deps, params map[string]any) (any, error) {
			data := healthCheckData{
				Name: paramString(params, "name"),
				URL:  paramString(params, "url"),
				Note: "记账同步状态以此探活为准（NocoDB / sidecar）；有 HTTP 响应即存活，404 也算",
			}
			if data.Name == "" {
				data.Name = "健康检查"
			}
			if data.URL == "" {
				data.Error = "未配置探活地址"
				return data, nil
			}
			status, latency, err := httpProbe(ctx, deps, http.MethodGet, data.URL)
			data.StatusCode = status
			data.LatencyMs = latency.Milliseconds()
			if err != nil {
				data.Error = err.Error()
				return data, nil
			}
			data.OK = status < 500 // align card-health verdict; 404 still alive
			return data, nil
		},
	}
}

type deviceOnlineData struct {
	Name       string `json:"name"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Online     bool   `json:"online"`
	StatusText string `json:"statusText"` // 在线 | 未响应（睡眠也会未响应，不写「离线」）
	LatencyMs  int64  `json:"latencyMs"`
	Error      string `json:"error,omitempty"`
}

func deviceOnlineWidget() *Widget {
	return &Widget{
		ID:          "device-online",
		Name:        "设备在线状态",
		Description: "TCP 端口探测（如 MSI 笔记本的 445/22）。睡眠时也会未响应，文案为「未响应」而非「离线」。",
		RefreshSec:  60,
		DefaultSize: "1x1",
		ParamsSchema: []ParamSchema{
			{Key: "name", Label: "名称", Type: "text", Default: "MSI 笔记本"},
			{Key: "host", Label: "主机（IP 或主机名）", Type: "text", Default: ""},
			{Key: "port", Label: "TCP 端口", Type: "number", Default: 445},
		},
		Fetch: func(ctx context.Context, deps *Deps, params map[string]any) (any, error) {
			data := deviceOnlineData{
				Name:       paramString(params, "name"),
				Host:       paramString(params, "host"),
				Port:       paramInt(params, "port", 445),
				StatusText: "未响应",
			}
			if data.Name == "" {
				data.Name = "设备"
			}
			if data.Host == "" {
				data.Error = "未配置主机地址"
				return data, nil
			}
			if data.Port < 1 || data.Port > 65535 {
				data.Error = "端口无效"
				return data, nil
			}
			dialCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			start := time.Now()
			conn, err := deps.dial(dialCtx, "tcp",
				net.JoinHostPort(data.Host, strconv.Itoa(data.Port)))
			data.LatencyMs = time.Since(start).Milliseconds()
			if err != nil {
				data.Error = err.Error()
				return data, nil
			}
			conn.Close()
			data.Online = true
			data.StatusText = "在线"
			return data, nil
		},
	}
}

type briefingLinkData struct {
	Title      string `json:"title"`
	URL        string `json:"url"`
	OK         bool   `json:"ok"`
	StatusCode int    `json:"statusCode"`
	LatencyMs  int64  `json:"latencyMs"`
	Error      string `json:"error,omitempty"`
}

func briefingLinkWidget() *Widget {
	return &Widget{
		ID:          "briefing-link",
		Name:        "简报入口",
		Description: "链接卡 + 探活状态（晨间简报等页面入口），点击打开。",
		RefreshSec:  300,
		DefaultSize: "1x1",
		ParamsSchema: []ParamSchema{
			{Key: "title", Label: "标题", Type: "text", Default: "晨间简报"},
			{Key: "url", Label: "链接地址", Type: "url", Default: ""},
		},
		Fetch: func(ctx context.Context, deps *Deps, params map[string]any) (any, error) {
			data := briefingLinkData{
				Title: paramString(params, "title"),
				URL:   paramString(params, "url"),
			}
			if data.Title == "" {
				data.Title = "简报"
			}
			if data.URL == "" {
				data.Error = "未配置链接地址"
				return data, nil
			}
			status, latency, err := httpProbe(ctx, deps, http.MethodHead, data.URL)
			if err == nil && (status == http.StatusMethodNotAllowed || status == http.StatusNotImplemented) {
				status, latency, err = httpProbe(ctx, deps, http.MethodGet, data.URL)
			}
			data.StatusCode = status
			data.LatencyMs = latency.Milliseconds()
			if err != nil {
				data.Error = err.Error()
				return data, nil
			}
			data.OK = status < 500 // align card-health verdict; 404 still alive
			return data, nil
		},
	}
}

// httpProbe performs one request; any HTTP response (even 404/500) is a
// successful probe. Only transport failures return an error.
func httpProbe(ctx context.Context, deps *Deps, method, rawURL string) (int, time.Duration, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, method, rawURL, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("地址无效：%w", err)
	}
	req.Header.Set("User-Agent", "Leopanel-Widget/1.0")
	start := time.Now()
	resp, err := deps.httpClient().Do(req)
	latency := time.Since(start)
	if err != nil {
		return 0, latency, err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, latency, nil
}
