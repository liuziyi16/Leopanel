package widgets

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
	_ "modernc.org/sqlite"
)

func TestCatalogComplete(t *testing.T) {
	want := []string{"nas-status", "docker-containers", "health-check",
		"device-online", "countdown", "briefing-link", "todo-summary", "magpie-usage",
		"calendar", "media-recommendations", "weather", "important-dates", "github-trending",
		"moviepilot-subscriptions"}
	reg := DefaultRegistry()
	if len(reg.Catalog()) != len(want) {
		t.Fatalf("catalog size = %d, want %d", len(reg.Catalog()), len(want))
	}
	for _, id := range want {
		w, ok := reg.Get(id)
		if !ok {
			t.Fatalf("missing widget %s", id)
		}
		if w.Name == "" || w.Description == "" || w.RefreshSec <= 0 || !ValidSize(w.DefaultSize) {
			t.Errorf("widget %s incomplete metadata: %+v", id, w)
		}
		for _, p := range w.ParamsSchema {
			switch p.Type {
			case "text", "number", "url", "url-list", "date":
			default:
				t.Errorf("widget %s param %s bad type %q", id, p.Key, p.Type)
			}
		}
		if _, err := ValidateParams(w, nil); err != nil {
			t.Errorf("widget %s defaults do not validate: %v", id, err)
		}
	}
}

func TestValidateParams(t *testing.T) {
	reg := DefaultRegistry()
	health, _ := reg.Get("health-check")
	params, err := ValidateParams(health, map[string]any{
		"name": " sidecar ", "url": "ds923plus:8091/", "junk": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if params["name"] != "sidecar" || params["url"] != "http://ds923plus:8091/" {
		t.Errorf("coerced params = %v", params)
	}
	if _, present := params["junk"]; present {
		t.Errorf("unknown key not dropped: %v", params)
	}
	if _, err := ValidateParams(health, map[string]any{"url": "ftp://x"}); err == nil {
		t.Error("ftp url should be rejected")
	}
	device, _ := reg.Get("device-online")
	params, err = ValidateParams(device, map[string]any{"port": "22"})
	if err != nil || params["port"] != int64(22) {
		t.Errorf("port coercion = %v, %v", params, err)
	}
	countdown, _ := reg.Get("countdown")
	if _, err := ValidateParams(countdown, map[string]any{"date": "2026/12/22"}); err == nil {
		t.Error("bad date should be rejected")
	}
}

func fakeEngine(w *Widget, deps *Deps) *Engine {
	return NewEngineWithRegistry(NewRegistry(w), deps)
}

func TestEngineCacheAndForce(t *testing.T) {
	var calls atomic.Int32
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	w := &Widget{ID: "fake", Name: "Fake", RefreshSec: 60,
		Fetch: func(_ context.Context, _ *Deps, _ map[string]any) (any, error) {
			return map[string]any{"n": calls.Add(1)}, nil
		}}
	engine := fakeEngine(w, &Deps{Now: func() time.Time { return now }})
	inst := store.WidgetInstance{ID: 1, WidgetID: "fake", Params: map[string]any{}}

	first := engine.Data(context.Background(), inst, false)
	second := engine.Data(context.Background(), inst, false)
	if !first.Ok || calls.Load() != 1 {
		t.Fatalf("cache miss twice: calls=%d first=%+v", calls.Load(), first)
	}
	if fmt.Sprint(second.Data) != fmt.Sprint(first.Data) {
		t.Errorf("cached data differs: %v vs %v", second.Data, first.Data)
	}
	engine.Data(context.Background(), inst, true) // force bypass
	if calls.Load() != 2 {
		t.Fatalf("force should refetch, calls=%d", calls.Load())
	}
	now = now.Add(61 * time.Second) // TTL expiry
	engine.Data(context.Background(), inst, false)
	if calls.Load() != 3 {
		t.Fatalf("expired cache should refetch, calls=%d", calls.Load())
	}
	// Different instance id = different cache entry.
	other := inst
	other.ID = 2
	engine.Data(context.Background(), other, false)
	if calls.Load() != 4 {
		t.Fatalf("other instance should fetch, calls=%d", calls.Load())
	}
}

func TestEngineErrorEnvelopeAndTimeout(t *testing.T) {
	errWidget := &Widget{ID: "err", Name: "Err", RefreshSec: 60,
		Fetch: func(_ context.Context, _ *Deps, _ map[string]any) (any, error) {
			return nil, errors.New("上游挂了")
		}}
	engine := fakeEngine(errWidget, &Deps{})
	res := engine.Data(context.Background(),
		store.WidgetInstance{ID: 1, WidgetID: "err"}, false)
	if res.Ok || res.Error != "上游挂了" || res.Data != nil || res.FetchedAt == "" {
		t.Errorf("error envelope = %+v", res)
	}

	slow := &Widget{ID: "slow", Name: "Slow", RefreshSec: 60,
		Fetch: func(ctx context.Context, _ *Deps, _ map[string]any) (any, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}}
	engine = fakeEngine(slow, &Deps{})
	engine.timeout = 50 * time.Millisecond
	start := time.Now()
	res = engine.Data(context.Background(),
		store.WidgetInstance{ID: 1, WidgetID: "slow"}, false)
	if res.Ok || time.Since(start) > 2*time.Second {
		t.Errorf("timeout envelope = %+v after %v", res, time.Since(start))
	}

	res = engine.Data(context.Background(),
		store.WidgetInstance{ID: 9, WidgetID: "nope"}, false)
	if res.Ok || !strings.Contains(res.Error, "未知小组件") {
		t.Errorf("unknown widget envelope = %+v", res)
	}
}

func TestCountdown(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 13, 23, 30, 0, 0, loc)
	deps := &Deps{Now: func() time.Time { return now }}
	engine := NewEngine(deps)
	data := engine.Data(context.Background(), store.WidgetInstance{
		ID: 1, WidgetID: "countdown",
		Params: map[string]any{"title": "生日", "date": "2026-12-22"},
	}, false)
	if !data.Ok {
		t.Fatalf("countdown failed: %+v", data)
	}
	got := data.Data.(countdownData)
	if got.DaysLeft != 9 || got.Label != "还有 9 天" || got.IsToday || got.IsPast {
		t.Errorf("countdown = %+v", got)
	}
	today := countdownOf("x", "2026-12-13", now, now)
	if !today.IsToday || today.DaysLeft != 0 {
		t.Errorf("today countdown = %+v", today)
	}
	past := countdownOf("x", "2026-12-01", now.AddDate(0, 0, -12), now)
	if !past.IsPast || past.DaysLeft != -12 {
		t.Errorf("past countdown = %+v", past)
	}
	missing := engine.Data(context.Background(), store.WidgetInstance{
		ID: 2, WidgetID: "countdown", Params: map[string]any{},
	}, false)
	if missing.Ok {
		t.Errorf("missing date should error: %+v", missing)
	}
}

func TestHealthCheckProbe404CountsAlive(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"ok":false}`))
	}))
	defer srv.Close()
	engine := NewEngine(&Deps{})
	res := engine.Data(context.Background(), store.WidgetInstance{
		ID: 1, WidgetID: "health-check",
		Params: map[string]any{"name": "sidecar", "url": srv.URL + "/"},
	}, false)
	if !res.Ok {
		t.Fatalf("envelope not ok: %+v", res)
	}
	data := res.Data.(healthCheckData)
	if !data.OK || data.StatusCode != 404 {
		t.Errorf("404 should count alive: %+v", data)
	}

	// Dead target: envelope ok, data ok=false with error.
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close()
	res = engine.Data(context.Background(), store.WidgetInstance{
		ID: 2, WidgetID: "health-check",
		Params: map[string]any{"name": "x", "url": deadURL},
	}, false)
	if !res.Ok {
		t.Fatalf("dead probe envelope should stay ok: %+v", res)
	}
	data = res.Data.(healthCheckData)
	if data.OK || data.Error == "" {
		t.Errorf("dead probe data = %+v", data)
	}
}

func TestDeviceOnlineProbe(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	engine := NewEngine(&Deps{})
	res := engine.Data(context.Background(), store.WidgetInstance{
		ID: 1, WidgetID: "device-online",
		Params: map[string]any{"name": "MSI", "host": "127.0.0.1", "port": float64(port)},
	}, false)
	data := res.Data.(deviceOnlineData)
	if !data.Online || data.StatusText != "在线" {
		t.Errorf("online probe = %+v", data)
	}

	res = engine.Data(context.Background(), store.WidgetInstance{
		ID: 2, WidgetID: "device-online",
		Params: map[string]any{"name": "MSI", "host": "127.0.0.1", "port": float64(1)},
	}, false)
	data = res.Data.(deviceOnlineData)
	if data.Online || data.StatusText != "未响应" {
		t.Errorf("offline probe = %+v", data)
	}
}

func TestBriefingLinkHeadFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	engine := NewEngine(&Deps{})
	res := engine.Data(context.Background(), store.WidgetInstance{
		ID: 1, WidgetID: "briefing-link",
		Params: map[string]any{"title": "晨间简报", "url": srv.URL},
	}, false)
	data := res.Data.(briefingLinkData)
	if !data.OK || data.StatusCode != 200 {
		t.Errorf("briefing probe = %+v", data)
	}
}

// 简报入口三地址：内/外/自定义回填到 data 供前端 pickUrl 选址；探活优先
// 内网，内网未填依次回落外网、自定义，全空才报未配置。
func TestBriefingLinkThreeAddresses(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	engine := NewEngine(&Deps{})

	// 三地址齐全：回填完整，探活打内网（srv），外网/自定义不参与探活
	res := engine.Data(context.Background(), store.WidgetInstance{
		ID: 11, WidgetID: "briefing-link",
		Params: map[string]any{
			"title": "晨间简报", "url": srv.URL,
			"urlWan": "https://brief.example.com", "urlCustom": "http://100.68.2.33:8080",
		},
	}, false)
	data := res.Data.(briefingLinkData)
	if !data.OK || data.URL != srv.URL || data.URLWan != "https://brief.example.com" ||
		data.URLCustom != "http://100.68.2.33:8080" {
		t.Errorf("three-address briefing = %+v", data)
	}

	// 内网未填：探活回落外网，不误报未配置
	res = engine.Data(context.Background(), store.WidgetInstance{
		ID: 12, WidgetID: "briefing-link",
		Params: map[string]any{"urlWan": srv.URL, "urlCustom": "http://100.68.2.33:8080"},
	}, false)
	data = res.Data.(briefingLinkData)
	if !data.OK || data.Error != "" || data.URL != "" || data.URLWan != srv.URL {
		t.Errorf("wan-fallback briefing = %+v", data)
	}

	// 内外都未填：探活回落自定义
	res = engine.Data(context.Background(), store.WidgetInstance{
		ID: 13, WidgetID: "briefing-link",
		Params: map[string]any{"urlCustom": srv.URL},
	}, false)
	data = res.Data.(briefingLinkData)
	if !data.OK || data.Error != "" || len(data.OtherURLs) != 1 || data.OtherURLs[0] != srv.URL {
		t.Errorf("custom-fallback briefing = %+v", data)
	}

	// 全空：未配置，且不发探活请求
	before := hits.Load()
	res = engine.Data(context.Background(), store.WidgetInstance{
		ID: 14, WidgetID: "briefing-link", Params: map[string]any{},
	}, false)
	data = res.Data.(briefingLinkData)
	if data.OK || data.Error != "未配置链接地址" || hits.Load() != before {
		t.Errorf("empty briefing = %+v hits %d->%d", data, before, hits.Load())
	}

	// schema 含三地址（参数表单/MCP/备份导入都按 schema 透传新字段）
	def, ok := DefaultRegistry().Get("briefing-link")
	if !ok {
		t.Fatal("briefing-link missing from registry")
	}
	params, err := ValidateParams(def, map[string]any{
		"url": "http://192.168.1.10:8080", "urlWan": "https://brief.example.com",
		"urlCustom": "http://100.68.2.33:8080",
	})
	if err != nil {
		t.Fatalf("ValidateParams three addresses: %v", err)
	}
	if s, _ := params["url"].(string); s == "" {
		t.Errorf("validated params missing url: %v", params)
	}
	others, _ := params["otherUrls"].([]any)
	if len(others) != 2 || others[0] != "https://brief.example.com" || others[1] != "http://100.68.2.33:8080" {
		t.Errorf("validated otherUrls = %v, want legacy pair merged", params["otherUrls"])
	}
}

func TestDockerDegradeWithoutSocket(t *testing.T) {
	engine := NewEngine(&Deps{DockerSocket: filepath.Join(t.TempDir(), "nope.sock")})
	res := engine.Data(context.Background(), store.WidgetInstance{
		ID: 1, WidgetID: "docker-containers",
	}, false)
	if !res.Ok {
		t.Fatalf("envelope should stay ok: %+v", res)
	}
	data := res.Data.(dockerWidgetData)
	if data.Available || data.Error == "" || data.Total != 0 {
		t.Errorf("degraded docker data = %+v", data)
	}
	if _, err := ListContainers(context.Background(), "/nonexistent/docker.sock"); err == nil {
		t.Error("ListContainers should error without socket")
	}
	if err := ContainerAction(context.Background(), "/nonexistent/docker.sock", "abc", "start"); err == nil {
		t.Error("ContainerAction should error without socket")
	}
	if err := ContainerAction(context.Background(), "/nonexistent/docker.sock", "../etc", "start"); err == nil {
		t.Error("ContainerAction should reject bad id")
	}
	if err := ContainerAction(context.Background(), "/nonexistent/docker.sock", "abc", "rm"); err == nil {
		t.Error("ContainerAction should reject unknown action")
	}
}

// fakeDocker serves the Docker API over a real unix socket.
func fakeDocker(t *testing.T) (socket string, actions *[]string) {
	t.Helper()
	socket = filepath.Join(t.TempDir(), "docker.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	got := &[]string{}
	mux := http.NewServeMux()
	mux.HandleFunc("/containers/json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[
			{"Id":"aaa111","Names":["/leopanel"],"Image":"leopanel:latest","State":"running","Status":"Up 2 days",
			 "Labels":{"leopanel.url":"http://192.168.1.10:3004/","leopanel.icon":"🦁"},
			 "Ports":[{"IP":"0.0.0.0","PrivatePort":3003,"PublicPort":3004,"Type":"tcp"}]},
			{"Id":"bbb222","Names":["/old-job"],"Image":"busybox","State":"exited","Status":"Exited (0) 3 days ago","Ports":[]},
			{"Id":"ccc333","Names":["/flappy"],"Image":"x","State":"restarting","Status":"Restarting","Ports":[]}
		]`))
	})
	mux.HandleFunc("/containers/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/stats") {
			// cpuDelta=100, systemDelta=1000, 4 CPUs -> 40%.
			// memory usage 1GiB - 256MiB cache = 768MiB of 2GiB -> 37.5%.
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{
				"cpu_stats":{"cpu_usage":{"total_usage":200,"percpu_usage":[50,50,50,50]},
					"system_cpu_usage":2000,"online_cpus":4},
				"precpu_stats":{"cpu_usage":{"total_usage":100},"system_cpu_usage":1000},
				"memory_stats":{"usage":1073741824,"limit":2147483648,
					"stats":{"inactive_file":268435456}}
			}`))
			return
		}
		*got = append(*got, r.Method+" "+r.URL.Path)
		if strings.Contains(r.URL.Path, "missing") {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"message":"No such container"}`))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return socket, got
}

func TestDockerListAndAction(t *testing.T) {
	socket, actions := fakeDocker(t)
	containers, err := ListContainers(context.Background(), socket)
	if err != nil {
		t.Fatal(err)
	}
	if len(containers) != 3 || containers[0].Name != "flappy" {
		t.Fatalf("containers = %+v", containers)
	}
	var leo *Container
	for i := range containers {
		if containers[i].Name == "leopanel" {
			leo = &containers[i]
		}
	}
	if leo == nil || leo.ID != "aaa111" || len(leo.Ports) != 1 || leo.Ports[0].HostPort != 3004 {
		t.Errorf("leopanel container = %+v", leo)
	}

	withStats, err := ListContainersWithStats(context.Background(), socket)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range withStats {
		if c.Name == "leopanel" {
			if c.CPUPercent == nil || *c.CPUPercent != 40 {
				t.Errorf("cpu percent = %v, want 40", c.CPUPercent)
			}
			if c.MemoryUsageBytes != 768<<20 || c.MemoryLimitBytes != 2<<30 {
				t.Errorf("memory = %d/%d", c.MemoryUsageBytes, c.MemoryLimitBytes)
			}
			if c.MemoryPercent == nil || *c.MemoryPercent != 37.5 {
				t.Errorf("memory percent = %v, want 37.5", c.MemoryPercent)
			}
			if c.WebURL != "http://192.168.1.10:3004/" || c.Icon != "🦁" {
				t.Errorf("labels = %q %q", c.WebURL, c.Icon)
			}
		}
		if c.Name == "old-job" && c.CPUPercent != nil {
			t.Errorf("stopped container should have no cpu percent: %+v", c)
		}
	}

	engine := NewEngine(&Deps{DockerSocket: socket})
	res := engine.Data(context.Background(), store.WidgetInstance{
		ID: 1, WidgetID: "docker-containers",
	}, false)
	data := res.Data.(dockerWidgetData)
	if !data.Available || data.Running != 1 || data.Total != 3 || data.Abnormal != 2 {
		t.Errorf("docker widget = %+v", data)
	}
	if data.Containers[0].State == "running" {
		t.Errorf("abnormal containers should sort first: %+v", data.Containers)
	}

	if err := ContainerAction(context.Background(), socket, "bbb222", "start"); err != nil {
		t.Fatal(err)
	}
	if len(*actions) != 1 || (*actions)[0] != "POST /containers/bbb222/start" {
		t.Errorf("actions = %v", *actions)
	}
	if err := ContainerAction(context.Background(), socket, "missing1", "stop"); err == nil {
		t.Error("missing container should error")
	}
}

// Stale container lists pass through the widget with their label and
// shorten the engine cache so the widget turns fresh promptly.
func TestDockerWidgetStalePassthrough(t *testing.T) {
	engine := NewEngine(&Deps{Containers: func(context.Context) (ContainerList, error) {
		return ContainerList{
			Containers: []Container{{Name: "app", State: "running"}},
			FetchedAt:  "2026-12-30T12:00:00Z",
			Stale:      true,
		}, nil
	}})
	res := engine.Data(context.Background(), store.WidgetInstance{
		ID: 9, WidgetID: "docker-containers",
	}, false)
	data := res.Data.(dockerWidgetData)
	if !data.Available || !data.Stale || data.FetchedAt == "" || data.Total != 1 {
		t.Fatalf("stale widget data = %+v", data)
	}
	if data.CacheTTLSeconds() != 2 {
		t.Fatalf("stale cache TTL = %d, want 2", data.CacheTTLSeconds())
	}
}

func TestNASStatusParsing(t *testing.T) {
	proc := t.TempDir()
	sys := t.TempDir()
	os.WriteFile(filepath.Join(proc, "stat"),
		[]byte("cpu  100 0 100 800 0 0 0 0 0 0\ncpu0 50 0 50 400 0 0 0 0 0 0\n"), 0o644)
	os.WriteFile(filepath.Join(proc, "loadavg"), []byte("0.50 0.40 0.30 1/100 123\n"), 0o644)
	os.WriteFile(filepath.Join(proc, "meminfo"),
		[]byte("MemTotal:       16384000 kB\nMemAvailable:    8192000 kB\n"), 0o644)
	os.WriteFile(filepath.Join(proc, "uptime"), []byte("86400.00 1000.00\n"), 0o644)
	zone := filepath.Join(sys, "class", "thermal", "thermal_zone0")
	os.MkdirAll(zone, 0o755)
	os.WriteFile(filepath.Join(zone, "temp"), []byte("45000\n"), 0o644)

	engine := NewEngine(&Deps{ProcRoot: proc, SysRoot: sys, DiskPath: t.TempDir()})
	res := engine.Data(context.Background(), store.WidgetInstance{
		ID: 1, WidgetID: "nas-status",
	}, false)
	if !res.Ok {
		t.Fatalf("nas fetch failed: %+v", res)
	}
	data := res.Data.(nasStatusData)
	if data.MemTotalBytes != 16384000*1024 || data.MemPercent == nil || *data.MemPercent != 50 {
		t.Errorf("mem = %+v", data)
	}
	if len(data.LoadAvg) != 3 || data.LoadAvg[0] != 0.5 || data.UptimeSec != 86400 {
		t.Errorf("load/uptime = %+v", data)
	}
	if data.TempC == nil || *data.TempC != 45 {
		t.Errorf("temp = %+v", data.TempC)
	}
	if data.DiskTotalBytes == 0 || data.DiskPercent == nil {
		t.Errorf("disk = %+v", data)
	}
	if !strings.Contains(data.Note, "/proc") {
		t.Errorf("note = %q", data.Note)
	}

	// CPU percent math on synthetic samples.
	pct, ok := cpuPercent(cpuSample{idle: 800, total: 1000}, cpuSample{idle: 900, total: 1200})
	if !ok || pct != 50 {
		t.Errorf("cpuPercent = %v %v", pct, ok)
	}
	if _, ok := cpuPercent(cpuSample{idle: 1, total: 2}, cpuSample{idle: 1, total: 2}); ok {
		t.Error("zero delta should not produce a percent")
	}
}

// openStoreWithTables pre-creates todos/magpie_cache in the DB file, then
// opens the real store on top (its schema is CREATE IF NOT EXISTS).
func openStoreWithTables(t *testing.T, setup func(db *sql.DB)) *store.Store {
	t.Helper()
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "leopanel.db"))
	if err != nil {
		t.Fatal(err)
	}
	setup(db)
	db.Close()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestTodoAndMagpieWidgets(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, loc)
	st := openStoreWithTables(t, func(db *sql.DB) {
		stmts := []string{
			`CREATE TABLE todos (id INTEGER PRIMARY KEY, title TEXT, important INTEGER,
				my_day_date TEXT, due_at TEXT, done_at TEXT, deleted_at TEXT)`,
			// my-day today
			`INSERT INTO todos VALUES(1,'写周报',1,'2026-12-13','','','')`,
			// due today 18:00 CST = 10:00 UTC
			`INSERT INTO todos VALUES(2,'交电费',0,'','2026-12-13T10:00:00Z','','')`,
			// overdue: due yesterday
			`INSERT INTO todos VALUES(3,'逾期任务',0,'','2026-12-12T02:00:00Z','','')`,
			// done + deleted never count
			`INSERT INTO todos VALUES(4,'已完成',0,'2026-12-13','','2026-12-13T01:00:00Z','')`,
			`INSERT INTO todos VALUES(5,'已删除',0,'2026-12-13','','','2026-12-13T01:00:00Z')`,
			// due tomorrow 00:30 CST = today 16:30 UTC: NOT today locally
			`INSERT INTO todos VALUES(6,'明天凌晨',0,'','2026-12-13T16:30:00Z','','')`,
			`CREATE TABLE magpie_cache (key TEXT PRIMARY KEY, value TEXT, fetched_at TEXT)`,
			`INSERT INTO magpie_cache VALUES('usage_today','{"requests":42}','2026-12-13T09:00:00Z')`,
		}
		for _, stmt := range stmts {
			if _, err := db.Exec(stmt); err != nil {
				t.Fatal(err)
			}
		}
	})
	engine := NewEngine(&Deps{Store: st, Now: func() time.Time { return now }})

	res := engine.Data(context.Background(), store.WidgetInstance{
		ID: 1, WidgetID: "todo-summary",
	}, false)
	if !res.Ok {
		t.Fatalf("todo fetch: %+v", res)
	}
	todo := res.Data.(store.TodoSummaryData)
	if !todo.Available || todo.TodayCount != 2 || todo.OverdueCount != 1 {
		t.Errorf("todo summary = %+v", todo)
	}
	if len(todo.Items) != 3 || !todo.Items[0].Overdue || todo.Items[0].Title != "逾期任务" {
		t.Errorf("todo items = %+v", todo.Items)
	}

	res = engine.Data(context.Background(), store.WidgetInstance{
		ID: 2, WidgetID: "magpie-usage",
	}, false)
	if !res.Ok || !strings.Contains(fmt.Sprint(res.Data), "true") {
		t.Errorf("magpie data = %+v", res)
	}
}

func TestTodoMagpieDegradeWithoutTables(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	engine := NewEngine(&Deps{Store: st})

	res := engine.Data(context.Background(), store.WidgetInstance{
		ID: 1, WidgetID: "todo-summary",
	}, false)
	todo := res.Data.(store.TodoSummaryData)
	if !res.Ok || todo.Available || todo.TodayCount != 0 || len(todo.Items) != 0 {
		t.Errorf("todo degrade = %+v / %+v", res, todo)
	}
	res = engine.Data(context.Background(), store.WidgetInstance{
		ID: 2, WidgetID: "magpie-usage",
	}, false)
	if !res.Ok || !strings.Contains(fmt.Sprint(res.Data), "false") {
		t.Errorf("magpie degrade = %+v", res)
	}
}

func TestStoreWidgetInstancesAndSeeds(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.EnsureWidgetTables(); err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureWidgetTables(); err != nil { // idempotent, no double seed
		t.Fatal(err)
	}
	instances, err := st.ListWidgetInstances()
	if err != nil {
		t.Fatal(err)
	}
	if len(instances) != 6 {
		t.Fatalf("seeded instances = %d", len(instances))
	}
	var healthURLs []string
	for _, inst := range instances {
		if inst.WidgetID == "health-check" {
			healthURLs = append(healthURLs, fmt.Sprint(inst.Params["url"]))
		}
	}
	if len(healthURLs) != 2 || !strings.Contains(healthURLs[0], "ds923plus:8090") ||
		!strings.Contains(healthURLs[1], "ds923plus:8091") {
		t.Errorf("seed health urls = %v", healthURLs)
	}

	created, err := st.CreateWidgetInstance(store.WidgetInstance{
		WidgetID: "countdown", Params: map[string]any{"title": "生日", "date": "2026-12-22"},
		Enabled: true, Size: "1x1",
	})
	if err != nil {
		t.Fatal(err)
	}
	created.Enabled = false
	created.Size = "2x2"
	updated, err := st.UpdateWidgetInstance(created)
	if err != nil || updated.Enabled || updated.Size != "2x2" {
		t.Errorf("updated = %+v, %v", updated, err)
	}
	ids := []int64{created.ID}
	for _, inst := range instances {
		ids = append(ids, inst.ID)
	}
	if err := st.ReorderWidgetInstances(ids); err != nil {
		t.Fatal(err)
	}
	instances, _ = st.ListWidgetInstances()
	if instances[0].ID != created.ID {
		t.Errorf("reorder failed, first = %d", instances[0].ID)
	}
	if err := st.DeleteWidgetInstance(created.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteWidgetInstance(created.ID); err == nil {
		t.Error("second delete should be not-found")
	}
}
