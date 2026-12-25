package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/liuziyi16/leopanel/internal/netmode"
	"github.com/liuziyi16/leopanel/internal/store"
	"github.com/liuziyi16/leopanel/internal/weather"
	"github.com/liuziyi16/leopanel/internal/widgets"
)

// Config export/import （数据备份）: a JSON snapshot of groups, cards
// (all fields), widget instances and non-secret settings. Secrets are
// never exported — no weather/service keys, no API tokens, no password
// hash — and import only accepts the same allowlisted settings keys.
// Both endpoints are session-only (see api.go route registration).

const (
	backupVersion      = 1
	maxBackupBytes     = 8 << 20
	maxBackupGroups    = 500
	maxBackupCards     = 5000
	maxBackupWidgets   = 500
	maxBackupDates     = 1000
	backupAppSignature = "leopanel"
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
	ProxyRoutes       *map[string]bool `json:"proxyRoutes,omitempty"`   // toggles only; proxy credentials never exported
}

type backupFile struct {
	App        string                 `json:"app"`
	Version    int                    `json:"version"`
	ExportedAt string                 `json:"exportedAt"`
	Groups     []store.Group          `json:"groups"`
	Cards      []store.Card           `json:"cards"`
	Widgets    []store.WidgetInstance `json:"widgets"`
	// ImportantDates has no omitempty: an exported empty array is
	// authoritative on replace-import, while a missing field (old
	// backups, nil slice) leaves existing entries untouched.
	ImportantDates []store.ImportantDate `json:"importantDates"`
	// IpLabels: nil in old backups (leave existing, drop card refs).
	IpLabels []store.IpLabel `json:"ipLabels"`
	Settings backupSettings  `json:"settings"`
}

func strPtr(v string) *string { return &v }
func intPtr(v int) *int       { return &v }

func (s *Server) buildBackup() (backupFile, error) {
	if err := s.st.EnsureWidgetTables(); err != nil {
		return backupFile{}, err
	}
	// One read transaction: the export is a consistent snapshot even
	// if the panel is edited while it is being built.
	groups, cards, instances, dates, err := s.st.BackupSnapshot()
	if err != nil {
		return backupFile{}, err
	}
	labels, err := s.st.ListIpLabels()
	if err != nil {
		return backupFile{}, err
	}
	view := s.settingsViewOf()
	return backupFile{
		App:            backupAppSignature,
		Version:        backupVersion,
		ExportedAt:     s.now().UTC().Format(time.RFC3339),
		Groups:         groups,
		Cards:          cards,
		Widgets:        instances,
		ImportantDates: dates,
		IpLabels:       labels,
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

// handleBackupImport: POST /api/backup/import {mode, data}. The
// frontend parses the chosen file first to preview counts; the server
// re-validates everything before touching the database.
func (s *Server) handleBackupImport(w http.ResponseWriter, r *http.Request) {
	if !isJSONContentType(r) {
		writeError(w, http.StatusUnsupportedMediaType, "content_type_must_be_application_json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBackupBytes)
	var req backupImportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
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
	// Origin binding (same rule as PUT /api/settings): an imported
	// qweatherHost that differs from the stored one must not inherit
	// the stored QWeather key — backups never carry keys, so the key
	// is cleared and re-entered against the new host.
	oldQweatherHost := strings.TrimSpace(s.settingOr(setQweatherHost, ""))
	oldMoviePilotURL := strings.TrimSpace(s.settingOr(setMoviePilotURL, ""))
	result, err := s.st.ApplyBackup(data, req.Mode == "replace")
	if err != nil {
		storeError(w, err)
		return
	}
	if newHost, ok := data.Settings[setQweatherHost]; ok &&
		!strings.EqualFold(strings.TrimSpace(newHost), oldQweatherHost) {
		_ = s.st.SetSetting(setQweatherKeyEnc, "")
	}
	// Same origin binding for MoviePilot: an imported address on a
	// different origin (or cleared) must not inherit the stored
	// API Token — backups never carry it.
	if newURL, ok := data.Settings[setMoviePilotURL]; ok &&
		!sameOrigin(oldMoviePilotURL, strings.TrimSpace(newURL)) {
		_ = s.st.SetSetting(setMoviePilotKeyEnc, "")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"mode":              req.Mode,
		"groups":            result.Groups,
		"cards":             result.Cards,
		"widgets":           result.Widgets,
		"importantDates":    result.ImportantDates,
		"ipLabels":          result.IpLabels,
		"skippedWidgets":    skippedWidgets,
		"skippedDuplicates": result.SkippedDuplicates,
	})
}

// validateBackup checks an imported file end to end and converts it to
// store rows. Unknown widget types are skipped (forward compatibility
// with backups from a newer panel) and reported, not fatal.
func (s *Server) validateBackup(file backupFile) (store.BackupData, int, error) {
	var out store.BackupData
	if file.App != "" && file.App != backupAppSignature {
		return out, 0, fmt.Errorf("不是 Leopanel 备份文件（app=%q）", file.App)
	}
	if file.Version != backupVersion {
		return out, 0, fmt.Errorf("备份版本 %d 不受支持（本面板支持版本 %d）",
			file.Version, backupVersion)
	}
	if len(file.Groups) > maxBackupGroups || len(file.Cards) > maxBackupCards ||
		len(file.Widgets) > maxBackupWidgets || len(file.ImportantDates) > maxBackupDates {
		return out, 0, fmt.Errorf("备份内容过多（分组 ≤%d、卡片 ≤%d、小组件 ≤%d、重要日期 ≤%d）",
			maxBackupGroups, maxBackupCards, maxBackupWidgets, maxBackupDates)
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

	settings, err := validateBackupSettings(file.Settings)
	if err != nil {
		return out, 0, err
	}
	out.Settings = settings
	return out, skipped, nil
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
