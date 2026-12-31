package store

import (
	"database/sql"
	"strings"
	"time"
)

// Notification center: one inbox for panel-generated reminders
// (important dates, GitHub releases, expiring certs) and messages
// pushed by LAN services through the API. Category groups by origin
// kind; Source is the human-facing service name （重要日期 / GitHub /
// 证书监控 / the external service's own name). DedupeKey makes
// repeated generation of the same event idempotent: the same event
// yields one row whose text refreshes, never a daily re-post.
type Notification struct {
	ID             int64  `json:"id"`
	Category       string `json:"category"` // important-date | github | cert | external | system
	Source         string `json:"source"`
	Title          string `json:"title"`
	Body           string `json:"body"`
	ImageURL       string `json:"imageUrl"` // original URL; API rewrites to proxy path
	Link           string `json:"link"`
	Level          string `json:"level"` // info | warn | danger
	Read           bool   `json:"read"`
	Pinned         bool   `json:"pinned"`         // item pin （本条置顶）: danger auto-pins; manual toggle
	CategoryPinned bool   `json:"categoryPinned"` // category pin （本类置顶）: at most one current row per category; a newer non-muted row of the category replaces it
	Muted          bool   `json:"muted"`          // computed from mute rules; stored anyway
	Archived       bool   `json:"archived"`       // read + moved to monthly archive
	CreatedAt      string `json:"createdAt"`
	ReadAt         string `json:"readAt"`

	DedupeKey string `json:"-"`
}

const notificationSchema = `
CREATE TABLE IF NOT EXISTS notifications (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	category   TEXT NOT NULL DEFAULT 'external',
	source     TEXT NOT NULL DEFAULT '',
	title      TEXT NOT NULL DEFAULT '',
	body       TEXT NOT NULL DEFAULT '',
	image_url  TEXT NOT NULL DEFAULT '',
	link       TEXT NOT NULL DEFAULT '',
	level      TEXT NOT NULL DEFAULT 'info',
	dedupe_key TEXT NOT NULL DEFAULT '',
	pinned     INTEGER NOT NULL DEFAULT 0,
	category_pinned INTEGER NOT NULL DEFAULT 0,
	read_at    TEXT NOT NULL DEFAULT '',
	archived_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_notifications_dedupe
	ON notifications(dedupe_key) WHERE dedupe_key <> '';
CREATE INDEX IF NOT EXISTS idx_notifications_created
	ON notifications(created_at DESC, id DESC);
CREATE TABLE IF NOT EXISTS notification_mutes (
	kind  TEXT NOT NULL, -- category | source
	value TEXT NOT NULL,
	PRIMARY KEY (kind, value)
);
CREATE TABLE IF NOT EXISTS notification_image_cache (
	url_hash   TEXT PRIMARY KEY, -- sha256 of the original image URL
	file_name  TEXT NOT NULL,    -- sha256 of content, under data/notification-images
	size       INTEGER NOT NULL DEFAULT 0,
	last_used_at TEXT NOT NULL DEFAULT ''
);
`

// EnsureNotificationTables creates the table on existing databases
// (fresh ones get it from the same DDL via Open's migrate pass).
func (s *Store) EnsureNotificationTables() error {
	if _, err := s.db.Exec(notificationSchema); err != nil {
		return err
	}
	// Existing tables predate pinned/archived_at/category_pinned.
	if err := addMissingColumns(s.db, "notifications"); err != nil {
		return err
	}
	return ensureCategoryPinIndex(s.db)
}

// ensureCategoryPinIndex enforces at most one category-pin holder
// per category. Legacy/hand-edited duplicates keep the newest row;
// the rest lose only the category pin (item pin/read state intact).
func ensureCategoryPinIndex(db interface {
	Exec(string, ...any) (sql.Result, error)
}) error {
	if _, err := db.Exec(`UPDATE notifications SET category_pinned=0
		WHERE category_pinned <> 0 AND id NOT IN (
			SELECT MAX(id) FROM notifications
			WHERE category_pinned <> 0 GROUP BY category)`); err != nil {
		return err
	}
	_, err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_notifications_category_pin
		ON notifications(category) WHERE category_pinned <> 0`)
	return err
}

const notificationCols = `id, category, source, title, body, image_url, link,
	level, dedupe_key, pinned, category_pinned, read_at, archived_at, created_at`

func scanNotification(rows interface{ Scan(...any) error }) (Notification, error) {
	var n Notification
	var pinned, categoryPinned int
	var archivedAt string
	err := rows.Scan(&n.ID, &n.Category, &n.Source, &n.Title, &n.Body,
		&n.ImageURL, &n.Link, &n.Level, &n.DedupeKey, &pinned, &categoryPinned,
		&n.ReadAt, &archivedAt, &n.CreatedAt)
	n.Read = n.ReadAt != ""
	n.Pinned = pinned != 0
	n.CategoryPinned = categoryPinned != 0
	n.Archived = archivedAt != ""
	return n, err
}

// CreateNotification inserts one notification. When DedupeKey is set
// and a row with that key already exists, the existing row's text is
// refreshed in place (read state and created_at preserved) and
// created=false is returned — the same event never re-posts or
// resurrects as unread.
func (s *Store) CreateNotification(n Notification) (out Notification, created bool, err error) {
	now := time.Now().UTC().Format(time.RFC3339)
	if n.CreatedAt == "" {
		n.CreatedAt = now
	}
	if n.DedupeKey != "" {
		existing, gerr := scanNotification(s.db.QueryRow(
			`SELECT `+notificationCols+` FROM notifications WHERE dedupe_key=?`, n.DedupeKey))
		if gerr == nil {
			wasArchived := existing.Archived
			unchanged := !wasArchived && existing.Category == n.Category &&
				existing.Source == n.Source && existing.Title == n.Title &&
				existing.Body == n.Body && existing.ImageURL == n.ImageURL &&
				existing.Link == n.Link && existing.Level == n.Level
			if unchanged {
				return existing, false, nil
			}
			if _, uerr := s.db.Exec(`UPDATE notifications
				SET category=?, source=?, title=?, body=?, image_url=?, link=?, level=?,
					archived_at=''
				WHERE id=?`,
				n.Category, n.Source, n.Title, n.Body, n.ImageURL, n.Link, n.Level, existing.ID); uerr != nil {
				return Notification{}, false, uerr
			}
			existing.Category, existing.Source, existing.Title = n.Category, n.Source, n.Title
			existing.Body, existing.ImageURL, existing.Link, existing.Level = n.Body, n.ImageURL, n.Link, n.Level
			existing.Archived = false
			// An archived row materializing again is a genuine
			// re-arrival, not a routine refresh: it returns to the
			// inbox (above) and takes the category pin like a new
			// row would. Plain refreshes never steal the slot.
			if wasArchived && !existing.CategoryPinned {
				if err := s.categoryPinSuccession(existing); err != nil {
					return Notification{}, false, err
				}
				if refreshed, rerr := s.GetNotification(existing.ID); rerr == nil {
					existing.CategoryPinned = refreshed.CategoryPinned
				}
			}
			return existing, false, nil
		} else if gerr != sql.ErrNoRows {
			return Notification{}, false, gerr
		}
	}
	// danger pins itself on arrival; a manual unpin afterwards sticks
	// (dedupe refresh never touches pinned).
	pinned := 0
	if n.Pinned || n.Level == "danger" {
		pinned = 1
	}
	// Insert without the category pin even when requested: the
	// unique index would reject the row while the previous holder
	// still owns the slot. Succession below moves it over.
	categoryPinned := 0
	res, err := s.db.Exec(`INSERT INTO notifications
		(category, source, title, body, image_url, link, level, dedupe_key, pinned, category_pinned, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		n.Category, n.Source, n.Title, n.Body, n.ImageURL, n.Link, n.Level,
		n.DedupeKey, pinned, categoryPinned, n.CreatedAt)
	if err != nil {
		return Notification{}, false, err
	}
	id, _ := res.LastInsertId()
	n.ID = id
	if err := s.categoryPinSuccession(n); err != nil {
		return Notification{}, false, err
	}
	out, err = scanNotification(s.db.QueryRow(
		`SELECT `+notificationCols+` FROM notifications WHERE id=?`, id))
	if err == nil {
		if mutes, merr := s.notificationMuteSet(); merr == nil {
			out.Muted = mutes.muted(out.Category, out.Source)
		}
	}
	return out, err == nil, err
}

// categoryPinSuccession moves the category pin （本类置顶） to n when
// the category already has a holder and n is a genuine arrival
// (new insert or archived row re-materializing): the old holder
// keeps its item pin and read state. A muted arrival never steals
// the slot; explicit CategoryPinned on create also takes over (and
// claims an empty slot). Routine dedupe refreshes never call this.
func (s *Store) categoryPinSuccession(n Notification) error {
	mutes, err := s.notificationMuteSet()
	if err != nil {
		return err
	}
	if !n.CategoryPinned && mutes.muted(n.Category, n.Source) {
		return nil
	}
	var holderID int64
	herr := s.db.QueryRow(`SELECT id FROM notifications
		WHERE category=? AND category_pinned <> 0 AND id <> ?`,
		n.Category, n.ID).Scan(&holderID)
	switch {
	case herr == nil:
		if _, err := s.db.Exec(`UPDATE notifications SET category_pinned=0 WHERE id=?`, holderID); err != nil {
			return err
		}
		_, err := s.db.Exec(`UPDATE notifications SET category_pinned=1 WHERE id=?`, n.ID)
		return err
	case herr == sql.ErrNoRows && n.CategoryPinned:
		_, err := s.db.Exec(`UPDATE notifications SET category_pinned=1 WHERE id=?`, n.ID)
		return err
	case herr != sql.ErrNoRows:
		return herr
	}
	return nil
}

// NotificationByDedupeKey returns the row for a dedupe key, if any.
func (s *Store) NotificationByDedupeKey(key string) (Notification, bool, error) {
	n, err := scanNotification(s.db.QueryRow(
		`SELECT `+notificationCols+` FROM notifications WHERE dedupe_key=?`, key))
	if err == sql.ErrNoRows {
		return Notification{}, false, nil
	}
	return n, err == nil, err
}

// CategoryPinHolder returns the category's current 本类置顶 row.
func (s *Store) CategoryPinHolder(category string) (Notification, bool, error) {
	n, err := scanNotification(s.db.QueryRow(
		`SELECT `+notificationCols+` FROM notifications
		 WHERE category=? AND category_pinned <> 0`, category))
	if err == sql.ErrNoRows {
		return Notification{}, false, nil
	}
	if err == nil {
		if mutes, merr := s.notificationMuteSet(); merr == nil {
			n.Muted = mutes.muted(n.Category, n.Source)
		}
	}
	return n, err == nil, err
}

func (s *Store) GetNotification(id int64) (Notification, error) {
	n, err := scanNotification(s.db.QueryRow(
		`SELECT `+notificationCols+` FROM notifications WHERE id=?`, id))
	if err == sql.ErrNoRows {
		return n, ErrNotFound
	}
	return n, err
}

// NotificationFilter narrows ListNotifications; zero values match all.
type NotificationFilter struct {
	Category      string
	Source        string
	UnreadOnly    bool
	ExcludeMuted  bool   // summary/homepage: muted never surfaces there
	Archived      bool   // false = inbox only; true = archive only
	Month         string // archive month by read_at, "2006-01"
	PinnedOnly    bool   // item pin or category pin
	ExcludePinned bool   // summary latest: pinned rows listed separately
	Query         string // substring over title/body/source
	Limit         int    // <=0 = 50, capped 200
	Offset        int
}

func (f NotificationFilter) where() (string, []any) {
	clauses := []string{"1=1"}
	args := []any{}
	if f.Archived {
		clauses = append(clauses, "archived_at <> ''")
	} else {
		clauses = append(clauses, "archived_at = ''")
	}
	if f.Month != "" {
		clauses = append(clauses, "substr(read_at, 1, 7) = ?")
		args = append(args, f.Month)
	}
	if f.PinnedOnly {
		clauses = append(clauses, "(pinned <> 0 OR category_pinned <> 0)")
	}
	if f.ExcludePinned {
		clauses = append(clauses, "pinned = 0 AND category_pinned = 0")
	}
	if f.Category != "" {
		clauses = append(clauses, "category=?")
		args = append(args, f.Category)
	}
	if f.Source != "" {
		clauses = append(clauses, "source=?")
		args = append(args, f.Source)
	}
	if f.UnreadOnly {
		clauses = append(clauses, "read_at=''")
	}
	if f.ExcludeMuted {
		clauses = append(clauses, `NOT EXISTS (SELECT 1 FROM notification_mutes m
			WHERE (m.kind='category' AND m.value=notifications.category)
			   OR (m.kind='source' AND m.value=notifications.source))`)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		clauses = append(clauses, "(title LIKE ? OR body LIKE ? OR source LIKE ?)")
		like := "%" + q + "%"
		args = append(args, like, like, like)
	}
	return strings.Join(clauses, " AND "), args
}

// ListNotifications returns pinned first (unread pinned ahead of read
// pinned), then unread, then newest; the archive sorts by read time.
// Muted is filled from the mute rules.
func (s *Store) ListNotifications(f NotificationFilter) ([]Notification, int, error) {
	where, args := f.where()
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM notifications WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	// Category-pin holders first so the homepage cap can never push
	// a 本类置顶 current row out of view behind item pins.
	order := `category_pinned DESC, pinned DESC, (read_at='') DESC, created_at DESC, id DESC`
	if f.Archived {
		order = `read_at DESC, id DESC`
	}
	rows, err := s.db.Query(`SELECT `+notificationCols+` FROM notifications
		WHERE `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Notification{}
	for rows.Next() {
		n, err := scanNotification(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	mutes, err := s.notificationMuteSet()
	if err != nil {
		return nil, 0, err
	}
	for i := range out {
		out[i].Muted = mutes.muted(out[i].Category, out[i].Source)
	}
	return out, total, nil
}

// NotificationCategoryCount is one category's inbox totals for filter
// chips. Unread excludes muted rows (they never badge); MutedUnread
// reports them separately so the mute panel can show what is held back.
type NotificationCategoryCount struct {
	Category    string `json:"category"`
	Total       int    `json:"total"`
	Unread      int    `json:"unread"`
	MutedUnread int    `json:"mutedUnread"`
}

// NotificationSourceCount is one source service's inbox totals
// (external sub-filter and per-source mute toggles).
type NotificationSourceCount struct {
	Source      string `json:"source"`
	Category    string `json:"category"`
	Total       int    `json:"total"`
	Unread      int    `json:"unread"`
	MutedUnread int    `json:"mutedUnread"`
}

// NotificationCounts aggregates the inbox only (archive excluded).
// unreadTotal is the single badge number shared by the homepage entry
// and the console chips: unread and not muted.
func (s *Store) NotificationCounts() (cats []NotificationCategoryCount, sources []NotificationSourceCount, unreadTotal int, err error) {
	mutes, err := s.notificationMuteSet()
	if err != nil {
		return nil, nil, 0, err
	}
	rows, err := s.db.Query(`SELECT category, source, COUNT(*),
		SUM(CASE WHEN read_at='' THEN 1 ELSE 0 END)
		FROM notifications WHERE archived_at=''
		GROUP BY category, source ORDER BY category, source`)
	if err != nil {
		return nil, nil, 0, err
	}
	defer rows.Close()
	cats = []NotificationCategoryCount{}
	sources = []NotificationSourceCount{}
	catIdx := map[string]int{}
	for rows.Next() {
		var sc NotificationSourceCount
		var unread int
		if err := rows.Scan(&sc.Category, &sc.Source, &sc.Total, &unread); err != nil {
			return nil, nil, 0, err
		}
		if mutes.muted(sc.Category, sc.Source) {
			sc.MutedUnread = unread
		} else {
			sc.Unread = unread
		}
		sources = append(sources, sc)
		i, ok := catIdx[sc.Category]
		if !ok {
			cats = append(cats, NotificationCategoryCount{Category: sc.Category})
			i = len(cats) - 1
			catIdx[sc.Category] = i
		}
		cats[i].Total += sc.Total
		cats[i].Unread += sc.Unread
		cats[i].MutedUnread += sc.MutedUnread
		unreadTotal += sc.Unread
	}
	return cats, sources, unreadTotal, rows.Err()
}

// MarkNotificationsRead marks the given ids read; empty ids with
// all=true marks everything (optionally one category). Returns rows
// changed.
func (s *Store) MarkNotificationsRead(ids []int64, all bool, category string) (int, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	if all {
		q := `UPDATE notifications SET read_at=? WHERE read_at=''`
		args := []any{now}
		if category != "" {
			q += ` AND category=?`
			args = append(args, category)
		}
		res, err := s.db.Exec(q, args...)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		return int(n), nil
	}
	if len(ids) == 0 {
		return 0, nil
	}
	ph := make([]string, len(ids))
	args := []any{now}
	for i, id := range ids {
		ph[i] = "?"
		args = append(args, id)
	}
	res, err := s.db.Exec(`UPDATE notifications SET read_at=?
		WHERE read_at='' AND id IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// MarkNotificationsUnread restores the given ids to unread
// ("恢复未读", keep reminding): read_at is cleared, and an archived
// row also has archived_at cleared so it returns to the inbox as
// unread. Rows already unread in the inbox are not counted again.
// Returns rows changed.
func (s *Store) MarkNotificationsUnread(ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	res, err := s.db.Exec(`UPDATE notifications SET read_at='', archived_at=''
		WHERE (read_at <> '' OR archived_at <> '')
		AND id IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *Store) DeleteNotifications(ids []int64) (int, error) {
	n, _, err := s.DeleteNotificationsReturningImages(ids)
	return n, err
}

// DeleteNotificationsReturningImages deletes rows and reports the
// image URLs they referenced, so the caller can drop cache entries
// that no remaining notification uses.
func (s *Store) DeleteNotificationsReturningImages(ids []int64) (int, []string, error) {
	if len(ids) == 0 {
		return 0, nil, nil
	}
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	urls, err := s.notificationImageURLs(`id IN (`+strings.Join(ph, ",")+`)`, args)
	if err != nil {
		return 0, nil, err
	}
	res, err := s.db.Exec(`DELETE FROM notifications WHERE id IN (`+
		strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return 0, nil, err
	}
	n, _ := res.RowsAffected()
	return int(n), urls, nil
}

func (s *Store) notificationImageURLs(where string, args []any) ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT image_url FROM notifications
		WHERE image_url <> '' AND `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	urls := []string{}
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		urls = append(urls, u)
	}
	return urls, rows.Err()
}

// NotificationImageURLReferenced reports whether any notification
// (inbox or archive) still points at this image URL.
func (s *Store) NotificationImageURLReferenced(url string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM notifications WHERE image_url=?`, url).Scan(&n)
	return n > 0, err
}

// ArchiveNotifications replaces the old delete-on-retention policy:
// read rows older than readMaxAge, or beyond the newest readCap read
// rows in the inbox, move to the monthly archive instead of being
// deleted. The archive itself is capped at archiveCap rows (newest
// read_at kept); rows beyond that are deleted and their image URLs
// returned for cache cleanup. Unread rows are never archived or
// deleted automatically.
func (s *Store) ArchiveNotifications(readMaxAge time.Duration, readCap, archiveCap int) (archived int, deletedImageURLs []string, err error) {
	now := time.Now().UTC().Format(time.RFC3339)
	cutoff := time.Now().UTC().Add(-readMaxAge).Format(time.RFC3339)
	// Pinned rows (item or category) are exempt from every automatic
	// archive/cap path: they stay on the homepage until manually
	// unpinned, then normal retention applies again.
	res, err := s.db.Exec(`UPDATE notifications SET archived_at=?
		WHERE archived_at='' AND read_at <> '' AND read_at < ?
		AND pinned = 0 AND category_pinned = 0`, now, cutoff)
	if err != nil {
		return 0, nil, err
	}
	n, _ := res.RowsAffected()
	archived += int(n)
	if readCap > 0 {
		res, err = s.db.Exec(`UPDATE notifications SET archived_at=?
			WHERE archived_at='' AND read_at <> ''
			AND pinned = 0 AND category_pinned = 0 AND id NOT IN (
				SELECT id FROM notifications WHERE archived_at='' AND read_at <> ''
				AND pinned = 0 AND category_pinned = 0
				ORDER BY read_at DESC, id DESC LIMIT ?)`, now, readCap)
		if err != nil {
			return archived, nil, err
		}
		n, _ = res.RowsAffected()
		archived += int(n)
	}
	if archiveCap > 0 {
		where := `archived_at <> '' AND pinned = 0 AND category_pinned = 0 AND id NOT IN (
			SELECT id FROM notifications WHERE archived_at <> ''
			AND pinned = 0 AND category_pinned = 0
			ORDER BY read_at DESC, id DESC LIMIT ?)`
		deletedImageURLs, err = s.notificationImageURLs(where, []any{archiveCap})
		if err != nil {
			return archived, nil, err
		}
		if _, err := s.db.Exec(`DELETE FROM notifications WHERE `+where, archiveCap); err != nil {
			return archived, nil, err
		}
	}
	return archived, deletedImageURLs, nil
}

// ArchiveReadNotifications moves every read inbox row to the archive
// (manual "归档已读"). Unread and pinned rows stay.
func (s *Store) ArchiveReadNotifications() (int, error) {
	res, err := s.db.Exec(`UPDATE notifications SET archived_at=?
		WHERE archived_at='' AND read_at <> ''
		AND pinned = 0 AND category_pinned = 0`,
		time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// NotificationArchiveMonth is one month bucket of the archive,
// grouped by the month the notification was read.
type NotificationArchiveMonth struct {
	Month string `json:"month"` // 2006-01
	Total int    `json:"total"`
}

func (s *Store) NotificationArchiveMonths() ([]NotificationArchiveMonth, error) {
	rows, err := s.db.Query(`SELECT substr(read_at, 1, 7) AS m, COUNT(*)
		FROM notifications WHERE archived_at <> '' AND read_at <> ''
		GROUP BY m ORDER BY m DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NotificationArchiveMonth{}
	for rows.Next() {
		var m NotificationArchiveMonth
		if err := rows.Scan(&m.Month, &m.Total); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeleteArchivedMonth permanently deletes one archive month,
// returning referenced image URLs for cache cleanup.
func (s *Store) DeleteArchivedMonth(month string) (int, []string, error) {
	// Pinned archived rows (legacy) survive a month delete too:
	// unpin first, then they follow normal archive rules.
	where := `archived_at <> '' AND pinned = 0 AND category_pinned = 0
		AND substr(read_at, 1, 7) = ?`
	urls, err := s.notificationImageURLs(where, []any{month})
	if err != nil {
		return 0, nil, err
	}
	res, err := s.db.Exec(`DELETE FROM notifications WHERE `+where, month)
	if err != nil {
		return 0, nil, err
	}
	n, _ := res.RowsAffected()
	return int(n), urls, nil
}

// PinNotifications sets or clears the item pin （本条置顶） on the
// given ids (batch compatible). Pinning an archived row also returns
// it to the inbox so it surfaces on the homepage again. The category
// pin is untouched. Returns rows changed.
func (s *Store) PinNotifications(ids []int64, pinned bool) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	in := strings.Join(ph, ",")
	var res sql.Result
	var err error
	if pinned {
		res, err = s.db.Exec(`UPDATE notifications SET pinned=1, archived_at=''
			WHERE (pinned = 0 OR archived_at <> '') AND id IN (`+in+`)`, args...)
	} else {
		res, err = s.db.Exec(`UPDATE notifications SET pinned=0
			WHERE pinned <> 0 AND id IN (`+in+`)`, args...)
	}
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// SetCategoryPin sets or clears the category pin （本类置顶） on one
// row. Setting it takes the slot from the category's previous holder
// (returned as replaced, nil when none) and returns an archived row
// to the inbox; clearing only affects this row's category pin. The
// item pin is untouched either way.
func (s *Store) SetCategoryPin(id int64, pinned bool) (changed int, replaced *Notification, err error) {
	row, err := s.GetNotification(id)
	if err != nil {
		return 0, nil, err
	}
	if !pinned {
		res, err := s.db.Exec(`UPDATE notifications SET category_pinned=0
			WHERE id=? AND category_pinned <> 0`, id)
		if err != nil {
			return 0, nil, err
		}
		n, _ := res.RowsAffected()
		return int(n), nil, nil
	}
	var holder Notification
	herr := func() error {
		h, e := scanNotification(s.db.QueryRow(
			`SELECT `+notificationCols+` FROM notifications
			WHERE category=? AND category_pinned <> 0 AND id <> ?`, row.Category, id))
		holder = h
		return e
	}()
	if herr != nil && herr != sql.ErrNoRows {
		return 0, nil, herr
	}
	if herr == nil {
		if _, err := s.db.Exec(`UPDATE notifications SET category_pinned=0 WHERE id=?`, holder.ID); err != nil {
			return 0, nil, err
		}
		replaced = &holder
	}
	res, err := s.db.Exec(`UPDATE notifications SET category_pinned=1, archived_at=''
		WHERE id=? AND (category_pinned = 0 OR archived_at <> '')`, id)
	if err != nil {
		return 0, nil, err
	}
	n, _ := res.RowsAffected()
	return int(n), replaced, nil
}

// NotificationPinnedCount counts inbox rows carrying either pin.
// excludeMuted matches the homepage/summary surface (muted pinned
// rows stay in the console but never surface at home).
func (s *Store) NotificationPinnedCount(excludeMuted bool) (int, error) {
	q := `SELECT COUNT(*) FROM notifications
		WHERE archived_at='' AND (pinned <> 0 OR category_pinned <> 0)`
	if excludeMuted {
		q += ` AND NOT EXISTS (SELECT 1 FROM notification_mutes m
			WHERE (m.kind='category' AND m.value=notifications.category)
			   OR (m.kind='source' AND m.value=notifications.source))`
	}
	var n int
	err := s.db.QueryRow(q).Scan(&n)
	return n, err
}

// --- mute rules （免打扰） ---

// NotificationMute silences one category or one source service:
// matching notifications are still stored and listable, but never
// count toward unread badges or the homepage entry.
type NotificationMute struct {
	Kind  string `json:"kind"` // category | source
	Value string `json:"value"`
}

type notificationMuteSet struct {
	categories map[string]bool
	sources    map[string]bool
}

func (m notificationMuteSet) muted(category, source string) bool {
	return m.categories[category] || m.sources[source]
}

func (s *Store) notificationMuteSet() (notificationMuteSet, error) {
	set := notificationMuteSet{categories: map[string]bool{}, sources: map[string]bool{}}
	rows, err := s.db.Query(`SELECT kind, value FROM notification_mutes`)
	if err != nil {
		return set, err
	}
	defer rows.Close()
	for rows.Next() {
		var m NotificationMute
		if err := rows.Scan(&m.Kind, &m.Value); err != nil {
			return set, err
		}
		if m.Kind == "category" {
			set.categories[m.Value] = true
		} else {
			set.sources[m.Value] = true
		}
	}
	return set, rows.Err()
}

func (s *Store) ListNotificationMutes() ([]NotificationMute, error) {
	rows, err := s.db.Query(`SELECT kind, value FROM notification_mutes
		ORDER BY kind, value`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NotificationMute{}
	for rows.Next() {
		var m NotificationMute
		if err := rows.Scan(&m.Kind, &m.Value); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) SetNotificationMute(kind, value string, muted bool) error {
	if muted {
		_, err := s.db.Exec(`INSERT OR IGNORE INTO notification_mutes(kind, value)
			VALUES(?, ?)`, kind, value)
		return err
	}
	_, err := s.db.Exec(`DELETE FROM notification_mutes WHERE kind=? AND value=?`, kind, value)
	return err
}

// --- notification image cache index ---

// NotificationImageCacheEntry maps one original image URL (by hash)
// to a content-addressed file under data/notification-images.
type NotificationImageCacheEntry struct {
	URLHash    string
	FileName   string
	Size       int64
	LastUsedAt string
}

func (s *Store) GetNotificationImageCache(urlHash string) (NotificationImageCacheEntry, bool, error) {
	var e NotificationImageCacheEntry
	err := s.db.QueryRow(`SELECT url_hash, file_name, size, last_used_at
		FROM notification_image_cache WHERE url_hash=?`, urlHash).
		Scan(&e.URLHash, &e.FileName, &e.Size, &e.LastUsedAt)
	if err == sql.ErrNoRows {
		return e, false, nil
	}
	return e, err == nil, err
}

func (s *Store) PutNotificationImageCache(e NotificationImageCacheEntry) error {
	_, err := s.db.Exec(`INSERT INTO notification_image_cache
		(url_hash, file_name, size, last_used_at) VALUES(?, ?, ?, ?)
		ON CONFLICT(url_hash) DO UPDATE SET file_name=excluded.file_name,
			size=excluded.size, last_used_at=excluded.last_used_at`,
		e.URLHash, e.FileName, e.Size, e.LastUsedAt)
	return err
}

func (s *Store) TouchNotificationImageCache(urlHash string) {
	s.db.Exec(`UPDATE notification_image_cache SET last_used_at=? WHERE url_hash=?`,
		time.Now().UTC().Format(time.RFC3339), urlHash)
}

func (s *Store) ListNotificationImageCache() ([]NotificationImageCacheEntry, error) {
	rows, err := s.db.Query(`SELECT url_hash, file_name, size, last_used_at
		FROM notification_image_cache ORDER BY last_used_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NotificationImageCacheEntry{}
	for rows.Next() {
		var e NotificationImageCacheEntry
		if err := rows.Scan(&e.URLHash, &e.FileName, &e.Size, &e.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) DeleteNotificationImageCache(urlHash string) error {
	_, err := s.db.Exec(`DELETE FROM notification_image_cache WHERE url_hash=?`, urlHash)
	return err
}

// NotificationImageCacheFileReferenced reports whether another cached
// URL still points at this content file (same image, different URL).
func (s *Store) NotificationImageCacheFileReferenced(fileName string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM notification_image_cache
		WHERE file_name=?`, fileName).Scan(&n)
	return n > 0, err
}

// CountRecentNotificationsBySource backs the send rate limit.
func (s *Store) CountRecentNotificationsBySource(source string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM notifications
		WHERE source=? AND created_at>=?`,
		source, since.UTC().Format(time.RFC3339)).Scan(&n)
	return n, err
}

// ResolveStaleSystemNotifications marks unread panel-generated
// notifications read when their event is no longer active (cert
// renewed, GitHub release marked seen, date left the remind
// window), so the inbox never disagrees with the source surface.
func (s *Store) ResolveStaleSystemNotifications(activeKeys map[string]bool) (int, error) {
	rows, err := s.db.Query(`SELECT id, dedupe_key FROM notifications
		WHERE read_at='' AND category IN ('important-date','github','cert')
		AND dedupe_key <> ''`)
	if err != nil {
		return 0, err
	}
	stale := []int64{}
	for rows.Next() {
		var id int64
		var key string
		if err := rows.Scan(&id, &key); err != nil {
			rows.Close()
			return 0, err
		}
		if !activeKeys[key] {
			stale = append(stale, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	if len(stale) == 0 {
		return 0, nil
	}
	return s.MarkNotificationsRead(stale, false, "")
}
