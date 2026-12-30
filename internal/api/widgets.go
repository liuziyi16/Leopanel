package api

import (
	"context"
	"log"
	"net/http"
	"strconv"

	"github.com/liuziyi16/leopanel/internal/store"
	"github.com/liuziyi16/leopanel/internal/widgets"
)

// widgetHandlers carries the widget engine without adding fields to Server
// (the engine cache lives as long as the Handler() that registered it).
type widgetHandlers struct {
	s      *Server
	engine *widgets.Engine
}

// newWidgetHandlers returns handlers over the server-shared widget
// engine (homepage routes and MCP tools alike).
// widgetDeps is the shared dependency set for widget data and
// media detail resolution (TMDB config + outbound proxy routing).
func (s *Server) widgetDeps() *widgets.Deps {
	return &widgets.Deps{
		DockerSocket: s.dockerSocket,
		Store:        s.st,
		TMDBConfig:   s.tmdbConfig,
		ProxyFor:     s.proxyFor,
		GithubTrending: func(ctx context.Context, period, language string) (any, error) {
			return s.github.TrendingQuery(ctx, period, language, false), nil
		},
		MoviePilotSubscriptions: s.moviePilotWidgetData,
		MagpieUsage:             s.magpieWidgetData,
		Containers: func(ctx context.Context) (widgets.ContainerList, error) {
			res := s.listContainersSWR(ctx)
			return widgets.ContainerList{
				Containers: res.containers,
				FetchedAt:  formatFetchedAt(res.fetchedAt),
				Stale:      res.stale,
			}, res.err
		},
		Weather: func(ctx context.Context) (any, error) {
			return s.weather.Get(ctx, s.weatherConfig())
		},
	}
}

func (s *Server) newWidgetHandlers() *widgetHandlers {
	s.widgetEngineMu.Lock()
	defer s.widgetEngineMu.Unlock()
	if s.widgetEngine == nil {
		s.widgetEngine = widgets.NewEngine(s.widgetDeps())
	}
	return &widgetHandlers{s: s, engine: s.widgetEngine}
}

// registerWidgetRoutes wires the widget system + container control routes.
// Integrator: call s.registerWidgetRoutes(mux) from Server.Handler().
func (s *Server) registerWidgetRoutes(mux *http.ServeMux) {
	if err := s.st.EnsureWidgetTables(); err != nil {
		log.Printf("widgets: ensure tables failed: %v", err)
	}
	h := s.newWidgetHandlers()

	mux.Handle("GET /api/widgets/catalog", s.requireAuth(h.handleCatalog))
	mux.Handle("GET /api/widgets/instances", s.requireAuth(h.handleListInstances))
	mux.Handle("POST /api/widgets/instances", s.requireAuth(h.handleCreateInstance))
	mux.Handle("POST /api/widgets/instances/reorder", s.requireAuth(h.handleReorderInstances))
	mux.Handle("PUT /api/widgets/instances/{id}", s.requireAuth(h.handleUpdateInstance))
	mux.Handle("DELETE /api/widgets/instances/{id}", s.requireAuth(h.handleDeleteInstance))
	mux.Handle("GET /api/widgets/data/{instanceId}", s.requireAuth(h.handleWidgetData))

	s.registerContainerRoutes(mux)
}

func (h *widgetHandlers) handleCatalog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"widgets": h.engine.Catalog()})
}

func (h *widgetHandlers) handleListInstances(w http.ResponseWriter, r *http.Request) {
	instances, err := h.s.st.ListWidgetInstances()
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"instances": instances})
}

type widgetInstanceRequest struct {
	WidgetID string         `json:"widgetId"`
	Params   map[string]any `json:"params"`
	Enabled  *bool          `json:"enabled"`
	Size     *string        `json:"size"`
}

func (h *widgetHandlers) handleCreateInstance(w http.ResponseWriter, r *http.Request) {
	var req widgetInstanceRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	def, ok := h.engine.Lookup(req.WidgetID)
	if !ok {
		writeError(w, http.StatusBadRequest, "未知小组件："+req.WidgetID)
		return
	}
	params, err := widgets.ValidateParams(def, req.Params)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	size := def.DefaultSize
	if req.Size != nil {
		size = *req.Size
	}
	if !widgets.ValidSize(size) {
		writeError(w, http.StatusBadRequest, "尺寸只能是 1x1 / 2x1 / 2x2 / 4x2")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	created, err := h.s.st.CreateWidgetInstance(store.WidgetInstance{
		WidgetID: req.WidgetID, Params: params, Enabled: enabled, Size: size,
	})
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, created)
}

// handleUpdateInstance accepts partial updates: omitted fields keep their
// current values. widgetId is immutable (delete + re-add to change type).
func (h *widgetHandlers) handleUpdateInstance(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req widgetInstanceRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	current, err := h.s.st.GetWidgetInstance(id)
	if err != nil {
		storeError(w, err)
		return
	}
	if req.Params != nil {
		def, known := h.engine.Lookup(current.WidgetID)
		if !known {
			writeError(w, http.StatusBadRequest, "未知小组件："+current.WidgetID)
			return
		}
		params, err := widgets.ValidateParams(def, req.Params)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		current.Params = params
	}
	if req.Enabled != nil {
		current.Enabled = *req.Enabled
	}
	if req.Size != nil {
		if !widgets.ValidSize(*req.Size) {
			writeError(w, http.StatusBadRequest, "尺寸只能是 1x1 / 2x1 / 2x2 / 4x2")
			return
		}
		current.Size = *req.Size
	}
	updated, err := h.s.st.UpdateWidgetInstance(current)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *widgetHandlers) handleDeleteInstance(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.s.st.DeleteWidgetInstance(id); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}

func (h *widgetHandlers) handleReorderInstances(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := h.s.st.ReorderWidgetInstances(req.IDs); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}

// handleWidgetData always answers 200 with the {ok,error?,fetchedAt,data}
// envelope for known instances (fetch failures are card-level state, not
// HTTP errors). ?refresh=1 bypasses the cache.
func (h *widgetHandlers) handleWidgetData(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("instanceId"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_id")
		return
	}
	inst, err := h.s.st.GetWidgetInstance(id)
	if err != nil {
		storeError(w, err)
		return
	}
	force := r.URL.Query().Get("refresh") == "1"
	writeJSON(w, http.StatusOK, h.engine.Data(r.Context(), inst, force))
}
