package api

// Dynamic PNG/ICO branding icons.
//
// /favicon.svg already follows the custom site logo, but the PNG
// endpoints (apple-touch-icon, manifest 192/512, favicon.png/ico)
// used to serve the built-in paw unconditionally — so an iOS
// bookmark / home-screen icon and the installed PWA icon ignored a
// custom emoji logo (🐬). The server has no emoji font to rasterize
// a glyph, so the browser (which does) renders the current logo to
// a 512px PNG on a canvas after login and uploads it here; the
// public icon endpoints then serve that rendering whenever it
// matches the currently configured logo, and fall back to the paw
// otherwise (no logo, or the browser has not uploaded yet).
//
// Note: iOS caches bookmark/home-screen icons aggressively; after
// changing the logo an existing bookmark may need to be deleted
// and re-added to pick up the new icon. Responses therefore use
// no-cache + ETag so a fresh fetch always revalidates.

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/liuziyi16/leopanel/internal/webui"
)

// brandingIconMeta records which logo the uploaded PNG was rendered
// from; a mismatch means the logo changed and the PNG is stale.
type brandingIconMeta struct {
	Logo  string `json:"logo"`
	Style string `json:"style"`
}

func (s *Server) brandingIconDir() string {
	return filepath.Join(s.st.DataDir(), "icons", "branding")
}

// customIconPNG returns the browser-rendered PNG for the current
// logo, or nil when there is no custom logo / no matching upload.
func (s *Server) customIconPNG() []byte {
	icon, style := s.siteLogo()
	if icon == "" {
		return nil
	}
	dir := s.brandingIconDir()
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return nil
	}
	var meta brandingIconMeta
	if json.Unmarshal(raw, &meta) != nil || meta.Logo != icon || meta.Style != style {
		return nil
	}
	body, err := os.ReadFile(filepath.Join(dir, "icon-512.png"))
	if err != nil || len(body) == 0 {
		return nil
	}
	return body
}

// handleUploadBrandingIcon accepts the browser-rendered 512px PNG
// for the current logo (multipart-free raw body, logo in query so a
// render that raced a settings change is rejected, not stored).
func (s *Server) handleUploadBrandingIcon(w http.ResponseWriter, r *http.Request) {
	icon, style := s.siteLogo()
	if icon == "" {
		writeError(w, http.StatusBadRequest, "未设置自定义 Logo")
		return
	}
	if r.URL.Query().Get("logo") != icon || r.URL.Query().Get("style") != style {
		writeError(w, http.StatusConflict, "logo_changed")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, (2<<20)+1))
	if err != nil || len(body) == 0 {
		writeError(w, http.StatusBadRequest, "图标数据为空")
		return
	}
	if len(body) > 2<<20 {
		writeError(w, http.StatusBadRequest, "图标数据过大（上限 2MB）")
		return
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(body))
	if err != nil || cfg.Width != 512 || cfg.Height != 512 {
		writeError(w, http.StatusBadRequest, "图标必须是 512x512 PNG")
		return
	}
	dir := s.brandingIconDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "保存图标失败")
		return
	}
	if err := writeFileAtomic(filepath.Join(dir, "icon-512.png"), body); err != nil {
		writeError(w, http.StatusInternalServerError, "保存图标失败")
		return
	}
	meta, _ := json.Marshal(brandingIconMeta{Logo: icon, Style: style})
	if err := writeFileAtomic(filepath.Join(dir, "meta.json"), meta); err != nil {
		writeError(w, http.StatusInternalServerError, "保存图标失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// serveIconBytes writes an icon response with revalidation headers.
func serveIconBytes(w http.ResponseWriter, r *http.Request, body []byte, contentType string) {
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("ETag", etag)
	h.Set("Cache-Control", "public, no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

// icoWrapPNG wraps a PNG in an ICO container (0 width/height byte
// means 256+; modern browsers accept the PNG-compressed entry).
func icoWrapPNG(pngBytes []byte) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	buf.WriteByte(0)
	buf.WriteByte(0)
	buf.WriteByte(0)
	buf.WriteByte(0)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(32))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(pngBytes)))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(6+16))
	buf.Write(pngBytes)
	return buf.Bytes()
}

// handleBrandingIconPNG serves every PNG icon path (apple-touch,
// favicon.png, manifest 192/512): custom rendered logo when
// available, built-in paw otherwise. The stored 512px rendering is
// served for all sizes; clients scale it down.
func (s *Server) handleBrandingIconPNG(w http.ResponseWriter, r *http.Request) {
	if body := s.customIconPNG(); body != nil {
		serveIconBytes(w, r, body, "image/png")
		return
	}
	size := 192
	switch {
	case strings.Contains(r.URL.Path, "apple-touch-icon"):
		size = 180
	case strings.Contains(r.URL.Path, "512"):
		size = 512
	}
	serveIconBytes(w, r, webui.PawIconPNG(size), "image/png")
}

// handleBrandingIconICO serves /favicon.ico following the logo.
func (s *Server) handleBrandingIconICO(w http.ResponseWriter, r *http.Request) {
	if body := s.customIconPNG(); body != nil {
		serveIconBytes(w, r, icoWrapPNG(body), "image/x-icon")
		return
	}
	serveIconBytes(w, r, webui.PawICO(), "image/x-icon")
}
