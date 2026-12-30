package widgets

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Container is the API view of one Docker container (list + widget).
type Container struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Image  string          `json:"image"`
	State  string          `json:"state"`  // running | exited | restarting | created | paused | dead
	Status string          `json:"status"` // human text, e.g. "Up 3 days"
	Ports  []ContainerPort `json:"ports"`
	// WebURL/Icon come from container labels (leopanel.url / leopanel.icon,
	// homepage.href / homepage.icon) when present; the frontend otherwise
	// derives a site URL from the first published TCP port.
	WebURL string `json:"webUrl,omitempty"`
	Icon   string `json:"icon,omitempty"`
	// Resource usage from the Docker stats API (running containers only;
	// nil/zero when unavailable, e.g. stopped or stats call failed).
	CPUPercent       *float64 `json:"cpuPercent"`
	MemoryUsageBytes uint64   `json:"memoryUsageBytes"`
	MemoryLimitBytes uint64   `json:"memoryLimitBytes"`
	MemoryPercent    *float64 `json:"memoryPercent"`
}

type ContainerPort struct {
	HostIP        string `json:"hostIp"`
	HostPort      int    `json:"hostPort"`
	ContainerPort int    `json:"containerPort"`
	Proto         string `json:"proto"`
}

type dockerRawContainer struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	Image  string            `json:"Image"`
	State  string            `json:"State"`
	Status string            `json:"Status"`
	Labels map[string]string `json:"Labels"`
	Ports  []struct {
		IP          string `json:"IP"`
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	} `json:"Ports"`
}

func dockerClient(socketPath string, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socketPath)
			},
		},
	}
}

func checkSocket(socketPath string) error {
	if socketPath == "" {
		return fmt.Errorf("未配置 docker socket 路径")
	}
	if _, err := os.Stat(socketPath); err != nil {
		return fmt.Errorf("docker socket 不可用 (%s): %v", socketPath, err)
	}
	return nil
}

// ListContainers queries GET /containers/json?all=1 over the unix socket.
// Callers degrade to available:false on error (socket not mounted, etc.).
func ListContainers(ctx context.Context, socketPath string) ([]Container, error) {
	if err := checkSocket(socketPath); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://docker/containers/json?all=1", nil)
	if err != nil {
		return nil, err
	}
	resp, err := dockerClient(socketPath, 5*time.Second).Do(req)
	if err != nil {
		return nil, fmt.Errorf("docker API 请求失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("docker API 返回 %d", resp.StatusCode)
	}
	var raw []dockerRawContainer
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&raw); err != nil {
		return nil, fmt.Errorf("解析 docker API 响应失败: %w", err)
	}
	out := []Container{}
	for _, rc := range raw {
		c := Container{
			ID: rc.ID, Image: rc.Image, State: rc.State, Status: rc.Status,
			Ports: []ContainerPort{},
		}
		if len(rc.Names) > 0 {
			c.Name = strings.TrimPrefix(rc.Names[0], "/")
		}
		for _, key := range []string{"leopanel.url", "homepage.href", "sun-panel.url"} {
			if v := strings.TrimSpace(rc.Labels[key]); v != "" {
				c.WebURL = v
				break
			}
		}
		for _, key := range []string{"leopanel.icon", "homepage.icon", "sun-panel.icon"} {
			if v := strings.TrimSpace(rc.Labels[key]); v != "" {
				c.Icon = v
				break
			}
		}
		seen := map[ContainerPort]bool{}
		for _, p := range rc.Ports {
			pm := ContainerPort{HostIP: p.IP, HostPort: p.PublicPort,
				ContainerPort: p.PrivatePort, Proto: p.Type}
			if pm.Proto == "" {
				pm.Proto = "tcp"
			}
			if seen[pm] {
				continue
			}
			seen[pm] = true
			c.Ports = append(c.Ports, pm)
		}
		sort.Slice(c.Ports, func(i, j int) bool {
			if c.Ports[i].HostPort != c.Ports[j].HostPort {
				return c.Ports[i].HostPort < c.Ports[j].HostPort
			}
			return c.Ports[i].ContainerPort < c.Ports[j].ContainerPort
		})
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// --- container resource stats (Docker stats API, one-shot) ---

type dockerStats struct {
	CPUStats struct {
		CPUUsage struct {
			TotalUsage  uint64   `json:"total_usage"`
			PercpuUsage []uint64 `json:"percpu_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs     int    `json:"online_cpus"`
	} `json:"cpu_stats"`
	PreCPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
	} `json:"precpu_stats"`
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
}

// applyStats folds one stats payload into the container view using the
// official Docker CPU formula; memory usage excludes page cache
// (cgroup v1 "cache", v2 "inactive_file") like `docker stats` does.
func applyStats(c *Container, st dockerStats) {
	cpuDelta := float64(st.CPUStats.CPUUsage.TotalUsage) -
		float64(st.PreCPUStats.CPUUsage.TotalUsage)
	systemDelta := float64(st.CPUStats.SystemCPUUsage) -
		float64(st.PreCPUStats.SystemCPUUsage)
	cpus := st.CPUStats.OnlineCPUs
	if cpus <= 0 {
		cpus = len(st.CPUStats.CPUUsage.PercpuUsage)
	}
	if cpus <= 0 {
		cpus = 1
	}
	if cpuDelta > 0 && systemDelta > 0 {
		pct := cpuDelta / systemDelta * float64(cpus) * 100
		c.CPUPercent = &pct
	}
	usage := st.MemoryStats.Usage
	for _, key := range []string{"inactive_file", "cache"} {
		if cache, ok := st.MemoryStats.Stats[key]; ok && usage > cache {
			usage -= cache
			break
		}
	}
	c.MemoryUsageBytes = usage
	c.MemoryLimitBytes = st.MemoryStats.Limit
	if st.MemoryStats.Limit > 0 {
		pct := float64(usage) / float64(st.MemoryStats.Limit) * 100
		c.MemoryPercent = &pct
	}
}

func fetchContainerStats(ctx context.Context, socketPath, id string) (dockerStats, error) {
	var out dockerStats
	if !ValidContainerID(id) {
		return out, fmt.Errorf("容器 id 无效")
	}
	endpoint := "http://docker/containers/" + url.PathEscape(id) + "/stats?stream=false"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return out, err
	}
	resp, err := dockerClient(socketPath, 4*time.Second).Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return out, fmt.Errorf("docker stats 返回 %d", resp.StatusCode)
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out)
	return out, err
}

// ListContainersWithStats lists containers and, for running ones, fills in
// CPU/memory usage via parallel one-shot stats calls (bounded fan-out).
// Individual stats failures leave that card without usage numbers instead
// of failing the whole list.
func ListContainersWithStats(ctx context.Context, socketPath string) ([]Container, error) {
	containers, err := ListContainers(ctx, socketPath)
	if err != nil {
		return nil, err
	}
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i := range containers {
		if containers[i].State != "running" && containers[i].State != "paused" {
			continue
		}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			if st, err := fetchContainerStats(ctx, socketPath, containers[idx].ID); err == nil {
				applyStats(&containers[idx], st)
			}
		}(i)
	}
	wg.Wait()
	return containers, nil
}

var containerIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// ValidContainerID guards the id path segment against injection.
func ValidContainerID(id string) bool { return containerIDPattern.MatchString(id) }

// ContainerAction runs start|stop|restart. Docker answers 204 on success
// and 304 when the container is already in the desired state; both are ok.
// Stop/restart get a 10s grace period inside Docker, so the client timeout
// is generous (30s) and bounded by the caller's context.
func ContainerAction(ctx context.Context, socketPath, id, action string) error {
	if action != "start" && action != "stop" && action != "restart" {
		return fmt.Errorf("不支持的操作：%s", action)
	}
	if !ValidContainerID(id) {
		return fmt.Errorf("容器 id 无效")
	}
	if err := checkSocket(socketPath); err != nil {
		return err
	}
	endpoint := "http://docker/containers/" + url.PathEscape(id) + "/" + action
	if action == "stop" || action == "restart" {
		endpoint += "?t=10"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := dockerClient(socketPath, 35*time.Second).Do(req)
	if err != nil {
		return fmt.Errorf("docker API 请求失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusNotModified:
		return nil
	case http.StatusNotFound:
		return fmt.Errorf("容器不存在（可能已被删除）")
	default:
		msg := strings.TrimSpace(string(body))
		var parsed struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(body, &parsed) == nil && parsed.Message != "" {
			msg = parsed.Message
		}
		if msg == "" {
			msg = fmt.Sprintf("docker API 返回 %d", resp.StatusCode)
		}
		return fmt.Errorf("%s", msg)
	}
}

// --- docker-containers widget ---

// ContainerList is one container-list answer with freshness, shared
// by the bound cards, this widget and MCP (single source, same
// stale labelling everywhere).
type ContainerList struct {
	Containers []Container
	FetchedAt  string // RFC3339 of last successful fetch, "" when never
	Stale      bool   // served past the fresh TTL while refreshing
}

type dockerWidgetData struct {
	Available  bool        `json:"available"`
	Error      string      `json:"error,omitempty"`
	Running    int         `json:"running"`
	Total      int         `json:"total"`
	Abnormal   int         `json:"abnormal"`
	Containers []Container `json:"containers"` // abnormal first, then running/stopped
	FetchedAt  string      `json:"fetchedAt,omitempty"`
	Stale      bool        `json:"stale,omitempty"`
}

// CacheTTLSeconds: a stale payload must not sit in the engine cache
// for the full refresh interval — retry in 2s so the widget turns
// fresh as soon as the background refresh lands.
func (d dockerWidgetData) CacheTTLSeconds() int {
	if d.Stale {
		return 2
	}
	return 0
}

func isAbnormalState(state string) bool {
	return state == "exited" || state == "restarting" || state == "dead"
}

func dockerContainersWidget() *Widget {
	return &Widget{
		ID:          "docker-containers",
		Name:        "Docker 容器",
		Description: "每个容器一张卡：站点图标、状态、CPU/RAM 占用（需挂载 docker.sock；未挂载时显示不可用）。开启容器启停后可在卡片上直接启停。",
		RefreshSec:  10,
		DefaultSize: "2x2",
		ParamsSchema: []ParamSchema{
			{Key: "refreshSec", Label: "刷新间隔（秒）", Type: "number", Default: 10},
		},
		Fetch: func(ctx context.Context, deps *Deps, _ map[string]any) (any, error) {
			var list ContainerList
			var err error
			if deps.Containers != nil {
				list, err = deps.Containers(ctx)
			} else {
				list.Containers, err = ListContainersWithStats(ctx, deps.DockerSocket)
			}
			containers := list.Containers
			if err != nil {
				// Degrade as data, not an envelope error: the card explains
				// the missing socket instead of looking broken.
				return dockerWidgetData{Available: false, Error: err.Error(),
					Containers: []Container{}}, nil
			}
			data := dockerWidgetData{Available: true, Total: len(containers),
				Containers: []Container{}, FetchedAt: list.FetchedAt, Stale: list.Stale}
			for _, c := range containers {
				if c.State == "running" {
					data.Running++
				}
				if isAbnormalState(c.State) {
					data.Abnormal++
				}
			}
			sorted := append([]Container{}, containers...)
			sort.SliceStable(sorted, func(i, j int) bool {
				return containerRank(sorted[i].State) < containerRank(sorted[j].State)
			})
			data.Containers = sorted
			return data, nil
		},
	}
}

func containerRank(state string) int {
	switch {
	case isAbnormalState(state):
		return 0
	case state == "running":
		return 1
	default:
		return 2
	}
}

// ImageLabels returns the OCI labels of an image (GET /images/{name}/json).
// The container list only carries container labels, so version/revision
// identification needs the image itself. Missing image -> error.
func ImageLabels(ctx context.Context, socketPath, image string) (map[string]string, error) {
	if err := checkSocket(socketPath); err != nil {
		return nil, err
	}
	if strings.TrimSpace(image) == "" {
		return nil, fmt.Errorf("镜像名为空")
	}
	// Image refs contain slashes/colons the daemon expects verbatim.
	endpoint := "http://docker/images/" +
		strings.NewReplacer("?", "%3F", "#", "%23", " ", "%20").Replace(image) + "/json"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := dockerClient(socketPath, 5*time.Second).Do(req)
	if err != nil {
		return nil, fmt.Errorf("docker API 请求失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil, fmt.Errorf("docker 镜像查询返回 %d", resp.StatusCode)
	}
	var payload struct {
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("解析 docker 镜像响应失败: %w", err)
	}
	if payload.Config.Labels == nil {
		return map[string]string{}, nil
	}
	return payload.Config.Labels, nil
}
