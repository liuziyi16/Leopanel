package api

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Uploaded card icons: user-supplied images stored content-addressed
// under DataDir/icons/uploads/<sha256>.<ext>, so the same upload always
// maps to the same URL and can be cached immutably. The gallery lists
// previous uploads for reuse in the card editor.

var uploadedIconNameRe = regexp.MustCompile(
	`^[0-9a-f]{64}\.(png|jpg|gif|webp|ico|svg)$`)

// iconContentTypeByExt is the serve-side allowlist (mirrors upload).
var iconContentTypeByExt = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".ico":  "image/x-icon",
	".svg":  "image/svg+xml",
}

func (s *Server) cardIconUploadsDir() string {
	return filepath.Join(s.st.DataDir(), "icons", "uploads")
}

// handleUploadCardIcon: POST /api/card-icon/upload (multipart, field
// "file", ≤1MB). Type is decided by magic bytes (sniffImageType), not
// the client-supplied name/type; non-images are rejected.
func (s *Server) handleUploadCardIcon(w http.ResponseWriter, r *http.Request) {
	// Cap the whole body a little above the file limit for multipart
	// framing; the file itself is checked exactly below.
	r.Body = http.MaxBytesReader(w, r.Body, maxIconBytes+(64<<10))
	defer func() {
		if r.MultipartForm != nil {
			r.MultipartForm.RemoveAll()
		}
	}()
	if err := r.ParseMultipartForm(maxIconBytes); err != nil {
		writeError(w, http.StatusBadRequest, "上传解析失败（文件需 ≤1MB）")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "缺少 file 字段")
		return
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, maxIconBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "读取上传文件失败")
		return
	}
	if len(body) == 0 {
		writeError(w, http.StatusBadRequest, "文件为空")
		return
	}
	if int64(len(body)) > maxIconBytes {
		writeError(w, http.StatusBadRequest, "图标文件需 ≤1MB")
		return
	}
	ct := sniffImageType(body)
	ext := imageExt(ct)
	if ct == "" || ext == "" {
		writeError(w, http.StatusBadRequest, "只支持 png / jpg / gif / webp / ico / svg 图片")
		return
	}
	if _, ok := iconContentTypeByExt[ext]; !ok { // e.g. bmp sniffed but not allowed
		writeError(w, http.StatusBadRequest, "只支持 png / jpg / gif / webp / ico / svg 图片")
		return
	}
	sum := sha256.Sum256(body)
	name := hex.EncodeToString(sum[:]) + ext
	if err := writeFileAtomic(filepath.Join(s.cardIconUploadsDir(), name), body); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	s.pruneUploadedIcons(name)
	writeJSON(w, http.StatusOK, map[string]string{
		"iconUrl": "/api/card-icon/" + name,
		"name":    name,
	})
}

type cardIconEntry struct {
	URL  string `json:"url"`
	Name string `json:"name"`
}

// handleListCardIcons: GET /api/card-icons → {icons:[{url,name}]},
// newest upload first.
func (s *Server) handleListCardIcons(w http.ResponseWriter, r *http.Request) {
	entries, err := os.ReadDir(s.cardIconUploadsDir())
	icons := []cardIconEntry{}
	if err == nil {
		type timed struct {
			entry cardIconEntry
			mtime int64
		}
		var list []timed
		for _, e := range entries {
			if e.IsDir() || !uploadedIconNameRe.MatchString(e.Name()) {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			list = append(list, timed{
				entry: cardIconEntry{URL: "/api/card-icon/" + e.Name(), Name: e.Name()},
				mtime: info.ModTime().UnixNano(),
			})
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].mtime != list[j].mtime {
				return list[i].mtime > list[j].mtime
			}
			return list[i].entry.Name < list[j].entry.Name
		})
		for _, t := range list {
			icons = append(icons, t.entry)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"icons": icons})
}

// handleServeCardIcon: GET /api/card-icon/{name}. Name must be a bare
// content-addressed filename we generated — anything else (including
// traversal attempts) is a 404.
func (s *Server) handleServeCardIcon(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name != filepath.Base(name) || !uploadedIconNameRe.MatchString(name) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	ct := iconContentTypeByExt[strings.ToLower(filepath.Ext(name))]
	body, err := os.ReadFile(filepath.Join(s.cardIconUploadsDir(), name))
	if err != nil || len(body) == 0 {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	etag := `"` + strings.TrimSuffix(name, filepath.Ext(name)) + `"`
	w.Header().Set("Content-Type", ct)
	w.Header().Set("ETag", etag)
	// Content-addressed: bytes for a name never change.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if ct == "image/svg+xml" {
		// Uploaded SVG must never run script in the panel origin.
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	}
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
