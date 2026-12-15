package api

import (
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/liuziyi16/leopanel/internal/netmode"
	"github.com/liuziyi16/leopanel/internal/weather"
)

// Setting keys in the settings table. API keys are stored AES-GCM
// encrypted under *KeyEnc and never returned (has_* flags only).
const (
	setWeatherCity       = "weatherCity"
	setWeatherProvider   = "weatherProvider"
	setGaodeKeyEnc       = "gaodeKeyEnc"
	setQweatherKeyEnc    = "qweatherKeyEnc"
	setQweatherHost      = "qweatherHost"
	setTheme             = "theme"
	setLanCidrs          = "lanCidrs"
	setWallpaperSource   = "wallpaperSource"
	setWallpaperRefresh  = "wallpaperRefresh"
	setWallpaperURL      = "wallpaperUrl"
	setWallpaperBlur     = "wallpaperBlur"
	setWallpaperDim      = "wallpaperDim"
	setDefaultOpenMode   = "defaultOpenMode" // new | current | window
	setSearchEngine      = "searchEngine"    // site | baidu | bing | google | duckduckgo | custom
	setCustomSearchURL   = "customSearchUrl" // URL template with %s placeholder
	setCustomCSS         = "customCss"
	setSiteTitle         = "siteTitle"         // '' = default "Leopanel"
	setSiteLogo          = "siteLogo"          // icon value, '' = built-in logo
	setSiteLogoStyle     = "siteLogoStyle"     // text | image | online | '' (infer)
	setAccentColor       = "accentColor"       // '' = default orange, else #rrggbb
	setCardHealthCheck   = "cardHealthCheck"   // ''/'1' = on (default), '0' = off
	setLayoutDensity     = "layoutDensity"     // loose | standard | compact
	setCalendarWeekStart = "calendarWeekStart" // monday | sunday
)

// maxCustomCSSBytes caps the user stylesheet (plenty for panel tweaks,
// small enough to keep settings payloads and the injected <style> sane).
const maxCustomCSSBytes = 20000

// validCardOpenMode checks a per-card open mode (” = follow global).
func validCardOpenMode(v string) bool {
	return v == "" || v == "new" || v == "current" || v == "window"
}

// validDefaultOpenMode checks the global default (no ” allowed).
func validDefaultOpenMode(v string) bool {
	return v == "new" || v == "current" || v == "window"
}

// accentColorRe accepts #rgb / #rrggbb; normalizeAccentColor expands
// the short form and lower-cases. ” stays ” (built-in default).
var accentColorRe = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

func normalizeAccentColor(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	if !accentColorRe.MatchString(v) {
		return "", errString("accentColor 须为 #rgb 或 #rrggbb 颜色值（留空恢复默认橙）")
	}
	v = strings.ToLower(v)
	if len(v) == 4 {
		v = "#" + string([]byte{v[1], v[1], v[2], v[2], v[3], v[3]})
	}
	return v, nil
}

// cardHealthCheckEnabled is the global homepage health-dot switch
// (default on; per-card opt-out lives on the card itself).
func (s *Server) cardHealthCheckEnabled() bool {
	return strings.TrimSpace(s.settingOr(setCardHealthCheck, "1")) != "0"
}

func validLayoutDensity(v string) bool {
	return v == "loose" || v == "standard" || v == "compact"
}

func validCalendarWeekStart(v string) bool {
	return v == "monday" || v == "sunday"
}

// layoutDensity is the homepage spacing density (default standard;
// unknown stored values degrade to the default).
func (s *Server) layoutDensity() string {
	v := strings.TrimSpace(s.settingOr(setLayoutDensity, "standard"))
	if !validLayoutDensity(v) {
		return "standard"
	}
	return v
}

// calendarWeekStart is the global calendar week start (default monday).
func (s *Server) calendarWeekStart() string {
	v := strings.TrimSpace(s.settingOr(setCalendarWeekStart, "monday"))
	if !validCalendarWeekStart(v) {
		return "monday"
	}
	return v
}

func validSearchEngine(v string) bool {
	switch v {
	case "site", "baidu", "bing", "google", "duckduckgo", "custom":
		return true
	}
	return false
}

// validateCustomSearchURL checks a search-engine URL template: empty is
// allowed (custom engine just stays unusable), otherwise it must carry
// a %s placeholder and parse as an http(s) URL once substituted.
func validateCustomSearchURL(v string) error {
	if v == "" {
		return nil
	}
	if len(v) > 2048 {
		return errString("customSearchUrl 过长")
	}
	if !strings.Contains(v, "%s") {
		return errString("自定义搜索引擎地址需包含 %s 占位符（搜索词位置）")
	}
	u, err := url.Parse(strings.ReplaceAll(v, "%s", "test"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return errString("customSearchUrl 不是有效的 http(s) 地址模板")
	}
	return nil
}

type errString string

func (e errString) Error() string { return string(e) }

var (
	cssStyleTagRe   = regexp.MustCompile(`(?is)</?\s*style\b[^>]*>`)
	cssJavaScriptRe = regexp.MustCompile(`(?i)javascript\s*:`)
	cssExpressionRe = regexp.MustCompile(`(?i)expression\s*\(`)
)

// sanitizeCustomCSS strips the constructs that could break out of the
// injected <style> element or smuggle script into CSS. Custom JS is
// deliberately not supported; this is CSS only.
func sanitizeCustomCSS(css string) string {
	css = cssStyleTagRe.ReplaceAllString(css, "")
	css = cssJavaScriptRe.ReplaceAllString(css, "")
	css = cssExpressionRe.ReplaceAllString(css, "")
	return css
}

type settingsView struct {
	WeatherCity       string `json:"weatherCity"`
	WeatherProvider   string `json:"weatherProvider"`
	HasGaodeKey       bool   `json:"hasGaodeKey"`
	HasQweatherKey    bool   `json:"hasQweatherKey"`
	QweatherHost      string `json:"qweatherHost"`
	Theme             string `json:"theme"`
	LanCidrs          string `json:"lanCidrs"`
	WallpaperSource   string `json:"wallpaperSource"`  // off | bing | random | custom
	WallpaperRefresh  string `json:"wallpaperRefresh"` // open | hourly | daily
	WallpaperURL      string `json:"wallpaperUrl"`
	WallpaperBlur     int    `json:"wallpaperBlur"`   // px, 0..30
	WallpaperDim      int    `json:"wallpaperDim"`    // overlay percent, 0..80
	DefaultOpenMode   string `json:"defaultOpenMode"` // new | current | window
	SearchEngine      string `json:"searchEngine"`
	CustomSearchURL   string `json:"customSearchUrl"`
	CustomCSS         string `json:"customCss"`
	SiteTitle         string `json:"siteTitle"`
	SiteLogo          string `json:"siteLogo"`
	SiteLogoStyle     string `json:"siteLogoStyle"`
	AccentColor       string `json:"accentColor"` // '' = default
	CardHealthCheck   bool   `json:"cardHealthCheck"`
	LayoutDensity     string `json:"layoutDensity"`     // loose | standard | compact
	CalendarWeekStart string `json:"calendarWeekStart"` // monday | sunday
	MasterKeySet      bool   `json:"masterKeySet"`
	HasTmdbKey        bool   `json:"hasTmdbKey"`
	TmdbApiBaseURL    string `json:"tmdbApiBaseUrl"`   // "" = default api.themoviedb.org/3
	TmdbImageBaseURL  string `json:"tmdbImageBaseUrl"` // "" = default image.tmdb.org/t/p
	HasTmdbProxy      bool   `json:"hasTmdbProxy"`     // proxy itself (may embed credentials) never echoed
}

func (s *Server) settingOr(key, fallback string) string {
	v, err := s.st.Setting(key)
	if err != nil || v == "" {
		return fallback
	}
	return v
}

func (s *Server) settingIntOr(key string, fallback, min, max int) int {
	v, err := strconv.Atoi(strings.TrimSpace(s.settingOr(key, "")))
	if err != nil {
		return fallback
	}
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

func validWallpaperSource(v string) bool {
	return v == "off" || v == "bing" || v == "random" || v == "custom"
}

// validateWallpaperURL checks a custom wallpaper address: empty is
// allowed (non-custom sources), otherwise an http(s) URL with a host,
// no embedded credentials, length-capped. Shared by PUT /api/settings
// and backup import so both apply identical rules.
func validateWallpaperURL(v string) error {
	if v == "" {
		return nil
	}
	if len(v) > 2048 {
		return errString("wallpaperUrl 过长（最多 2048 字符）")
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Host == "" || u.User != nil || strings.ContainsAny(v, " \t\r\n") {
		return errString("wallpaperUrl 不是有效的 http(s) 图片地址")
	}
	return nil
}

func validWallpaperRefresh(v string) bool {
	return v == "open" || v == "hourly" || v == "daily"
}

func (s *Server) wallpaperConfig() wallpaperConfig {
	source := s.settingOr(setWallpaperSource, "bing")
	if !validWallpaperSource(source) {
		source = "bing"
	}
	refresh := s.settingOr(setWallpaperRefresh, "daily")
	if !validWallpaperRefresh(refresh) {
		refresh = "daily"
	}
	return wallpaperConfig{
		Source: source, Refresh: refresh,
		URL:  strings.TrimSpace(s.settingOr(setWallpaperURL, "")),
		Blur: s.settingIntOr(setWallpaperBlur, 0, 0, 30),
		Dim:  s.settingIntOr(setWallpaperDim, 22, 0, 80),
	}
}

// accentColorOf returns the stored accent color, ” when unset/invalid.
func accentColorOf(s *Server) string {
	v, err := normalizeAccentColor(s.settingOr(setAccentColor, ""))
	if err != nil {
		return ""
	}
	return v
}

// settingsViewOf is the sanitized settings view (no key material),
// shared by the REST handler and the MCP get_settings tool.
func (s *Server) settingsViewOf() settingsView {
	wp := s.wallpaperConfig()
	siteLogo, siteLogoStyle := s.siteLogo()
	gaodeEnc, _ := s.st.Setting(setGaodeKeyEnc)
	tmdbKeyEnc, _ := s.st.Setting(setTMDBKeyEnc)
	tmdbProxyEnc, _ := s.st.Setting(setTMDBProxyEnc)
	tmdbBase, _ := s.st.Setting(setTMDBApiBaseURL)
	tmdbImageBase, _ := s.st.Setting(setTMDBImageBaseURL)
	qweatherEnc, _ := s.st.Setting(setQweatherKeyEnc)
	return settingsView{
		WeatherCity:       s.settingOr(setWeatherCity, "北京"),
		WeatherProvider:   s.settingOr(setWeatherProvider, "openmeteo"),
		HasGaodeKey:       gaodeEnc != "",
		HasQweatherKey:    qweatherEnc != "",
		QweatherHost:      s.settingOr(setQweatherHost, ""),
		Theme:             s.settingOr(setTheme, "system"),
		LanCidrs:          s.settingOr(setLanCidrs, ""),
		WallpaperSource:   wp.Source,
		WallpaperRefresh:  wp.Refresh,
		WallpaperURL:      wp.URL,
		WallpaperBlur:     wp.Blur,
		WallpaperDim:      wp.Dim,
		DefaultOpenMode:   s.defaultOpenMode(),
		SearchEngine:      s.searchEngine(),
		CustomSearchURL:   strings.TrimSpace(s.settingOr(setCustomSearchURL, "")),
		CustomCSS:         sanitizeCustomCSS(s.settingOr(setCustomCSS, "")),
		SiteTitle:         s.siteTitle(),
		SiteLogo:          siteLogo,
		SiteLogoStyle:     siteLogoStyle,
		AccentColor:       accentColorOf(s),
		CardHealthCheck:   s.cardHealthCheckEnabled(),
		LayoutDensity:     s.layoutDensity(),
		CalendarWeekStart: s.calendarWeekStart(),
		MasterKeySet:      s.box != nil,
		HasTmdbKey:        tmdbKeyEnc != "",
		TmdbApiBaseURL:    tmdbBase,
		TmdbImageBaseURL:  tmdbImageBase,
		HasTmdbProxy:      tmdbProxyEnc != "",
	}
}

// defaultOpenMode is the global card open mode ('new' preserves the
// historical always-new-tab behavior for existing installs).
func (s *Server) defaultOpenMode() string {
	v := strings.TrimSpace(s.settingOr(setDefaultOpenMode, "new"))
	if !validDefaultOpenMode(v) {
		return "new"
	}
	return v
}

func (s *Server) searchEngine() string {
	v := strings.TrimSpace(s.settingOr(setSearchEngine, "site"))
	if !validSearchEngine(v) {
		return "site"
	}
	return v
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.settingsViewOf())
}

type settingsRequest struct {
	WeatherCity     *string `json:"weatherCity"`
	WeatherProvider *string `json:"weatherProvider"`
	GaodeKey        string  `json:"gaodeKey"`
	QweatherKey     string  `json:"qweatherKey"`
	QweatherHost    *string `json:"qweatherHost"`
	Theme           *string `json:"theme"`
	LanCidrs        *string `json:"lanCidrs"`
	// Pointers: omitted wallpaper fields preserve current values, so older
	// clients / partial updates do not silently reset the background.
	WallpaperSource  *string `json:"wallpaperSource"`
	WallpaperRefresh *string `json:"wallpaperRefresh"`
	WallpaperURL     *string `json:"wallpaperUrl"`
	WallpaperBlur    *int    `json:"wallpaperBlur"`
	WallpaperDim     *int    `json:"wallpaperDim"`
	// Pointers for the same partial-update reason as wallpaper fields.
	DefaultOpenMode   *string `json:"defaultOpenMode"`
	SearchEngine      *string `json:"searchEngine"`
	CustomSearchURL   *string `json:"customSearchUrl"`
	CustomCSS         *string `json:"customCss"`
	SiteTitle         *string `json:"siteTitle"`
	SiteLogo          *string `json:"siteLogo"`
	SiteLogoStyle     *string `json:"siteLogoStyle"`
	AccentColor       *string `json:"accentColor"`
	CardHealthCheck   *bool   `json:"cardHealthCheck"`
	LayoutDensity     *string `json:"layoutDensity"`
	CalendarWeekStart *string `json:"calendarWeekStart"`
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var req settingsRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	// Contract: key fields empty = keep existing; providing a key while
	// no master key is configured is a hard error, not a silent drop.
	if (strings.TrimSpace(req.GaodeKey) != "" || strings.TrimSpace(req.QweatherKey) != "") && s.box == nil {
		writeError(w, http.StatusBadRequest, "master_key_not_set")
		return
	}
	provider := strings.TrimSpace(s.settingOr(setWeatherProvider, "openmeteo"))
	if req.WeatherProvider != nil {
		provider = strings.TrimSpace(*req.WeatherProvider)
	}
	if provider == "" {
		provider = "openmeteo"
	}
	if provider != "openmeteo" && provider != "gaode" && provider != "qweather" {
		writeError(w, http.StatusBadRequest, "weatherProvider 无效")
		return
	}
	theme := strings.TrimSpace(s.settingOr(setTheme, "system"))
	if req.Theme != nil {
		theme = strings.TrimSpace(*req.Theme)
	}
	if theme == "" {
		theme = "system"
	}
	if theme != "light" && theme != "dark" && theme != "system" {
		writeError(w, http.StatusBadRequest, "theme 无效")
		return
	}
	lanCidrs := strings.TrimSpace(s.settingOr(setLanCidrs, ""))
	if req.LanCidrs != nil {
		lanCidrs = strings.TrimSpace(*req.LanCidrs)
	}
	if _, err := netmode.ParseCIDRs(lanCidrs); err != nil {
		writeError(w, http.StatusBadRequest, "lanCidrs 无效: "+err.Error())
		return
	}
	qweatherHostRaw := s.settingOr(setQweatherHost, "")
	if req.QweatherHost != nil {
		qweatherHostRaw = *req.QweatherHost
	}
	qweatherHost, err := weather.NormalizeQweatherHost(qweatherHostRaw)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	city := strings.TrimSpace(s.settingOr(setWeatherCity, "北京"))
	if req.WeatherCity != nil {
		city = strings.TrimSpace(*req.WeatherCity)
	}
	if city == "" {
		city = "北京"
	}

	wp := s.wallpaperConfig()
	if req.WallpaperSource != nil {
		wp.Source = strings.TrimSpace(*req.WallpaperSource)
	}
	if req.WallpaperRefresh != nil {
		wp.Refresh = strings.TrimSpace(*req.WallpaperRefresh)
	}
	if req.WallpaperURL != nil {
		wp.URL = strings.TrimSpace(*req.WallpaperURL)
	}
	if req.WallpaperBlur != nil {
		wp.Blur = *req.WallpaperBlur
	}
	if req.WallpaperDim != nil {
		wp.Dim = *req.WallpaperDim
	}
	if !validWallpaperSource(wp.Source) {
		writeError(w, http.StatusBadRequest, "wallpaperSource 无效")
		return
	}
	if !validWallpaperRefresh(wp.Refresh) {
		writeError(w, http.StatusBadRequest, "wallpaperRefresh 无效")
		return
	}
	if wp.Blur < 0 || wp.Blur > 30 {
		writeError(w, http.StatusBadRequest, "wallpaperBlur 须在 0..30 之间")
		return
	}
	if wp.Dim < 0 || wp.Dim > 80 {
		writeError(w, http.StatusBadRequest, "wallpaperDim 须在 0..80 之间")
		return
	}
	if err := validateWallpaperURL(wp.URL); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if wp.Source == "custom" && wp.URL == "" {
		writeError(w, http.StatusBadRequest, "自定义壁纸需要填写图片 URL")
		return
	}

	defaultOpenMode := s.defaultOpenMode()
	if req.DefaultOpenMode != nil {
		defaultOpenMode = strings.TrimSpace(*req.DefaultOpenMode)
	}
	if !validDefaultOpenMode(defaultOpenMode) {
		writeError(w, http.StatusBadRequest, "defaultOpenMode 必须是 new / current / window")
		return
	}
	searchEngine := s.searchEngine()
	if req.SearchEngine != nil {
		searchEngine = strings.TrimSpace(*req.SearchEngine)
	}
	if !validSearchEngine(searchEngine) {
		writeError(w, http.StatusBadRequest, "searchEngine 无效")
		return
	}
	customSearchURL := strings.TrimSpace(s.settingOr(setCustomSearchURL, ""))
	if req.CustomSearchURL != nil {
		customSearchURL = strings.TrimSpace(*req.CustomSearchURL)
	}
	if err := validateCustomSearchURL(customSearchURL); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	customCSS := sanitizeCustomCSS(s.settingOr(setCustomCSS, ""))
	if req.CustomCSS != nil {
		customCSS = sanitizeCustomCSS(*req.CustomCSS)
	}
	if len(customCSS) > maxCustomCSSBytes {
		writeError(w, http.StatusBadRequest, "customCss 过长（最多 20000 字节）")
		return
	}

	siteTitle := strings.TrimSpace(s.settingOr(setSiteTitle, ""))
	if req.SiteTitle != nil {
		siteTitle = *req.SiteTitle
	}
	siteTitle, err = validateSiteTitle(siteTitle)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	siteLogo, siteLogoStyle := s.siteLogo()
	if req.SiteLogo != nil {
		siteLogo = *req.SiteLogo
	}
	if req.SiteLogoStyle != nil {
		siteLogoStyle = *req.SiteLogoStyle
	}
	siteLogo, siteLogoStyle, err = validatePanelIcon(siteLogo, siteLogoStyle)
	if err != nil {
		writeError(w, http.StatusBadRequest, "siteLogo 无效: "+err.Error())
		return
	}
	accentColor := accentColorOf(s)
	if req.AccentColor != nil {
		accentColor, err = normalizeAccentColor(*req.AccentColor)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	cardHealthCheck := s.cardHealthCheckEnabled()
	if req.CardHealthCheck != nil {
		cardHealthCheck = *req.CardHealthCheck
	}
	layoutDensity := s.layoutDensity()
	if req.LayoutDensity != nil {
		layoutDensity = strings.TrimSpace(*req.LayoutDensity)
	}
	if !validLayoutDensity(layoutDensity) {
		writeError(w, http.StatusBadRequest, "layoutDensity 必须是 loose / standard / compact")
		return
	}
	calendarWeekStart := s.calendarWeekStart()
	if req.CalendarWeekStart != nil {
		calendarWeekStart = strings.TrimSpace(*req.CalendarWeekStart)
	}
	if !validCalendarWeekStart(calendarWeekStart) {
		writeError(w, http.StatusBadRequest, "calendarWeekStart 必须是 monday / sunday")
		return
	}

	updates := map[string]string{
		setWeatherCity:       city,
		setWeatherProvider:   provider,
		setQweatherHost:      qweatherHost,
		setTheme:             theme,
		setLanCidrs:          lanCidrs,
		setWallpaperSource:   wp.Source,
		setWallpaperRefresh:  wp.Refresh,
		setWallpaperURL:      wp.URL,
		setWallpaperBlur:     strconv.Itoa(wp.Blur),
		setWallpaperDim:      strconv.Itoa(wp.Dim),
		setDefaultOpenMode:   defaultOpenMode,
		setSearchEngine:      searchEngine,
		setCustomSearchURL:   customSearchURL,
		setCustomCSS:         customCSS,
		setSiteTitle:         siteTitle,
		setSiteLogo:          siteLogo,
		setSiteLogoStyle:     siteLogoStyle,
		setAccentColor:       accentColor,
		setCardHealthCheck:   map[bool]string{true: "1", false: "0"}[cardHealthCheck],
		setLayoutDensity:     layoutDensity,
		setCalendarWeekStart: calendarWeekStart,
	}
	// Origin binding: the stored QWeather key is bound to the stored
	// host. Changing (or clearing) the host while leaving the key
	// field blank clears the stored key instead of sending it to the
	// new host on the next weather fetch. Supplying a fresh key with
	// the new host works as before. (Gaode's host is hardcoded, so
	// its key has no origin to move.)
	if strings.TrimSpace(req.QweatherKey) == "" &&
		!strings.EqualFold(qweatherHost, strings.TrimSpace(s.settingOr(setQweatherHost, ""))) {
		updates[setQweatherKeyEnc] = ""
	}
	for key, plain := range map[string]string{
		setGaodeKeyEnc:    strings.TrimSpace(req.GaodeKey),
		setQweatherKeyEnc: strings.TrimSpace(req.QweatherKey),
	} {
		if plain == "" {
			continue // keep existing (unless cleared above)
		}
		enc, err := s.box.Encrypt(plain)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		updates[key] = enc
	}
	for key, value := range updates {
		if err := s.st.SetSetting(key, value); err != nil {
			storeError(w, err)
			return
		}
	}
	s.handleGetSettings(w, r)
}

// weatherConfig assembles provider config, decrypting stored keys.
// A decrypt failure (master key changed) degrades to "no key", which
// makes the weather service fall back to Open-Meteo.
func (s *Server) weatherConfig() weather.Config {
	cfg := weather.Config{
		City:         s.settingOr(setWeatherCity, "北京"),
		Provider:     s.settingOr(setWeatherProvider, "openmeteo"),
		QweatherHost: s.settingOr(setQweatherHost, ""),
	}
	if s.box != nil {
		if enc, _ := s.st.Setting(setGaodeKeyEnc); enc != "" {
			if plain, err := s.box.Decrypt(enc); err == nil {
				cfg.GaodeKey = plain
			} else {
				log.Printf("weather: gaode key decrypt failed: %v", err)
			}
		}
		if enc, _ := s.st.Setting(setQweatherKeyEnc); enc != "" {
			if plain, err := s.box.Decrypt(enc); err == nil {
				cfg.QweatherKey = plain
			} else {
				log.Printf("weather: qweather key decrypt failed: %v", err)
			}
		}
	}
	return cfg
}

func (s *Server) handleWeather(w http.ResponseWriter, r *http.Request) {
	result, err := s.weather.Get(r.Context(), s.weatherConfig())
	if err != nil {
		// Contract: 200 with error field, frontend hides/degrades.
		writeJSON(w, http.StatusOK, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, result)
}
