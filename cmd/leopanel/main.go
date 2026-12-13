// Leopanel: personal navigation panel + lightweight service console.
// Single binary, SQLite storage, embedded frontend.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/liuziyi16/leopanel/internal/api"
	"github.com/liuziyi16/leopanel/internal/certs"
	"github.com/liuziyi16/leopanel/internal/secret"
	"github.com/liuziyi16/leopanel/internal/store"
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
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
			"设置该环境变量（base64 32 字节或任意口令）后重启即可启用。")
	}

	st, err := store.Open(dataDir)
	if err != nil {
		log.Fatalf("打开数据库失败: %v", err)
	}
	defer st.Close()

	if err := st.EnsureServiceTables(); err != nil {
		log.Printf("服务集成表初始化失败: %v", err)
	}
	if err := st.EnsureTodoTables(); err != nil {
		log.Printf("待办表初始化失败: %v", err)
	}
	if err := st.EnsureWidgetTables(); err != nil {
		log.Printf("小组件表初始化失败: %v", err)
	}
	srv := api.New(st, box, dockerSocket)
	httpServer := &http.Server{
		Addr:              ":" + port,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go pollLoop(ctx, st, srv)
	go srv.StartServicePoller(ctx)

	go func() {
		log.Printf("Leopanel listening on :%s (data dir %s)", port, dataDir)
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
