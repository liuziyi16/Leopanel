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
}

type ContainerPort struct {
	HostIP        string `json:"hostIp"`
	HostPort      int    `json:"hostPort"`
	ContainerPort int    `json:"containerPort"`
	Proto         string `json:"proto"`
}

type dockerRawContainer struct {
	ID     string   `json:"Id"`
	Names  []string `json:"Names"`
	Image  string   `json:"Image"`
	State  string   `json:"State"`
	Status string   `json:"Status"`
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

type dockerWidgetData struct {
	Available  bool        `json:"available"`
	Error      string      `json:"error,omitempty"`
	Running    int         `json:"running"`
	Total      int         `json:"total"`
	Abnormal   int         `json:"abnormal"`
	Containers []Container `json:"containers"` // abnormal first, then running, capped
}

func isAbnormalState(state string) bool {
	return state == "exited" || state == "restarting" || state == "dead"
}

func dockerContainersWidget() *Widget {
	return &Widget{
		ID:          "docker-containers",
		Name:        "Docker 容器",
		Description: "容器运行数与异常状态（需挂载 docker.sock；未挂载时显示不可用）。开启容器启停后可在卡片上直接启停。",
		RefreshSec:  30,
		DefaultSize: "2x1",
		Fetch: func(ctx context.Context, deps *Deps, _ map[string]any) (any, error) {
			containers, err := ListContainers(ctx, deps.DockerSocket)
			if err != nil {
				// Degrade as data, not an envelope error: the card explains
				// the missing socket instead of looking broken.
				return dockerWidgetData{Available: false, Error: err.Error(),
					Containers: []Container{}}, nil
			}
			data := dockerWidgetData{Available: true, Total: len(containers),
				Containers: []Container{}}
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
			if len(sorted) > 8 {
				sorted = sorted[:8]
			}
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
