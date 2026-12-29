package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
)

// Notification center extras: per-category/source mute （免打扰）,
// pinning, manual test send from the console, monthly archive
// operations, and the on-disk image cache.

// --- mute ---

type setNotificationMuteRequest struct {
	Kind  string `json:"kind"` // category | source
	Value string `json:"value"`
	Muted bool   `json:"muted"`
}

func (s *Server) setNotificationMute(req setNotificationMuteRequest) ([]store.NotificationMute, error) {
	value := strings.TrimSpace(req.Value)
	switch req.Kind {
	case "category":
		if !notifyCategories[value] {
			return nil, errors.New("category 无效")
		}
	case "source":
		if value == "" || len([]rune(value)) > 50 {
			return nil, errors.New("source 无效（1–50 字）")
		}
	default:
		return nil, errors.New("kind 只能是 category / source")
	}
	if err := s.st.SetNotificationMute(req.Kind, value, req.Muted); err != nil {
		return nil, err
	}
	return s.st.ListNotificationMutes()
}

func (s *Server) handleSetNotificationMute(w http.ResponseWriter, r *http.Request) {
	var req setNotificationMuteRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	mutes, err := s.setNotificationMute(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mutes": mutes})
}

// --- pin ---

// pinNotificationsRequest: scope "" or "item" is the item pin
// （本条置顶， the historical {ids,pinned} shape, batch allowed);
// scope "category" is the category pin （本类置顶， exactly one id —
// it takes the category slot from the previous holder).
type pinNotificationsRequest struct {
	IDs    []int64 `json:"ids"`
	Pinned bool    `json:"pinned"`
	Scope  string  `json:"scope"`
}

type pinNotificationsResult struct {
	OK       bool              `json:"ok"`
	Count    int               `json:"count"`
	Scope    string            `json:"scope"`    // item | category
	Replaced *notificationView `json:"replaced"` // previous category holder displaced, else null
}

func (s *Server) pinNotifications(req pinNotificationsRequest) (pinNotificationsResult, error) {
	scope := strings.TrimSpace(req.Scope)
	if scope == "" {
		scope = "item"
	}
	if scope != "item" && scope != "category" {
		return pinNotificationsResult{}, errors.New("scope 只能是 item（本条置顶）/ category（本类置顶）")
	}
	if !validIDs(req.IDs) || len(req.IDs) == 0 {
		return pinNotificationsResult{}, errors.New("ids 无效（1–1000 个）")
	}
	if scope == "category" {
		if len(req.IDs) != 1 {
			return pinNotificationsResult{}, errors.New("本类置顶一次只能选一条")
		}
		n, replaced, err := s.st.SetCategoryPin(req.IDs[0], req.Pinned)
		if err != nil {
			return pinNotificationsResult{}, err
		}
		out := pinNotificationsResult{OK: true, Count: n, Scope: scope}
		if replaced != nil {
			v := viewNotification(*replaced)
			out.Replaced = &v
		}
		return out, nil
	}
	n, err := s.st.PinNotifications(req.IDs, req.Pinned)
	if err != nil {
		return pinNotificationsResult{}, err
	}
	return pinNotificationsResult{OK: true, Count: n, Scope: scope}, nil
}

func (s *Server) handlePinNotifications(w http.ResponseWriter, r *http.Request) {
	var req pinNotificationsRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	out, err := s.pinNotifications(req)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			storeError(w, err)
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePinNotification(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req pinNotificationsRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.IDs = []int64{id}
	out, err := s.pinNotifications(req)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			storeError(w, err)
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// --- manual test send (console form) ---

type manualNotificationRequest struct {
	sendNotificationRequest
	Category string `json:"category"` // any category; session-only endpoint
}

// handleManualNotification backs the console "手动发测试通知" form.
// Unlike the external send endpoint it may pick any category, so it
// is session-only: API tokens (including write) cannot forge
// panel-generated categories.
func (s *Server) handleManualNotification(w http.ResponseWriter, r *http.Request) {
	if p, ok := principalOf(r); ok && p.viaToken {
		writeError(w, http.StatusForbidden, "手动发送只能在面板登录后操作")
		return
	}
	var req manualNotificationRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	category := strings.TrimSpace(req.Category)
	if category == "" {
		category = "system"
	}
	if !notifyCategories[category] {
		writeError(w, http.StatusBadRequest, "category 无效")
		return
	}
	// Reuse the external validation path, then re-home the category:
	// sendNotification forces external, so validate here and insert
	// directly with the same field rules.
	source := strings.TrimSpace(req.Source)
	if source == "" {
		source = "手动发送"
	}
	title := strings.TrimSpace(req.Title)
	if title == "" || len([]rune(title)) > 200 {
		writeError(w, http.StatusBadRequest, "title 不能为空且最多 200 字")
		return
	}
	if len([]rune(source)) > 50 {
		writeError(w, http.StatusBadRequest, "source 最多 50 字")
		return
	}
	body := strings.TrimSpace(req.Body)
	if len([]rune(body)) > 4000 {
		writeError(w, http.StatusBadRequest, "body 最多 4000 字")
		return
	}
	level := strings.TrimSpace(req.Level)
	if level == "" {
		level = "info"
	}
	if !notifyLevels[level] {
		writeError(w, http.StatusBadRequest, "level 只能是 info / warn / danger")
		return
	}
	imageURL := strings.TrimSpace(req.ImageURL)
	if imageURL != "" {
		if err := validateNotificationURL(imageURL); err != nil {
			writeError(w, http.StatusBadRequest, "imageUrl "+err.Error())
			return
		}
	}
	link := strings.TrimSpace(req.Link)
	if link != "" {
		if err := validateNotificationURL(link); err != nil {
			writeError(w, http.StatusBadRequest, "link "+err.Error())
			return
		}
	}
	n, _, err := s.st.CreateNotification(store.Notification{
		Category: category, Source: source, Title: title, Body: body,
		ImageURL: imageURL, Link: link, Level: level,
	})
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "notification": viewNotification(n),
	})
}

// --- archive operations ---

func (s *Server) handleArchiveReadNotifications(w http.ResponseWriter, r *http.Request) {
	n, err := s.st.ArchiveReadNotifications()
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": n})
}

func (s *Server) handleDeleteArchiveMonth(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Month string `json:"month"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if _, err := time.Parse("2006-01", req.Month); err != nil {
		writeError(w, http.StatusBadRequest, "month 格式应为 YYYY-MM")
		return
	}
	n, urls, err := s.st.DeleteArchivedMonth(req.Month)
	if err != nil {
		storeError(w, err)
		return
	}
	s.cleanupNotificationImages(urls)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": n})
}

// --- image disk cache ---

// Notification images are cached on disk under
// data/notification-images, content-addressed by sha256 so the same
// image from different URLs is stored once. The origin going away
// no longer blanks the picture. Total size is capped with LRU
// eviction by last use; deleting the last notification referencing
// a URL drops its cache entry (and the file when unshared).
const notifyImageCacheCap = 200 << 20 // 200MB

func (s *Server) notificationImageDir() string {
	return filepath.Join(s.st.DataDir(), "notification-images")
}

func notificationURLHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// notificationImageBytes serves from the disk cache when present,
// otherwise fetches (same SSRF/redirect/size/sniff rules as before),
// stores, and returns. Cache failures degrade to plain proxying.
func (s *Server) notificationImageBytes(ctx context.Context, rawURL string) ([]byte, string, error) {
	urlHash := notificationURLHash(rawURL)
	if entry, ok, err := s.st.GetNotificationImageCache(urlHash); err == nil && ok {
		if body, rerr := os.ReadFile(filepath.Join(s.notificationImageDir(), entry.FileName)); rerr == nil && len(body) > 0 {
			s.st.TouchNotificationImageCache(urlHash)
			return body, http.DetectContentType(body), nil
		}
		// Index without file (manual cleanup, disk issue): drop and refetch.
		s.st.DeleteNotificationImageCache(urlHash)
	}
	body, ct, err := fetchNotificationImage(ctx, rawURL)
	if err != nil {
		return nil, "", err
	}
	s.storeNotificationImage(urlHash, body)
	return body, ct, nil
}

func fetchNotificationImage(ctx context.Context, rawURL string) ([]byte, string, error) {
	if err := validateNotificationURL(rawURL); err != nil {
		return nil, "", fmt.Errorf("图片地址不合法")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", errors.New("图片拉取失败")
	}
	req.Header.Set("User-Agent", "Leopanel/1.0")
	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			return validateNotificationURL(req.URL.String())
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", errors.New("图片拉取失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", errors.New("图片拉取失败")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, notifyImageMax+1))
	if err != nil || len(body) > notifyImageMax {
		return nil, "", errors.New("图片过大或拉取失败")
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "image/") {
		ct = http.DetectContentType(body)
	}
	if !strings.HasPrefix(ct, "image/") {
		return nil, "", errors.New("目标不是图片")
	}
	return body, ct, nil
}

func (s *Server) storeNotificationImage(urlHash string, body []byte) {
	sum := sha256.Sum256(body)
	fileName := hex.EncodeToString(sum[:])
	dir := s.notificationImageDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	path := filepath.Join(dir, fileName)
	if _, err := os.Stat(path); err != nil {
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, body, 0o644); err != nil {
			return
		}
		if err := os.Rename(tmp, path); err != nil {
			os.Remove(tmp)
			return
		}
	}
	s.st.PutNotificationImageCache(store.NotificationImageCacheEntry{
		URLHash: urlHash, FileName: fileName, Size: int64(len(body)),
		LastUsedAt: time.Now().UTC().Format(time.RFC3339),
	})
	s.pruneNotificationImageCache()
}

// pruneNotificationImageCache evicts least-recently-used entries
// until the indexed total fits the cap. Shared content files are
// counted once and removed only with their last index entry.
func (s *Server) pruneNotificationImageCache() {
	entries, err := s.st.ListNotificationImageCache() // LRU first
	if err != nil {
		return
	}
	fileSize := map[string]int64{}
	for _, e := range entries {
		fileSize[e.FileName] = e.Size
	}
	var total int64
	for _, size := range fileSize {
		total += size
	}
	for _, e := range entries {
		if total <= notifyImageCacheCap {
			break
		}
		s.st.DeleteNotificationImageCache(e.URLHash)
		if referenced, err := s.st.NotificationImageCacheFileReferenced(e.FileName); err == nil && !referenced {
			os.Remove(filepath.Join(s.notificationImageDir(), e.FileName))
			total -= fileSize[e.FileName]
		}
	}
}

// cleanupNotificationImages drops cache entries for image URLs no
// remaining notification references.
func (s *Server) cleanupNotificationImages(urls []string) {
	seen := map[string]bool{}
	for _, raw := range urls {
		if raw == "" || seen[raw] {
			continue
		}
		seen[raw] = true
		if referenced, err := s.st.NotificationImageURLReferenced(raw); err != nil || referenced {
			continue
		}
		urlHash := notificationURLHash(raw)
		entry, ok, err := s.st.GetNotificationImageCache(urlHash)
		if err != nil || !ok {
			continue
		}
		s.st.DeleteNotificationImageCache(urlHash)
		if referenced, err := s.st.NotificationImageCacheFileReferenced(entry.FileName); err == nil && !referenced {
			os.Remove(filepath.Join(s.notificationImageDir(), entry.FileName))
		}
	}
}
