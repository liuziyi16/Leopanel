package api

import (
	"context"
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
	usage, _ := s.magpieUsage(r.Context())
	writeJSON(w, http.StatusOK, usage)
}

// magpieUsage is the single source for magpie usage: console tab and
// home widget both resolve through here (same 5-min cache, same
// upstream fetch), so their numbers can never diverge. configured
// reports whether a magpie address is set at all.
func (s *Server) magpieUsage(ctx context.Context) (services.MagpieUsage, bool) {
	empty := func(msg string) services.MagpieUsage {
		return services.MagpieUsage{
			OK: false, Error: msg,
			FetchedAt: time.Now().UTC().Format(time.RFC3339),
			Usage:     map[string]json.RawMessage{},
			Quotas:    json.RawMessage("[]"),
		}
	}
	url := s.settingOr(setMagpieURL, "")
	if url == "" {
		return empty("未配置 magpie 地址"), false
	}
	key := ""
	if enc, _ := s.st.Setting(setMagpieKeyEnc); enc != "" {
		if s.box == nil {
			return empty("未设置主密钥，无法解密 magpie Gateway Key"), true
		}
		plain, err := s.box.Decrypt(enc)
		if err != nil {
			log.Printf("magpie: key decrypt failed: %v", err)
			return empty("magpie Gateway Key 解密失败（主密钥可能已变更），请重新填写"), true
		}
		key = plain
	}
	sum := sha256.Sum256([]byte(url + "|" + key))
	cacheKey := hex.EncodeToString(sum[:8])
	for {
		// Negative results are cached briefly too: a down magpie
		// must not be re-fetched (5 upstream calls) on every poll.
		if cached, ok := magpieCache.Get(cacheKey); ok {
			return cached, true
		}
		flight, leader := joinServiceFlight("magpie|" + cacheKey)
		if !leader {
			select {
			case <-flight:
				continue
			case <-ctx.Done():
				return empty("请求已取消"), true
			}
		}
		usage := services.FetchMagpie(ctx, url, key)
		if ctx.Err() == nil {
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
		return usage, true
	}
}

// magpieWidgetData adapts magpieUsage to the widget payload shape.
// On upstream failure it falls back to the persisted snapshot marked
// stale, instead of blanking the card.
func (s *Server) magpieWidgetData(ctx context.Context) (any, error) {
	usage, configured := s.magpieUsage(ctx)
	if !configured {
		return map[string]any{"configured": false, "fetchedAt": "",
			"stale": false, "entries": map[string]any{},
			"note": "用量详情见控制台用量 tab"}, nil
	}
	if !usage.OK {
		if cache, err := s.st.WidgetMagpieCache(); err == nil && cache.Configured {
			return map[string]any{"configured": true,
				"fetchedAt": cache.FetchedAt, "stale": true,
				"entries": cache.Entries,
				"note":    "用量详情见控制台用量 tab"}, nil
		}
	}
	return map[string]any{
		"configured": true, "fetchedAt": usage.FetchedAt, "stale": false,
		"entries": map[string]any{
			"usage": map[string]any{"value": usage, "fetchedAt": usage.FetchedAt},
		},
		"note": "用量详情见控制台用量 tab",
	}, nil
}
