package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/liuziyi16/leopanel/internal/services"
)

// magpie usage proxy: config in settings KV (URL plain, Gateway Key
// AES-GCM encrypted, never echoed), usage cached 5 minutes server-side.
const (
	setMagpieURL    = "magpieUrl"
	setMagpieKeyEnc = "magpieKeyEnc"
)

var magpieCache = services.NewCache[services.MagpieUsage](5 * time.Minute)

func (s *Server) handleGetMagpieConfig(w http.ResponseWriter, r *http.Request) {
	keyEnc, _ := s.st.Setting(setMagpieKeyEnc)
	writeJSON(w, http.StatusOK, map[string]any{
		"url":    s.settingOr(setMagpieURL, ""),
		"hasKey": keyEnc != "",
	})
}

func (s *Server) handlePutMagpieConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
		Key string `json:"key"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	req.URL = strings.TrimSpace(req.URL)
	req.Key = strings.TrimSpace(req.Key)
	if req.Key != "" && s.box == nil {
		writeError(w, http.StatusBadRequest, "master_key_not_set")
		return
	}
	if req.URL != "" {
		normalized, err := services.ValidateBaseURL(req.URL)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		req.URL = normalized
	}
	storedURL := s.settingOr(setMagpieURL, "")
	if err := s.st.SetSetting(setMagpieURL, req.URL); err != nil {
		storeError(w, err)
		return
	}
	if req.URL == "" || (req.Key == "" && !sameOrigin(storedURL, req.URL)) {
		// Clearing the URL clears the stored key with it. So does
		// moving to a different origin with a blank key field: the
		// stored Gateway Key is bound to the stored origin and must
		// not be sent to the new host (hasKey=false in the response;
		// re-enter the key against the new address). Same-origin
		// edits with a blank key keep it, as before.
		if err := s.st.SetSetting(setMagpieKeyEnc, ""); err != nil {
			storeError(w, err)
			return
		}
	} else if req.Key != "" { // blank key = keep existing (same origin)
		enc, err := s.box.Encrypt(req.Key)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		if err := s.st.SetSetting(setMagpieKeyEnc, enc); err != nil {
			storeError(w, err)
			return
		}
	}
	magpieCache.Clear()
	s.handleGetMagpieConfig(w, r)
}

func (s *Server) handleMagpieUsage(w http.ResponseWriter, r *http.Request) {
	url := s.settingOr(setMagpieURL, "")
	if url == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "error": "未配置 magpie 地址",
			"fetchedAt": time.Now().UTC().Format(time.RFC3339),
			"usage":     map[string]any{}, "quotas": []any{},
		})
		return
	}
	key := ""
	if enc, _ := s.st.Setting(setMagpieKeyEnc); enc != "" {
		if s.box == nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": false, "error": "未设置主密钥，无法解密 magpie Gateway Key",
				"fetchedAt": time.Now().UTC().Format(time.RFC3339),
				"usage":     map[string]any{}, "quotas": []any{},
			})
			return
		}
		plain, err := s.box.Decrypt(enc)
		if err != nil {
			log.Printf("magpie: key decrypt failed: %v", err)
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": false, "error": "magpie Gateway Key 解密失败（主密钥可能已变更），请重新填写",
				"fetchedAt": time.Now().UTC().Format(time.RFC3339),
				"usage":     map[string]any{}, "quotas": []any{},
			})
			return
		}
		key = plain
	}
	sum := sha256.Sum256([]byte(url + "|" + key))
	cacheKey := hex.EncodeToString(sum[:8])
	for {
		// Negative results are cached briefly too: a down magpie
		// must not be re-fetched (5 upstream calls) on every poll.
		if cached, ok := magpieCache.Get(cacheKey); ok {
			writeJSON(w, http.StatusOK, cached)
			return
		}
		flight, leader := joinServiceFlight("magpie|" + cacheKey)
		if !leader {
			select {
			case <-flight:
				continue
			case <-r.Context().Done():
				return
			}
		}
		usage := services.FetchMagpie(r.Context(), url, key)
		if r.Context().Err() == nil {
			if usage.OK {
				magpieCache.Set(cacheKey, usage)
				// Persist a snapshot for the magpie-usage home widget.
				if raw, err := json.Marshal(usage); err == nil {
					_ = s.st.SaveMagpieCache("usage", string(raw), usage.FetchedAt)
				}
			} else {
				magpieCache.SetWithTTL(cacheKey, usage, 30*time.Second)
			}
		}
		finishServiceFlight("magpie|"+cacheKey, flight)
		writeJSON(w, http.StatusOK, usage)
		return
	}
}
