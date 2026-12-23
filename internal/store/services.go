package store

import (
	"database/sql"
	"sync"
	"time"
)

// Service integrations (HA / qBittorrent / Emby) + Emby play history.
// Tables are created by EnsureServiceTables (called by the integrator at
// startup; handlers also call it lazily, it is idempotent and cheap after
// the first run per Store). Credentials live in auth_enc as one encrypted
// JSON blob (secret.Box); config_json holds non-secret options only.

const serviceSchema = `
CREATE TABLE IF NOT EXISTS integrations (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	type        TEXT NOT NULL,
	name        TEXT NOT NULL,
	url         TEXT NOT NULL,
	open_url    TEXT NOT NULL DEFAULT '',
	open_url_wan    TEXT NOT NULL DEFAULT '',
	open_url_custom TEXT NOT NULL DEFAULT '',
	open_other_urls TEXT NOT NULL DEFAULT '[]',
	enabled     INTEGER NOT NULL DEFAULT 1,
	sort        INTEGER NOT NULL DEFAULT 0,
	auth_enc    TEXT NOT NULL DEFAULT '',
	config_json TEXT NOT NULL DEFAULT '{}',
	last_ok_at  TEXT NOT NULL DEFAULT '',
	last_error  TEXT NOT NULL DEFAULT '',
	created_at  TEXT NOT NULL DEFAULT '',
	updated_at  TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS emby_play_history (
	id             INTEGER PRIMARY KEY AUTOINCREMENT,
	integration_id INTEGER NOT NULL,
	user           TEXT NOT NULL DEFAULT '',
	title          TEXT NOT NULL DEFAULT '',
	played_seconds INTEGER NOT NULL DEFAULT 0,
	started_at     TEXT NOT NULL DEFAULT '',
	updated_at     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_emby_history_started
	ON emby_play_history(started_at);
`

var (
	serviceTablesMu   sync.Mutex
	serviceTablesDone = map[*Store]bool{}
)

// EnsureServiceTables creates the service-integration tables if missing.
// Safe to call repeatedly and concurrently.
func (s *Store) EnsureServiceTables() error {
	serviceTablesMu.Lock()
	defer serviceTablesMu.Unlock()
	if serviceTablesDone[s] {
		return nil
	}
	if _, err := s.db.Exec(serviceSchema); err != nil {
		return err
	}
	if err := addMissingColumns(s.db, "integrations", "emby_play_history"); err != nil {
		return err
	}
	serviceTablesDone[s] = true
	return nil
}

// Integration is one configured third-party service. AuthEnc is the
// encrypted auth JSON and must never be serialized to clients.
type Integration struct {
	ID            int64
	Type          string // ha | qb | emby
	Name          string
	URL           string
	OpenURL       string
	OpenURLWan    string
	OpenURLCustom string
	OpenOtherURLs []string // full 其他地址 list; Wan/Custom mirror first two
	Enabled       bool
	Sort          int
	AuthEnc       string
	ConfigJSON    string
	LastOkAt      string
	LastError     string
	CreatedAt     string
	UpdatedAt     string
}

const integrationCols = `id, type, name, url, open_url, open_url_wan, open_url_custom, open_other_urls, enabled, sort,
	auth_enc, config_json, last_ok_at, last_error, created_at, updated_at`

func scanIntegration(row interface{ Scan(...any) error }) (Integration, error) {
	var in Integration
	var enabled int
	var otherRaw string
	err := row.Scan(&in.ID, &in.Type, &in.Name, &in.URL, &in.OpenURL, &in.OpenURLWan, &in.OpenURLCustom, &otherRaw,
		&enabled, &in.Sort, &in.AuthEnc, &in.ConfigJSON,
		&in.LastOkAt, &in.LastError, &in.CreatedAt, &in.UpdatedAt)
	in.Enabled = enabled != 0
	in.OpenOtherURLs = ParseOtherURLs(otherRaw, in.OpenURLWan, in.OpenURLCustom)
	in.OpenURLWan, in.OpenURLCustom = LegacyPair(in.OpenOtherURLs)
	return in, err
}

func (s *Store) ListIntegrations() ([]Integration, error) {
	if err := s.EnsureServiceTables(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT ` + integrationCols +
		` FROM integrations ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Integration{}
	for rows.Next() {
		in, err := scanIntegration(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

func (s *Store) GetIntegration(id int64) (Integration, error) {
	if err := s.EnsureServiceTables(); err != nil {
		return Integration{}, err
	}
	in, err := scanIntegration(s.db.QueryRow(
		`SELECT `+integrationCols+` FROM integrations WHERE id=?`, id))
	if err == sql.ErrNoRows {
		return Integration{}, ErrNotFound
	}
	return in, err
}

func (s *Store) CountIntegrations() (int, error) {
	if err := s.EnsureServiceTables(); err != nil {
		return 0, err
	}
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM integrations`).Scan(&n)
	return n, err
}

func (s *Store) CreateIntegration(in Integration) (Integration, error) {
	in.NormalizeAddresses()
	if err := s.EnsureServiceTables(); err != nil {
		return Integration{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	enabled := 0
	if in.Enabled {
		enabled = 1
	}
	res, err := s.db.Exec(`INSERT INTO integrations
		(type, name, url, open_url, open_url_wan, open_url_custom, open_other_urls, enabled, sort, auth_enc, config_json,
		 created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, (SELECT COALESCE(MAX(sort), -1) + 1 FROM integrations),
		 ?, ?, ?, ?)`,
		in.Type, in.Name, in.URL, in.OpenURL, in.OpenURLWan, in.OpenURLCustom, MarshalOtherURLs(in.OpenOtherURLs), enabled,
		in.AuthEnc, in.ConfigJSON, now, now)
	if err != nil {
		return Integration{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Integration{}, err
	}
	return s.GetIntegration(id)
}

func (s *Store) UpdateIntegration(in Integration) (Integration, error) {
	in.NormalizeAddresses()
	if err := s.EnsureServiceTables(); err != nil {
		return Integration{}, err
	}
	enabled := 0
	if in.Enabled {
		enabled = 1
	}
	res, err := s.db.Exec(`UPDATE integrations SET
		type=?, name=?, url=?, open_url=?, open_url_wan=?, open_url_custom=?, open_other_urls=?, enabled=?, auth_enc=?,
		config_json=?, updated_at=? WHERE id=?`,
		in.Type, in.Name, in.URL, in.OpenURL, in.OpenURLWan, in.OpenURLCustom, MarshalOtherURLs(in.OpenOtherURLs), enabled, in.AuthEnc,
		in.ConfigJSON, time.Now().UTC().Format(time.RFC3339), in.ID)
	if err != nil {
		return Integration{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Integration{}, ErrNotFound
	}
	return s.GetIntegration(in.ID)
}

func (s *Store) DeleteIntegration(id int64) error {
	if err := s.EnsureServiceTables(); err != nil {
		return err
	}
	res, err := s.db.Exec(`DELETE FROM integrations WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	// Play history of a deleted integration is dropped with it.
	_, err = s.db.Exec(`DELETE FROM emby_play_history WHERE integration_id=?`, id)
	return err
}

func (s *Store) ReorderIntegrations(ids []int64) error {
	if err := s.EnsureServiceTables(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE integrations SET sort=? WHERE id=?`, i, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetIntegrationHealth records the outcome of the latest status fetch.
func (s *Store) SetIntegrationHealth(id int64, ok bool, errMsg string) error {
	if err := s.EnsureServiceTables(); err != nil {
		return err
	}
	if ok {
		_, err := s.db.Exec(`UPDATE integrations SET last_ok_at=?, last_error=''
			WHERE id=?`, time.Now().UTC().Format(time.RFC3339), id)
		return err
	}
	_, err := s.db.Exec(`UPDATE integrations SET last_error=? WHERE id=?`, errMsg, id)
	return err
}

// --- Emby play history ---

// StartPlaySession inserts a new history row for a viewing session that
// just appeared in the now-playing snapshot; returns its row id.
func (s *Store) StartPlaySession(integrationID int64, user, title string, at time.Time) (int64, error) {
	if err := s.EnsureServiceTables(); err != nil {
		return 0, err
	}
	ts := at.UTC().Format(time.RFC3339)
	res, err := s.db.Exec(`INSERT INTO emby_play_history
		(integration_id, user, title, played_seconds, started_at, updated_at)
		VALUES(?, ?, ?, 0, ?, ?)`, integrationID, user, title, ts, ts)
	if err != nil {
		return 0, err
	}
	s.prunePlayHistory(at)
	return res.LastInsertId()
}

// AddPlaySeconds accumulates played time onto an open session row.
func (s *Store) AddPlaySeconds(rowID int64, seconds int, at time.Time) error {
	if err := s.EnsureServiceTables(); err != nil {
		return err
	}
	_, err := s.db.Exec(`UPDATE emby_play_history
		SET played_seconds = played_seconds + ?, updated_at=? WHERE id=?`,
		seconds, at.UTC().Format(time.RFC3339), rowID)
	return err
}

// PlayHistoryItem is one aggregated (user, title) row for the report.
type PlayHistoryItem struct {
	User          string `json:"user"`
	Title         string `json:"title"`
	Plays         int    `json:"plays"`
	PlayedSeconds int64  `json:"playedSeconds"`
	LastPlayedAt  string `json:"lastPlayedAt"`
}

// PlayHistory aggregates sessions started within the last `days` days.
func (s *Store) PlayHistory(days int) ([]PlayHistoryItem, error) {
	if err := s.EnsureServiceTables(); err != nil {
		return nil, err
	}
	since := time.Now().UTC().AddDate(0, 0, -days).Format(time.RFC3339)
	rows, err := s.db.Query(`SELECT user, title, COUNT(*),
		COALESCE(SUM(played_seconds), 0), COALESCE(MAX(updated_at), '')
		FROM emby_play_history WHERE started_at >= ?
		GROUP BY user, title
		ORDER BY SUM(played_seconds) DESC, COUNT(*) DESC
		LIMIT 50`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlayHistoryItem{}
	for rows.Next() {
		var it PlayHistoryItem
		if err := rows.Scan(&it.User, &it.Title, &it.Plays,
			&it.PlayedSeconds, &it.LastPlayedAt); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// PlayHistoryTotals sums plays/seconds over ALL rows in the window
// (PlayHistory's item list is capped at 50 aggregated rows, so totals
// derived from it would undercount busy libraries).
func (s *Store) PlayHistoryTotals(days int) (totalSeconds int64, totalPlays int, err error) {
	if err := s.EnsureServiceTables(); err != nil {
		return 0, 0, err
	}
	since := time.Now().UTC().AddDate(0, 0, -days).Format(time.RFC3339)
	err = s.db.QueryRow(`SELECT COALESCE(SUM(played_seconds), 0), COUNT(*)
		FROM emby_play_history WHERE started_at >= ?`, since).
		Scan(&totalSeconds, &totalPlays)
	return totalSeconds, totalPlays, err
}

// prunePlayHistory bounds the history table: rows older than a year
// go, and the table is capped at maxPlayHistoryRows (oldest first).
// Called on insert; both deletes are indexed/cheap at this scale.
const maxPlayHistoryRows = 100000

func (s *Store) prunePlayHistory(now time.Time) {
	cutoff := now.UTC().AddDate(-1, 0, 0).Format(time.RFC3339)
	s.db.Exec(`DELETE FROM emby_play_history WHERE started_at < ?`, cutoff)
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM emby_play_history`).Scan(&n); err == nil &&
		n > maxPlayHistoryRows {
		s.db.Exec(`DELETE FROM emby_play_history WHERE id IN
			(SELECT id FROM emby_play_history ORDER BY started_at, id LIMIT ?)`,
			n-maxPlayHistoryRows)
	}
}

// SaveMagpieCache persists a magpie usage snapshot for the magpie-usage
// home widget (which reads magpie_cache defensively). value is JSON text.
func (s *Store) SaveMagpieCache(key, value, fetchedAt string) error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS magpie_cache (
		key TEXT PRIMARY KEY, value TEXT NOT NULL DEFAULT '',
		fetched_at TEXT NOT NULL DEFAULT '')`); err != nil {
		return err
	}
	_, err := s.db.Exec(`INSERT INTO magpie_cache(key, value, fetched_at) VALUES(?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, fetched_at=excluded.fetched_at`,
		key, value, fetchedAt)
	return err
}
