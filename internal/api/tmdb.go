package api

import (
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/liuziyi16/leopanel/internal/services"
)

// TMDB config for the media-recommendations widget + Emby poster proxy.
//
// The TMDB key follows the magpie/weather pattern: AES-GCM encrypted in
// the settings KV (tmdbKeyEnc), never echoed (hasKey only), blank on
// save = keep, explicit clear removes it. The widget engine receives
// the decrypted key through a Deps callback (see widgets.go wiring).

const setTMDBKeyEnc = "tmdbKeyEnc"

// tmdbKey decrypts the stored TMDB credential. "" + nil = not
// configured; an error means configured-but-unreadable (master key
// changed / unset) and is surfaced on the card.
func (s *Server) tmdbKey() (string, error) {
	enc, _ := s.st.Setting(setTMDBKeyEnc)
	if enc == "" {
		return "", nil
	}
	if s.box == nil {
		return "", fmt.Errorf("未设置主密钥，无法解密 TMDB API Key")
	}
	plain, err := s.box.Decrypt(enc)
	if err != nil {
		log.Printf("media: tmdb key decrypt failed: %v", err)
		return "", fmt.Errorf("TMDB API Key 解密失败（主密钥可能已变更），请重新填写")
	}
	return plain, nil
}

func (s *Server) handleGetTMDBConfig(w http.ResponseWriter, r *http.Request) {
	enc, _ := s.st.Setting(setTMDBKeyEnc)
	writeJSON(w, http.StatusOK, map[string]any{"hasKey": enc != ""})
}

func (s *Server) handlePutTMDBConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key   string `json:"key"`
		Clear bool   `json:"clear"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Key = strings.TrimSpace(req.Key)
	if req.Clear {
		if err := s.st.SetSetting(setTMDBKeyEnc, ""); err != nil {
			storeError(w, err)
			return
		}
		s.handleGetTMDBConfig(w, r)
		return
	}
	if req.Key == "" {
		// Blank = keep existing.
		s.handleGetTMDBConfig(w, r)
		return
	}
	if len(req.Key) > 4096 || strings.ContainsAny(req.Key, " \t\r\n") {
		writeError(w, http.StatusBadRequest, "TMDB API Key 格式不合法")
		return
	}
	if s.box == nil {
		writeError(w, http.StatusBadRequest, "master_key_not_set")
		return
	}
	enc, err := s.box.Encrypt(req.Key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	if err := s.st.SetSetting(setTMDBKeyEnc, enc); err != nil {
		storeError(w, err)
		return
	}
	s.handleGetTMDBConfig(w, r)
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
