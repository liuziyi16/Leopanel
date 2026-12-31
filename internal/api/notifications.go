package api

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
)

// Notification center: panel-generated reminders (important dates,
// GitHub releases, expiring certs — formerly the homepage AlertsBar
// chips) and messages pushed by LAN services land in one inbox with
// read/delete/batch operations. Generation is idempotent via
// dedupe keys, so syncing on every summary poll never re-posts the
// same event; a state change (new tag, next occurrence, renewed
// cert) is a new key and therefore a new notification.
//
// Retention: read rows move to the monthly archive after 30 days or
// beyond the newest 1000 read inbox rows (archive capped at 5000,
// oldest deleted); unread rows are never auto-archived or deleted.
// Muted categories/sources are stored and listable but never count
// toward unread badges or the homepage entry. danger auto-pins
// (item pin). Two pin kinds: item pin （本条置顶） sticks to one row;
// category pin （本类置顶） keeps one current row per category and a
// newer non-muted row of that category replaces it automatically.
// Either pin keeps the row on the homepage entry read or unread and
// exempts it from automatic archiving until manually unpinned.

const (
	notifyReadMaxAge = 30 * 24 * time.Hour
	notifyReadCap    = 1000
	notifyArchiveCap = 5000
	// External send rate limit per source name.
	notifySendPerHour = 60
	notifyImageMax    = 5 << 20
)

var notifyCategories = map[string]bool{
	"important-date": true, "github": true, "cert": true,
	"external": true, "system": true,
}

var notifyLevels = map[string]bool{"info": true, "warn": true, "danger": true}

// notificationView rewrites the stored image URL to the same-origin
// proxy path so the browser never fetches the origin directly
// (unreachable hosts, hotlink protection, mixed content).
type notificationView struct {
	store.Notification
}

func viewNotification(n store.Notification) notificationView {
	if n.ImageURL != "" {
		n.ImageURL = fmt.Sprintf("/api/notifications/%d/image", n.ID)
	}
	return notificationView{n}
}

func viewNotifications(list []store.Notification) []notificationView {
	out := make([]notificationView, 0, len(list))
	for _, n := range list {
		out = append(out, viewNotification(n))
	}
	return out
}

func (s *Server) registerNotificationRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/notifications", s.requireAuth(s.handleListNotifications))
	mux.Handle("GET /api/notifications/summary", s.requireAuth(s.handleNotificationSummary))
	mux.Handle("POST /api/notifications", s.requireAuth(s.handleSendNotification))
	mux.Handle("POST /api/notifications/manual", s.requireAuth(s.handleManualNotification))
	mux.Handle("POST /api/notifications/mutes", s.requireAuth(s.handleSetNotificationMute))
	mux.Handle("POST /api/notifications/pin", s.requireAuth(s.handlePinNotifications))
	mux.Handle("POST /api/notifications/{id}/pin", s.requireAuth(s.handlePinNotification))
	mux.Handle("POST /api/notifications/archive", s.requireAuth(s.handleArchiveReadNotifications))
	mux.Handle("POST /api/notifications/archive/delete-month", s.requireAuth(s.handleDeleteArchiveMonth))
	mux.Handle("POST /api/notifications/read", s.requireAuth(s.handleMarkNotificationsRead))
	mux.Handle("POST /api/notifications/unread", s.requireAuth(s.handleMarkNotificationsUnread))
	mux.Handle("POST /api/notifications/delete", s.requireAuth(s.handleDeleteNotifications))
	mux.Handle("POST /api/notifications/{id}/read", s.requireAuth(s.handleMarkNotificationRead))
	mux.Handle("POST /api/notifications/{id}/unread", s.requireAuth(s.handleMarkNotificationUnread))
	mux.Handle("DELETE /api/notifications/{id}", s.requireAuth(s.handleDeleteNotification))
	mux.Handle("GET /api/notifications/{id}/image", s.requireAuth(s.handleNotificationImage))
}

// syncSystemNotifications materializes current alerts as
// notifications. Called before list/summary reads so the inbox is
// always current without a background loop; dedupe keys make repeat
// calls cheap no-ops (text refresh only).
func (s *Server) syncSystemNotifications() error {
	alerts, err := s.alertsOf()
	if err != nil {
		return err
	}
	active := map[string]bool{}
	// Category-pin succession for panel-generated rows: expiry/cert
	// rows materialize days ahead and then only dedupe-refresh, so
	// "new message" for the pin means a row newly entering the
	// window, a material transition (date becomes today, cert
	// escalates to danger), or the holder's event leaving the
	// window. Routine countdown refreshes never move a manually
	// chosen holder. When triggered, the holder becomes the
	// soonest active row (alerts are soonest-first), so a batch of
	// simultaneous arrivals cannot end on the farthest one.
	type pinTrack struct {
		holderID   int64
		holderMute bool
		activeIDs  []int64 // materialization order = soonest first
		triggered  bool
	}
	tracks := map[string]*pinTrack{}
	for _, cat := range []string{"important-date", "github", "cert"} {
		holder, ok, herr := s.st.CategoryPinHolder(cat)
		if herr != nil {
			return herr
		}
		if ok {
			tracks[cat] = &pinTrack{holderID: holder.ID, holderMute: holder.Muted}
		}
	}
	materialize := func(n store.Notification, transition bool) error {
		out, created, err := s.st.CreateNotification(n)
		if err != nil {
			return err
		}
		if tr := tracks[n.Category]; tr != nil {
			tr.activeIDs = append(tr.activeIDs, out.ID)
			if created || transition {
				tr.triggered = true
			}
		}
		return nil
	}
	// transitionOf reports whether the existing row for key is
	// about to escalate to newLevel from a lower one.
	levelRank := map[string]int{"info": 0, "warn": 1, "danger": 2}
	transitionOf := func(key, newLevel string) bool {
		existing, ok, err := s.st.NotificationByDedupeKey(key)
		return err == nil && ok && levelRank[newLevel] > levelRank[existing.Level]
	}
	for _, d := range alerts.ImportantDates {
		title := d.Title
		if who := strings.TrimSpace(d.Who); who != "" && !strings.Contains(title, who) {
			title = fmt.Sprintf("%s（%s）", title, who)
		}
		body := ""
		level := "info"
		switch {
		case d.IsToday:
			body = fmt.Sprintf("%s 就是今天", title)
			level = "warn"
		case d.DaysRemaining != nil && *d.DaysRemaining > 0:
			body = fmt.Sprintf("%s 还有 %d 天", title, *d.DaysRemaining)
		}
		if d.NextDate != nil && *d.NextDate != "" {
			body += "（" + *d.NextDate + "）"
		}
		if d.Tip != "" {
			body += " · " + d.Tip
		}
		next := ""
		if d.NextDate != nil {
			next = *d.NextDate
		}
		key := activeKey(active, fmt.Sprintf("important-date:%d:%s", d.ID, next))
		if err := materialize(store.Notification{
			Category:  "important-date",
			Source:    "重要日期",
			Title:     title,
			Body:      body,
			Level:     level,
			DedupeKey: key,
		}, d.IsToday && transitionOf(key, level)); err != nil {
			return err
		}
	}
	for _, g := range alerts.GithubNew {
		if err := materialize(store.Notification{
			Category:  "github",
			Source:    "GitHub",
			Title:     fmt.Sprintf("%s 发布了 %s", g.FullName, g.LatestTag),
			Body:      "监控仓库有新版本，可在控制台「GitHub 发布」查看详情。",
			Link:      g.LatestURL,
			Level:     "info",
			DedupeKey: activeKey(active, fmt.Sprintf("github:%s:%s", g.FullName, g.LatestTag)),
		}, false); err != nil {
			return err
		}
	}
	for _, c := range alerts.CertExpiring {
		name := c.Label
		if name == "" {
			name = c.Domain
		}
		body := ""
		level := "warn"
		if c.DaysLeft < 0 {
			body = fmt.Sprintf("%s 证书已过期 %d 天", name, -c.DaysLeft)
			level = "danger"
		} else {
			body = fmt.Sprintf("%s 证书还有 %d 天到期", name, c.DaysLeft)
			if c.DaysLeft <= 3 {
				level = "danger"
			}
		}
		key := activeKey(active, fmt.Sprintf("cert:%s:%s", c.Domain, c.NotAfter))
		if err := materialize(store.Notification{
			Category:  "cert",
			Source:    "证书监控",
			Title:     name + " 证书到期提醒",
			Body:      body,
			Level:     level,
			DedupeKey: key,
		}, transitionOf(key, level)); err != nil {
			return err
		}
	}
	if _, err := s.st.ResolveStaleSystemNotifications(active); err != nil {
		return err
	}
	// Correct the category-pin holder after the batch: per-insert
	// succession alone ends on the last inserted row (the farthest
	// date in a simultaneous batch) and never fires on transitions.
	for cat, tr := range tracks {
		if tr.holderMute || len(tr.activeIDs) == 0 {
			continue
		}
		holderActive := false
		for _, id := range tr.activeIDs {
			if id == tr.holderID {
				holderActive = true
			}
		}
		if !tr.triggered && holderActive {
			continue // routine refresh: manual holder stays
		}
		target := tr.activeIDs[0] // soonest for important-date/cert
		if cat == "github" {
			if tr.triggered {
				continue // insert succession already picked the newest release
			}
			target = tr.activeIDs[len(tr.activeIDs)-1]
		}
		if current, ok, herr := s.st.CategoryPinHolder(cat); herr != nil {
			return herr
		} else if ok && current.ID == target {
			continue
		}
		if _, _, err := s.st.SetCategoryPin(target, true); err != nil {
			return err
		}
	}
	_, deletedURLs, err := s.st.ArchiveNotifications(notifyReadMaxAge, notifyReadCap, notifyArchiveCap)
	if err == nil && len(deletedURLs) > 0 {
		s.cleanupNotificationImages(deletedURLs)
	}
	return err
}

type notificationListView struct {
	Items         []notificationView                `json:"items"`
	Total         int                               `json:"total"`
	UnreadTotal   int                               `json:"unreadTotal"` // unread, muted excluded
	PinnedTotal   int                               `json:"pinnedTotal"` // homepage-visible pinned (muted excluded), same definition as summary
	Categories    []store.NotificationCategoryCount `json:"categories"`
	Sources       []store.NotificationSourceCount   `json:"sources"`
	Mutes         []store.NotificationMute          `json:"mutes"`
	ArchiveMonths []store.NotificationArchiveMonth  `json:"archiveMonths"`
}

func (s *Server) listNotifications(f store.NotificationFilter) (notificationListView, error) {
	if err := s.syncSystemNotifications(); err != nil {
		return notificationListView{}, err
	}
	items, total, err := s.st.ListNotifications(f)
	if err != nil {
		return notificationListView{}, err
	}
	cats, sources, unread, err := s.st.NotificationCounts()
	if err != nil {
		return notificationListView{}, err
	}
	mutes, err := s.st.ListNotificationMutes()
	if err != nil {
		return notificationListView{}, err
	}
	months, err := s.st.NotificationArchiveMonths()
	if err != nil {
		return notificationListView{}, err
	}
	pinnedTotal, err := s.st.NotificationPinnedCount(true)
	if err != nil {
		return notificationListView{}, err
	}
	return notificationListView{
		Items: viewNotifications(items), Total: total,
		UnreadTotal: unread, PinnedTotal: pinnedTotal,
		Categories: cats, Sources: sources,
		Mutes: mutes, ArchiveMonths: months,
	}, nil
}

func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	view, err := s.listNotifications(store.NotificationFilter{
		Category:   q.Get("category"),
		Source:     q.Get("source"),
		UnreadOnly: q.Get("unread") == "1",
		Archived:   q.Get("archived") == "1",
		Month:      q.Get("month"),
		PinnedOnly: q.Get("pinned") == "1",
		Query:      q.Get("q"),
		Limit:      limit,
		Offset:     offset,
	})
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// notificationSummaryView is the single source for the homepage
// entry and the MCP summary tool. Pinned rows (item or category pin,
// read or unread, muted excluded) always surface, capped at
// summaryPinnedCap lines with PinnedMore counting the rest; Latest
// is the newest unread non-pinned rows so nothing is listed twice.
// UnreadTotal never counts read pinned rows.
const summaryPinnedCap = 5

type notificationSummaryView struct {
	UnreadTotal int                               `json:"unreadTotal"`
	PinnedTotal int                               `json:"pinnedTotal"`
	PinnedMore  int                               `json:"pinnedMore"` // pinned beyond the cap
	Categories  []store.NotificationCategoryCount `json:"categories"`
	Pinned      []notificationView                `json:"pinned"`
	Latest      []notificationView                `json:"latest"` // newest unread non-pinned, up to 3
}

func (s *Server) notificationSummary() (notificationSummaryView, error) {
	if err := s.syncSystemNotifications(); err != nil {
		return notificationSummaryView{}, err
	}
	pinned, pinnedTotal, err := s.st.ListNotifications(store.NotificationFilter{
		PinnedOnly: true, ExcludeMuted: true, Limit: summaryPinnedCap,
	})
	if err != nil {
		return notificationSummaryView{}, err
	}
	latest, _, err := s.st.ListNotifications(store.NotificationFilter{
		UnreadOnly: true, ExcludeMuted: true, ExcludePinned: true, Limit: 3,
	})
	if err != nil {
		return notificationSummaryView{}, err
	}
	cats, _, unread, err := s.st.NotificationCounts()
	if err != nil {
		return notificationSummaryView{}, err
	}
	more := pinnedTotal - len(pinned)
	if more < 0 {
		more = 0
	}
	return notificationSummaryView{
		UnreadTotal: unread, PinnedTotal: pinnedTotal, PinnedMore: more,
		Categories: cats,
		Pinned:     viewNotifications(pinned),
		Latest:     viewNotifications(latest),
	}, nil
}

func (s *Server) handleNotificationSummary(w http.ResponseWriter, r *http.Request) {
	view, err := s.notificationSummary()
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// --- external send ---

type sendNotificationRequest struct {
	Source    string `json:"source"`    // service name, shown as the origin
	Title     string `json:"title"`     // required
	Body      string `json:"body"`      // optional text
	ImageURL  string `json:"imageUrl"`  // optional http(s) image
	Link      string `json:"link"`      // optional http(s) target
	Level     string `json:"level"`     // info|warn|danger, default info
	DedupeKey string `json:"dedupeKey"` // optional; same key never re-posts
}

// validateNotificationURL accepts http/https URLs without embedded
// credentials. Private LAN hosts are allowed (the sender is a LAN
// service and its images usually live there too); loopback and
// link-local/metadata addresses are not.
func validateNotificationURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("必须是 http/https 地址")
	}
	if u.User != nil {
		return errors.New("地址不能带用户名密码")
	}
	if hostBlockedForNotify(u.Hostname()) {
		return errors.New("地址指向本机或链路本地，拒绝")
	}
	return nil
}

func hostBlockedForNotify(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsLinkLocalUnicast() ||
			ip.IsLinkLocalMulticast() || ip.IsUnspecified()
	}
	return false
}

// sendNotification validates and stores one external message.
// Shared by REST and MCP. Category is forced to external: callers
// cannot forge panel-generated categories.
func (s *Server) sendNotification(req sendNotificationRequest) (notificationView, bool, error) {
	source := strings.TrimSpace(req.Source)
	if source == "" {
		source = "外部服务"
	}
	if len([]rune(source)) > 50 {
		return notificationView{}, false, errors.New("source 最多 50 字")
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return notificationView{}, false, errors.New("title 不能为空")
	}
	if len([]rune(title)) > 200 {
		return notificationView{}, false, errors.New("title 最多 200 字")
	}
	body := strings.TrimSpace(req.Body)
	if len([]rune(body)) > 4000 {
		return notificationView{}, false, errors.New("body 最多 4000 字")
	}
	level := strings.TrimSpace(req.Level)
	if level == "" {
		level = "info"
	}
	if !notifyLevels[level] {
		return notificationView{}, false, errors.New("level 只能是 info / warn / danger")
	}
	imageURL := strings.TrimSpace(req.ImageURL)
	if imageURL != "" {
		if err := validateNotificationURL(imageURL); err != nil {
			return notificationView{}, false, fmt.Errorf("imageUrl %w", err)
		}
	}
	link := strings.TrimSpace(req.Link)
	if link != "" {
		if err := validateNotificationURL(link); err != nil {
			return notificationView{}, false, fmt.Errorf("link %w", err)
		}
	}
	dedupe := strings.TrimSpace(req.DedupeKey)
	if len(dedupe) > 200 {
		return notificationView{}, false, errors.New("dedupeKey 最长 200 字符")
	}
	if dedupe != "" {
		// Namespace external keys so a service cannot collide with
		// panel-generated dedupe keys.
		dedupe = "external:" + source + ":" + dedupe
	}
	recent, err := s.st.CountRecentNotificationsBySource(source, s.now().Add(-time.Hour))
	if err != nil {
		return notificationView{}, false, err
	}
	if recent >= notifySendPerHour {
		return notificationView{}, false, fmt.Errorf("发送太频繁：来源「%s」每小时最多 %d 条", source, notifySendPerHour)
	}
	n, created, err := s.st.CreateNotification(store.Notification{
		Category: "external", Source: source, Title: title, Body: body,
		ImageURL: imageURL, Link: link, Level: level, DedupeKey: dedupe,
	})
	if err != nil {
		return notificationView{}, false, err
	}
	return viewNotification(n), created, nil
}

func (s *Server) handleSendNotification(w http.ResponseWriter, r *http.Request) {
	var req sendNotificationRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	view, created, err := s.sendNotification(req)
	if err != nil {
		if strings.Contains(err.Error(), "发送太频繁") {
			writeError(w, http.StatusTooManyRequests, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "created": created, "notification": view,
	})
}

// --- read / delete ---

type notificationIDsRequest struct {
	IDs      []int64 `json:"ids"`
	All      bool    `json:"all"`
	Category string  `json:"category"`
}

func validIDs(ids []int64) bool {
	if len(ids) > 1000 {
		return false
	}
	for _, id := range ids {
		if id <= 0 {
			return false
		}
	}
	return true
}

func (s *Server) handleMarkNotificationsRead(w http.ResponseWriter, r *http.Request) {
	var req notificationIDsRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !validIDs(req.IDs) {
		writeError(w, http.StatusBadRequest, "ids 无效（最多 1000 个）")
		return
	}
	if req.Category != "" && !notifyCategories[req.Category] {
		writeError(w, http.StatusBadRequest, "category 无效")
		return
	}
	n, err := s.st.MarkNotificationsRead(req.IDs, req.All, req.Category)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": n})
}

// handleMarkNotificationsUnread restores ids to unread (batch);
// archived rows return to the inbox unread (see store).
func (s *Server) handleMarkNotificationsUnread(w http.ResponseWriter, r *http.Request) {
	var req notificationIDsRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !validIDs(req.IDs) || len(req.IDs) == 0 {
		writeError(w, http.StatusBadRequest, "ids 无效（1–1000 个）")
		return
	}
	n, err := s.st.MarkNotificationsUnread(req.IDs)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": n})
}

func (s *Server) handleDeleteNotifications(w http.ResponseWriter, r *http.Request) {
	var req notificationIDsRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !validIDs(req.IDs) || len(req.IDs) == 0 {
		writeError(w, http.StatusBadRequest, "ids 无效（1–1000 个）")
		return
	}
	n, urls, err := s.st.DeleteNotificationsReturningImages(req.IDs)
	if err != nil {
		storeError(w, err)
		return
	}
	s.cleanupNotificationImages(urls)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": n})
}

func (s *Server) handleMarkNotificationRead(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	n, err := s.st.MarkNotificationsRead([]int64{id}, false, "")
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": n})
}

func (s *Server) handleMarkNotificationUnread(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	n, err := s.st.MarkNotificationsUnread([]int64{id})
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": n})
}

func (s *Server) handleDeleteNotification(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	n, urls, err := s.st.DeleteNotificationsReturningImages([]int64{id})
	if err != nil {
		storeError(w, err)
		return
	}
	s.cleanupNotificationImages(urls)
	if n == 0 {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	writeOK(w)
}

// --- image proxy ---

// handleNotificationImage serves the stored image same-origin,
// from the on-disk cache when present (origin may be gone), else
// fetched server-side with per-hop redirect validation.
func (s *Server) handleNotificationImage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	n, err := s.st.GetNotification(id)
	if err != nil {
		storeError(w, err)
		return
	}
	if n.ImageURL == "" {
		writeError(w, http.StatusNotFound, "该通知没有图片")
		return
	}
	body, ct, err := s.notificationImageBytes(r.Context(), n.ImageURL)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Write(body)
}

func activeKey(active map[string]bool, key string) string {
	active[key] = true
	return key
}
