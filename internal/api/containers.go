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
//
// at/containers hold the last SUCCESSFUL fetch (zero at = never).
// A failed refresh never overwrites it: stale readers keep getting
// the old list (labelled stale) instead of flipping to unavailable.
// err/errAt hold the last fetch error for the no-success-yet case
// (brief error cache, so a fixed socket recovers fast) and double as
// the refresh-retry throttle after a failed background refresh.
type containersCacheEntry struct {
	at         time.Time
	containers []widgets.Container
	err        error
	errAt      time.Time
}

// containersFlight is one in-flight fetch (singleflight). gen is the
// cache generation it started in: invalidateContainersCache bumps the
// generation, so a fetch that started before a container action can
// neither refill the cache nor satisfy post-action readers — they
// wait for it to finish, then fetch again.
type containersFlight struct {
	done chan struct{}
	gen  uint64
}

// containersResult is one list answer with its freshness, shared by
// GET /api/containers, the docker widget and MCP so every surface
// labels stale the same way.
type containersResult struct {
	containers []widgets.Container
	fetchedAt  time.Time // last successful fetch; zero when never
	stale      bool      // true when served past the fresh TTL
	refreshErr error     // last background-refresh failure, if any
	err        error     // no usable data at all (never fetched OK)
}

const (
	containersCacheTTL      = 5 * time.Second // fresh window
	containersErrorCacheTTL = 2 * time.Second // errors / refresh-retry throttle
)

// listContainersSWR serves display surfaces (bound cards, docker
// widget): fresh cache as-is; expired success immediately as stale
// while one background refresh runs; only a cold cache (no success
// yet) blocks on the fetch. Reopening a tab therefore never waits
// for the docker list+stats fan-out when the server has seen the
// containers before.
func (s *Server) listContainersSWR(ctx context.Context) containersResult {
	return s.listContainers(ctx, false)
}

// listContainersFresh serves authoritative callers (docker wizard,
// autobind, MCP list_containers): an expired cache waits for the
// refresh and a refresh failure is an error, never stale data —
// creation/binding decisions must not be made on old state. A cache
// inside the fresh TTL still answers immediately.
func (s *Server) listContainersFresh(ctx context.Context) containersResult {
	return s.listContainers(ctx, true)
}

// listContainersFreshList is listContainersFresh for callers that
// only need the list or the error.
func (s *Server) listContainersFreshList(ctx context.Context) ([]widgets.Container, error) {
	res := s.listContainersFresh(ctx)
	return res.containers, res.err
}

func (s *Server) listContainers(ctx context.Context, fresh bool) containersResult {
	for {
		now := s.now()
		s.containersMu.Lock()
		cache := s.containersCache
		hasSuccess := !cache.at.IsZero()
		if hasSuccess && now.Sub(cache.at) < containersCacheTTL {
			s.containersMu.Unlock()
			return containersResult{containers: cache.containers, fetchedAt: cache.at}
		}
		if !hasSuccess && cache.err != nil && now.Sub(cache.errAt) < containersErrorCacheTTL {
			s.containersMu.Unlock()
			return containersResult{containers: []widgets.Container{}, err: cache.err}
		}
		flight := s.containersFlight
		if flight != nil && flight.gen == s.containersGen {
			if hasSuccess && !fresh {
				// A refresh is already running; serve stale now.
				s.containersMu.Unlock()
				return staleResult(cache)
			}
			// Cold cache or authoritative caller: join the flight,
			// then re-check what it landed in the cache.
			s.containersMu.Unlock()
			select {
			case <-flight.done:
				if fresh {
					if res, failed := s.freshFlightFailure(now); failed {
						return res
					}
				}
				continue
			case <-ctx.Done():
				return containersResult{containers: []widgets.Container{}, err: ctx.Err()}
			}
		}
		if flight != nil {
			// Pre-invalidate flight: its result must not be served
			// (it may predate a container action). Wait it out,
			// then loop and fetch in the new generation.
			s.containersMu.Unlock()
			select {
			case <-flight.done:
				continue
			case <-ctx.Done():
				return containersResult{containers: []widgets.Container{}, err: ctx.Err()}
			}
		}
		// No flight running. A stale reader whose last refresh
		// failed moments ago does not retrigger it yet (throttle);
		// everyone else starts the single flight.
		if hasSuccess && !fresh && cache.err != nil &&
			now.Sub(cache.errAt) < containersErrorCacheTTL {
			s.containersMu.Unlock()
			return staleResult(cache)
		}
		flight = &containersFlight{done: make(chan struct{}), gen: s.containersGen}
		s.containersFlight = flight
		s.containersMu.Unlock()

		if hasSuccess && !fresh {
			// Stale-while-revalidate: refresh detached, answer now.
			go s.runContainersFetch(ctx, flight)
			return staleResult(cache)
		}
		// Cold cache or authoritative: this caller waits. The fetch
		// itself runs detached from ctx cancellation (see below);
		// a cancelled waiter just stops waiting.
		go s.runContainersFetch(ctx, flight)
		select {
		case <-flight.done:
			if fresh {
				if res, failed := s.freshFlightFailure(now); failed {
					return res
				}
			}
			continue
		case <-ctx.Done():
			return containersResult{containers: []widgets.Container{}, err: ctx.Err()}
		}
	}
}

// freshFlightFailure reports whether the flight a fresh-demanding
// caller waited on (started or joined at/after since) failed, so the
// caller surfaces that error instead of looping into another fetch
// or silently receiving the stale cache.
func (s *Server) freshFlightFailure(since time.Time) (containersResult, bool) {
	s.containersMu.Lock()
	cache := s.containersCache
	s.containersMu.Unlock()
	if cache.err != nil && !cache.errAt.Before(since) &&
		(cache.at.IsZero() || cache.errAt.After(cache.at)) {
		return containersResult{containers: []widgets.Container{},
			fetchedAt: cache.at, err: cache.err}, true
	}
	return containersResult{}, false
}

func staleResult(cache containersCacheEntry) containersResult {
	return containersResult{
		containers: cache.containers,
		fetchedAt:  cache.at,
		stale:      true,
		refreshErr: cache.err,
	}
}

// runContainersFetch performs the one docker list+stats fan-out for a
// flight and publishes it. It runs on a detached context so one
// client disconnecting cannot poison the cache with a cancelled
// error for everyone else. Success replaces the snapshot; failure
// keeps the last success and only records the error/throttle.
func (s *Server) runContainersFetch(ctx context.Context, flight *containersFlight) {
	fetch := s.containersFetch
	if fetch == nil {
		fetch = widgets.ListContainersWithStats
	}
	fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	containers, err := fetch(fetchCtx, s.dockerSocket)
	cancelled := fetchCtx.Err() == context.Canceled
	cancel()
	if containers == nil {
		containers = []widgets.Container{}
	}

	s.containersMu.Lock()
	if !cancelled && flight.gen == s.containersGen {
		if err == nil {
			s.containersCache = containersCacheEntry{at: s.now(), containers: containers}
		} else {
			s.containersCache.err = err
			s.containersCache.errAt = s.now()
		}
	}
	if s.containersFlight == flight {
		s.containersFlight = nil
	}
	close(flight.done)
	s.containersMu.Unlock()
}

func (s *Server) invalidateContainersCache() {
	s.containersMu.Lock()
	s.containersCache = containersCacheEntry{}
	s.containersGen++
	s.containersMu.Unlock()
}

// handleListContainers degrades to available:false (still HTTP 200) when
// docker.sock is not mounted, mirroring the ports endpoint. With a
// previous success it serves that list stale (available:true,
// stale:true, fetchedAt of the last success) while refreshing.
func (s *Server) handleListContainers(w http.ResponseWriter, r *http.Request) {
	res := s.listContainersSWR(r.Context())
	resp := map[string]any{
		"available":      res.err == nil,
		"controlEnabled": s.containerControlEnabled(),
		"containers":     res.containers,
		"stale":          res.stale,
		"fetchedAt":      formatFetchedAt(res.fetchedAt),
	}
	if res.containers == nil {
		resp["containers"] = []widgets.Container{}
	}
	if res.err != nil {
		resp["error"] = res.err.Error()
		resp["containers"] = []widgets.Container{}
	} else if res.refreshErr != nil {
		resp["refreshError"] = res.refreshErr.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}

func formatFetchedAt(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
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
