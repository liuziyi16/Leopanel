package api

import (
	"context"
	"net/http"
	"time"

	"github.com/liuziyi16/leopanel/internal/widgets"
)

// Container control is opt-in: start/stop/restart only work when the
// container_control_enabled setting is on (default off). Toggling the
// setting itself is session-only, like token management — an API token
// must not be able to arm container control.
const containerControlSetting = "container_control_enabled"

func (s *Server) registerContainerRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/containers", s.requireAuth(s.handleListContainers))
	mux.Handle("GET /api/containers/control", s.requireAuth(s.handleGetContainerControl))
	mux.Handle("PUT /api/containers/control", s.requireSession(s.handlePutContainerControl))
	mux.Handle("POST /api/containers/{id}/start", s.requireAuth(s.handleContainerAction("start")))
	mux.Handle("POST /api/containers/{id}/stop", s.requireAuth(s.handleContainerAction("stop")))
	mux.Handle("POST /api/containers/{id}/restart", s.requireAuth(s.handleContainerAction("restart")))
}

func (s *Server) containerControlEnabled() bool {
	v, err := s.st.Setting(containerControlSetting)
	return err == nil && v == "1"
}

// containersCacheEntry is one cached docker list+stats snapshot. The
// socket path is fixed per Server, so no key is needed.
type containersCacheEntry struct {
	at         time.Time
	containers []widgets.Container
	err        error
}

const (
	containersCacheTTL      = 5 * time.Second // success
	containersErrorCacheTTL = 2 * time.Second // errors: brief, so a fixed socket recovers fast
)

// listContainersCached serves GET /api/containers from a short
// server-side cache: card status polling plus the docker widget would
// otherwise each fan out list+per-container stats calls on docker.sock
// every few seconds. The mutex is held across the fetch, which also
// deduplicates concurrent cache misses into one upstream round.
func (s *Server) listContainersCached(ctx context.Context) ([]widgets.Container, error) {
	s.containersMu.Lock()
	defer s.containersMu.Unlock()
	ttl := containersCacheTTL
	if s.containersCache.err != nil {
		ttl = containersErrorCacheTTL
	}
	if !s.containersCache.at.IsZero() && s.now().Sub(s.containersCache.at) < ttl {
		return s.containersCache.containers, s.containersCache.err
	}
	fetch := s.containersFetch
	if fetch == nil {
		fetch = widgets.ListContainersWithStats
	}
	containers, err := fetch(ctx, s.dockerSocket)
	s.containersCache = containersCacheEntry{at: s.now(), containers: containers, err: err}
	return containers, err
}

func (s *Server) invalidateContainersCache() {
	s.containersMu.Lock()
	s.containersCache = containersCacheEntry{}
	s.containersMu.Unlock()
}

// handleListContainers degrades to available:false (still HTTP 200) when
// docker.sock is not mounted, mirroring the ports endpoint.
func (s *Server) handleListContainers(w http.ResponseWriter, r *http.Request) {
	containers, err := s.listContainersCached(r.Context())
	resp := map[string]any{
		"available":      err == nil,
		"controlEnabled": s.containerControlEnabled(),
		"containers":     containers,
	}
	if err != nil {
		resp["error"] = err.Error()
		resp["containers"] = []widgets.Container{}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetContainerControl(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": s.containerControlEnabled()})
}

func (s *Server) handlePutContainerControl(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	value := "0"
	if req.Enabled {
		value = "1"
	}
	if err := s.st.SetSetting(containerControlSetting, value); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": req.Enabled})
}

func (s *Server) handleContainerAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.containerControlEnabled() {
			writeError(w, http.StatusForbidden,
				"容器启停未开启：先在小组件编辑模式打开「容器启停」开关")
			return
		}
		id := r.PathValue("id")
		if !widgets.ValidContainerID(id) {
			writeError(w, http.StatusBadRequest, "容器 id 无效")
			return
		}
		if err := widgets.ContainerAction(r.Context(), s.dockerSocket, id, action); err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		s.invalidateContainersCache() // next list reflects the new state
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "action": action})
	}
}
