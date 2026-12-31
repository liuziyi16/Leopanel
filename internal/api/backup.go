package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/liuziyi16/leopanel/internal/certs"
	"github.com/liuziyi16/leopanel/internal/githubmon"
	"github.com/liuziyi16/leopanel/internal/netmode"
	"github.com/liuziyi16/leopanel/internal/services"
	"github.com/liuziyi16/leopanel/internal/store"
	"github.com/liuziyi16/leopanel/internal/weather"
	"github.com/liuziyi16/leopanel/internal/widgets"
)

// Config export/import （数据备份）: a JSON snapshot of the panel's
// user data — groups, cards (all fields), widget instances, IP
// labels, important dates, todos, service-integration config, cert
// monitors, the GitHub watchlist, manual/blocked ports, the
// notification inbox+archive with pins and mutes, and non-secret
// settings. Secrets are NEVER exported — no weather/service/magpie/
// MoviePilot/TMDB keys, no proxy credentials, no API tokens, no
// password hash, no sessions — and import only accepts the same
// allowlisted settings keys. The export records only WHICH secrets
// existed (hasSecrets hints + per-integration hasAuth) so the import
// response can list what to re-enter (needsRefill). Runtime data is
// excluded: card usage, Emby play history, magpie cache, cert/GitHub
// check snapshots, notification image cache files (URLs are kept;
// images refetch), and the container-control safety switch (must be
// re-enabled explicitly, never restored silently).
//
// Version 2 added the categories above; version 1 files still import
// (missing categories leave existing data untouched in both modes).
// A v2 file imported into an older panel is rejected by its version
// check — upgrade the panel first, or re-export from the old panel.
// Both endpoints are session-only (see api.go route registration).

const (
	backupVersion      = 2
	backupMinVersion   = 1
	maxBackupBytes     = 32 << 20
	maxBackupGroups    = 500
	maxBackupCards     = 5000
	maxBackupWidgets   = 500
	maxBackupDates     = 1000
	maxBackupIpLabels  = 500
	maxBackupTodoLists = 500
	maxBackupTodos     = 20000
	maxBackupCerts     = 500
	maxBackupRepos     = 1000
	maxBackupPorts     = 1000
	maxBackupBlocked   = 1000
	// Archive cap (5000) + read inbox cap (1000) + unread headroom.
	maxBackupNotifications = 10000
	maxBackupMutes         = 1000
	backupAppSignature     = "leopanel"
)

// backupSettings is the exportable subset of settings. Pointer fields
// on import distinguish "absent" (keep current) from "set to empty".
type backupSettings struct {
	WeatherCity       *string          `json:"weatherCity,omitempty"`
	WeatherProvider   *string          `json:"weatherProvider,omitempty"`
	QweatherHost      *string          `json:"qweatherHost,omitempty"`
	Theme             *string          `json:"theme,omitempty"`
	LanCidrs          *string          `json:"lanCidrs,omitempty"`
	WallpaperSource   *string          `json:"wallpaperSource,omitempty"`
	WallpaperRefresh  *string          `json:"wallpaperRefresh,omitempty"`
	WallpaperURL      *string          `json:"wallpaperUrl,omitempty"`
	WallpaperBlur     *int             `json:"wallpaperBlur,omitempty"`
	WallpaperDim      *int             `json:"wallpaperDim,omitempty"`
	DefaultOpenMode   *string          `json:"defaultOpenMode,omitempty"`
	SearchEngine      *string          `json:"searchEngine,omitempty"`
	CustomSearchURL   *string          `json:"customSearchUrl,omitempty"`
	CustomCSS         *string          `json:"customCss,omitempty"`
	SiteTitle         *string          `json:"siteTitle,omitempty"`
	SiteLogo          *string          `json:"siteLogo,omitempty"`
	SiteLogoStyle     *string          `json:"siteLogoStyle,omitempty"`
	AccentColor       *string          `json:"accentColor,omitempty"`
	CardHealthCheck   *bool            `json:"cardHealthCheck,omitempty"`
	LayoutDensity     *string          `json:"layoutDensity,omitempty"`
	CalendarWeekStart *string          `json:"calendarWeekStart,omitempty"`
	TmdbApiBaseURL    *string          `json:"tmdbApiBaseUrl,omitempty"`
	TmdbImageBaseURL  *string          `json:"tmdbImageBaseUrl,omitempty"`
	MoviePilotURL     *string          `json:"moviepilotUrl,omitempty"` // address only; API Token never exported
	MagpieURL         *string          `json:"magpieUrl,omitempty"`     // address only; Gateway Key never exported
	ProxyRoutes       *map[string]bool `json:"proxyRoutes,omitempty"`   // toggles only; proxy credentials never exported
}

// backupSecretHints records which secrets existed at export time
// (booleans only, never values) so import can report needsRefill
// precisely: a hinted secret that is missing after import — fresh
// panel, or cleared by an origin change — must be re-entered.
type backupSecretHints struct {
	GaodeKey      bool `json:"gaodeKey"`
	QweatherKey   bool `json:"qweatherKey"`
	TmdbKey       bool `json:"tmdbKey"`
	Proxy         bool `json:"proxy"` // global proxy (incl. legacy TMDB proxy)
	MagpieKey     bool `json:"magpieKey"`
	MoviePilotKey bool `json:"moviepilotKey"`
}

type backupFile struct {
	App        string                 `json:"app"`
	Version    int                    `json:"version"`
	ExportedAt string                 `json:"exportedAt"`
	Groups     []store.Group          `json:"groups"`
	Cards      []store.Card           `json:"cards"`
	Widgets    []store.WidgetInstance `json:"widgets"`
	// Categories below have no omitempty: an exported empty array
	// is authoritative on replace-import, while a missing field
	// (old backups, nil slice) leaves existing entries untouched
	// in both modes. The frontend preview counts these arrays.
	ImportantDates    []store.ImportantDate      `json:"importantDates"`
	IpLabels          []store.IpLabel            `json:"ipLabels"`
	TodoLists         []store.BackupTodoList     `json:"todoLists"`
	Todos             []store.BackupTodo         `json:"todos"`
	Integrations      []store.BackupIntegration  `json:"integrations"`
	Certs             []store.BackupCert         `json:"certs"`
	GithubRepos       []store.BackupGithubRepo   `json:"githubRepos"`
	ManualPorts       []store.ManualPort         `json:"manualPorts"`
	BlockedContainers []string                   `json:"blockedContainers"`
	Notifications     []store.BackupNotification `json:"notifications"`
	NotificationMutes []store.NotificationMute   `json:"notificationMutes"`
	Settings          backupSettings             `json:"settings"`
	// HasSecrets is absent in v1 backups (nil = unknown; import
	// then only reports refills caused by origin-change clearing).
	HasSecrets *backupSecretHints `json:"hasSecrets,omitempty"`
}

func strPtr(v string) *string { return &v }
func intPtr(v int) *int       { return &v }

func (s *Server) buildBackup() (backupFile, error) {
	// One read transaction: the export is a consistent snapshot even
	// if the panel is edited while it is being built.
	snap, err := s.st.BackupSnapshotAll()
	if err != nil {
		return backupFile{}, err
	}
	// Re-normalize integration config through parseConfig so unknown
	// fields stored before they were dropped cannot leak into the
	// backup (config is plaintext; only known fields survive).
	for i := range snap.Integrations {
		cfgJSON, _, err := parseConfig(snap.Integrations[i].Config)
		if err != nil {
			cfgJSON = "{}"
		}
		snap.Integrations[i].Config = json.RawMessage(cfgJSON)
		if snap.Integrations[i].OpenOtherURLs == nil {
			snap.Integrations[i].OpenOtherURLs = []string{}
		}
	}
	hasSecret := func(key string) bool {
		v, _ := s.st.Setting(key)
		return v != ""
	}
	view := s.settingsViewOf()
	return backupFile{
		App:               backupAppSignature,
		Version:           backupVersion,
		ExportedAt:        s.now().UTC().Format(time.RFC3339),
		Groups:            snap.Groups,
		Cards:             snap.Cards,
		Widgets:           snap.Widgets,
		ImportantDates:    snap.ImportantDates,
		IpLabels:          snap.IpLabels,
		TodoLists:         snap.TodoLists,
		Todos:             snap.Todos,
		Integrations:      snap.Integrations,
		Certs:             snap.Certs,
		GithubRepos:       snap.GithubRepos,
		ManualPorts:       snap.ManualPorts,
		BlockedContainers: snap.BlockedContainers,
		Notifications:     snap.Notifications,
		NotificationMutes: snap.NotificationMutes,
		HasSecrets: &backupSecretHints{
			GaodeKey:      hasSecret(setGaodeKeyEnc),
			QweatherKey:   hasSecret(setQweatherKeyEnc),
			TmdbKey:       hasSecret(setTMDBKeyEnc),
			Proxy:         s.hasGlobalProxy(),
			MagpieKey:     hasSecret(setMagpieKeyEnc),
			MoviePilotKey: hasSecret(setMoviePilotKeyEnc),
		},
		Settings: backupSettings{
			WeatherCity:       strPtr(view.WeatherCity),
			WeatherProvider:   strPtr(view.WeatherProvider),
			QweatherHost:      strPtr(view.QweatherHost),
			Theme:             strPtr(view.Theme),
			LanCidrs:          strPtr(view.LanCidrs),
			WallpaperSource:   strPtr(view.WallpaperSource),
			WallpaperRefresh:  strPtr(view.WallpaperRefresh),
			WallpaperURL:      strPtr(view.WallpaperURL),
			WallpaperBlur:     intPtr(view.WallpaperBlur),
			WallpaperDim:      intPtr(view.WallpaperDim),
			DefaultOpenMode:   strPtr(view.DefaultOpenMode),
			SearchEngine:      strPtr(view.SearchEngine),
			CustomSearchURL:   strPtr(view.CustomSearchURL),
			CustomCSS:         strPtr(view.CustomCSS),
			SiteTitle:         strPtr(view.SiteTitle),
			SiteLogo:          strPtr(view.SiteLogo),
			SiteLogoStyle:     strPtr(view.SiteLogoStyle),
			AccentColor:       strPtr(view.AccentColor),
			CardHealthCheck:   &view.CardHealthCheck,
			LayoutDensity:     strPtr(view.LayoutDensity),
			CalendarWeekStart: strPtr(view.CalendarWeekStart),
			TmdbApiBaseURL:    strPtr(view.TmdbApiBaseURL),
			TmdbImageBaseURL:  strPtr(view.TmdbImageBaseURL),
			MoviePilotURL:     strPtr(s.settingOr(setMoviePilotURL, "")),
			MagpieURL:         strPtr(s.settingOr(setMagpieURL, "")),
			ProxyRoutes:       func() *map[string]bool { r := s.proxyRoutes(); return &r }(),
		},
	}, nil
}

// handleBackupExport: GET /api/backup/export downloads the JSON file.
func (s *Server) handleBackupExport(w http.ResponseWriter, r *http.Request) {
	backup, err := s.buildBackup()
	if err != nil {
		storeError(w, err)
		return
	}
	body, err := json.MarshalIndent(backup, "", "  ")
	if err != nil {
		storeError(w, err)
		return
	}
	filename := "leopanel-backup-" + s.now().Format("20060102-150405") + ".json"
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

type backupImportRequest struct {
	Mode string     `json:"mode"` // merge | replace
	Data backupFile `json:"data"`
}

// needsRefillItem is one secret the user must re-enter after an
// import (backups never carry secret values). kind is stable for the
// frontend to deep-link the right settings section; message is the
// human-readable line; id/name identify an integration when kind is
// "integration".
type needsRefillItem struct {
	Kind    string `json:"kind"`
	ID      int64  `json:"id,omitempty"`
	Name    string `json:"name,omitempty"`
	Message string `json:"message"`
}

// handleBackupImport: POST /api/backup/import {mode, data}. The
// frontend parses the chosen file first to preview counts; the server
// re-validates everything before touching the database. The response
// reports inserted counts per category plus needsRefill: every
// secret that existed at export time (or was cleared by an origin
// change) and is missing after the import.
func (s *Server) handleBackupImport(w http.ResponseWriter, r *http.Request) {
	if !isJSONContentType(r) {
		writeError(w, http.StatusUnsupportedMediaType, "content_type_must_be_application_json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBackupBytes)
	var req backupImportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge,
				fmt.Sprintf("备份文件过大（上限 %dMB）", maxBackupBytes>>20))
			return
		}
		writeError(w, http.StatusBadRequest, "备份文件不是有效的 JSON")
		return
	}
	if req.Mode != "merge" && req.Mode != "replace" {
		writeError(w, http.StatusBadRequest, "mode 必须是 merge（合并追加）或 replace（覆盖现有）")
		return
	}
	data, skippedWidgets, err := s.validateBackup(req.Data)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	replace := req.Mode == "replace"
	// Merge must not push integrations past the cap (the store
	// enforces it too, but as a 500; here it is a clean 400 before
	// anything is written).
	if !replace && data.Integrations != nil {
		existing, err := s.st.ListIntegrations()
		if err != nil {
			storeError(w, err)
			return
		}
		seen := map[string]bool{}
		for _, in := range existing {
			seen[in.Type+"\x00"+in.URL+"\x00"+in.Name] = true
		}
		fresh := 0
		for _, in := range data.Integrations {
			key := in.Type + "\x00" + in.URL + "\x00" + in.Name
			if !seen[key] {
				seen[key] = true
				fresh++
			}
		}
		if len(existing)+fresh > services.MaxIntegrations {
			writeError(w, http.StatusBadRequest, fmt.Sprintf(
				"合并后服务集成将超过上限 %d 个（现有 %d + 新增 %d），请改用覆盖导入或先删除现有集成",
				services.MaxIntegrations, len(existing), fresh))
			return
		}
	}
	// Pre-import secret state, for origin-binding + needsRefill.
	hasSecret := func(key string) bool {
		v, _ := s.st.Setting(key)
		return v != ""
	}
	oldQweatherHost := strings.TrimSpace(s.settingOr(setQweatherHost, ""))
	oldMoviePilotURL := strings.TrimSpace(s.settingOr(setMoviePilotURL, ""))
	oldMagpieURL := strings.TrimSpace(s.settingOr(setMagpieURL, ""))
	hadQweatherKey := hasSecret(setQweatherKeyEnc)
	hadMoviePilotKey := hasSecret(setMoviePilotKeyEnc)
	hadMagpieKey := hasSecret(setMagpieKeyEnc)
	// Image URLs a replace import is about to orphan (cache cleanup
	// after; entries still referenced by surviving rows are kept).
	var orphanImageURLs []string
	if replace && data.Notifications != nil {
		orphanImageURLs, _ = s.st.NotificationImageURLs()
	}

	result, err := s.st.ApplyBackup(data, replace)
	if err != nil {
		storeError(w, err)
		return
	}
	// Origin binding (same rule as the settings endpoints): an
	// imported address on a different origin must not inherit the
	// stored secret — backups never carry secrets, so the stored
	// one is cleared and re-entered against the new address.
	clearedQweather := false
	if newHost, ok := data.Settings[setQweatherHost]; ok &&
		!strings.EqualFold(strings.TrimSpace(newHost), oldQweatherHost) {
		_ = s.st.SetSetting(setQweatherKeyEnc, "")
		clearedQweather = hadQweatherKey
	}
	clearedMoviePilot := false
	if newURL, ok := data.Settings[setMoviePilotURL]; ok &&
		!sameOrigin(oldMoviePilotURL, strings.TrimSpace(newURL)) {
		_ = s.st.SetSetting(setMoviePilotKeyEnc, "")
		clearedMoviePilot = hadMoviePilotKey
	}
	clearedMagpie := false
	if newURL, ok := data.Settings[setMagpieURL]; ok &&
		!sameOrigin(oldMagpieURL, strings.TrimSpace(newURL)) {
		_ = s.st.SetSetting(setMagpieKeyEnc, "")
		clearedMagpie = hadMagpieKey
	}
	if len(orphanImageURLs) > 0 {
		s.cleanupNotificationImages(orphanImageURLs)
	}
	// Integrations/magpie config may have changed under the status
	// caches.
	clearStatusCaches()
	magpieCache.Clear()

	needsRefill := s.backupNeedsRefill(req.Data.HasSecrets, data,
		clearedQweather, clearedMoviePilot, clearedMagpie)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"mode":              req.Mode,
		"groups":            result.Groups,
		"cards":             result.Cards,
		"widgets":           result.Widgets,
		"importantDates":    result.ImportantDates,
		"ipLabels":          result.IpLabels,
		"todoLists":         result.TodoLists,
		"todos":             result.Todos,
		"integrations":      result.Integrations,
		"certs":             result.Certs,
		"githubRepos":       result.GithubRepos,
		"manualPorts":       result.ManualPorts,
		"blockedContainers": result.BlockedContainers,
		"notifications":     result.Notifications,
		"notificationMutes": result.NotificationMutes,
		"skippedWidgets":    skippedWidgets,
		"skippedDuplicates": result.SkippedDuplicates,
		"needsRefill":       needsRefill,
	})
}

// backupNeedsRefill lists secrets missing after an import: hinted at
// export (hasSecrets / integration hasAuth) or cleared by an origin
// change, and still absent now. Address-bound secrets are only
// listed while their address is configured (a cleared address needs
// no key). Always returns a non-nil slice.
func (s *Server) backupNeedsRefill(hints *backupSecretHints, data store.BackupData,
	clearedQweather, clearedMoviePilot, clearedMagpie bool) []needsRefillItem {
	out := []needsRefillItem{}
	hasSecret := func(key string) bool {
		v, _ := s.st.Setting(key)
		return v != ""
	}
	hint := func(get func(*backupSecretHints) bool) bool {
		return hints != nil && get(hints)
	}
	if hint(func(h *backupSecretHints) bool { return h.GaodeKey }) &&
		!hasSecret(setGaodeKeyEnc) {
		out = append(out, needsRefillItem{Kind: "gaode-key",
			Message: "高德天气 Key 需重新填写（设置 → 天气）"})
	}
	if (hint(func(h *backupSecretHints) bool { return h.QweatherKey }) || clearedQweather) &&
		!hasSecret(setQweatherKeyEnc) {
		out = append(out, needsRefillItem{Kind: "qweather-key",
			Message: "和风天气 Key 需重新填写（设置 → 天气）"})
	}
	if hint(func(h *backupSecretHints) bool { return h.TmdbKey }) &&
		!hasSecret(setTMDBKeyEnc) {
		out = append(out, needsRefillItem{Kind: "tmdb-key",
			Message: "TMDB API Key 需重新填写（设置 → 外部地址与代理）"})
	}
	if hint(func(h *backupSecretHints) bool { return h.Proxy }) &&
		!s.hasGlobalProxy() {
		out = append(out, needsRefillItem{Kind: "proxy",
			Message: "全局代理地址需重新填写（设置 → 外部地址与代理）"})
	}
	if (hint(func(h *backupSecretHints) bool { return h.MagpieKey }) || clearedMagpie) &&
		s.settingOr(setMagpieURL, "") != "" && !hasSecret(setMagpieKeyEnc) {
		out = append(out, needsRefillItem{Kind: "magpie-key",
			Message: "magpie Gateway Key 需重新填写（控制台 → 用量查询）"})
	}
	if (hint(func(h *backupSecretHints) bool { return h.MoviePilotKey }) || clearedMoviePilot) &&
		s.settingOr(setMoviePilotURL, "") != "" && !hasSecret(setMoviePilotKeyEnc) {
		out = append(out, needsRefillItem{Kind: "moviepilot-key",
			Message: "MoviePilot API Token 需重新填写（设置 → MoviePilot）"})
	}
	// Integrations that had credentials at export and have none now
	// (freshly inserted, or merge-matched to an unauthenticated row).
	if data.Integrations != nil {
		wantAuth := map[string]bool{}
		for _, in := range data.Integrations {
			if in.HasAuth {
				wantAuth[in.Type+"\x00"+in.URL+"\x00"+in.Name] = true
			}
		}
		if len(wantAuth) > 0 {
			if list, err := s.st.ListIntegrations(); err == nil {
				for _, in := range list {
					if in.AuthEnc == "" &&
						wantAuth[in.Type+"\x00"+in.URL+"\x00"+in.Name] {
						out = append(out, needsRefillItem{
							Kind: "integration", ID: in.ID, Name: in.Name,
							Message: fmt.Sprintf("服务集成「%s」凭据需重新填写（设置 → 服务集成）", in.Name),
						})
					}
				}
			}
		}
	}
	return out
}

// validateBackup checks an imported file end to end and converts it to
// store rows. Unknown widget types are skipped (forward compatibility
// with backups from a newer panel) and reported, not fatal.
func (s *Server) validateBackup(file backupFile) (store.BackupData, int, error) {
	var out store.BackupData
	if file.App != "" && file.App != backupAppSignature {
		return out, 0, fmt.Errorf("不是 Leopanel 备份文件（app=%q）", file.App)
	}
	if file.Version < backupMinVersion || file.Version > backupVersion {
		return out, 0, fmt.Errorf("备份版本 %d 不受支持（本面板支持版本 %d–%d）",
			file.Version, backupMinVersion, backupVersion)
	}
	if len(file.Groups) > maxBackupGroups || len(file.Cards) > maxBackupCards ||
		len(file.Widgets) > maxBackupWidgets || len(file.ImportantDates) > maxBackupDates ||
		len(file.IpLabels) > maxBackupIpLabels || len(file.TodoLists) > maxBackupTodoLists ||
		len(file.Todos) > maxBackupTodos || len(file.Integrations) > services.MaxIntegrations ||
		len(file.Certs) > maxBackupCerts || len(file.GithubRepos) > maxBackupRepos ||
		len(file.ManualPorts) > maxBackupPorts || len(file.BlockedContainers) > maxBackupBlocked ||
		len(file.Notifications) > maxBackupNotifications || len(file.NotificationMutes) > maxBackupMutes {
		return out, 0, fmt.Errorf("备份内容过多（分组 ≤%d、卡片 ≤%d、小组件 ≤%d、重要日期 ≤%d、"+
			"IP 标签 ≤%d、待办清单 ≤%d、待办 ≤%d、服务集成 ≤%d、证书 ≤%d、GitHub 仓库 ≤%d、"+
			"手动端口 ≤%d、屏蔽容器 ≤%d、通知 ≤%d、免打扰 ≤%d）",
			maxBackupGroups, maxBackupCards, maxBackupWidgets, maxBackupDates,
			maxBackupIpLabels, maxBackupTodoLists, maxBackupTodos, services.MaxIntegrations,
			maxBackupCerts, maxBackupRepos, maxBackupPorts, maxBackupBlocked,
			maxBackupNotifications, maxBackupMutes)
	}
	if file.Todos != nil && file.TodoLists == nil {
		return out, 0, fmt.Errorf("备份含 todos 但缺少 todoLists（清单 id 为文件内引用）")
	}

	groupIDs := map[int64]bool{}
	for _, g := range file.Groups {
		g.Name = strings.TrimSpace(g.Name)
		// Generous cap: bookmark imports flatten folder paths into
		// group names, and an exported backup must stay re-importable.
		if g.Name == "" || len([]rune(g.Name)) > 2000 {
			return out, 0, fmt.Errorf("分组名无效：%q", g.Name)
		}
		if g.ID <= 0 || groupIDs[g.ID] {
			return out, 0, fmt.Errorf("分组 id 无效或重复：%d", g.ID)
		}
		icon, iconStyle, err := validatePanelIcon(g.Icon, g.IconStyle)
		if err != nil {
			return out, 0, fmt.Errorf("分组「%s」图标无效：%w", g.Name, err)
		}
		g.Icon, g.IconStyle = icon, iconStyle
		// Old backups have no displayMode: '' normalizes to 'card'.
		displayMode, err := validateDisplayMode(g.DisplayMode)
		if err != nil {
			return out, 0, fmt.Errorf("分组「%s」displayMode 无效：%w", g.Name, err)
		}
		g.DisplayMode = displayMode
		groupIDs[g.ID] = true
		out.Groups = append(out.Groups, g)
	}

	if file.IpLabels != nil {
		out.IpLabels = []store.IpLabel{}
		seenLabel := map[int64]bool{}
		for _, l := range file.IpLabels {
			l.Name = strings.TrimSpace(l.Name)
			l.Host = strings.TrimSpace(l.Host)
			if l.ID <= 0 || seenLabel[l.ID] || l.Name == "" || len([]rune(l.Name)) > 32 {
				return out, 0, fmt.Errorf("IP 标签无效：%q", l.Name)
			}
			if err := store.ValidateIpLabelHost(l.Host); err != nil {
				return out, 0, fmt.Errorf("IP 标签「%s」无效：%w", l.Name, err)
			}
			seenLabel[l.ID] = true
			out.IpLabels = append(out.IpLabels, l)
		}
	}

	for _, c := range file.Cards {
		if !groupIDs[c.GroupID] {
			return out, 0, fmt.Errorf("卡片「%s」引用了不存在的分组 %d", c.Name, c.GroupID)
		}
		card, err := validateCardInput(cardRequest{
			GroupID: c.GroupID, Name: c.Name, Icon: c.Icon,
			LanURL: c.LanURL, WanURL: c.WanURL, Note: c.Note,
			ContainerName: c.ContainerName, Size: c.Size,
			IconStyle: c.IconStyle, CustomURL: c.CustomURL, OpenMode: c.OpenMode,
			HealthCheckOff: c.HealthCheckOff, OtherURLs: c.OtherURLs,
			IpLabelIds: c.IpLabelIds, LabelPort: c.LabelPort, LabelScheme: c.LabelScheme,
		})
		if err != nil {
			return out, 0, fmt.Errorf("卡片「%s」无效：%w", c.Name, err)
		}
		card.Sort = c.Sort
		out.Cards = append(out.Cards, card)
	}

	registry := widgets.DefaultRegistry()
	skipped := 0
	for _, inst := range file.Widgets {
		def, ok := registry.Get(inst.WidgetID)
		if !ok {
			skipped++
			continue
		}
		params, err := widgets.ValidateParams(def, inst.Params)
		if err != nil {
			return out, 0, fmt.Errorf("小组件 %s 参数无效：%w", inst.WidgetID, err)
		}
		size := inst.Size
		if size == "" {
			size = def.DefaultSize
		}
		if !widgets.ValidSize(size) {
			return out, 0, fmt.Errorf("小组件 %s 尺寸无效：%s", inst.WidgetID, size)
		}
		inst.Params = params
		inst.Size = size
		out.Widgets = append(out.Widgets, inst)
	}

	if file.ImportantDates != nil {
		out.ImportantDates = []store.ImportantDate{}
		for _, d := range file.ImportantDates {
			in, err := store.ValidateImportantDateInput(existingInput(d))
			if err != nil {
				return out, 0, fmt.Errorf("重要日期「%s」无效：%w", d.Title, err)
			}
			// Keep the file's timestamps; id and computed
			// nextDate/daysRemaining/isToday are not imported.
			out.ImportantDates = append(out.ImportantDates, store.ImportantDate{
				Title: in.Title, Who: in.Who, Type: in.Type, Kind: in.Kind,
				Recurrence: in.Recurrence, Year: in.Year, Month: in.Month,
				Day: in.Day, LunarMonth: in.LunarMonth, LunarDay: in.LunarDay,
				LunarLeap: in.LunarLeap, Weekday: in.Weekday, Nth: in.Nth,
				JieqiName: in.JieqiName, Note: in.Note, Tip: in.Tip,
				RemindDaysBefore: in.RemindDaysBefore,
				CreatedAt:        d.CreatedAt, UpdatedAt: d.UpdatedAt,
			})
		}
	}

	if err := validateBackupV2(file, &out); err != nil {
		return out, 0, err
	}

	settings, err := validateBackupSettings(file.Settings)
	if err != nil {
		return out, 0, err
	}
	out.Settings = settings
	return out, skipped, nil
}

// validateBackupV2 validates the v2 categories into out, reusing the
// same validators as the live endpoints wherever they exist. A nil
// file field stays nil in out (leave existing data untouched).
func validateBackupV2(file backupFile, out *store.BackupData) error {
	if file.TodoLists != nil {
		out.TodoLists = []store.BackupTodoList{}
		seen := map[int64]bool{}
		for _, l := range file.TodoLists {
			if l.ID <= 0 || seen[l.ID] {
				return fmt.Errorf("待办清单 id 无效或重复：%d", l.ID)
			}
			seen[l.ID] = true
			name, color, err := store.ValidateTodoListInput(l.Name, l.Color)
			if err != nil {
				return fmt.Errorf("待办清单「%s」无效：%w", l.Name, err)
			}
			l.Name, l.Color = name, color
			out.TodoLists = append(out.TodoLists, l)
		}
	}
	if file.Todos != nil {
		out.Todos = []store.BackupTodo{}
		listIDs := map[int64]bool{}
		for _, l := range out.TodoLists {
			listIDs[l.ID] = true
		}
		byID := map[int64]store.BackupTodo{}
		for _, t := range file.Todos {
			if t.ID <= 0 {
				return fmt.Errorf("待办 id 无效：%d", t.ID)
			}
			if _, dup := byID[t.ID]; dup {
				return fmt.Errorf("待办 id 重复：%d", t.ID)
			}
			if !listIDs[t.ListID] {
				return fmt.Errorf("待办「%s」引用了不存在的清单 %d", t.Title, t.ListID)
			}
			validated, err := store.ValidateBackupTodo(t)
			if err != nil {
				return fmt.Errorf("待办「%s」无效：%w", t.Title, err)
			}
			byID[t.ID] = validated
			out.Todos = append(out.Todos, validated)
		}
		// Tree shape: parent exists, same list, depth ≤ MaxTodoDepth,
		// no cycles (the walk is depth-capped, so a cycle trips the
		// depth check instead of looping).
		for _, t := range out.Todos {
			depth := 1
			for cur := t; cur.ParentID != 0; {
				parent, ok := byID[cur.ParentID]
				if !ok {
					return fmt.Errorf("待办「%s」引用了不存在的父任务 %d", t.Title, cur.ParentID)
				}
				if parent.ListID != t.ListID {
					return fmt.Errorf("待办「%s」的子任务不在同一清单", t.Title)
				}
				depth++
				if depth > store.MaxTodoDepth {
					return fmt.Errorf("待办「%s」嵌套超过 %d 级（或父任务成环）",
						t.Title, store.MaxTodoDepth)
				}
				cur = parent
			}
		}
	}
	if file.Integrations != nil {
		out.Integrations = []store.BackupIntegration{}
		seen := map[int64]bool{}
		for _, in := range file.Integrations {
			if in.ID <= 0 || seen[in.ID] {
				return fmt.Errorf("服务集成 id 无效或重复：%d", in.ID)
			}
			seen[in.ID] = true
			enabled := in.Enabled
			req := serviceRequest{
				Type: in.Type, Name: in.Name, URL: in.URL,
				OpenURL: in.OpenURL, OpenURLWan: in.OpenURLWan,
				OpenURLCustom: in.OpenURLCustom, OpenOtherURLs: in.OpenOtherURLs,
				Enabled: &enabled, Config: in.Config,
			}
			base, _, err := validateServiceInput(&req)
			if err != nil {
				return fmt.Errorf("服务集成「%s」无效：%w", in.Name, err)
			}
			cfgJSON, _, err := parseConfig(req.Config)
			if err != nil {
				return fmt.Errorf("服务集成「%s」config 无效：%w", in.Name, err)
			}
			out.Integrations = append(out.Integrations, store.BackupIntegration{
				ID: in.ID, Type: req.Type, Name: req.Name, URL: base,
				OpenURL: req.OpenURL, OpenURLWan: req.OpenURLWan,
				OpenURLCustom: req.OpenURLCustom, OpenOtherURLs: req.OpenOtherURLs,
				Enabled: in.Enabled, Sort: in.Sort,
				Config: json.RawMessage(cfgJSON), HasAuth: in.HasAuth,
			})
		}
	}
	if file.Certs != nil {
		out.Certs = []store.BackupCert{}
		seen := map[int64]bool{}
		for _, c := range file.Certs {
			if c.ID <= 0 || seen[c.ID] {
				return fmt.Errorf("证书监控 id 无效或重复：%d", c.ID)
			}
			seen[c.ID] = true
			domain, embeddedPort := certs.NormalizeDomainPort(c.Domain)
			if domain == "" {
				return fmt.Errorf("证书监控域名无效：%q", c.Domain)
			}
			port := c.Port
			if port == 0 {
				port = embeddedPort
			}
			if port == 0 {
				port = 443
			}
			if port < 1 || port > 65535 {
				return fmt.Errorf("证书监控「%s」端口无效：%d", c.Domain, c.Port)
			}
			label := strings.TrimSpace(c.Label)
			if len([]rune(label)) > 30 {
				return fmt.Errorf("证书监控「%s」标签最多 30 字", c.Domain)
			}
			out.Certs = append(out.Certs, store.BackupCert{
				ID: c.ID, Domain: domain, Label: label, Port: port,
			})
		}
	}
	if file.GithubRepos != nil {
		out.GithubRepos = []store.BackupGithubRepo{}
		seen := map[int64]bool{}
		for _, r := range file.GithubRepos {
			if r.ID <= 0 || seen[r.ID] {
				return fmt.Errorf("GitHub 监控 id 无效或重复：%d", r.ID)
			}
			seen[r.ID] = true
			fullName := strings.TrimSuffix(
				strings.TrimPrefix(strings.TrimSpace(r.FullName), "https://github.com/"), "/")
			if !githubmon.ValidFullName(fullName) {
				return fmt.Errorf("GitHub 仓库格式应为 owner/repo：%q", r.FullName)
			}
			containerName := strings.TrimSpace(r.ContainerName)
			if containerName != "" && !validContainerName(containerName) {
				return fmt.Errorf("GitHub 仓库「%s」绑定容器名无效", fullName)
			}
			versionOverride := strings.TrimSpace(r.VersionOverride)
			if len([]rune(versionOverride)) > 256 {
				return fmt.Errorf("GitHub 仓库「%s」版本覆盖过长", fullName)
			}
			out.GithubRepos = append(out.GithubRepos, store.BackupGithubRepo{
				ID: r.ID, FullName: fullName, Enabled: r.Enabled, Sort: r.Sort,
				ContainerName: containerName, VersionOverride: versionOverride,
			})
		}
	}
	if file.ManualPorts != nil {
		out.ManualPorts = []store.ManualPort{}
		seen := map[int64]bool{}
		for _, m := range file.ManualPorts {
			if m.ID <= 0 || seen[m.ID] {
				return fmt.Errorf("手动端口 id 无效或重复：%d", m.ID)
			}
			seen[m.ID] = true
			validated, err := validateManualPort(manualPortRequest{
				Name: m.Name, Port: m.Port, Proto: m.Proto, Note: m.Note,
			})
			if err != nil {
				return fmt.Errorf("手动端口「%s」无效：%w", m.Name, err)
			}
			if len([]rune(validated.Name)) > 1000 || len([]rune(validated.Note)) > 10000 {
				return fmt.Errorf("手动端口「%s」名称/备注过长", m.Name)
			}
			validated.ID = m.ID
			out.ManualPorts = append(out.ManualPorts, validated)
		}
	}
	if file.BlockedContainers != nil {
		out.BlockedContainers = []string{}
		for _, name := range file.BlockedContainers {
			name = strings.TrimSpace(name)
			if !validContainerName(name) {
				return fmt.Errorf("屏蔽容器名无效：%q", name)
			}
			out.BlockedContainers = append(out.BlockedContainers, name)
		}
	}
	if file.Notifications != nil {
		out.Notifications = []store.BackupNotification{}
		seen := map[int64]bool{}
		// At most one category pin per category survives: the
		// newest by createdAt (then id), mirroring the live
		// succession rule; extras are demoted, not fatal.
		pinWinner := map[string]int{} // category -> index in out
		for _, n := range file.Notifications {
			if n.ID <= 0 || seen[n.ID] {
				return fmt.Errorf("通知 id 无效或重复：%d", n.ID)
			}
			seen[n.ID] = true
			if !notifyCategories[n.Category] {
				return fmt.Errorf("通知 category 无效：%q", n.Category)
			}
			if !notifyLevels[n.Level] {
				return fmt.Errorf("通知 level 无效：%q", n.Level)
			}
			n.Source = strings.TrimSpace(n.Source)
			n.Title = strings.TrimSpace(n.Title)
			if n.Title == "" || len([]rune(n.Title)) > 1000 ||
				len([]rune(n.Source)) > 200 || len([]rune(n.Body)) > 20000 ||
				len(n.DedupeKey) > 500 {
				return fmt.Errorf("通知「%s」字段过长或标题为空", n.Title)
			}
			for _, u := range []struct {
				name string
				raw  *string
			}{{"imageUrl", &n.ImageURL}, {"link", &n.Link}} {
				*u.raw = strings.TrimSpace(*u.raw)
				if *u.raw == "" {
					continue
				}
				if len(*u.raw) > 2048 {
					return fmt.Errorf("通知「%s」%s 过长", n.Title, u.name)
				}
				if err := validateNotificationURL(*u.raw); err != nil {
					return fmt.Errorf("通知「%s」%s 无效：%w", n.Title, u.name, err)
				}
			}
			for _, f := range []struct {
				name string
				dst  *string
			}{
				{"readAt", &n.ReadAt}, {"archivedAt", &n.ArchivedAt},
				{"createdAt", &n.CreatedAt},
			} {
				v := strings.TrimSpace(*f.dst)
				if v == "" {
					*f.dst = ""
					continue
				}
				parsed, err := time.Parse(time.RFC3339, v)
				if err != nil {
					return fmt.Errorf("通知「%s」%s 需为 RFC3339 时间", n.Title, f.name)
				}
				*f.dst = parsed.UTC().Format(time.RFC3339)
			}
			if n.CategoryPinned {
				if idx, taken := pinWinner[n.Category]; taken {
					prev := out.Notifications[idx]
					if n.CreatedAt > prev.CreatedAt ||
						(n.CreatedAt == prev.CreatedAt && n.ID > prev.ID) {
						out.Notifications[idx].CategoryPinned = false
						pinWinner[n.Category] = len(out.Notifications)
					} else {
						n.CategoryPinned = false
					}
				} else {
					pinWinner[n.Category] = len(out.Notifications)
				}
			}
			out.Notifications = append(out.Notifications, n)
		}
	}
	if file.NotificationMutes != nil {
		out.NotificationMutes = []store.NotificationMute{}
		for _, m := range file.NotificationMutes {
			m.Value = strings.TrimSpace(m.Value)
			switch m.Kind {
			case "category":
				if !notifyCategories[m.Value] {
					return fmt.Errorf("免打扰 category 无效：%q", m.Value)
				}
			case "source":
				if m.Value == "" || len([]rune(m.Value)) > 50 {
					return fmt.Errorf("免打扰 source 无效：%q", m.Value)
				}
			default:
				return fmt.Errorf("免打扰 kind 无效：%q", m.Kind)
			}
			out.NotificationMutes = append(out.NotificationMutes, m)
		}
	}
	return nil
}

// validateBackupSettings maps the allowlisted settings to raw
// key/value pairs, applying the same validation as PUT /api/settings.
func validateBackupSettings(in backupSettings) (map[string]string, error) {
	out := map[string]string{}
	setStr := func(key string, v *string, validate func(string) error) error {
		if v == nil {
			return nil
		}
		value := strings.TrimSpace(*v)
		if validate != nil {
			if err := validate(value); err != nil {
				return err
			}
		}
		out[key] = value
		return nil
	}
	oneOf := func(field string, allowed ...string) func(string) error {
		return func(v string) error {
			for _, a := range allowed {
				if v == a {
					return nil
				}
			}
			return fmt.Errorf("设置 %s 无效：%q", field, v)
		}
	}

	if err := setStr(setWeatherCity, in.WeatherCity, func(v string) error {
		if v == "" {
			return fmt.Errorf("设置 weatherCity 不能为空")
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := setStr(setWeatherProvider, in.WeatherProvider,
		oneOf("weatherProvider", "openmeteo", "gaode", "qweather")); err != nil {
		return nil, err
	}
	if in.QweatherHost != nil {
		host, err := weather.NormalizeQweatherHost(*in.QweatherHost)
		if err != nil {
			return nil, err
		}
		out[setQweatherHost] = host
	}
	if err := setStr(setTheme, in.Theme, oneOf("theme", "light", "dark", "system")); err != nil {
		return nil, err
	}
	if err := setStr(setLanCidrs, in.LanCidrs, func(v string) error {
		_, err := netmode.ParseCIDRs(v)
		return err
	}); err != nil {
		return nil, err
	}
	if err := setStr(setWallpaperSource, in.WallpaperSource,
		oneOf("wallpaperSource", "off", "bing", "random", "custom")); err != nil {
		return nil, err
	}
	if err := setStr(setWallpaperRefresh, in.WallpaperRefresh,
		oneOf("wallpaperRefresh", "open", "hourly", "daily")); err != nil {
		return nil, err
	}
	if err := setStr(setWallpaperURL, in.WallpaperURL, validateWallpaperURL); err != nil {
		return nil, err
	}
	if in.WallpaperBlur != nil {
		if *in.WallpaperBlur < 0 || *in.WallpaperBlur > 30 {
			return nil, fmt.Errorf("设置 wallpaperBlur 须在 0..30 之间")
		}
		out[setWallpaperBlur] = strconv.Itoa(*in.WallpaperBlur)
	}
	if in.WallpaperDim != nil {
		if *in.WallpaperDim < 0 || *in.WallpaperDim > 80 {
			return nil, fmt.Errorf("设置 wallpaperDim 须在 0..80 之间")
		}
		out[setWallpaperDim] = strconv.Itoa(*in.WallpaperDim)
	}
	if err := setStr(setDefaultOpenMode, in.DefaultOpenMode,
		oneOf("defaultOpenMode", "new", "current", "window")); err != nil {
		return nil, err
	}
	if err := setStr(setSearchEngine, in.SearchEngine, func(v string) error {
		if !validSearchEngine(v) {
			return fmt.Errorf("设置 searchEngine 无效：%q", v)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := setStr(setCustomSearchURL, in.CustomSearchURL, validateCustomSearchURL); err != nil {
		return nil, err
	}
	if in.SiteTitle != nil {
		title, err := validateSiteTitle(*in.SiteTitle)
		if err != nil {
			return nil, err
		}
		out[setSiteTitle] = title
	}
	if in.SiteLogo != nil || in.SiteLogoStyle != nil {
		logo, style := "", ""
		if in.SiteLogo != nil {
			logo = *in.SiteLogo
		}
		if in.SiteLogoStyle != nil {
			style = *in.SiteLogoStyle
		}
		logo, style, err := validatePanelIcon(logo, style)
		if err != nil {
			return nil, fmt.Errorf("设置 siteLogo 无效：%w", err)
		}
		// Logo + style move together; an absent half in the file means
		// "no logo" rather than keeping the current panel's half.
		out[setSiteLogo] = logo
		out[setSiteLogoStyle] = style
	}
	if in.AccentColor != nil {
		accent, err := normalizeAccentColor(*in.AccentColor)
		if err != nil {
			return nil, err
		}
		out[setAccentColor] = accent
	}
	if in.CardHealthCheck != nil {
		out[setCardHealthCheck] = map[bool]string{true: "1", false: "0"}[*in.CardHealthCheck]
	}
	if err := setStr(setLayoutDensity, in.LayoutDensity,
		oneOf("layoutDensity", "loose", "standard", "compact")); err != nil {
		return nil, err
	}
	if err := setStr(setCalendarWeekStart, in.CalendarWeekStart,
		oneOf("calendarWeekStart", "monday", "sunday")); err != nil {
		return nil, err
	}
	if in.TmdbApiBaseURL != nil {
		base, err := widgets.NormalizeTMDBBaseURL(*in.TmdbApiBaseURL)
		if err != nil {
			return nil, err
		}
		out[setTMDBApiBaseURL] = base
	}
	if in.TmdbImageBaseURL != nil {
		base, err := widgets.NormalizeTMDBImageBaseURL(*in.TmdbImageBaseURL)
		if err != nil {
			return nil, err
		}
		out[setTMDBImageBaseURL] = base
	}
	if in.MoviePilotURL != nil {
		value := strings.TrimSpace(*in.MoviePilotURL)
		if value != "" {
			normalized, err := validateMoviePilotURL(value)
			if err != nil {
				return nil, err
			}
			value = normalized
		}
		out[setMoviePilotURL] = value
	}
	if in.MagpieURL != nil {
		value := strings.TrimSpace(*in.MagpieURL)
		if value != "" {
			normalized, err := services.ValidateBaseURL(value)
			if err != nil {
				return nil, fmt.Errorf("设置 magpieUrl 无效：%w", err)
			}
			value = normalized
		}
		out[setMagpieURL] = value
	}
	if in.ProxyRoutes != nil {
		routes := map[string]bool{}
		for k, v := range *in.ProxyRoutes {
			if !outboundKnown(k) {
				return nil, fmt.Errorf("设置 proxyRoutes 含未知类别 %q", k)
			}
			routes[k] = v
		}
		raw, _ := json.Marshal(routes)
		out[setProxyRoutes] = string(raw)
	}
	if in.CustomCSS != nil {
		css := sanitizeCustomCSS(*in.CustomCSS)
		if len(css) > maxCustomCSSBytes {
			return nil, fmt.Errorf("设置 customCss 过长（最多 %d 字节）", maxCustomCSSBytes)
		}
		out[setCustomCSS] = css
	}
	return out, nil
}
