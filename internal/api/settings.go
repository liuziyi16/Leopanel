package api

import (
	"log"
	"net/http"
	"strings"

	"github.com/liuziyi16/leopanel/internal/netmode"
	"github.com/liuziyi16/leopanel/internal/weather"
)

// Setting keys in the settings table. API keys are stored AES-GCM
// encrypted under *KeyEnc and never returned (has_* flags only).
const (
	setWeatherCity     = "weatherCity"
	setWeatherProvider = "weatherProvider"
	setGaodeKeyEnc     = "gaodeKeyEnc"
	setQweatherKeyEnc  = "qweatherKeyEnc"
	setQweatherHost    = "qweatherHost"
	setTheme           = "theme"
	setLanCidrs        = "lanCidrs"
)

type settingsView struct {
	WeatherCity     string `json:"weatherCity"`
	WeatherProvider string `json:"weatherProvider"`
	HasGaodeKey     bool   `json:"hasGaodeKey"`
	HasQweatherKey  bool   `json:"hasQweatherKey"`
	QweatherHost    string `json:"qweatherHost"`
	Theme           string `json:"theme"`
	LanCidrs        string `json:"lanCidrs"`
	MasterKeySet    bool   `json:"masterKeySet"`
}

func (s *Server) settingOr(key, fallback string) string {
	v, err := s.st.Setting(key)
	if err != nil || v == "" {
		return fallback
	}
	return v
}

// settingsViewOf is the sanitized settings view (no key material),
// shared by the REST handler and the MCP get_settings tool.
func (s *Server) settingsViewOf() settingsView {
	gaodeEnc, _ := s.st.Setting(setGaodeKeyEnc)
	qweatherEnc, _ := s.st.Setting(setQweatherKeyEnc)
	return settingsView{
		WeatherCity:     s.settingOr(setWeatherCity, "北京"),
		WeatherProvider: s.settingOr(setWeatherProvider, "openmeteo"),
		HasGaodeKey:     gaodeEnc != "",
		HasQweatherKey:  qweatherEnc != "",
		QweatherHost:    s.settingOr(setQweatherHost, ""),
		Theme:           s.settingOr(setTheme, "system"),
		LanCidrs:        s.settingOr(setLanCidrs, ""),
		MasterKeySet:    s.box != nil,
	}
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.settingsViewOf())
}

type settingsRequest struct {
	WeatherCity     string `json:"weatherCity"`
	WeatherProvider string `json:"weatherProvider"`
	GaodeKey        string `json:"gaodeKey"`
	QweatherKey     string `json:"qweatherKey"`
	QweatherHost    string `json:"qweatherHost"`
	Theme           string `json:"theme"`
	LanCidrs        string `json:"lanCidrs"`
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
	provider := strings.TrimSpace(req.WeatherProvider)
	if provider == "" {
		provider = "openmeteo"
	}
	if provider != "openmeteo" && provider != "gaode" && provider != "qweather" {
		writeError(w, http.StatusBadRequest, "weatherProvider 无效")
		return
	}
	theme := strings.TrimSpace(req.Theme)
	if theme == "" {
		theme = "system"
	}
	if theme != "light" && theme != "dark" && theme != "system" {
		writeError(w, http.StatusBadRequest, "theme 无效")
		return
	}
	lanCidrs := strings.TrimSpace(req.LanCidrs)
	if _, err := netmode.ParseCIDRs(lanCidrs); err != nil {
		writeError(w, http.StatusBadRequest, "lanCidrs 无效: "+err.Error())
		return
	}
	qweatherHost, err := weather.NormalizeQweatherHost(req.QweatherHost)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	city := strings.TrimSpace(req.WeatherCity)
	if city == "" {
		city = "北京"
	}

	updates := map[string]string{
		setWeatherCity:     city,
		setWeatherProvider: provider,
		setQweatherHost:    qweatherHost,
		setTheme:           theme,
		setLanCidrs:        lanCidrs,
	}
	for key, plain := range map[string]string{
		setGaodeKeyEnc:    strings.TrimSpace(req.GaodeKey),
		setQweatherKeyEnc: strings.TrimSpace(req.QweatherKey),
	} {
		if plain == "" {
			continue // keep existing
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
