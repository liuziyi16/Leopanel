// Package api implements the HTTP JSON API defined in the MVP contract.
// Same-origin /api, session cookie auth, errors as {error: "msg"}.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"mime"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/liuziyi16/leopanel/internal/certs"
	"github.com/liuziyi16/leopanel/internal/githubmon"
	"github.com/liuziyi16/leopanel/internal/secret"
	"github.com/liuziyi16/leopanel/internal/services"
	"github.com/liuziyi16/leopanel/internal/store"
	"github.com/liuziyi16/leopanel/internal/weather"
	"github.com/liuziyi16/leopanel/internal/webui"
	"github.com/liuziyi16/leopanel/internal/widgets"
)

type Server struct {
	st           *store.Store
	box          *secret.Box // nil when LEOPANEL_MASTER_KEY unset
	weather      *weather.Service
	github       *githubmon.Client
	dockerSocket string

	// Build identity from main's -ldflags -X injection (see
	// version.go); zero values mean a dev build.
	buildVersion string
	buildCommit  string

	loginMu       sync.Mutex
	loginFailures map[string][]time.Time

	// Media proxy/cache (wallpaper + site icons). Fields are injectable
	// for tests; zero values use production endpoints/clients.
	// Containers list cache (5s fresh + stale-while-revalidate; see containers.go).
	containersMu     sync.Mutex
	containersCache  containersCacheEntry
	containersFetch  func(ctx context.Context, socket string) ([]widgets.Container, error)
	containersFlight *containersFlight // non-nil while a fetch is in flight
	containersGen    uint64            // bumped on invalidate; pre-action flights must not refill

	mediaMu      sync.Mutex
	iconFailures map[string]time.Time
	mediaFlights map[string]chan struct{} // per-key fetch singleflight

	// MoviePilot history cache (5m; see moviepilot.go).
	mpHistoryMu    sync.Mutex
	mpHistoryCache mpHistoryCacheEntry
	// MoviePilot active-list stale cache (serve last good on timeout).
	mpActiveMu    sync.Mutex
	mpActiveCache mpActiveCacheEntry
	// MoviePilot subscribe jobs: MP create is synchronous and can
	// take >15s; jobs run in background, callers get pending.
	mpSubMu         sync.Mutex
	mpSubJobs       map[string]*mpSubscribeJob
	mpSubscribeWait time.Duration // grace wait before pending (tests)

	// Card health-dot probe cache (see card_health.go).
	healthMu       sync.Mutex
	healthCache    map[int64]healthCacheEntry
	healthInflight map[int64]bool
	healthClient   *http.Client

	// Iconify online-icon proxy/cache (see iconify.go). Injectable for tests.
	iconifyMu       sync.Mutex
	iconifySearches map[string]iconifySearchCacheEntry
	iconifyBaseURL  string
	iconifyClient   *http.Client
	mediaClient     *http.Client
	iconClient      *http.Client
	bingBaseURL     string
	randomImageURL  string
	nowFunc         func() time.Time

	// Shared widget engine (homepage + MCP): one cache/registry, so
	// MCP get_widget_data sees the same payload as the homepage and
	// daily media fetch budget is not bypassed per call.
	widgetEngineMu sync.Mutex
	widgetEngine   *widgets.Engine
}

func New(st *store.Store, box *secret.Box, dockerSocket string) *Server {
	s := &Server{
		st:            st,
		box:           box,
		weather:       weather.New(),
		github:        githubmon.New(st),
		dockerSocket:  dockerSocket,
		loginFailures: map[string][]time.Time{},
	}
	// Per-category proxy routing for server-initiated requests
	// (see outbound.go). Package-level hooks for services/certs,
	// whose fetch functions take no client parameter.
	s.weather.ProxyFor = s.proxyFor
	s.github.ProxyFor = s.proxyFor
	services.ProxyFor = s.proxyFor
	certs.ProxyFor = s.proxyFor
	return s
}

// Github exposes the monitor for background polling from main.
func (s *Server) Github() *githubmon.Client { return s.github }

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Build identity is public (version only, no panel data).
	mux.HandleFunc("GET /api/version", s.handleVersion)

	// Auth (status/setup/login reachable while logged out).
	mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/auth/setup", s.handleSetup)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	mux.Handle("POST /api/auth/password", s.requireSession(s.handlePassword))

	// API token management is session-only (tokens cannot mint tokens).
	mux.Handle("GET /api/tokens", s.requireSession(s.handleListTokens))
	mux.Handle("POST /api/tokens", s.requireSession(s.handleCreateToken))
	mux.Handle("DELETE /api/tokens/{id}", s.requireSession(s.handleDeleteToken))

	// Built-in MCP server (Streamable HTTP, API-token auth inside).
	mux.HandleFunc("/mcp", s.handleMCP)

	// Site branding is public (title/logo are not secrets): the PWA
	// manifest and the configured logo image must load pre-login.
	mux.HandleFunc("GET /manifest.webmanifest", s.handleManifest)
	mux.HandleFunc("GET /favicon.svg", s.handleFavicon)
	mux.HandleFunc("GET /icons/icon.svg", s.handleFavicon)
	// PNG/ICO icon paths follow the custom logo too (browser-rendered
	// PNG uploaded after login; paw fallback). iOS bookmarks and the
	// PWA manifest read these, not the SVG.
	for _, p := range []string{
		"/favicon.png", "/apple-touch-icon.png",
		"/apple-touch-icon-precomposed.png",
		"/icons/icon-192.png", "/icons/icon-512.png",
	} {
		mux.HandleFunc("GET "+p, s.handleBrandingIconPNG)
	}
	mux.HandleFunc("GET /favicon.ico", s.handleBrandingIconICO)
	mux.HandleFunc("GET /api/branding/logo", s.handleBrandingLogo)
	mux.Handle("POST /api/branding/icon-png", s.requireAuth(s.handleUploadBrandingIcon))

	mux.Handle("GET /api/network", s.requireAuth(s.handleNetwork))

	mux.Handle("GET /api/groups", s.requireAuth(s.handleListGroups))
	mux.Handle("POST /api/groups", s.requireAuth(s.handleCreateGroup))
	mux.Handle("POST /api/groups/reorder", s.requireAuth(s.handleReorderGroups))
	mux.Handle("PUT /api/groups/{id}", s.requireAuth(s.handleRenameGroup))
	mux.Handle("DELETE /api/groups/{id}", s.requireAuth(s.handleDeleteGroup))

	mux.Handle("GET /api/cards", s.requireAuth(s.handleListCards))
	mux.Handle("POST /api/cards", s.requireAuth(s.handleCreateCard))
	mux.Handle("POST /api/cards/reorder", s.requireAuth(s.handleReorderCards))
	mux.Handle("PUT /api/cards/{id}", s.requireAuth(s.handleUpdateCard))
	mux.Handle("DELETE /api/cards/{id}", s.requireAuth(s.handleDeleteCard))
	mux.Handle("POST /api/cards/{id}/duplicate", s.requireAuth(s.handleDuplicateCard))
	mux.Handle("POST /api/cards/{id}/click", s.requireAuth(s.handleRecordCardClick))
	mux.Handle("GET /api/cards/usage", s.requireAuth(s.handleListCardUsage))
	mux.Handle("DELETE /api/cards/usage", s.requireAuth(s.handleResetCardUsage))
	mux.Handle("DELETE /api/cards/{id}/usage", s.requireAuth(s.handleRemoveCardUsage))
	mux.Handle("GET /api/cards/health", s.requireAuth(s.handleCardsHealth))
	mux.Handle("GET /api/ip-labels", s.requireAuth(s.handleListIpLabels))
	mux.Handle("POST /api/ip-labels", s.requireAuth(s.handleCreateIpLabel))
	mux.Handle("POST /api/ip-labels/reorder", s.requireAuth(s.handleReorderIpLabels))
	mux.Handle("PUT /api/ip-labels/{id}", s.requireAuth(s.handleUpdateIpLabel))
	mux.Handle("DELETE /api/ip-labels/{id}", s.requireAuth(s.handleDeleteIpLabel))
	mux.Handle("POST /api/cards/deadlinks/check", s.requireAuth(s.handleDeadLinksCheck))
	mux.Handle("POST /api/site-meta", s.requireAuth(s.handleSiteMeta))

	// Docker one-click card wizard (list suggestions + batch create).
	mux.Handle("GET /api/docker/wizard", s.requireAuth(s.handleDockerWizard))
	mux.Handle("POST /api/docker/wizard/create", s.requireAuth(s.handleDockerWizardCreate))
	// Auto-bind existing unbound cards whose name exactly matches a container.
	mux.Handle("GET /api/docker/autobind", s.requireAuth(s.handleDockerAutobindPreview))
	mux.Handle("POST /api/docker/autobind", s.requireAuth(s.handleDockerAutobindApply))

	// Bookmark HTML import is session-only (like backup import).
	mux.Handle("POST /api/bookmarks/preview", s.requireSession(s.handleBookmarksPreview))
	mux.Handle("POST /api/bookmarks/import", s.requireSession(s.handleBookmarksImport))

	// Config backup is session-only (like tokens/password): an API
	// token must not be able to exfiltrate or overwrite the whole panel.
	mux.Handle("GET /api/backup/export", s.requireSession(s.handleBackupExport))
	mux.Handle("POST /api/backup/import", s.requireSession(s.handleBackupImport))

	mux.Handle("GET /api/iconify/search", s.requireAuth(s.handleIconifySearch))
	mux.Handle("GET /api/iconify/icon", s.requireAuth(s.handleIconifyIcon))

	mux.Handle("GET /api/settings", s.requireAuth(s.handleGetSettings))
	mux.Handle("PUT /api/settings", s.requireAuth(s.handlePutSettings))
	mux.Handle("GET /api/weather", s.requireAuth(s.handleWeather))
	mux.Handle("GET /api/wallpaper", s.requireAuth(s.handleWallpaper))
	mux.Handle("GET /api/site-icon", s.requireAuth(s.handleSiteIcon))
	mux.Handle("POST /api/site-icon/fetch", s.requireAuth(s.handleFetchSiteIcon))
	mux.Handle("POST /api/card-icon/upload", s.requireAuth(s.handleUploadCardIcon))
	mux.Handle("GET /api/card-icons", s.requireAuth(s.handleListCardIcons))
	mux.Handle("GET /api/card-icon/{name}", s.requireAuth(s.handleServeCardIcon))

	mux.Handle("GET /api/certs", s.requireAuth(s.handleListCerts))
	mux.Handle("POST /api/certs", s.requireAuth(s.handleCreateCert))
	mux.Handle("DELETE /api/certs/{id}", s.requireAuth(s.handleDeleteCert))
	mux.Handle("POST /api/certs/{id}/check", s.requireAuth(s.handleCheckCert))

	mux.Handle("GET /api/github/repos", s.requireAuth(s.handleListGithubRepos))
	mux.Handle("POST /api/github/repos", s.requireAuth(s.handleCreateGithubRepo))
	mux.Handle("DELETE /api/github/repos/{id}", s.requireAuth(s.handleDeleteGithubRepo))
	mux.Handle("PUT /api/github/repos/{id}", s.requireAuth(s.handleUpdateGithubRepo))
	mux.Handle("POST /api/github/repos/reorder", s.requireAuth(s.handleReorderGithubRepos))
	mux.Handle("POST /api/github/refresh", s.requireAuth(s.handleGithubRefresh))
	mux.Handle("POST /api/github/seen", s.requireAuth(s.handleGithubSeen))
	mux.Handle("GET /api/github/trending", s.requireAuth(s.handleGithubTrending))
	mux.Handle("GET /api/github/repo", s.requireAuth(s.handleGithubRepoDetail))

	mux.Handle("GET /api/ports", s.requireAuth(s.handlePorts))
	mux.Handle("POST /api/ports/manual", s.requireAuth(s.handleCreateManualPort))
	mux.Handle("PUT /api/ports/manual/{id}", s.requireAuth(s.handleUpdateManualPort))
	mux.Handle("DELETE /api/ports/manual/{id}", s.requireAuth(s.handleDeleteManualPort))
	mux.Handle("POST /api/ports/block", s.requireAuth(s.handleBlockPortContainer))
	mux.Handle("DELETE /api/ports/block/{name}", s.requireAuth(s.handleUnblockPortContainer))
	mux.Handle("POST /api/ports/block/batch", s.requireAuth(s.handleBlockPortContainers))
	mux.Handle("POST /api/ports/unblock/batch", s.requireAuth(s.handleUnblockPortContainers))

	mux.Handle("GET /api/alerts", s.requireAuth(s.handleAlerts))
	s.registerNotificationRoutes(mux)

	// MVP+ service integrations + magpie, phase-2 todos and widgets.
	s.registerServiceRoutes(mux)
	s.registerTodoRoutes(mux)
	s.registerWidgetRoutes(mux)
	s.registerImportantDateRoutes(mux)
	s.registerAlmanacRoutes(mux)

	mux.Handle("/", webui.Handler())
	// gzip outside, ETag/no-store inside: the validator is computed
	// over the identity body and sent weak, so it stays valid for
	// the gzipped variant too. See httpcache.go.
	return securityHeaders(csrfProtect(gzipResponses(apiCacheHeaders(mux))))
}

// --- helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeOK(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// decodeJSON reads a bounded JSON body; empty body decodes as zero value.
// Content-Type must be application/json: a cross-site form/fetch cannot
// set that without a CORS preflight, so this is a CSRF barrier on top of
// the Origin check (see csrfProtect). All panel clients already send it
// whenever they send a body.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if !isJSONContentType(r) {
		writeError(w, http.StatusUnsupportedMediaType, "content_type_must_be_application_json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		if err.Error() == "EOF" {
			return true
		}
		writeError(w, http.StatusBadRequest, "invalid_json")
		return false
	}
	return true
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_id")
		return 0, false
	}
	return id, true
}

// storeError maps store errors to HTTP responses.
func storeError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if errors.Is(err, store.ErrContainerBound) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	log.Printf("store error: %v", err)
	writeError(w, http.StatusInternalServerError, "internal_error")
}

// isJSONContentType reports whether the request declares a JSON body
// (parameters such as charset are fine).
func isJSONContentType(r *http.Request) bool {
	ct := r.Header.Get("Content-Type")
	if ct == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(ct)
	return err == nil && mediaType == "application/json"
}
