package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Site branding （站点标题/Logo 自定义）: siteTitle + siteLogo (+ style,
// mirroring the card/group icon system) live in settings. The title and
// logo are not secrets, so they are also exposed pre-login (auth status,
// dynamic PWA manifest, and the public logo image endpoint below) —
// that is what lets the login page, browser tab and installed PWA show
// the custom identity. Only the *currently configured* logo image is
// public; arbitrary uploads still require auth.

const defaultSiteTitle = "Leopanel"

// siteTitle returns the configured title, defaulting to Leopanel.
func (s *Server) siteTitle() string {
	title := strings.TrimSpace(s.settingOr(setSiteTitle, ""))
	if title == "" {
		return defaultSiteTitle
	}
	return title
}

// siteLogo returns the configured logo icon + style (” = default logo).
func (s *Server) siteLogo() (icon, style string) {
	return strings.TrimSpace(s.settingOr(setSiteLogo, "")),
		strings.TrimSpace(s.settingOr(setSiteLogoStyle, ""))
}

// validateSiteTitle checks a custom site title; empty resets to the
// default. Control characters are rejected (the value lands in
// document.title, the manifest name and meta tags).
func validateSiteTitle(v string) (string, error) {
	title := strings.TrimSpace(v)
	if len([]rune(title)) > 60 {
		return "", errString("站点标题过长（最多 60 字）")
	}
	for _, r := range title {
		if r < 0x20 || r == 0x7f {
			return "", errString("站点标题不能包含控制字符")
		}
	}
	return title, nil
}

// validatePanelIcon checks an icon value + style pair shared by group
// icons and the site logo, mirroring the card icon system:
//   - style 'text': emoji / short text (≤16 runes)
//   - style 'image'/'online': an image reference — a same-origin
//     upload/Iconify path (/api/card-icon/… or /api/iconify/… only;
//     other panel paths such as /api/site-icon or /api/backup/… are
//     not valid group/logo icons) or an http(s) URL without userinfo
//   - style ”: inferred from the content, same rules as above
//
// It returns the normalized pair (empty icon clears the style too).
func validatePanelIcon(icon, style string) (string, string, error) {
	icon = strings.TrimSpace(icon)
	style = strings.TrimSpace(style)
	switch style {
	case "", "text", "image", "online":
	default:
		return "", "", errString("iconStyle 必须是 text / image / online 或空")
	}
	if icon == "" {
		return "", "", nil
	}
	if len(icon) > 2048 {
		return "", "", errString("图标地址过长")
	}
	isURL := strings.HasPrefix(icon, "/") || strings.HasPrefix(icon, "http://") ||
		strings.HasPrefix(icon, "https://")
	if style == "text" || (style == "" && !isURL) {
		if len([]rune(icon)) > 16 {
			return "", "", errString("文字图标最多 16 字")
		}
		return icon, style, nil
	}
	// image / online (or inferred URL): must be a safe image reference.
	if strings.HasPrefix(icon, "/") {
		if (!strings.HasPrefix(icon, "/api/card-icon/") &&
			!strings.HasPrefix(icon, "/api/iconify/")) || hasDotDotSegment(icon) ||
			strings.ContainsAny(icon, "\\\r\n\x00 ") {
			return "", "", errString("图标地址无效（站内图标须为 /api/card-icon/… 或 /api/iconify/…）")
		}
		return icon, style, nil
	}
	u, err := url.Parse(icon)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Host == "" || u.User != nil {
		return "", "", errString("图标地址不是有效的 http(s) 图片地址")
	}
	return icon, style, nil
}

// logoIsImage reports whether the configured logo renders as an image
// (vs emoji/text or the built-in default).
func logoIsImage(icon, style string) bool {
	if icon == "" || style == "text" {
		return false
	}
	return strings.HasPrefix(icon, "/") || strings.HasPrefix(icon, "http://") ||
		strings.HasPrefix(icon, "https://")
}

// handleManifest serves a dynamic PWA manifest reflecting the custom
// site title/logo, shadowing the static file in the embedded dist.
// Note: browsers cache the manifest and an already-installed PWA may
// keep the old name/icon until it is reinstalled — that is a platform
// limitation, not something the server can force.
func (s *Server) handleManifest(w http.ResponseWriter, r *http.Request) {
	title := s.siteTitle()
	icon, style := s.siteLogo()
	// The PNG endpoints are dynamic (custom logo rendering or paw
	// fallback), so they are correct for every branding state;
	// maskable entries reuse the 512 rendering (logo drawn inside
	// the safe zone by the browser renderer).
	icons := []map[string]any{
		{"src": "/icons/icon-192.png", "sizes": "192x192", "type": "image/png", "purpose": "any"},
		{"src": "/icons/icon-512.png", "sizes": "512x512", "type": "image/png", "purpose": "any"},
		{"src": "/icons/icon-512.png", "sizes": "512x512", "type": "image/png", "purpose": "maskable"},
		{"src": "/icons/icon.svg", "sizes": "any", "type": "image/svg+xml", "purpose": "any"},
	}
	if icon != "" && !logoIsImage(icon, style) {
		icons = append([]map[string]any{
			{"src": "/favicon.svg", "sizes": "any", "type": "image/svg+xml", "purpose": "any"},
		}, icons...)
	}
	if logoIsImage(icon, style) {
		src := icon
		if strings.HasPrefix(icon, "/") {
			// Internal references need auth; the branding endpoint
			// serves exactly the configured logo without it.
			src = "/api/branding/logo"
		}
		custom := map[string]any{"src": src, "sizes": "any", "purpose": "any"}
		if ct := logoContentType(icon); ct != "" {
			custom["type"] = ct
		}
		icons = append([]map[string]any{custom}, icons...)
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"name":             title,
		"short_name":       title,
		"description":      "个人导航面板：服务入口、设备状态与小组件一页看完",
		"lang":             "zh-CN",
		"start_url":        "/",
		"scope":            "/",
		"display":          "standalone",
		"orientation":      "any",
		"background_color": "#f5f4f1",
		"theme_color":      "#ea580c",
		"icons":            icons,
	})
}

// logoContentType guesses an image MIME type from a logo reference for
// the manifest icon entry ("" = let the browser sniff).
func logoContentType(icon string) string {
	if strings.HasPrefix(icon, "/api/iconify/") {
		return "image/svg+xml"
	}
	path := icon
	if u, err := url.Parse(icon); err == nil && u.Path != "" {
		path = u.Path
	}
	if ct, ok := iconContentTypeByExt[strings.ToLower(filepath.Ext(path))]; ok {
		return ct
	}
	return ""
}

// handleBrandingLogo serves the currently configured logo image
// without auth (login page + PWA manifest icon need it pre-login).
// External logos redirect; uploaded/Iconify logos are read from the
// same on-disk caches the authenticated endpoints use. Anything else
// (no logo, emoji/text logo, stale reference) is a 404 and the
// frontend falls back to the built-in logo.
func (s *Server) handleBrandingLogo(w http.ResponseWriter, r *http.Request) {
	icon, style := s.siteLogo()
	if !logoIsImage(icon, style) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if strings.HasPrefix(icon, "http://") || strings.HasPrefix(icon, "https://") {
		http.Redirect(w, r, icon, http.StatusFound)
		return
	}
	var body []byte
	var contentType string
	switch {
	case strings.HasPrefix(icon, "/api/card-icon/"):
		name := strings.TrimPrefix(icon, "/api/card-icon/")
		if name != filepath.Base(name) || !uploadedIconNameRe.MatchString(name) {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		contentType = iconContentTypeByExt[strings.ToLower(filepath.Ext(name))]
		var err error
		body, err = os.ReadFile(filepath.Join(s.cardIconUploadsDir(), name))
		if err != nil {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
	case strings.HasPrefix(icon, "/api/iconify/icon"):
		u, err := url.Parse(icon)
		name := ""
		if err == nil {
			name = strings.TrimSpace(u.Query().Get("name"))
		}
		if !validIconifyName(name) {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		contentType = "image/svg+xml"
		path := filepath.Join(s.iconifyDir(), iconifyCacheFile(name))
		body, err = os.ReadFile(path)
		if err != nil || len(body) == 0 {
			body, err = s.fetchIconifySVG(r.Context(), name)
			if err != nil {
				writeError(w, http.StatusNotFound, "not_found")
				return
			}
			_ = writeFileAtomic(path, body)
		}
	default:
		// Other same-origin paths are not ours to serve publicly.
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if len(body) == 0 || contentType == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("ETag", etag)
	// The configured logo can change at any time: revalidate.
	w.Header().Set("Cache-Control", "public, no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if contentType == "image/svg+xml" {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	}
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// defaultFaviconSVG is the built-in paw, same geometry as
// web/public/favicon.svg (kept in sync manually).
const defaultFaviconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#f59e0b"/><stop offset="1" stop-color="#ea580c"/></linearGradient></defs><rect width="64" height="64" rx="16" fill="url(#g)"/><ellipse cx="32" cy="40" rx="11" ry="9" fill="#fff"/><circle cx="16" cy="28" r="5.5" fill="#fff"/><circle cx="27" cy="21" r="5.5" fill="#fff"/><circle cx="39" cy="21" r="5.5" fill="#fff"/><circle cx="49" cy="28" r="5.5" fill="#fff"/></svg>`

// handleFavicon serves /favicon.svg dynamically so the browser tab
// icon always matches the configured site logo: emoji/text logo ->
// that glyph as SVG, image logo -> the logo itself, none -> paw.
// (Previously the tab icon was only swapped by JS after load, and
// browsers that had cached /favicon.ico or ignored the data-URI
// swap kept showing the paw/globe instead of e.g. a custom emoji.)
func (s *Server) handleFavicon(w http.ResponseWriter, r *http.Request) {
	icon, style := s.siteLogo()
	if logoIsImage(icon, style) {
		s.handleBrandingLogo(w, r)
		return
	}
	body := defaultFaviconSVG
	if icon != "" {
		text := []rune(icon)
		if len(text) > 4 {
			text = text[:4]
		}
		body = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><text x="32" y="47" font-size="44" text-anchor="middle">` +
			html.EscapeString(string(text)) + `</text></svg>`
	}
	sum := sha256.Sum256([]byte(body))
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "public, no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}
