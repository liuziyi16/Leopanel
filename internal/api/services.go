package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/liuziyi16/leopanel/internal/services"
	"github.com/liuziyi16/leopanel/internal/store"
)

// Service integrations (HA / qBittorrent / Emby): CRUD + proxied status
// cards. Credentials are AES-GCM encrypted at rest (secret.Box), never
// echoed (hasAuth flag only, blank fields on edit keep existing), and
// status fetches are cached 30s server-side.
//
// Integration wiring (one line in api.go Handler):
//
//	s.registerServiceRoutes(mux)
//
// plus, in main: st.EnsureServiceTables() and
// go srv.StartServicePoller(ctx) for cache warming + Emby history.

var statusCache = services.NewCache[services.Result](30 * time.Second)

// downloaderStatusCache is shorter-lived: speeds on downloader cards
// go stale fast, and qB/Transmission status calls are cheap.
var downloaderStatusCache = services.NewCache[services.Result](10 * time.Second)

func clearStatusCaches() {
	statusCache.Clear()
	downloaderStatusCache.Clear()
}

// registerServiceRoutes mounts all service-integration + magpie routes.
func (s *Server) registerServiceRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/services", s.requireAuth(s.handleListServices))
	mux.Handle("POST /api/services", s.requireAuth(s.handleCreateService))
	mux.Handle("POST /api/services/reorder", s.requireAuth(s.handleReorderServices))
	mux.Handle("POST /api/services/test", s.requireAuth(s.handleTestService))
	mux.Handle("GET /api/services/status", s.requireAuth(s.handleServiceStatus))
	mux.Handle("GET /api/services/emby/history", s.requireAuth(s.handleEmbyHistory))
	mux.Handle("GET /api/services/{id}/downloader", s.requireAuth(s.handleDownloaderDetail))
	mux.Handle("PUT /api/services/{id}", s.requireAuth(s.handleUpdateService))
	mux.Handle("DELETE /api/services/{id}", s.requireAuth(s.handleDeleteService))

	mux.Handle("GET /api/magpie/config", s.requireAuth(s.handleGetMagpieConfig))
	mux.Handle("PUT /api/magpie/config", s.requireAuth(s.handlePutMagpieConfig))
	mux.Handle("GET /api/magpie/usage", s.requireAuth(s.handleMagpieUsage))
}

// integrationView is the client-facing shape: no credential material.
type integrationView struct {
	ID        int64           `json:"id"`
	Type      string          `json:"type"`
	Name      string          `json:"name"`
	URL       string          `json:"url"`
	OpenURL   string          `json:"openUrl"`
	Enabled   bool            `json:"enabled"`
	Sort      int             `json:"sort"`
	HasAuth   bool            `json:"hasAuth"`
	LastOkAt  string          `json:"lastOkAt"`
	LastError string          `json:"lastError"`
	Config    json.RawMessage `json:"config"`
}

func viewOf(in store.Integration) integrationView {
	cfg := json.RawMessage(in.ConfigJSON)
	if len(cfg) == 0 || !json.Valid(cfg) {
		cfg = json.RawMessage("{}")
	}
	return integrationView{
		ID: in.ID, Type: in.Type, Name: in.Name, URL: in.URL,
		OpenURL: in.OpenURL, Enabled: in.Enabled, Sort: in.Sort,
		HasAuth: in.AuthEnc != "", LastOkAt: in.LastOkAt,
		LastError: in.LastError, Config: cfg,
	}
}

type serviceRequest struct {
	ID      int64           `json:"id"` // test endpoint only
	Type    string          `json:"type"`
	Name    string          `json:"name"`
	URL     string          `json:"url"`
	OpenURL string          `json:"openUrl"`
	Enabled *bool           `json:"enabled"`
	Auth    services.Auth   `json:"auth"`
	Config  json.RawMessage `json:"config"`
}

// parseConfig validates the raw config object; returns it normalized
// (unknown fields preserved) plus the parsed struct for adapters.
func parseConfig(raw json.RawMessage) (string, services.Config, error) {
	var cfg services.Config
	if len(raw) == 0 || string(raw) == "null" {
		return "{}", cfg, nil
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return "", cfg, fmt.Errorf("config 不合法")
	}
	return string(raw), cfg, nil
}

// validateServiceInput checks type/name/url/openUrl/config. Returns the
// normalized base URL and parsed config.
func validateServiceInput(req *serviceRequest) (string, services.Config, error) {
	req.Type = strings.TrimSpace(req.Type)
	req.Name = strings.TrimSpace(req.Name)
	if !services.ValidType(req.Type) {
		return "", services.Config{}, fmt.Errorf("type 必须是 ha / qb / emby / transmission")
	}
	if req.Name == "" || len([]rune(req.Name)) > 50 {
		return "", services.Config{}, fmt.Errorf("名称不能为空且不超过 50 字")
	}
	base, err := services.ValidateBaseURL(req.URL)
	if err != nil {
		return "", services.Config{}, err
	}
	if strings.TrimSpace(req.OpenURL) != "" {
		open, err := services.ValidateBaseURL(req.OpenURL)
		if err != nil {
			return "", services.Config{}, fmt.Errorf("打开地址不合法")
		}
		req.OpenURL = open
	} else {
		req.OpenURL = ""
	}
	_, cfg, err := parseConfig(req.Config)
	if err != nil {
		return "", cfg, err
	}
	if err := services.ValidateConfig(req.Type, cfg); err != nil {
		return "", cfg, err
	}
	return base, cfg, nil
}

// decryptAuth resolves stored credentials. A decrypt failure (master
// key changed) is an explicit error so the user re-enters them.
func (s *Server) decryptAuth(in store.Integration) (services.Auth, error) {
	var auth services.Auth
	if in.AuthEnc == "" {
		return auth, nil
	}
	if s.box == nil {
		return auth, fmt.Errorf("未设置主密钥，无法解密已存凭据")
	}
	plain, err := s.box.Decrypt(in.AuthEnc)
	if err != nil {
		return auth, fmt.Errorf("凭据解密失败（主密钥可能已变更），请重新填写凭据")
	}
	if err := json.Unmarshal([]byte(plain), &auth); err != nil {
		return auth, fmt.Errorf("已存凭据损坏，请重新填写")
	}
	return auth, nil
}

func (s *Server) encryptAuth(auth services.Auth) (string, error) {
	raw, err := json.Marshal(auth)
	if err != nil {
		return "", err
	}
	return s.box.Encrypt(string(raw))
}

func (s *Server) handleListServices(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListIntegrations()
	if err != nil {
		storeError(w, err)
		return
	}
	views := make([]integrationView, 0, len(list))
	for _, in := range list {
		views = append(views, viewOf(in))
	}
	writeJSON(w, http.StatusOK, map[string]any{"integrations": views})
}

func (s *Server) handleCreateService(w http.ResponseWriter, r *http.Request) {
	var req serviceRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	base, _, err := validateServiceInput(&req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := services.RequireAuth(req.Type, req.Auth); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.box == nil && !req.Auth.Empty() {
		writeError(w, http.StatusBadRequest, "master_key_not_set")
		return
	}
	count, err := s.st.CountIntegrations()
	if err != nil {
		storeError(w, err)
		return
	}
	if count >= services.MaxIntegrations {
		writeError(w, http.StatusBadRequest,
			fmt.Sprintf("集成上限 %d 个", services.MaxIntegrations))
		return
	}
	enc := ""
	if !req.Auth.Empty() {
		var err error
		if enc, err = s.encryptAuth(req.Auth); err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
	}
	cfgJSON, _, _ := parseConfig(req.Config)
	enabled := req.Enabled == nil || *req.Enabled
	created, err := s.st.CreateIntegration(store.Integration{
		Type: req.Type, Name: req.Name, URL: base, OpenURL: req.OpenURL,
		Enabled: enabled, AuthEnc: enc, ConfigJSON: cfgJSON,
	})
	if err != nil {
		storeError(w, err)
		return
	}
	clearStatusCaches()
	writeJSON(w, http.StatusOK, viewOf(created))
}

func (s *Server) handleUpdateService(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	existing, err := s.st.GetIntegration(id)
	if err != nil {
		storeError(w, err)
		return
	}
	var req serviceRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Type == "" {
		req.Type = existing.Type
	}
	base, _, err := validateServiceInput(&req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Auth: blank fields keep existing. Providing any credential while
	// no master key is set is a hard error, not a silent drop.
	authEnc := existing.AuthEnc
	if !req.Auth.Empty() {
		if s.box == nil {
			writeError(w, http.StatusBadRequest, "master_key_not_set")
			return
		}
		stored, err := s.decryptAuth(existing)
		if err != nil {
			// Stored blob unreadable (key rotated): the freshly
			// provided credentials replace it wholesale.
			stored = services.Auth{}
		}
		merged := stored.Merge(req.Auth)
		if err := services.RequireAuth(req.Type, merged); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if authEnc, err = s.encryptAuth(merged); err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
	} else if existing.AuthEnc == "" {
		if err := services.RequireAuth(req.Type, req.Auth); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	cfgJSON, _, _ := parseConfig(req.Config)
	enabled := existing.Enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	updated, err := s.st.UpdateIntegration(store.Integration{
		ID: id, Type: req.Type, Name: req.Name, URL: base,
		OpenURL: req.OpenURL, Enabled: enabled, AuthEnc: authEnc,
		ConfigJSON: cfgJSON,
	})
	if err != nil {
		storeError(w, err)
		return
	}
	clearStatusCaches()
	writeJSON(w, http.StatusOK, viewOf(updated))
}

func (s *Server) handleDeleteService(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteIntegration(id); err != nil {
		storeError(w, err)
		return
	}
	clearStatusCaches()
	writeOK(w)
}

func (s *Server) handleReorderServices(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.st.ReorderIntegrations(req.IDs); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}

// handleTestService probes a configuration immediately: either a stored
// integration ({id}, optionally with field overrides; blank auth fields
// fall back to stored credentials) or an unsaved one ({type,url,auth,config}).
func (s *Server) handleTestService(w http.ResponseWriter, r *http.Request) {
	var req serviceRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.ID > 0 {
		existing, err := s.st.GetIntegration(req.ID)
		if err != nil {
			storeError(w, err)
			return
		}
		stored, err := s.decryptAuth(existing)
		if err != nil && req.Auth.Empty() {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		req.Auth = stored.Merge(req.Auth)
		if req.Type == "" {
			req.Type = existing.Type
		}
		if req.URL == "" {
			req.URL = existing.URL
		}
		if len(req.Config) == 0 {
			req.Config = json.RawMessage(existing.ConfigJSON)
		}
		if req.Name == "" {
			req.Name = existing.Name
		}
	}
	base, cfg, err := validateServiceInput(&req)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := services.RequireAuth(req.Type, req.Auth); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	result := services.Fetch(r.Context(), req.Type, base, req.Auth, cfg)
	if req.ID > 0 {
		s.st.SetIntegrationHealth(req.ID, result.Online, result.Error)
	}
	resp := map[string]any{"ok": result.Online}
	if result.Online {
		resp["preview"] = map[string]any{"stats": result.Stats, "extra": result.Extra}
	} else {
		resp["error"] = result.Error
	}
	writeJSON(w, http.StatusOK, resp)
}

// --- status cards ---

type serviceCard struct {
	ID      int64           `json:"id"`
	Type    string          `json:"type"`
	Name    string          `json:"name"`
	OpenURL string          `json:"openUrl"`
	Online  bool            `json:"online"`
	Error   string          `json:"error"`
	Stats   []services.Stat `json:"stats"`
	Extra   map[string]any  `json:"extra"`
}

// fetchIntegration returns the (possibly cached) status for one
// integration and records health on fresh fetches.
func (s *Server) fetchIntegration(ctx context.Context, in store.Integration) services.Result {
	sum := sha256.Sum256([]byte(in.Type + "|" + in.URL + "|" + in.ConfigJSON + "|" + in.AuthEnc))
	key := strconv.FormatInt(in.ID, 10) + "|" + hex.EncodeToString(sum[:8])
	cache := statusCache
	if services.IsDownloaderType(in.Type) {
		cache = downloaderStatusCache
	}
	if cached, ok := cache.Get(key); ok {
		return cached
	}
	auth, err := s.decryptAuth(in)
	var result services.Result
	if err != nil {
		result = services.Result{Online: false, Error: err.Error(),
			Stats: []services.Stat{}, Extra: map[string]any{}}
	} else {
		_, cfg, _ := parseConfig(json.RawMessage(in.ConfigJSON))
		result = services.Fetch(ctx, in.Type, in.URL, auth, cfg)
	}
	cache.Set(key, result)
	if err := s.st.SetIntegrationHealth(in.ID, result.Online, result.Error); err != nil {
		log.Printf("services: health update %d: %v", in.ID, err)
	}
	return result
}

// cardsFor expands one integration result into display cards: HA splits
// every 4 entities into a continuation card ("名称 · 2", ...).
func cardsFor(in store.Integration, result services.Result) []serviceCard {
	openURL := in.OpenURL
	if openURL == "" {
		openURL = in.URL
	}
	base := serviceCard{
		ID: in.ID, Type: in.Type, Name: in.Name, OpenURL: openURL,
		Online: result.Online, Error: result.Error,
		Stats: result.Stats, Extra: result.Extra,
	}
	if base.Stats == nil {
		base.Stats = []services.Stat{}
	}
	if base.Extra == nil {
		base.Extra = map[string]any{}
	}
	if in.Type != services.TypeHA || !result.Online || len(result.Stats) <= 4 {
		return []serviceCard{base}
	}
	cards := []serviceCard{}
	for i := 0; i < len(result.Stats); i += 4 {
		end := i + 4
		if end > len(result.Stats) {
			end = len(result.Stats)
		}
		card := base
		card.Stats = result.Stats[i:end]
		card.Extra = map[string]any{"chunk": i / 4}
		if i > 0 {
			card.Name = fmt.Sprintf("%s · %d", in.Name, i/4+1)
		}
		cards = append(cards, card)
	}
	return cards
}

func (s *Server) handleServiceStatus(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListIntegrations()
	if err != nil {
		storeError(w, err)
		return
	}
	enabled := make([]store.Integration, 0, len(list))
	for _, in := range list {
		if in.Enabled {
			enabled = append(enabled, in)
		}
	}
	results := make([]services.Result, len(enabled))
	var wg sync.WaitGroup
	for i, in := range enabled {
		wg.Add(1)
		go func(i int, in store.Integration) {
			defer wg.Done()
			results[i] = s.fetchIntegration(r.Context(), in)
		}(i, in)
	}
	wg.Wait()
	cards := []serviceCard{}
	for i, in := range enabled {
		cards = append(cards, cardsFor(in, results[i])...)
	}
	writeJSON(w, http.StatusOK, map[string]any{"cards": cards})
}

// handleDownloaderDetail: GET /api/services/{id}/downloader — full
// torrent list for qb/transmission integrations. Credentials are
// decrypted server-side and never echoed; upstream failure is
// HTTP 200 with online:false + error.
func (s *Server) handleDownloaderDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	in, err := s.st.GetIntegration(id)
	if err != nil {
		storeError(w, err)
		return
	}
	if !services.IsDownloaderType(in.Type) {
		writeError(w, http.StatusBadRequest, "该集成不是下载器（仅 qb / transmission）")
		return
	}
	var detail services.DownloaderDetail
	auth, err := s.decryptAuth(in)
	if err != nil {
		detail = services.DownloaderDetail{
			Online: false, Error: err.Error(),
			FreeSpaceBytes: -1, DHT: -1, Torrents: []services.TorrentInfo{},
		}
	} else {
		_, cfg, _ := parseConfig(json.RawMessage(in.ConfigJSON))
		detail = services.FetchDownloaderDetail(r.Context(), in.Type, in.URL, auth, cfg)
	}
	detail.ID = in.ID
	detail.Type = in.Type
	detail.Name = in.Name
	detail.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	writeJSON(w, http.StatusOK, detail)
}

// --- Emby play history ---

func (s *Server) handleEmbyHistory(w http.ResponseWriter, r *http.Request) {
	days := 30
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			days = n
		}
	}
	if days > 365 {
		days = 365
	}
	items, err := s.st.PlayHistory(days)
	if err != nil {
		storeError(w, err)
		return
	}
	var totalSeconds int64
	totalPlays := 0
	for _, it := range items {
		totalSeconds += it.PlayedSeconds
		totalPlays += it.Plays
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"days": days, "totalSeconds": totalSeconds,
		"totalPlays": totalPlays, "items": items,
	})
}

// playSnapshot tracks open playback sessions between poll frames.
type playSession struct {
	rowID    int64
	lastSeen time.Time
	paused   bool
}

var (
	playMu       sync.Mutex
	playSessions = map[string]*playSession{}
)

// pollEmbyHistory diffs the current now-playing snapshot against the
// previous frame: new sessions open a history row, continuing sessions
// accumulate the elapsed seconds (capped per frame), vanished sessions
// close. Paused sessions do not accumulate.
func (s *Server) pollEmbyHistory(ctx context.Context, now time.Time) {
	list, err := s.st.ListIntegrations()
	if err != nil {
		return
	}
	playMu.Lock()
	defer playMu.Unlock()
	seen := map[string]bool{}
	for _, in := range list {
		if in.Type != services.TypeEmby || !in.Enabled {
			continue
		}
		auth, err := s.decryptAuth(in)
		if err != nil {
			continue
		}
		sessions, err := services.FetchEmbySessions(ctx, in.URL, auth)
		if err != nil {
			continue // keep previous snapshot; retry next frame
		}
		for _, np := range sessions {
			key := fmt.Sprintf("%d|%s|%s|%s", in.ID, np.User, np.ItemID, np.Title)
			seen[key] = true
			if prev, ok := playSessions[key]; ok && now.Sub(prev.lastSeen) <= 45*time.Second {
				if !prev.paused {
					elapsed := int(now.Sub(prev.lastSeen).Seconds())
					if elapsed > 90 {
						elapsed = 90
					}
					if elapsed > 0 {
						s.st.AddPlaySeconds(prev.rowID, elapsed, now)
					}
				}
				prev.lastSeen = now
				prev.paused = np.Paused
			} else {
				rowID, err := s.st.StartPlaySession(in.ID, np.User, np.Title, now)
				if err == nil {
					playSessions[key] = &playSession{rowID: rowID, lastSeen: now, paused: np.Paused}
				}
			}
		}
	}
	// Close sessions that disappeared. Sessions of integrations that
	// errored this frame stay open (their keys were not refreshed but
	// the integration is still configured); only prune when the
	// integration is gone or the session ended while reachable —
	// approximated by pruning keys unseen for >2 frames via lastSeen.
	for key, sess := range playSessions {
		if !seen[key] && now.Sub(sess.lastSeen) > 75*time.Second {
			delete(playSessions, key)
		}
	}
}

// StartServicePoller warms the status cache and records Emby play
// history every 30s until ctx is cancelled. Run it in a goroutine:
//
//	go srv.StartServicePoller(ctx)
func (s *Server) StartServicePoller(ctx context.Context) {
	if err := s.st.EnsureServiceTables(); err != nil {
		log.Printf("services: ensure tables: %v", err)
	}
	tick := func() {
		list, err := s.st.ListIntegrations()
		if err == nil {
			var wg sync.WaitGroup
			for _, in := range list {
				if !in.Enabled {
					continue
				}
				wg.Add(1)
				go func(in store.Integration) {
					defer wg.Done()
					s.fetchIntegration(ctx, in)
				}(in)
			}
			wg.Wait()
		}
		s.pollEmbyHistory(ctx, time.Now())
	}
	tick()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tick()
		}
	}
}
