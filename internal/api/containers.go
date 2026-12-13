package api

import (
	"net/http"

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

// handleListContainers degrades to available:false (still HTTP 200) when
// docker.sock is not mounted, mirroring the ports endpoint.
func (s *Server) handleListContainers(w http.ResponseWriter, r *http.Request) {
	containers, err := widgets.ListContainersWithStats(r.Context(), s.dockerSocket)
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
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "action": action})
	}
}
