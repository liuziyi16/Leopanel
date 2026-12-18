// Package dockerports reads container port mappings from the Docker API
// over the unix socket. Host-network containers publish no mappings, so
// their occupied ports are probed inside the container (see
// hostports.go; fixed read-only exec command, declared-port fallback).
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
	// Source is set only for host-network containers, where HostPort
	// == ContainerPort: "listen" (actually listening, probed via
	// /proc), "declared" (ExposedPorts) or "env" (PORT-like env var
	// guess). Empty for ordinary published mappings.
	Source string `json:"source,omitempty"`
}

type Container struct {
	ID          string        `json:"-"`
	Name        string        `json:"name"`
	Image       string        `json:"image"`
	State       string        `json:"state"`
	NetworkMode string        `json:"networkMode"`
	Ports       []PortMapping `json:"ports"`
	Blocked     bool          `json:"blocked,omitempty"`
}

// BlockedEntry is one blocklisted container name, with live info when
// the container still exists (so the UI can show what would come back).
type BlockedEntry struct {
	Name      string `json:"name"`
	Exists    bool   `json:"exists"`
	Image     string `json:"image,omitempty"`
	State     string `json:"state,omitempty"`
	PortCount int    `json:"portCount"`
}

type Result struct {
	DockerAvailable bool               `json:"dockerAvailable"`
	DockerError     string             `json:"dockerError"`
	Containers      []Container        `json:"containers"`
	Blocked         []BlockedEntry     `json:"blocked"`
	Manual          []store.ManualPort `json:"manual"`
	Conflicts       []int              `json:"conflicts"`
}

type dockerContainer struct {
	ID    string   `json:"Id"`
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
// and merges in manual entries + conflict detection. Blocklisted
// containers (by name) are hidden from Containers and never count
// toward conflicts; they are reported in Blocked for restore.
// includeBlocked keeps them in Containers too, flagged Blocked.
func List(ctx context.Context, socketPath string, manual []store.ManualPort,
	blockedNames []string, includeBlocked bool) Result {
	res := Result{
		Containers: []Container{},
		Blocked:    []BlockedEntry{},
		Manual:     manual,
		Conflicts:  []int{},
	}
	if res.Manual == nil {
		res.Manual = []store.ManualPort{}
	}
	containers, err := fetchContainers(ctx, socketPath)
	if err != nil {
		res.DockerError = err.Error()
		// Blocklist still reported (names only) so restore works offline.
		for _, name := range blockedNames {
			res.Blocked = append(res.Blocked, BlockedEntry{Name: name})
		}
	} else {
		res.DockerAvailable = true
		// Probe host-network containers for their real ports; skip
		// blocklisted ones unless they are being shown anyway.
		skip := map[string]bool{}
		if !includeBlocked {
			for _, n := range blockedNames {
				skip[n] = true
			}
		}
		enrichHostContainers(ctx, socketPath, containers, skip)
		res.Containers, res.Blocked = applyBlocklist(containers, blockedNames, includeBlocked)
	}
	res.Conflicts = conflicts(res.Containers, res.Manual)
	return res
}

// applyBlocklist splits containers into visible + blocked entries.
// Conflicts are computed on the visible set only (callers pass the
// returned visible list; with includeBlocked the flagged entries are
// skipped by conflicts()).
func applyBlocklist(containers []Container, blockedNames []string,
	includeBlocked bool) ([]Container, []BlockedEntry) {
	blocked := map[string]bool{}
	for _, n := range blockedNames {
		blocked[n] = true
	}
	visible := []Container{}
	entries := map[string]*BlockedEntry{}
	for _, name := range blockedNames {
		entries[name] = &BlockedEntry{Name: name}
	}
	for _, c := range containers {
		if c.Ports == nil {
			c.Ports = []PortMapping{}
		}
		if blocked[c.Name] {
			e := entries[c.Name]
			e.Exists = true
			e.Image = c.Image
			e.State = c.State
			e.PortCount = len(c.Ports)
			if includeBlocked {
				c.Blocked = true
				visible = append(visible, c)
			}
			continue
		}
		visible = append(visible, c)
	}
	out := []BlockedEntry{}
	for _, name := range blockedNames {
		out = append(out, *entries[name])
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return visible, out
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
			ID:          rc.ID,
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

// conflicts returns host ports claimed by more than one distinct source
// on the same protocol with overlapping bind IPs (tcp/53 vs udp/53, or
// 127.0.0.1:8080 vs 192.168.x:8080, do not conflict). Only running
// containers count; manual entries always count (bind IP unknown =
// overlaps everything). Env guesses never raise a conflict.
func conflicts(containers []Container, manual []store.ManualPort) []int {
	type claim struct{ source, proto, ip string }
	claims := map[int][]claim{}
	add := func(port int, c claim) {
		if port <= 0 {
			return
		}
		if c.proto == "" {
			c.proto = "tcp"
		}
		claims[port] = append(claims[port], c)
	}
	for _, c := range containers {
		if c.State != "running" || c.Blocked {
			continue
		}
		for _, p := range c.Ports {
			if p.Source == SourceEnv {
				continue
			}
			add(p.HostPort, claim{"container:" + c.Name, strings.ToLower(p.Proto), p.HostIP})
		}
	}
	for _, m := range manual {
		add(m.Port, claim{fmt.Sprintf("manual:%d", m.ID), strings.ToLower(m.Proto), ""})
	}
	wildcard := func(ip string) bool {
		return ip == "" || ip == "0.0.0.0" || ip == "::" || ip == "[::]"
	}
	out := []int{}
	for port, cs := range claims {
		conflict := false
		for i := 0; i < len(cs) && !conflict; i++ {
			for j := i + 1; j < len(cs); j++ {
				if cs[i].source == cs[j].source || cs[i].proto != cs[j].proto {
					continue
				}
				if wildcard(cs[i].ip) || wildcard(cs[j].ip) || cs[i].ip == cs[j].ip {
					conflict = true
					break
				}
			}
		}
		if conflict {
			out = append(out, port)
		}
	}
	sort.Ints(out)
	return out
}
