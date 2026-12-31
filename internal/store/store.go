// Package store is the SQLite data layer. All timestamps are stored as
// RFC3339 UTC strings; empty string means "never".
package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	db      *sql.DB
	dataDir string
}

// SeedGitHubRepos is the built-in popular-repo watchlist (contract).
var SeedGitHubRepos = []string{
	"vuejs/core",
	"golang/go",
	"yetone/magpie",
	"hslr-s/sun-panel",
	"gethomepage/homepage",
	"ajnart/homarr",
	"ollama/ollama",
	"open-webui/open-webui",
}

const schema = `
CREATE TABLE IF NOT EXISTS meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS sessions (
	token      TEXT PRIMARY KEY,
	created_at TEXT NOT NULL,
	expires_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS groups (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	name       TEXT NOT NULL,
	sort       INTEGER NOT NULL DEFAULT 0,
	collapsed  INTEGER NOT NULL DEFAULT 0,
	icon       TEXT NOT NULL DEFAULT '',
	icon_style TEXT NOT NULL DEFAULT '',
	hide_title INTEGER NOT NULL DEFAULT 0,
	display_mode TEXT NOT NULL DEFAULT 'card'
);
CREATE TABLE IF NOT EXISTS cards (
	id             INTEGER PRIMARY KEY AUTOINCREMENT,
	group_id       INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
	name           TEXT NOT NULL,
	icon           TEXT NOT NULL DEFAULT '',
	lan_url        TEXT NOT NULL DEFAULT '',
	wan_url        TEXT NOT NULL DEFAULT '',
	note           TEXT NOT NULL DEFAULT '',
	sort           INTEGER NOT NULL DEFAULT 0,
	container_name TEXT NOT NULL DEFAULT '',
	size           TEXT NOT NULL DEFAULT '1x2',
	icon_style     TEXT NOT NULL DEFAULT '',
	custom_url     TEXT NOT NULL DEFAULT '',
	open_mode      TEXT NOT NULL DEFAULT '',
	health_check_off INTEGER NOT NULL DEFAULT 0,
	other_urls     TEXT NOT NULL DEFAULT '[]',
	ip_label_ids   TEXT NOT NULL DEFAULT '[]',
	label_port     INTEGER NOT NULL DEFAULT 0,
	label_scheme   TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS card_usage (
	card_id      INTEGER PRIMARY KEY REFERENCES cards(id) ON DELETE CASCADE,
	click_count  INTEGER NOT NULL DEFAULT 0,
	last_used_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS certs (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	domain     TEXT NOT NULL,
	label      TEXT NOT NULL DEFAULT '',
	port       INTEGER NOT NULL DEFAULT 443,
	not_after  TEXT NOT NULL DEFAULT '',
	issuer     TEXT NOT NULL DEFAULT '',
	subject    TEXT NOT NULL DEFAULT '',
	san_json   TEXT NOT NULL DEFAULT '[]',
	last_error TEXT NOT NULL DEFAULT '',
	checked_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS github_repos (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	full_name     TEXT NOT NULL UNIQUE,
	enabled       INTEGER NOT NULL DEFAULT 1,
	releases_json TEXT NOT NULL DEFAULT '[]',
	latest_tag    TEXT NOT NULL DEFAULT '',
	latest_name   TEXT NOT NULL DEFAULT '',
	latest_url    TEXT NOT NULL DEFAULT '',
	latest_at     TEXT NOT NULL DEFAULT '',
	last_error    TEXT NOT NULL DEFAULT '',
	baseline_at   TEXT NOT NULL DEFAULT '',
	checked_at    TEXT NOT NULL DEFAULT '',
	sort          INTEGER NOT NULL DEFAULT 0,
	container_name   TEXT NOT NULL DEFAULT '',
	version_override TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS manual_ports (
	id    INTEGER PRIMARY KEY AUTOINCREMENT,
	name  TEXT NOT NULL,
	port  INTEGER NOT NULL,
	proto TEXT NOT NULL DEFAULT 'tcp',
	note  TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS port_blocked_containers (
	name       TEXT PRIMARY KEY,
	created_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS important_dates (
	id                 INTEGER PRIMARY KEY AUTOINCREMENT,
	title              TEXT NOT NULL,
	who                TEXT NOT NULL DEFAULT '',
	type               TEXT NOT NULL DEFAULT 'custom',
	kind               TEXT NOT NULL DEFAULT 'solar',
	recurrence         TEXT NOT NULL DEFAULT 'yearly',
	year               INTEGER,
	month              INTEGER,
	day                INTEGER,
	lunar_month        INTEGER,
	lunar_day          INTEGER,
	lunar_leap         INTEGER NOT NULL DEFAULT 0,
	weekday            INTEGER,
	nth                INTEGER,
	jieqi_name         TEXT NOT NULL DEFAULT '',
	note               TEXT NOT NULL DEFAULT '',
	tip                TEXT NOT NULL DEFAULT '',
	remind_days_before INTEGER NOT NULL DEFAULT 7,
	created_at         TEXT NOT NULL DEFAULT '',
	updated_at         TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS api_tokens (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	name         TEXT NOT NULL,
	prefix       TEXT NOT NULL,
	hash         TEXT NOT NULL UNIQUE,
	scope        TEXT NOT NULL DEFAULT 'read',
	created_at   TEXT NOT NULL,
	expires_at   TEXT NOT NULL DEFAULT '',
	last_used_at TEXT NOT NULL DEFAULT ''
);
`

// Open creates the data dir + database, applies schema and first-run seeds.
func Open(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "leopanel.db")
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// Single writer connection: avoids SQLITE_BUSY under concurrent polls.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	s := &Store{db: db, dataDir: dataDir}
	// Expired sessions are only deleted when their token is presented
	// again (SessionValid); a browser that never returns would leave
	// its row forever. Sweep on startup and on every new login so the
	// table stays bounded by live sessions.
	s.PruneExpiredSessions()
	if err := s.seed(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// additiveColumns are columns added after the first release (or columns
// of tables created lazily by Ensure* functions, which may exist in an
// older shape). The schema consts cover fresh databases; existing ones
// get missing columns via ALTER TABLE (SQLite has no ADD COLUMN IF NOT
// EXISTS, so probe PRAGMA table_info). Tables that do not exist yet are
// skipped — their Ensure* function creates them in current shape and
// then re-runs the additive pass for its tables.
var additiveColumns = []struct{ table, column, decl string }{
	{"groups", "collapsed", "INTEGER NOT NULL DEFAULT 0"},
	{"groups", "icon", "TEXT NOT NULL DEFAULT ''"},
	{"groups", "icon_style", "TEXT NOT NULL DEFAULT ''"},
	{"groups", "hide_title", "INTEGER NOT NULL DEFAULT 0"},
	{"groups", "display_mode", "TEXT NOT NULL DEFAULT 'card'"},
	{"cards", "container_name", "TEXT NOT NULL DEFAULT ''"},
	{"cards", "size", "TEXT NOT NULL DEFAULT '1x2'"},
	{"cards", "icon_style", "TEXT NOT NULL DEFAULT ''"},
	{"cards", "custom_url", "TEXT NOT NULL DEFAULT ''"},
	{"cards", "open_mode", "TEXT NOT NULL DEFAULT ''"},
	{"cards", "health_check_off", "INTEGER NOT NULL DEFAULT 0"},
	{"cards", "other_urls", "TEXT NOT NULL DEFAULT '[]'"},
	{"cards", "ip_label_ids", "TEXT NOT NULL DEFAULT '[]'"},
	{"cards", "label_port", "INTEGER NOT NULL DEFAULT 0"},
	{"cards", "label_scheme", "TEXT NOT NULL DEFAULT ''"},
	// todos / todo_lists (EnsureTodoTables)
	{"todo_lists", "color", "TEXT NOT NULL DEFAULT '#2563eb'"},
	{"todo_lists", "sort", "INTEGER NOT NULL DEFAULT 0"},
	{"todos", "list_id", "INTEGER NOT NULL DEFAULT 0"},
	{"todos", "parent_id", "INTEGER NOT NULL DEFAULT 0"},
	{"todos", "note", "TEXT NOT NULL DEFAULT ''"},
	{"todos", "important", "INTEGER NOT NULL DEFAULT 0"},
	{"todos", "my_day_date", "TEXT NOT NULL DEFAULT ''"},
	{"todos", "due_at", "TEXT NOT NULL DEFAULT ''"},
	{"todos", "repeat_rule", "TEXT NOT NULL DEFAULT ''"},
	{"todos", "remind", "INTEGER NOT NULL DEFAULT 0"},
	{"todos", "done_at", "TEXT NOT NULL DEFAULT ''"},
	{"todos", "deleted_at", "TEXT NOT NULL DEFAULT ''"},
	{"todos", "sort", "INTEGER NOT NULL DEFAULT 0"},
	{"todos", "created_at", "TEXT NOT NULL DEFAULT ''"},
	{"todos", "spawned_from", "INTEGER NOT NULL DEFAULT 0"},
	// integrations / emby_play_history (EnsureServiceTables)
	{"integrations", "open_url", "TEXT NOT NULL DEFAULT ''"},
	{"integrations", "open_url_wan", "TEXT NOT NULL DEFAULT ''"},
	{"integrations", "open_url_custom", "TEXT NOT NULL DEFAULT ''"},
	{"integrations", "open_other_urls", "TEXT NOT NULL DEFAULT '[]'"},
	{"integrations", "enabled", "INTEGER NOT NULL DEFAULT 1"},
	{"integrations", "sort", "INTEGER NOT NULL DEFAULT 0"},
	{"integrations", "auth_enc", "TEXT NOT NULL DEFAULT ''"},
	{"integrations", "config_json", "TEXT NOT NULL DEFAULT '{}'"},
	{"integrations", "last_ok_at", "TEXT NOT NULL DEFAULT ''"},
	{"integrations", "last_error", "TEXT NOT NULL DEFAULT ''"},
	{"integrations", "created_at", "TEXT NOT NULL DEFAULT ''"},
	{"integrations", "updated_at", "TEXT NOT NULL DEFAULT ''"},
	{"emby_play_history", "user", "TEXT NOT NULL DEFAULT ''"},
	{"emby_play_history", "title", "TEXT NOT NULL DEFAULT ''"},
	{"emby_play_history", "played_seconds", "INTEGER NOT NULL DEFAULT 0"},
	{"emby_play_history", "started_at", "TEXT NOT NULL DEFAULT ''"},
	{"emby_play_history", "updated_at", "TEXT NOT NULL DEFAULT ''"},
	// important_dates (EnsureImportantDateTables)
	{"important_dates", "who", "TEXT NOT NULL DEFAULT ''"},
	{"important_dates", "type", "TEXT NOT NULL DEFAULT 'custom'"},
	{"important_dates", "kind", "TEXT NOT NULL DEFAULT 'solar'"},
	{"important_dates", "recurrence", "TEXT NOT NULL DEFAULT 'yearly'"},
	{"important_dates", "year", "INTEGER"},
	{"important_dates", "month", "INTEGER"},
	{"important_dates", "day", "INTEGER"},
	{"important_dates", "lunar_month", "INTEGER"},
	{"important_dates", "lunar_day", "INTEGER"},
	{"important_dates", "lunar_leap", "INTEGER NOT NULL DEFAULT 0"},
	{"important_dates", "weekday", "INTEGER"},
	{"important_dates", "nth", "INTEGER"},
	{"important_dates", "jieqi_name", "TEXT NOT NULL DEFAULT ''"},
	{"important_dates", "note", "TEXT NOT NULL DEFAULT ''"},
	{"important_dates", "tip", "TEXT NOT NULL DEFAULT ''"},
	{"important_dates", "remind_days_before", "INTEGER NOT NULL DEFAULT 7"},
	{"important_dates", "created_at", "TEXT NOT NULL DEFAULT ''"},
	{"important_dates", "updated_at", "TEXT NOT NULL DEFAULT ''"},
	// widget_instances (EnsureWidgetTables)
	{"widget_instances", "params_json", "TEXT NOT NULL DEFAULT '{}'"},
	{"widget_instances", "sort", "INTEGER NOT NULL DEFAULT 0"},
	{"widget_instances", "enabled", "INTEGER NOT NULL DEFAULT 1"},
	{"widget_instances", "size", "TEXT NOT NULL DEFAULT '1x1'"},
	{"github_repos", "sort", "INTEGER NOT NULL DEFAULT 0"},
	{"github_repos", "container_name", "TEXT NOT NULL DEFAULT ''"},
	{"github_repos", "version_override", "TEXT NOT NULL DEFAULT ''"},
	// notifications (pin + monthly archive)
	{"notifications", "pinned", "INTEGER NOT NULL DEFAULT 0"},
	{"notifications", "category_pinned", "INTEGER NOT NULL DEFAULT 0"},
	{"notifications", "archived_at", "TEXT NOT NULL DEFAULT ''"},
}

// addMissingColumns applies additiveColumns for the given tables
// (all tables when none are named), skipping tables that do not exist.
func addMissingColumns(db *sql.DB, tables ...string) error {
	want := map[string]bool{}
	for _, t := range tables {
		want[t] = true
	}
	exists := map[string]bool{}
	for _, c := range additiveColumns {
		if len(want) > 0 && !want[c.table] {
			continue
		}
		if _, checked := exists[c.table]; !checked {
			var n int
			err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`,
				c.table).Scan(&n)
			if err != nil {
				return err
			}
			exists[c.table] = n > 0
		}
		if !exists[c.table] {
			continue
		}
		rows, err := db.Query(`PRAGMA table_info(` + c.table + `)`)
		if err != nil {
			return err
		}
		found := false
		for rows.Next() {
			var cid int
			var name, typ string
			var notNull, pk int
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
				rows.Close()
				return err
			}
			if name == c.column {
				found = true
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if found {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE ` + c.table + ` ADD COLUMN ` + c.column + ` ` + c.decl); err != nil {
			return fmt.Errorf("add %s.%s: %w", c.table, c.column, err)
		}
	}
	return nil
}

func migrate(db *sql.DB) error {
	if err := addMissingColumns(db); err != nil {
		return err
	}
	if _, err := db.Exec(notificationSchema); err != nil {
		return err
	}
	// Existing notifications tables predate pinned/archived_at/category_pinned.
	if err := addMissingColumns(db, "notifications"); err != nil {
		return err
	}
	if err := ensureCategoryPinIndex(db); err != nil {
		return err
	}
	if _, err := db.Exec(ipLabelSchema); err != nil {
		return err
	}
	ensureContainerUniqueIndex(db)
	return nil
}

// ensureContainerUniqueIndex creates the partial unique index on
// cards(container_name) so one container binds to at most one card
// (wizard/autobind races then conflict instead of duplicating). If the
// existing data already has duplicate bindings the index is skipped
// (logged) rather than failing startup or silently clearing bindings;
// it is retried on every startup, so fixing the duplicates by hand
// lets it land later.
func ensureContainerUniqueIndex(db *sql.DB) {
	var dupes int
	err := db.QueryRow(`SELECT COUNT(*) FROM (
		SELECT container_name FROM cards
		WHERE TRIM(container_name) <> ''
		GROUP BY container_name HAVING COUNT(*) > 1)`).Scan(&dupes)
	if err != nil {
		log.Printf("store: container unique index check failed: %v", err)
		return
	}
	if dupes > 0 {
		log.Printf("store: %d container name(s) bound to multiple cards; "+
			"skipping unique index on cards(container_name) until duplicates are resolved", dupes)
		return
	}
	if _, err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_cards_container_name
		ON cards(container_name) WHERE container_name <> ''`); err != nil {
		log.Printf("store: create container unique index failed: %v", err)
	}
}

func (s *Store) Close() error { return s.db.Close() }

// DataDir returns the directory holding the SQLite file and cached media
// (wallpaper / site icons). It is the same directory operators back up.
func (s *Store) DataDir() string { return s.dataDir }

// seed runs once ever (guarded by meta flag) so deleting everything later
// does not resurrect the defaults on restart.
func (s *Store) seed() error {
	seeded, err := s.Meta("seeded")
	if err != nil {
		return err
	}
	if seeded == "1" {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO groups(name, sort) VALUES('常用服务', 0)`); err != nil {
		return err
	}
	for _, full := range SeedGitHubRepos {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO github_repos(full_name) VALUES(?)`, full); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO meta(key, value) VALUES('seeded', '1')
		ON CONFLICT(key) DO UPDATE SET value='1'`); err != nil {
		return err
	}
	return tx.Commit()
}

// --- meta / settings key-value ---

func (s *Store) Meta(key string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key=?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

func (s *Store) SetMeta(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO meta(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// SetMetaIfAbsent atomically sets key only when it is absent or empty,
// reporting whether this call won. It makes first-run setup race-free:
// two concurrent setup requests cannot both claim the password.
func (s *Store) SetMetaIfAbsent(key, value string) (bool, error) {
	res, err := s.db.Exec(`INSERT INTO meta(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value WHERE meta.value=''`,
		key, value)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *Store) Setting(key string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// --- sessions ---

// Sessions are stored as SHA-256 hashes of the cookie token, never the
// token itself: a leaked database does not yield usable session cookies
// (same treatment as API tokens). Callers keep passing the plaintext
// token; hashing happens here. Sessions issued before this change hold
// plaintext rows and simply stop validating (one forced re-login).

func hashSessionToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Store) CreateSession(token string, ttl time.Duration) error {
	s.PruneExpiredSessions()
	now := time.Now().UTC()
	_, err := s.db.Exec(`INSERT INTO sessions(token, created_at, expires_at) VALUES(?, ?, ?)`,
		hashSessionToken(token), now.Format(time.RFC3339), now.Add(ttl).Format(time.RFC3339))
	return err
}

// PruneExpiredSessions deletes every session row past its expiry.
// expires_at is RFC3339 UTC, so the string comparison is chronological.
// Best-effort: a failure here must not block startup or login.
func (s *Store) PruneExpiredSessions() {
	s.db.Exec(`DELETE FROM sessions WHERE expires_at < ?`,
		time.Now().UTC().Format(time.RFC3339))
}

func (s *Store) SessionValid(token string) bool {
	if token == "" {
		return false
	}
	hashed := hashSessionToken(token)
	var expires string
	err := s.db.QueryRow(`SELECT expires_at FROM sessions WHERE token=?`, hashed).Scan(&expires)
	if err != nil {
		return false
	}
	exp, err := time.Parse(time.RFC3339, expires)
	if err != nil || time.Now().UTC().After(exp) {
		s.db.Exec(`DELETE FROM sessions WHERE token=?`, hashed)
		return false
	}
	return true
}

func (s *Store) DeleteSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token=?`, hashSessionToken(token))
	return err
}

// DeleteOtherSessions invalidates every session except keep (password change).
func (s *Store) DeleteOtherSessions(keep string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token<>?`, hashSessionToken(keep))
	return err
}
