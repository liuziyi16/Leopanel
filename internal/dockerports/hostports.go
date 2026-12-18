package dockerports

// Host-network containers publish no port mappings, so the inventory
// used to show only "host 网络". To surface the ports they actually
// occupy we probe inside the container via the Docker exec API.
//
// Security: the exec command is a compile-time constant argv
// (["sh", "-c", probeScript]); no user/container data is ever
// interpolated into it. The container ID only appears in the API URL
// path (path-escaped, and it comes from Docker itself). The script is
// read-only: it cats /proc/net/{tcp,tcp6,udp,udp6} and lists process
// fd symlinks. It runs as the container's default user, never root.
//
// Why the fd scan: a host-network container shares the host network
// namespace, so /proc/net/tcp lists EVERY host socket, not just this
// container's. The PID namespace is still the container's own, so
// /proc/[pid]/fd only exposes this container's processes; matching
// socket inodes from the fd symlinks against /proc/net/* attributes
// listening sockets to this container. Without that filter every
// host container would appear to own every host port.
//
// Fallbacks (exec unavailable: no sh, distroless/scratch image, fd
// dirs unreadable because processes run as another user, stopped
// container): declared ports from inspect — Config.ExposedPorts
// (source "declared") plus PORT-like env vars (source "env", a guess).
// Results are cached per container for probeCacheTTL so opening the
// port tab repeatedly does not exec into containers every time.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Port sources for host-network containers. Ordinary published
// mappings keep Source == "".
const (
	SourceListen   = "listen"   // actually listening (exec probe of /proc)
	SourceDeclared = "declared" // Config.ExposedPorts from inspect
	SourceEnv      = "env"      // guessed from a PORT-like env var
)

const (
	probeTimeout  = 3 * time.Second
	probeCacheTTL = 60 * time.Second
	probeMaxBytes = 1 << 20
	probeParallel = 4
)

// probeScript is fixed; see the security note at the top of the file.
// Section markers let the parser split net tables from fd listings.
const probeScript = `for f in tcp tcp6 udp udp6; do echo "@@net $f"; cat /proc/net/$f 2>/dev/null; done; ` +
	`echo "@@fds"; ls -l /proc/[0-9]*/fd 2>/dev/null; ` +
	`for l in /proc/[0-9]*/fd/*; do readlink "$l" 2>/dev/null; done`

type probeCacheEntry struct {
	ports   []PortMapping
	expires time.Time
}

var (
	probeMu    sync.Mutex
	probeCache = map[string]probeCacheEntry{}
)

// enrichHostContainers fills Ports for host-network containers in
// place. Non-host containers are untouched. Probing runs with bounded
// parallelism; every failure degrades to declared/env ports (possibly
// none) rather than failing the whole inventory.
func enrichHostContainers(ctx context.Context, socketPath string, containers []Container, skip map[string]bool) {
	sem := make(chan struct{}, probeParallel)
	var wg sync.WaitGroup
	for i := range containers {
		c := &containers[i]
		if c.NetworkMode != "host" || c.ID == "" || skip[c.Name] {
			continue
		}
		wg.Add(1)
		go func(c *Container) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			c.Ports = hostContainerPorts(ctx, socketPath, c)
		}(c)
	}
	wg.Wait()
}

func hostContainerPorts(ctx context.Context, socketPath string, c *Container) []PortMapping {
	key := socketPath + "\x00" + c.ID + "\x00" + c.State
	probeMu.Lock()
	if e, ok := probeCache[key]; ok && time.Now().Before(e.expires) {
		// make+copy, not append(nil, ...): an empty cached result must
		// stay a non-nil slice or JSON renders "ports":null and the
		// frontend crashes reading .length (blank page after blocking
		// a container triggered a reload inside the cache TTL).
		ports := make([]PortMapping, len(e.ports))
		copy(ports, e.ports)
		probeMu.Unlock()
		return ports
	}
	probeMu.Unlock()

	ports := probeHostContainerPorts(ctx, socketPath, c)
	if ports == nil {
		ports = []PortMapping{}
	}
	sortPorts(ports)

	cached := make([]PortMapping, len(ports))
	copy(cached, ports)
	probeMu.Lock()
	probeCache[key] = probeCacheEntry{
		ports:   cached,
		expires: time.Now().Add(probeCacheTTL),
	}
	probeMu.Unlock()
	return ports
}

func probeHostContainerPorts(ctx context.Context, socketPath string, c *Container) []PortMapping {
	if c.State == "running" {
		pctx, cancel := context.WithTimeout(ctx, probeTimeout)
		out, err := execProbe(pctx, socketPath, c.ID)
		cancel()
		if err == nil {
			if ports, ok := parseProbeOutput(out); ok && len(ports) > 0 {
				return ports
			}
		}
	}
	// Stopped, exec failed, or nothing owned was listening: fall back
	// to what the image/container declares.
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	ports, err := declaredPorts(pctx, socketPath, c.ID)
	if err != nil {
		return nil
	}
	return ports
}

func sortPorts(ports []PortMapping) {
	sort.Slice(ports, func(i, j int) bool {
		if ports[i].HostPort != ports[j].HostPort {
			return ports[i].HostPort < ports[j].HostPort
		}
		return ports[i].Proto < ports[j].Proto
	})
}

// --- /proc parsing ---------------------------------------------------

var socketInodeRe = regexp.MustCompile(`socket:\[(\d+)\]`)

// parseProbeOutput parses probeScript output into listening ports
// owned by the container's processes. ok=false means the fd scan
// produced no socket inodes at all (unreadable /proc, no ls/readlink),
// so ownership cannot be established and the caller must fall back —
// returning the raw host-wide table would misattribute every port.
func parseProbeOutput(out string) ([]PortMapping, bool) {
	type sock struct {
		port  int
		proto string
		inode string
	}
	var socks []sock
	owned := map[string]bool{}
	section := ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "@@net ") {
			section = strings.TrimSpace(strings.TrimPrefix(line, "@@net "))
			continue
		}
		if line == "@@fds" {
			section = "fds"
			continue
		}
		switch section {
		case "tcp", "tcp6", "udp", "udp6":
			if port, inode, ok := parseProcNetLine(line, section); ok {
				proto := "tcp"
				if strings.HasPrefix(section, "udp") {
					proto = "udp"
				}
				socks = append(socks, sock{port: port, proto: proto, inode: inode})
			}
		case "fds":
			for _, m := range socketInodeRe.FindAllStringSubmatch(line, -1) {
				owned[m[1]] = true
			}
		}
	}
	if len(owned) == 0 {
		return nil, false
	}
	seen := map[PortMapping]bool{}
	ports := []PortMapping{}
	for _, s := range socks {
		if !owned[s.inode] {
			continue
		}
		pm := PortMapping{
			HostPort: s.port, ContainerPort: s.port,
			Proto: s.proto, Source: SourceListen,
		}
		if seen[pm] {
			continue
		}
		seen[pm] = true
		ports = append(ports, pm)
	}
	sortPorts(ports)
	return ports, true
}

// parseProcNetLine extracts (localPort, inode) from one /proc/net/*
// row when the socket is listening/bound: TCP state 0A (LISTEN),
// UDP state 07 (unconnected bound socket; connected UDP is 01 and
// its local port is usually ephemeral). Header and malformed rows
// return ok=false.
func parseProcNetLine(line, table string) (int, string, bool) {
	fields := strings.Fields(line)
	// sl local rem st tx:rx tr:tm retr uid timeout inode ...
	if len(fields) < 10 || !strings.HasSuffix(fields[0], ":") {
		return 0, "", false
	}
	st := fields[3]
	if strings.HasPrefix(table, "udp") {
		if st != "07" {
			return 0, "", false
		}
	} else if st != "0A" {
		return 0, "", false
	}
	colon := strings.LastIndex(fields[1], ":")
	if colon < 0 {
		return 0, "", false
	}
	port64, err := strconv.ParseInt(fields[1][colon+1:], 16, 32)
	if err != nil || port64 <= 0 || port64 > 65535 {
		return 0, "", false
	}
	inode := fields[9]
	if inode == "" || inode == "0" {
		return 0, "", false
	}
	return int(port64), inode, true
}

// --- declared / env fallback -----------------------------------------

type inspectConfig struct {
	Config struct {
		ExposedPorts map[string]json.RawMessage `json:"ExposedPorts"`
		Env          []string                   `json:"Env"`
	} `json:"Config"`
}

// portEnvKey matches PORT, *_PORT and PORT_* env names (but not
// SUPPORT / EXPORT / PORTAL).
func portEnvKey(key string) bool {
	return key == "PORT" || strings.HasSuffix(key, "_PORT") ||
		strings.HasPrefix(key, "PORT_")
}

// declaredPortsFromInspect is the pure part of the fallback, split
// out for tests. ExposedPorts wins over an env guess for the same
// port+proto.
func declaredPortsFromInspect(cfg inspectConfig) []PortMapping {
	byKey := map[string]PortMapping{}
	add := func(port int, proto, source string) {
		if port <= 0 || port > 65535 {
			return
		}
		if proto != "udp" {
			proto = "tcp"
		}
		k := fmt.Sprintf("%d/%s", port, proto)
		if old, ok := byKey[k]; ok && old.Source == SourceDeclared {
			return
		}
		byKey[k] = PortMapping{
			HostPort: port, ContainerPort: port, Proto: proto, Source: source,
		}
	}
	for spec := range cfg.Config.ExposedPorts {
		// "3003/tcp", "53/udp", occasionally bare "8080" or a range
		// "8000-8010/tcp" (take the first port of a range).
		proto := "tcp"
		num := spec
		if i := strings.LastIndex(spec, "/"); i >= 0 {
			num, proto = spec[:i], strings.ToLower(spec[i+1:])
		}
		if i := strings.Index(num, "-"); i >= 0 {
			num = num[:i]
		}
		if port, err := strconv.Atoi(strings.TrimSpace(num)); err == nil {
			add(port, proto, SourceDeclared)
		}
	}
	for _, kv := range cfg.Config.Env {
		eq := strings.Index(kv, "=")
		if eq <= 0 || !portEnvKey(kv[:eq]) {
			continue
		}
		if port, err := strconv.Atoi(strings.TrimSpace(kv[eq+1:])); err == nil {
			add(port, "tcp", SourceEnv)
		}
	}
	ports := make([]PortMapping, 0, len(byKey))
	for _, pm := range byKey {
		ports = append(ports, pm)
	}
	sortPorts(ports)
	return ports
}

func declaredPorts(ctx context.Context, socketPath, id string) ([]PortMapping, error) {
	client := dockerHTTPClient(socketPath, probeTimeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://docker/containers/"+url.PathEscape(id)+"/json", nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("docker inspect 返回 %d", resp.StatusCode)
	}
	var cfg inspectConfig
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&cfg); err != nil {
		return nil, err
	}
	return declaredPortsFromInspect(cfg), nil
}

// --- Docker exec ------------------------------------------------------

func dockerHTTPClient(socketPath string, timeout time.Duration) *http.Client {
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

// execProbe runs the fixed probeScript in the container and returns
// its stdout. Any failure (no sh, exec denied, timeout) is an error;
// the caller falls back to declared ports.
func execProbe(ctx context.Context, socketPath, id string) (string, error) {
	client := dockerHTTPClient(socketPath, probeTimeout)
	createBody, _ := json.Marshal(map[string]any{
		"AttachStdout": true,
		"AttachStderr": true,
		// Fixed argv only — see the security note at the top.
		"Cmd": []string{"sh", "-c", probeScript},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"http://docker/containers/"+url.PathEscape(id)+"/exec",
		bytes.NewReader(createBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		io.Copy(io.Discard, resp.Body)
		return "", fmt.Errorf("docker exec 创建返回 %d", resp.StatusCode)
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&created); err != nil {
		return "", err
	}
	if created.ID == "" {
		return "", fmt.Errorf("docker exec 未返回 id")
	}
	return execStart(ctx, socketPath, created.ID)
}

// execStart starts the exec instance over a raw unix-socket HTTP
// exchange: Docker hijacks the connection and streams multiplexed
// stdout/stderr frames, which net/http's client does not reliably
// surface as a response body.
func execStart(ctx context.Context, socketPath, execID string) (string, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", socketPath)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	body := `{"Detach":false,"Tty":false}`
	_, err = fmt.Fprintf(conn,
		"POST /exec/%s/start HTTP/1.1\r\nHost: docker\r\n"+
			"Content-Type: application/json\r\nContent-Length: %d\r\n"+
			"Connection: close\r\n\r\n%s",
		url.PathEscape(execID), len(body), body)
	if err != nil {
		return "", err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return "", fmt.Errorf("docker exec 启动返回 %d", resp.StatusCode)
	}
	// After the headers the stream is raw multiplexed frames; read
	// from the buffered reader, not resp.Body (chunked decoding does
	// not apply to a hijacked connection, and Docker sends no
	// Content-Length here). If a daemon does use chunked encoding,
	// resp.Body handles it — detect via TransferEncoding.
	var stream io.Reader = br
	if len(resp.TransferEncoding) > 0 {
		stream = resp.Body
	}
	return demuxExecStream(io.LimitReader(stream, probeMaxBytes))
}

// demuxExecStream decodes Docker's multiplexed stream format:
// 8-byte header [streamType, 0,0,0, sizeBE32] + payload.
// Stream 1 = stdout, 2 = stderr (discarded). A stream that does not
// look multiplexed (some daemons/proxies) is returned as-is.
func demuxExecStream(r io.Reader) (string, error) {
	raw, err := io.ReadAll(r)
	if err != nil && len(raw) == 0 {
		return "", err
	}
	var out bytes.Buffer
	frames := 0
	rest := raw
	for len(rest) >= 8 {
		typ := rest[0]
		if typ > 2 || rest[1] != 0 || rest[2] != 0 || rest[3] != 0 {
			break
		}
		size := int(binary.BigEndian.Uint32(rest[4:8]))
		if size < 0 || size > len(rest)-8 {
			break
		}
		frames++
		if typ == 1 {
			out.Write(rest[8 : 8+size])
		}
		rest = rest[8+size:]
	}
	if frames == 0 {
		// Not multiplexed (some daemons/proxies): surface raw text so
		// parseProbeOutput can still try (it will fall back cleanly).
		return string(raw), nil
	}
	return out.String(), nil
}
