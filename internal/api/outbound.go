package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/liuziyi16/leopanel/internal/outbound"
	"github.com/liuziyi16/leopanel/internal/weather"
	"github.com/liuziyi16/leopanel/internal/widgets"
)

// External addresses & proxy routing (Jackie, 2026-12-15): the
// settings page lists every address the server itself contacts and
// lets the user choose per category whether it goes through the
// proxy server. The proxy was previously TMDB-only (tmdbProxyEnc);
// it is now global (proxyUrlEnc) with the TMDB key kept in sync for
// compatibility, and existing installs migrate transparently:
// globalProxy() falls back to the TMDB value, and the TMDB
// categories default to proxied, everything else to direct.
//
// The proxy address may embed credentials: AES-GCM encrypted, only
// hasProxy + a redacted host ever leave the server.
const (
	setProxyURLEnc = "proxyUrlEnc"
	setProxyRoutes = "proxyRoutes" // JSON map category -> bool
)

// globalProxy decrypts the global proxy, falling back to the legacy
// TMDB-only value (migration). "" + nil = not configured.
func (s *Server) globalProxy() (string, error) {
	enc, _ := s.st.Setting(setProxyURLEnc)
	key := setProxyURLEnc
	if enc == "" {
		enc, _ = s.st.Setting(setTMDBProxyEnc)
		key = setTMDBProxyEnc
	}
	if enc == "" {
		return "", nil
	}
	if s.box == nil {
		return "", fmt.Errorf("未设置主密钥，无法解密代理地址")
	}
	plain, err := s.box.Decrypt(enc)
	if err != nil {
		return "", fmt.Errorf("代理地址解密失败（主密钥可能已变更），请重新填写")
	}
	_ = key
	return plain, nil
}

func (s *Server) hasGlobalProxy() bool {
	enc, _ := s.st.Setting(setProxyURLEnc)
	if enc != "" {
		return true
	}
	enc, _ = s.st.Setting(setTMDBProxyEnc)
	return enc != ""
}

// proxyRoutes resolves category toggles: defaults overlaid with the
// stored JSON (unknown keys ignored).
func (s *Server) proxyRoutes() map[string]bool {
	routes := outbound.DefaultRoutes()
	raw, _ := s.st.Setting(setProxyRoutes)
	if strings.TrimSpace(raw) != "" {
		var stored map[string]bool
		if json.Unmarshal([]byte(raw), &stored) == nil {
			for k, v := range stored {
				if outbound.Known(k) {
					routes[k] = v
				}
			}
		}
	}
	return routes
}

// proxyFor is outbound.ProxyFor for this server: the parsed global
// proxy when the category is routed through it, else nil (direct).
// Decrypt/parse failures degrade to direct (the settings UI surfaces
// the problem via proxyDisplay); traffic must not silently reroute.
func (s *Server) proxyFor(category string) *url.URL {
	if !s.proxyRoutes()[category] {
		return nil
	}
	raw, err := s.globalProxy()
	if err != nil || raw == "" {
		return nil
	}
	normalized, err := widgets.ValidateProxyURL(raw)
	if err != nil {
		return nil
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return nil
	}
	return u
}

// proxyStringFor returns the proxy URL string for a category ("" =
// direct), for callers that take a string (TMDB client).
func (s *Server) proxyStringFor(category string) string {
	if u := s.proxyFor(category); u != nil {
		return u.String()
	}
	return ""
}

// applyProxy stamps the category proxy onto a transport.
func (s *Server) applyProxy(category string, tr *http.Transport) *http.Transport {
	return outbound.Apply(tr, s.proxyFor(category))
}

// storeGlobalProxy encrypts and writes the proxy to both the global
// and legacy TMDB keys ("" clears both).
func (s *Server) storeGlobalProxy(normalized string) error {
	if normalized == "" {
		if err := s.st.SetSetting(setProxyURLEnc, ""); err != nil {
			return err
		}
		return s.st.SetSetting(setTMDBProxyEnc, "")
	}
	enc, err := s.box.Encrypt(normalized)
	if err != nil {
		return err
	}
	if err := s.st.SetSetting(setProxyURLEnc, enc); err != nil {
		return err
	}
	return s.st.SetSetting(setTMDBProxyEnc, enc)
}

type outboundItem struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Purpose   string `json:"purpose"`
	Address   string `json:"address"`
	Note      string `json:"note,omitempty"`
	Editable  string `json:"editable,omitempty"`  // field id the UI may edit here
	EditValue string `json:"editValue,omitempty"` // raw stored value for the editable field
	Proxyable bool   `json:"proxyable"`
	Proxy     bool   `json:"proxy"`
}

func (s *Server) outboundView() map[string]any {
	routes := s.proxyRoutes()
	proxyDisplay := ""
	if s.hasGlobalProxy() {
		if raw, err := s.globalProxy(); err == nil {
			proxyDisplay = widgets.RedactedProxy(raw)
		} else {
			proxyDisplay = "已设置（无法解密）"
		}
	}
	tmdbBase, _ := s.st.Setting(setTMDBApiBaseURL)
	if n, err := widgets.NormalizeTMDBBaseURL(tmdbBase); err == nil && n != "" {
		tmdbBase = n
	} else if tmdbBase == "" {
		tmdbBase = widgets.DefaultTMDBBaseURL
	}
	tmdbImage, _ := s.st.Setting(setTMDBImageBaseURL)
	if n, err := widgets.NormalizeTMDBImageBaseURL(tmdbImage); err == nil && n != "" {
		tmdbImage = n
	} else if tmdbImage == "" {
		tmdbImage = widgets.DefaultTMDBImageBaseURL
	}
	qweatherHost := s.settingOr(setQweatherHost, "")
	qweatherAddr := "未配置（在上方天气区填写 Host）"
	if qweatherHost != "" {
		if host, err := weather.NormalizeQweatherHost(qweatherHost); err == nil {
			qweatherAddr = "https://" + host
		} else {
			qweatherAddr = qweatherHost
		}
	}
	wp := s.wallpaperConfig()
	wallpaperAddr := "https://cn.bing.com（必应每日一图）"
	switch wp.Source {
	case "random":
		wallpaperAddr = "https://picsum.photos（随机壁纸）"
	case "custom":
		wallpaperAddr = wp.URL
		if wallpaperAddr == "" {
			wallpaperAddr = "未配置自定义壁纸地址"
		}
	case "off":
		wallpaperAddr = "壁纸已关闭（当前来源必应）"
	}
	moviePilotAddr := s.settingOr(setMoviePilotURL, "")
	if moviePilotAddr == "" {
		moviePilotAddr = "未配置"
	}
	magpieURL := s.settingOr(setMagpieURL, "")
	if magpieURL == "" {
		magpieURL = "未配置"
	}
	servicesAddr := "未配置服务集成"
	if list, err := s.st.ListIntegrations(); err == nil && len(list) > 0 {
		parts := make([]string, 0, len(list))
		for _, in := range list {
			parts = append(parts, fmt.Sprintf("%s %s", in.Name, in.URL))
		}
		servicesAddr = strings.Join(parts, "；")
	}
	certsAddr := "未配置证书监控"
	if list, err := s.st.ListCerts(); err == nil && len(list) > 0 {
		parts := make([]string, 0, len(list))
		for _, c := range list {
			parts = append(parts, fmt.Sprintf("%s:%d", c.Domain, c.Port))
		}
		certsAddr = strings.Join(parts, "；")
	}
	githubAddr := "https://api.github.com"
	if repos, err := s.st.ListGithubRepos(); err == nil && len(repos) > 0 {
		githubAddr += fmt.Sprintf("（监控 %d 个仓库 + 趋势发现）", len(repos))
	}
	items := []outboundItem{
		{Key: outbound.TMDBAPI, Name: "TMDB API", Purpose: "影视推荐数据", Address: tmdbBase, Editable: "tmdbApiBaseUrl", EditValue: s.settingOr(setTMDBApiBaseURL, ""), Proxyable: true, Proxy: routes[outbound.TMDBAPI]},
		{Key: outbound.TMDBImage, Name: "TMDB 图片", Purpose: "影视推荐海报（服务器拉取）", Address: tmdbImage, Editable: "tmdbImageBaseUrl", EditValue: s.settingOr(setTMDBImageBaseURL, ""), Proxyable: true, Proxy: routes[outbound.TMDBImage]},
		{Key: outbound.MediaCN, Name: "国内影视源", Purpose: "影视推荐国内源数据与海报（腾讯/B站/爱奇艺/芒果/咪咕/CCTV，免 Key）", Address: "pbaccess.video.qq.com、api.bilibili.com、pcw-api.iqiyi.com、pianku.api.mgtv.com、jadeite.migu.cn、api.cntv.cn 及各海报 CDN", Note: "国内站点一般保持直连", Proxyable: true, Proxy: routes[outbound.MediaCN]},
		{Key: outbound.MediaBangumi, Name: "Bangumi", Purpose: "影视推荐每日放送数据与海报", Address: "https://api.bgm.tv、https://lain.bgm.tv", Note: "与 TMDB 一样默认走代理（直连常不通）", Proxyable: true, Proxy: routes[outbound.MediaBangumi]},
		{Key: outbound.MoviePilot, Name: "MoviePilot", Purpose: "影视订阅查询、搜索识别与添加订阅（含订阅海报）", Address: moviePilotAddr, Note: "地址与 API Token 在设置 MoviePilot 区编辑；多为内网，一般保持直连", Proxyable: true, Proxy: routes[outbound.MoviePilot]},
		{Key: outbound.WeatherOpenMeteo, Name: "天气 · Open-Meteo", Purpose: "天气（默认/兜底）", Address: "https://api.open-meteo.com、https://geocoding-api.open-meteo.com", Proxyable: true, Proxy: routes[outbound.WeatherOpenMeteo]},
		{Key: outbound.WeatherGaode, Name: "天气 · 高德", Purpose: "天气（高德服务商时）", Address: "https://restapi.amap.com", Proxyable: true, Proxy: routes[outbound.WeatherGaode]},
		{Key: outbound.WeatherQweather, Name: "天气 · 和风", Purpose: "天气（和风服务商时）", Address: qweatherAddr, Editable: "qweatherHost", EditValue: qweatherHost, Proxyable: true, Proxy: routes[outbound.WeatherQweather]},
		{Key: outbound.GitHub, Name: "GitHub API", Purpose: "仓库 Release 监控与趋势发现", Address: githubAddr, Proxyable: true, Proxy: routes[outbound.GitHub]},
		{Key: outbound.Iconify, Name: "Iconify 图标", Purpose: "在线图标搜索与 SVG 拉取", Address: s.iconifyBase(), Proxyable: true, Proxy: routes[outbound.Iconify]},
		{Key: outbound.Wallpaper, Name: "壁纸", Purpose: "必应/随机/自定义壁纸拉取", Address: wallpaperAddr, Note: "自定义地址在背景区编辑，此处显示当前来源", Proxyable: true, Proxy: routes[outbound.Wallpaper]},
		{Key: outbound.Cards, Name: "卡片站点", Purpose: "卡片健康状态点、死链检测、站点图标与信息抓取（各卡片的内/外网地址）", Address: "各导航卡片配置的地址", Note: "内网卡片走代理会连不上，一般保持直连", Proxyable: true, Proxy: routes[outbound.Cards]},
		{Key: outbound.Services, Name: "服务集成", Purpose: "Home Assistant / qBittorrent / Transmission / Emby 数据与海报", Address: servicesAddr, Note: "地址在服务集成区编辑；多为内网，一般保持直连", Proxyable: true, Proxy: routes[outbound.Services]},
		{Key: outbound.Magpie, Name: "magpie", Purpose: "AI 用量统计", Address: magpieURL, Note: "地址在控制台/magpie 配置编辑", Proxyable: true, Proxy: routes[outbound.Magpie]},
		{Key: outbound.Certs, Name: "证书监控", Purpose: "TLS 证书到期检测（直连域名:端口）", Address: certsAddr, Note: "经代理时用 CONNECT/SOCKS5 隧道", Proxyable: true, Proxy: routes[outbound.Certs]},
		{Key: outbound.Probe, Name: "探活小组件", Purpose: "健康检查 / 端口检查小组件的目标地址", Address: "各小组件配置的地址", Note: "多为内网目标，一般保持直连", Proxyable: true, Proxy: routes[outbound.Probe]},
		{Key: "browser", Name: "浏览器直连", Purpose: "打开卡片链接、搜索引擎、站点 Logo 图片等由浏览器直接访问", Address: "各卡片外网地址 / 搜索引擎", Note: "不经服务器，无法在此设置代理（用浏览器自身的代理）", Proxyable: false},
		{Key: "docker", Name: "Docker", Purpose: "容器列表/状态/端口（本机 Unix socket）", Address: dockerSocketOrDefault(s.dockerSocket), Note: "本机通信，无需代理", Proxyable: false},
	}
	return map[string]any{
		"hasProxy":     s.hasGlobalProxy(),
		"proxyDisplay": proxyDisplay,
		"routes":       routes,
		"items":        items,
	}
}

func (s *Server) handleGetOutbound(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.outboundView())
}

type outboundRequest struct {
	ProxyURL   *string           `json:"proxyUrl"`
	ClearProxy bool              `json:"clearProxy"`
	Routes     map[string]bool   `json:"routes"`
	Addresses  map[string]string `json:"addresses"`
}

func (s *Server) handlePutOutbound(w http.ResponseWriter, r *http.Request) {
	var req outboundRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	// Validate everything before writing anything.
	var proxy *string
	if req.ProxyURL != nil && strings.TrimSpace(*req.ProxyURL) != "" {
		normalized, err := widgets.ValidateProxyURL(*req.ProxyURL)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		proxy = &normalized
	}
	if proxy != nil && s.box == nil {
		writeError(w, http.StatusBadRequest, "master_key_not_set")
		return
	}
	routes := s.proxyRoutes()
	for k, v := range req.Routes {
		if !outbound.Known(k) {
			writeError(w, http.StatusBadRequest, "未知外部地址类别："+k)
			return
		}
		routes[k] = v
	}
	updates := map[string]string{}
	for field, value := range req.Addresses {
		value = strings.TrimSpace(value)
		switch field {
		case "tmdbApiBaseUrl":
			n, err := widgets.NormalizeTMDBBaseURL(value)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			updates[setTMDBApiBaseURL] = n
		case "tmdbImageBaseUrl":
			n, err := widgets.NormalizeTMDBImageBaseURL(value)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			updates[setTMDBImageBaseURL] = n
		case "qweatherHost":
			if value != "" {
				host, err := weather.NormalizeQweatherHost(value)
				if err != nil {
					writeError(w, http.StatusBadRequest, err.Error())
					return
				}
				value = host
			}
			updates[setQweatherHost] = value
		default:
			writeError(w, http.StatusBadRequest, "该地址不能在此编辑："+field)
			return
		}
	}
	if req.ClearProxy {
		if err := s.storeGlobalProxy(""); err != nil {
			storeError(w, err)
			return
		}
	} else if proxy != nil {
		if err := s.storeGlobalProxy(*proxy); err != nil {
			storeError(w, err)
			return
		}
	}
	if req.Routes != nil {
		raw, _ := json.Marshal(routes)
		if err := s.st.SetSetting(setProxyRoutes, string(raw)); err != nil {
			storeError(w, err)
			return
		}
	}
	for k, v := range updates {
		if err := s.st.SetSetting(k, v); err != nil {
			storeError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, s.outboundView())
}

func outboundKnown(category string) bool { return outbound.Known(category) }

func dockerSocketOrDefault(socket string) string {
	if socket == "" {
		return "/var/run/docker.sock"
	}
	return socket
}
