// Leopanel: personal navigation panel + lightweight service console.
// Single binary, SQLite storage, embedded frontend.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/liuziyi16/leopanel/internal/api"
	"github.com/liuziyi16/leopanel/internal/certs"
	"github.com/liuziyi16/leopanel/internal/secret"
	"github.com/liuziyi16/leopanel/internal/store"
)

// Build identity, injected at link time by CI/Docker:
//
//	go build -ldflags "-X main.version=sha-<short> -X main.commit=<full sha>"
//
// version matches the sha-<short> image tag so a running panel can be
// tied to an image; commit is the full git SHA. Local/dev builds keep
// version "dev" and an empty commit. Surfaced by -v/--version,
// GET /api/version and the MCP get_version tool.
var (
	version = "dev"
	commit  = ""
)

// buildVersion normalizes the injected values (an empty -X version
// from a misconfigured build still reads as a dev build).
func buildVersion() (string, string) {
	v := strings.TrimSpace(version)
	if v == "" {
		v = "dev"
	}
	return v, strings.TrimSpace(commit)
}

// versionString is the one-line form printed by -v/--version.
func versionString() string {
	v, c := buildVersion()
	if c == "" {
		return "leopanel " + v
	}
	return fmt.Sprintf("leopanel %s (commit %s)", v, c)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	// Configuration is env-only (LEOPANEL_*); the only flags are the
	// version print and the flag package's built-in -h/--help.
	showVersion := flag.Bool("v", false, "打印版本后退出")
	showVersionLong := flag.Bool("version", false, "打印版本后退出（同 -v）")
	flag.Parse()
	if *showVersion || *showVersionLong {
		fmt.Println(versionString())
		return
	}
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "未知参数: %s（配置走环境变量，见 README；-v 打印版本）\n",
			strings.Join(flag.Args(), " "))
		os.Exit(2)
	}

	port := envOr("LEOPANEL_PORT", "3003")
	if _, err := strconv.Atoi(port); err != nil {
		log.Fatalf("LEOPANEL_PORT 无效: %q", port)
	}
	dataDir := envOr("LEOPANEL_DATA_DIR", "./data")
	dockerSocket := envOr("DOCKER_SOCKET", "/var/run/docker.sock")

	box, err := secret.NewBox(os.Getenv("LEOPANEL_MASTER_KEY"))
	if err != nil {
		log.Fatalf("LEOPANEL_MASTER_KEY 处理失败: %v", err)
	}
	if box == nil {
		log.Printf("警告: 未设置 LEOPANEL_MASTER_KEY，第三方凭据（天气 Key 等）保存功能已禁用；" +
			"设置该环境变量（base64 32 字节随机值，或 ≥16 位口令）后重启即可启用。")
	}

	st, err := store.Open(dataDir)
	if err != nil {
		log.Fatalf("打开数据库失败: %v", err)
	}
	defer st.Close()

	// Schema init failures are fatal: continuing would serve a panel
	// whose writes fail one request at a time with no clear cause.
	if err := st.EnsureServiceTables(); err != nil {
		log.Fatalf("服务集成表初始化失败: %v", err)
	}
	if err := st.EnsureTodoTables(); err != nil {
		log.Fatalf("待办表初始化失败: %v", err)
	}
	if err := st.EnsureWidgetTables(); err != nil {
		log.Fatalf("小组件表初始化失败: %v", err)
	}
	srv := api.New(st, box, dockerSocket)
	srv.SetBuildInfo(buildVersion())
	httpServer := newHTTPServer(":"+port, srv.Handler())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go pollLoop(ctx, st, srv)
	go srv.StartServicePoller(ctx)

	go func() {
		log.Printf("Leopanel %s listening on :%s (data dir %s)", versionString(), port, dataDir)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP 服务失败: %v", err)
		}
	}()

	<-ctx.Done()
	log.Printf("shutting down...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	httpServer.Shutdown(shutdownCtx)
}

// pollLoop refreshes certs every 12h and GitHub releases every 4h,
// with one initial round shortly after startup so seeded data appears.
func pollLoop(ctx context.Context, st *store.Store, srv *api.Server) {
	initial := time.NewTimer(5 * time.Second)
	certTicker := time.NewTicker(12 * time.Hour)
	githubTicker := time.NewTicker(4 * time.Hour)
	defer certTicker.Stop()
	defer githubTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-initial.C:
			certs.CheckAll(ctx, st)
			srv.Github().RefreshAll(ctx)
		case <-certTicker.C:
			certs.CheckAll(ctx, st)
		case <-githubTicker.C:
			srv.Github().RefreshAll(ctx)
		}
	}
}

// newHTTPServer builds the HTTP server with bounded timeouts.
// WriteTimeout is generous because two handlers are legitimately
// slow: dead-link checks run up to ~5 minutes across many cards and
// container actions up to ~35s. ReadTimeout covers reading the whole
// request (largest legitimate body is a 10MB bookmark upload on a
// LAN); IdleTimeout reaps keep-alive connections.
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      6 * time.Minute,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
}
