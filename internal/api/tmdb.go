package api

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/liuziyi16/leopanel/internal/services"
	"github.com/liuziyi16/leopanel/internal/widgets"
)

// TMDB config for the media-recommendations widget + Emby poster proxy.
//
// The TMDB key follows the magpie/weather pattern: AES-GCM encrypted in
// the settings KV (tmdbKeyEnc), never echoed (hasKey only), blank on
// save = keep, explicit clear removes it. The widget engine receives
// the decrypted key through a Deps callback (see widgets.go wiring).
//
// Connectivity (Jackie, 2026-12-15): api.themoviedb.org may be
// unreachable from some networks while api.tmdb.org works, so the API
// base URL is user-configurable (tmdbApiBaseUrl, plain — no secret)
// and an optional proxy (tmdbProxyEnc, encrypted because it may embed
// credentials, only hasProxy + redacted host ever leave the server)
// routes TMDB requests through http/https/socks5 proxies. Both are
// admin-only settings; the fetch target is therefore owner-chosen
// (same trust level as service-integration URLs). Poster images are
// proxied by the server (tmdb_poster.go) from the configurable
// image base (tmdbImageBaseUrl, default image.tmdb.org/t/p) through
// the same proxy — browser-direct CDN loads broke on networks where
// only the API host/proxy path works.

const (
	setTMDBKeyEnc       = "tmdbKeyEnc"
	setTMDBApiBaseURL   = "tmdbApiBaseUrl"
	setTMDBImageBaseURL = "tmdbImageBaseUrl"
	setTMDBProxyEnc     = "tmdbProxyEnc"
)

func (s *Server) decryptSetting(encKey, label string) (string, error) {
	enc, _ := s.st.Setting(encKey)
	if enc == "" {
		return "", nil
	}
	if s.box == nil {
		return "", fmt.Errorf("未设置主密钥，无法解密%s", label)
	}
	plain, err := s.box.Decrypt(enc)
	if err != nil {
		log.Printf("media: %s decrypt failed: %v", encKey, err)
		return "", fmt.Errorf("%s解密失败（主密钥可能已变更），请重新填写", label)
	}
	return plain, nil
}

// tmdbKey decrypts the stored TMDB credential. "" + nil = not
// configured; an error means configured-but-unreadable (master key
// changed / unset) and is surfaced on the card.
func (s *Server) tmdbKey() (string, error) {
	return s.decryptSetting(setTMDBKeyEnc, "TMDB API Key")
}

// tmdbConfig resolves the full widget configuration.
func (s *Server) tmdbConfig() (widgets.TMDBConfig, error) {
	key, err := s.tmdbKey()
	if err != nil {
		return widgets.TMDBConfig{}, err
	}
	proxy, err := s.decryptSetting(setTMDBProxyEnc, "TMDB 代理地址")
	if err != nil {
		return widgets.TMDBConfig{}, err
	}
	base, _ := s.st.Setting(setTMDBApiBaseURL)
	imageBase, _ := s.st.Setting(setTMDBImageBaseURL)
	return widgets.TMDBConfig{
		Key: key, BaseURL: base, ImageBaseURL: imageBase, ProxyURL: proxy,
	}, nil
}

func (s *Server) tmdbConfigView() map[string]any {
	keyEnc, _ := s.st.Setting(setTMDBKeyEnc)
	proxyEnc, _ := s.st.Setting(setTMDBProxyEnc)
	base, _ := s.st.Setting(setTMDBApiBaseURL)
	if normalized, err := widgets.NormalizeTMDBBaseURL(base); err == nil {
		base = normalized
	}
	imageBase, _ := s.st.Setting(setTMDBImageBaseURL)
	if normalized, err := widgets.NormalizeTMDBImageBaseURL(imageBase); err == nil {
		imageBase = normalized
	}
	proxyDisplay := ""
	if proxyEnc != "" {
		if proxy, err := s.decryptSetting(setTMDBProxyEnc, "TMDB 代理地址"); err == nil {
			proxyDisplay = widgets.RedactedProxy(proxy)
		} else {
			proxyDisplay = "已设置（无法解密）"
		}
	}
	return map[string]any{
		"hasKey":              keyEnc != "",
		"apiBaseUrl":          base, // "" = default
		"defaultBaseUrl":      widgets.DefaultTMDBBaseURL,
		"imageBaseUrl":        imageBase, // "" = default
		"defaultImageBaseUrl": widgets.DefaultTMDBImageBaseURL,
		"hasProxy":            proxyEnc != "",
		"proxyDisplay":        proxyDisplay,
	}
}

func (s *Server) handleGetTMDBConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.tmdbConfigView())
}

type tmdbConfigRequest struct {
	Key          *string `json:"key"`
	Clear        bool    `json:"clear"`
	ApiBaseURL   *string `json:"apiBaseUrl"`
	ImageBaseURL *string `json:"imageBaseUrl"`
	ProxyURL     *string `json:"proxyUrl"`
	ClearProxy   bool    `json:"clearProxy"`
}

func (s *Server) handlePutTMDBConfig(w http.ResponseWriter, r *http.Request) {
	var req tmdbConfigRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	// Validate everything before writing anything.
	var base *string
	if req.ApiBaseURL != nil {
		normalized, err := widgets.NormalizeTMDBBaseURL(*req.ApiBaseURL)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		base = &normalized
	}
	var imageBase *string
	if req.ImageBaseURL != nil {
		normalized, err := widgets.NormalizeTMDBImageBaseURL(*req.ImageBaseURL)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		imageBase = &normalized
	}
	var proxy *string
	if req.ProxyURL != nil && strings.TrimSpace(*req.ProxyURL) != "" {
		normalized, err := widgets.ValidateProxyURL(*req.ProxyURL)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		proxy = &normalized
	}
	key := ""
	if req.Key != nil {
		key = strings.TrimSpace(*req.Key)
		if key != "" && (len(key) > 4096 || strings.ContainsAny(key, " \t\r\n")) {
			writeError(w, http.StatusBadRequest, "TMDB API Key 格式不合法")
			return
		}
	}
	needsBox := key != "" || proxy != nil
	if needsBox && s.box == nil {
		writeError(w, http.StatusBadRequest, "master_key_not_set")
		return
	}
	if req.Clear {
		if err := s.st.SetSetting(setTMDBKeyEnc, ""); err != nil {
			storeError(w, err)
			return
		}
	} else if key != "" {
		enc, err := s.box.Encrypt(key)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		if err := s.st.SetSetting(setTMDBKeyEnc, enc); err != nil {
			storeError(w, err)
			return
		}
	}
	if base != nil {
		if err := s.st.SetSetting(setTMDBApiBaseURL, *base); err != nil {
			storeError(w, err)
			return
		}
	}
	if imageBase != nil {
		if err := s.st.SetSetting(setTMDBImageBaseURL, *imageBase); err != nil {
			storeError(w, err)
			return
		}
	}
	if req.ClearProxy {
		if err := s.st.SetSetting(setTMDBProxyEnc, ""); err != nil {
			storeError(w, err)
			return
		}
	} else if proxy != nil {
		enc, err := s.box.Encrypt(*proxy)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		if err := s.st.SetSetting(setTMDBProxyEnc, enc); err != nil {
			storeError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, s.tmdbConfigView())
}

// handleTestTMDB probes the (possibly unsaved) configuration with one
// lightweight /configuration request. Blank fields fall back to the
// saved values. The response never contains the key or proxy
// credentials.
func (s *Server) handleTestTMDB(w http.ResponseWriter, r *http.Request) {
	var req tmdbConfigRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	cfg, err := s.tmdbConfig()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	if req.Key != nil && strings.TrimSpace(*req.Key) != "" {
		cfg.Key = strings.TrimSpace(*req.Key)
	}
	if req.ApiBaseURL != nil {
		cfg.BaseURL = *req.ApiBaseURL
	}
	if req.ClearProxy {
		cfg.ProxyURL = ""
	} else if req.ProxyURL != nil && strings.TrimSpace(*req.ProxyURL) != "" {
		cfg.ProxyURL = *req.ProxyURL
	}
	base, err := widgets.NormalizeTMDBBaseURL(cfg.BaseURL)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	if base == "" {
		base = widgets.DefaultTMDBBaseURL
	}
	if cfg.Key == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "未配置 TMDB API Key"})
		return
	}
	client, err := widgets.NewTMDBHTTPClient(cfg.ProxyURL)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	q := url.Values{}
	headers := map[string]string{"Accept": "application/json"}
	if strings.Count(cfg.Key, ".") == 2 {
		headers["Authorization"] = "Bearer " + cfg.Key
	} else {
		q.Set("api_key", cfg.Key)
	}
	rawURL := base + "/configuration?" + q.Encode()
	httpReq, err := http.NewRequestWithContext(r.Context(), http.MethodGet, rawURL, nil)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": "TMDB 请求构造失败"})
		return
	}
	httpReq.Header.Set("User-Agent", "Leopanel/0.1")
	for k, v := range headers {
		httpReq.Header.Set(k, v)
	}
	start := time.Now()
	resp, err := client.Do(httpReq)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		msg := "连接失败（网络不可达或超时）"
		if cfg.ProxyURL != "" {
			msg = "经代理 " + widgets.RedactedProxy(cfg.ProxyURL) + " 连接失败（代理不可达或超时）"
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": msg, "latencyMs": latency})
		return
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "status": resp.StatusCode, "latencyMs": latency,
			"message": "连接成功",
		})
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "status": resp.StatusCode, "latencyMs": latency,
			"message": "已连通，但 API Key 无效或无权限",
		})
	default:
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "status": resp.StatusCode, "latencyMs": latency,
			"message": fmt.Sprintf("TMDB 返回 %d", resp.StatusCode),
		})
	}
}

// handleEmbyPoster proxies one item's Primary image:
// GET /api/services/{id}/emby/poster/{itemId}
// The Emby API key stays server-side; the browser loads this
// same-origin URL with its session cookie.
func (s *Server) handleEmbyPoster(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	in, err := s.st.GetIntegration(id)
	if err != nil {
		storeError(w, err)
		return
	}
	if in.Type != services.TypeEmby {
		writeError(w, http.StatusBadRequest, "该集成不是 Emby")
		return
	}
	auth, err := s.decryptAuth(in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	body, contentType, err := services.FetchEmbyPoster(
		r.Context(), in.URL, auth, r.PathValue("itemId"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.WriteHeader(http.StatusOK)
	w.Write(body)
}
