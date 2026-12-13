// Package store is the SQLite data layer. All timestamps are stored as
// RFC3339 UTC strings; empty string means "never".
package store

import (
	"database/sql"
	"fmt"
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
	health_check_off INTEGER NOT NULL DEFAULT 0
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
	checked_at    TEXT NOT NULL DEFAULT ''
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
	if err := s.seed(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// additiveColumns are columns added after the first release. The schema
// const covers fresh databases; existing ones get them via ALTER TABLE
// (SQLite has no ADD COLUMN IF NOT EXISTS, so probe PRAGMA table_info).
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
}

func migrate(db *sql.DB) error {
	for _, c := range additiveColumns {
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

func (s *Store) CreateSession(token string, ttl time.Duration) error {
	now := time.Now().UTC()
	_, err := s.db.Exec(`INSERT INTO sessions(token, created_at, expires_at) VALUES(?, ?, ?)`,
		token, now.Format(time.RFC3339), now.Add(ttl).Format(time.RFC3339))
	return err
}

func (s *Store) SessionValid(token string) bool {
	if token == "" {
		return false
	}
	var expires string
	err := s.db.QueryRow(`SELECT expires_at FROM sessions WHERE token=?`, token).Scan(&expires)
	if err != nil {
		return false
	}
	exp, err := time.Parse(time.RFC3339, expires)
	if err != nil || time.Now().UTC().After(exp) {
		s.db.Exec(`DELETE FROM sessions WHERE token=?`, token)
		return false
	}
	return true
}

func (s *Store) DeleteSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token=?`, token)
	return err
}

// DeleteOtherSessions invalidates every session except keep (password change).
func (s *Store) DeleteOtherSessions(keep string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token<>?`, keep)
	return err
}
