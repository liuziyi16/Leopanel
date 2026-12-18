package dockerports

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
)

// Sample /proc/net rows. Ports are hex: 0BB8=3000, 1F90=8080,
// 0035=53, 14E9=5353, C350=50000 (ephemeral, connected).
const probeSample = `@@net tcp
  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:0BB8 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 11111 1 0000000000000000 100 0 0 10 0
   1: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 22222 1 0000000000000000 100 0 0 10 0
   2: 0100007F:C350 0100007F:0BB8 01 00000000:00000000 00:00000000 00000000  1000        0 33333 1 0000000000000000 100 0 0 10 0
   3: 00000000:1388 00000000:0000 06 00000000:00000000 00:00000000 00000000  1000        0 44444 1 0000000000000000 100 0 0 10 0
@@net tcp6
   0: 00000000000000000000000000000000:0BB8 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 55555 1 0000000000000000 100 0 0 10 0
   1: 00000000000000000000000001000000:0CEA 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 66666 1 0000000000000000 100 0 0 10 0
@@net udp
  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
  10: 00000000:0035 00000000:0000 07 00000000:00000000 00:00000000 00000000  1000        0 77777 2 0000000000000000 0
  11: 0100007F:C351 08080808:0035 01 00000000:00000000 00:00000000 00000000  1000        0 88888 2 0000000000000000 0
@@net udp6
  12: 00000000000000000000000000000000:14E9 00000000000000000000000000000000:0000 07 00000000:00000000 00:00000000 00000000  1000        0 99999 2 0000000000000000 0
@@fds
/proc/1/fd:
total 0
lrwx------ 1 root root 64 Dec 14 10:00 0 -> /dev/null
lrwx------ 1 root root 64 Dec 14 10:00 3 -> socket:[11111]
lrwx------ 1 root root 64 Dec 14 10:00 4 -> socket:[55555]
lrwx------ 1 root root 64 Dec 14 10:00 5 -> socket:[77777]
/proc/7/fd:
lrwx------ 1 root root 64 Dec 14 10:00 3 -> socket:[33333]
lrwx------ 1 root root 64 Dec 14 10:00 4 -> socket:[99999]
socket:[66666]
`

func TestParseProbeOutput(t *testing.T) {
	ports, ok := parseProbeOutput(probeSample)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	// Owned listening: 3000/tcp (v4+v6 deduped), 3306/tcp6 (0CEA),
	// 53/udp, 5353/udp6. Excluded: 8080 (other host process, inode
	// 22222 not owned), 50000 (ESTABLISHED), 5000 (TIME_WAIT 06),
	// connected UDP 50001.
	want := []PortMapping{
		{HostPort: 53, ContainerPort: 53, Proto: "udp", Source: SourceListen},
		{HostPort: 3000, ContainerPort: 3000, Proto: "tcp", Source: SourceListen},
		{HostPort: 3306, ContainerPort: 3306, Proto: "tcp", Source: SourceListen},
		{HostPort: 5353, ContainerPort: 5353, Proto: "udp", Source: SourceListen},
	}
	if len(ports) != len(want) {
		t.Fatalf("ports = %+v, want %+v", ports, want)
	}
	for i := range want {
		if ports[i] != want[i] {
			t.Errorf("ports[%d] = %+v, want %+v", i, ports[i], want[i])
		}
	}
}

func TestParseProbeOutputNoFdAccess(t *testing.T) {
	// No fd section / unreadable: ownership unknown -> not ok, so the
	// caller falls back instead of claiming all host ports.
	out := "@@net tcp\n   0: 00000000:0BB8 00000000:0000 0A 00000000:00000000 00:00000000 00000000 1000 0 11111 1 x\n@@fds\n"
	if ports, ok := parseProbeOutput(out); ok || ports != nil {
		t.Errorf("ports=%v ok=%v, want nil,false", ports, ok)
	}
	if _, ok := parseProbeOutput(""); ok {
		t.Error("empty output ok=true, want false")
	}
	if _, ok := parseProbeOutput("sh: not found\n"); ok {
		t.Error("garbage ok=true, want false")
	}
}

func TestParseProcNetLine(t *testing.T) {
	cases := []struct {
		line, table string
		port        int
		ok          bool
	}{
		{" 0: 00000000:1F90 00000000:0000 0A 0 0 0 0 0 4242", "tcp", 8080, true},
		{" 0: 00000000000000000000000000000000:01BB 00000000000000000000000000000000:0000 0A 0 0 0 0 0 4242", "tcp6", 443, true},
		{" 0: 00000000:0035 00000000:0000 07 0 0 0 0 0 4242", "udp", 53, true},
		{" 0: 00000000:0035 00000000:0000 01 0 0 0 0 0 4242", "udp", 0, false}, // connected
		{" 0: 00000000:1F90 00000000:0000 01 0 0 0 0 0 4242", "tcp", 0, false}, // established
		{" 0: 00000000:0000 00000000:0000 0A 0 0 0 0 0 4242", "tcp", 0, false}, // port 0
		{" 0: 00000000:1F90 00000000:0000 0A 0 0 0 0 0 0", "tcp", 0, false},    // inode 0
		{"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode", "tcp", 0, false},
		{"garbage", "tcp", 0, false},
		{"", "udp6", 0, false},
	}
	for _, c := range cases {
		port, inode, ok := parseProcNetLine(c.line, c.table)
		if ok != c.ok || (ok && (port != c.port || inode != "4242")) {
			t.Errorf("parseProcNetLine(%q,%s) = %d,%q,%v want %d,_,%v",
				c.line, c.table, port, inode, ok, c.port, c.ok)
		}
	}
}

func TestDeclaredPortsFromInspect(t *testing.T) {
	var cfg inspectConfig
	raw := `{"Config":{"ExposedPorts":{"3003/tcp":{},"53/udp":{},"8000-8010/tcp":{},"9090":{}},
		"Env":["PORT=3003","ADMIN_PORT=9000","PORT_DEBUG=9100","SUPPORT=1234","EXPORT=1",
		"HOSTNAME=abc","BAD_PORT=xyz","HUGE_PORT=99999","ZERO_PORT=0"]}}`
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	ports := declaredPortsFromInspect(cfg)
	want := []PortMapping{
		{HostPort: 53, ContainerPort: 53, Proto: "udp", Source: SourceDeclared},
		{HostPort: 3003, ContainerPort: 3003, Proto: "tcp", Source: SourceDeclared}, // declared beats env
		{HostPort: 8000, ContainerPort: 8000, Proto: "tcp", Source: SourceDeclared},
		{HostPort: 9000, ContainerPort: 9000, Proto: "tcp", Source: SourceEnv},
		{HostPort: 9090, ContainerPort: 9090, Proto: "tcp", Source: SourceDeclared},
		{HostPort: 9100, ContainerPort: 9100, Proto: "tcp", Source: SourceEnv},
	}
	if len(ports) != len(want) {
		t.Fatalf("ports = %+v, want %+v", ports, want)
	}
	for i := range want {
		if ports[i] != want[i] {
			t.Errorf("ports[%d] = %+v, want %+v", i, ports[i], want[i])
		}
	}
}

func TestConflictsIncludeHostPorts(t *testing.T) {
	containers := []Container{
		{Name: "moviepilot", State: "running", NetworkMode: "host",
			Ports: []PortMapping{{HostPort: 3003, ContainerPort: 3003, Proto: "tcp", Source: SourceListen}}},
		{Name: "other", State: "running",
			Ports: []PortMapping{{HostPort: 3003, ContainerPort: 80, Proto: "tcp"}}},
		{Name: "guessed", State: "running", NetworkMode: "host",
			Ports: []PortMapping{{HostPort: 8080, ContainerPort: 8080, Proto: "tcp", Source: SourceEnv}}},
		{Name: "web", State: "running",
			Ports: []PortMapping{{HostPort: 8080, ContainerPort: 80, Proto: "tcp"}}},
	}
	got := conflicts(containers, []store.ManualPort{})
	if len(got) != 1 || got[0] != 3003 {
		t.Errorf("conflicts = %v, want [3003] (env guess must not conflict)", got)
	}
}

func TestDemuxExecStream(t *testing.T) {
	frame := func(typ byte, payload string) []byte {
		b := make([]byte, 8+len(payload))
		b[0] = typ
		binary.BigEndian.PutUint32(b[4:8], uint32(len(payload)))
		copy(b[8:], payload)
		return b
	}
	raw := bytes.Join([][]byte{
		frame(1, "@@net tcp\n"),
		frame(2, "cat: /proc/net/udp6: No such file\n"),
		frame(1, "@@fds\nsocket:[1]\n"),
	}, nil)
	out, err := demuxExecStream(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if out != "@@net tcp\n@@fds\nsocket:[1]\n" {
		t.Errorf("out = %q", out)
	}
	// Plain (non-multiplexed) output passes through.
	out, err = demuxExecStream(strings.NewReader("@@net tcp\n"))
	if err != nil || out != "@@net tcp\n" {
		t.Errorf("plain out = %q err=%v", out, err)
	}
	// Stderr-only (e.g. sh missing) yields empty stdout.
	out, err = demuxExecStream(bytes.NewReader(frame(2, "exec: sh: not found")))
	if err != nil || out != "" {
		t.Errorf("stderr-only out = %q err=%v", out, err)
	}
}

// Regression: a host container whose probe found no ports caches an
// empty slice; a cache hit must return non-nil so JSON is "ports":[]
// not null (null crashed the ports tab render -> blank page after
// blocking a container reloaded the list inside the cache TTL).
func TestHostContainerPortsCacheEmptyNonNil(t *testing.T) {
	c := &Container{ID: "cache-empty-test", Name: "h", State: "running", NetworkMode: "host"}
	key := "sock\x00" + c.ID + "\x00" + c.State
	probeMu.Lock()
	probeCache[key] = probeCacheEntry{ports: []PortMapping{}, expires: time.Now().Add(time.Minute)}
	probeMu.Unlock()
	defer func() {
		probeMu.Lock()
		delete(probeCache, key)
		probeMu.Unlock()
	}()
	ports := hostContainerPorts(context.Background(), "sock", c)
	if ports == nil {
		t.Fatal("cache hit returned nil slice")
	}
	c.Ports = ports
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"ports":[]`) {
		t.Errorf("json = %s, want ports:[]", raw)
	}
	// applyBlocklist also normalizes nil ports.
	visible, _ := applyBlocklist([]Container{{Name: "x"}}, nil, false)
	if visible[0].Ports == nil {
		t.Error("applyBlocklist left Ports nil")
	}
}
