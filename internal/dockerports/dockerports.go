// Package dockerports reads container port mappings from the Docker API
// over the unix socket. Read-only: only GET /containers/json is used.
// Note mounting docker.sock is effectively host-root equivalent; see the
// project proposal §7 for the accepted tradeoff.
package dockerports

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
)

type PortMapping struct {
	HostIP        string `json:"hostIp"`
	HostPort      int    `json:"hostPort"`
	ContainerPort int    `json:"containerPort"`
	Proto         string `json:"proto"`
}

type Container struct {
	Name        string        `json:"name"`
	Image       string        `json:"image"`
	State       string        `json:"state"`
	NetworkMode string        `json:"networkMode"`
	Ports       []PortMapping `json:"ports"`
}

type Result struct {
	DockerAvailable bool               `json:"dockerAvailable"`
	DockerError     string             `json:"dockerError"`
	Containers      []Container        `json:"containers"`
	Manual          []store.ManualPort `json:"manual"`
	Conflicts       []int              `json:"conflicts"`
}

type dockerContainer struct {
	Names []string `json:"Names"`
	Image string   `json:"Image"`
	State string   `json:"State"`
	Ports []struct {
		IP          string `json:"IP"`
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	} `json:"Ports"`
	HostConfig struct {
		NetworkMode string `json:"NetworkMode"`
	} `json:"HostConfig"`
	NetworkSettings struct {
		Networks map[string]json.RawMessage `json:"Networks"`
	} `json:"NetworkSettings"`
}

// List queries Docker (degrading gracefully when the socket is missing)
// and merges in manual entries + conflict detection.
func List(ctx context.Context, socketPath string, manual []store.ManualPort) Result {
	res := Result{
		Containers: []Container{},
		Manual:     manual,
		Conflicts:  []int{},
	}
	if res.Manual == nil {
		res.Manual = []store.ManualPort{}
	}
	containers, err := fetchContainers(ctx, socketPath)
	if err != nil {
		res.DockerError = err.Error()
	} else {
		res.DockerAvailable = true
		res.Containers = containers
	}
	res.Conflicts = conflicts(res.Containers, res.Manual)
	return res
}

func fetchContainers(ctx context.Context, socketPath string) ([]Container, error) {
	if _, err := os.Stat(socketPath); err != nil {
		return nil, fmt.Errorf("docker socket 不可用 (%s): %v", socketPath, err)
	}
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socketPath)
			},
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://docker/containers/json?all=1", nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("docker API 请求失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("docker API 返回 %d", resp.StatusCode)
	}
	var raw []dockerContainer
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&raw); err != nil {
		return nil, fmt.Errorf("解析 docker API 响应失败: %w", err)
	}
	out := []Container{}
	for _, rc := range raw {
		c := Container{
			Image:       rc.Image,
			State:       rc.State,
			NetworkMode: rc.HostConfig.NetworkMode,
			Ports:       []PortMapping{},
		}
		if len(rc.Names) > 0 {
			c.Name = strings.TrimPrefix(rc.Names[0], "/")
		}
		if c.NetworkMode == "" {
			c.NetworkMode = networkModeFromNetworks(rc.NetworkSettings.Networks)
		}
		seen := map[PortMapping]bool{}
		for _, p := range rc.Ports {
			pm := PortMapping{
				HostIP: p.IP, HostPort: p.PublicPort,
				ContainerPort: p.PrivatePort, Proto: p.Type,
			}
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

func networkModeFromNetworks(networks map[string]json.RawMessage) string {
	if _, ok := networks["host"]; ok {
		return "host"
	}
	names := make([]string, 0, len(networks))
	for name := range networks {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) > 0 {
		return names[0]
	}
	return "bridge"
}

// conflicts returns host ports claimed by more than one distinct source.
// Only running containers count (a stopped container's declared mapping
// does not actually hold the port); manual entries always count. The same
// container mapping one port for both tcp and udp is not a conflict.
func conflicts(containers []Container, manual []store.ManualPort) []int {
	sources := map[int]map[string]bool{}
	add := func(port int, source string) {
		if port <= 0 {
			return
		}
		if sources[port] == nil {
			sources[port] = map[string]bool{}
		}
		sources[port][source] = true
	}
	for _, c := range containers {
		if c.State != "running" {
			continue
		}
		for _, p := range c.Ports {
			add(p.HostPort, "container:"+c.Name)
		}
	}
	for _, m := range manual {
		add(m.Port, fmt.Sprintf("manual:%d", m.ID))
	}
	out := []int{}
	for port, srcs := range sources {
		if len(srcs) > 1 {
			out = append(out, port)
		}
	}
	sort.Ints(out)
	return out
}
