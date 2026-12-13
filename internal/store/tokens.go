package store

import (
	"database/sql"
	"time"
)

// APIToken is a long-lived credential for agents/scripts. Only the
// SHA-256 hash of the plaintext token is stored; Prefix is the first
// characters of the plaintext, kept for identification in lists.
type APIToken struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	Scope      string `json:"scope"` // "read" | "write"
	CreatedAt  string `json:"createdAt"`
	ExpiresAt  string `json:"expiresAt"`  // "" = never
	LastUsedAt string `json:"lastUsedAt"` // "" = never used

	Hash string `json:"-"`
}

const tokenCols = `id, name, prefix, hash, scope, created_at, expires_at, last_used_at`

func scanToken(rows interface{ Scan(...any) error }) (APIToken, error) {
	var t APIToken
	err := rows.Scan(&t.ID, &t.Name, &t.Prefix, &t.Hash, &t.Scope,
		&t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt)
	return t, err
}

func (s *Store) CreateAPIToken(name, prefix, hash, scope string, expiresAt time.Time) (APIToken, error) {
	expires := ""
	if !expiresAt.IsZero() {
		expires = expiresAt.UTC().Format(time.RFC3339)
	}
	res, err := s.db.Exec(`INSERT INTO api_tokens(name, prefix, hash, scope, created_at, expires_at)
		VALUES(?, ?, ?, ?, ?, ?)`,
		name, prefix, hash, scope, time.Now().UTC().Format(time.RFC3339), expires)
	if err != nil {
		return APIToken{}, err
	}
	id, _ := res.LastInsertId()
	return scanToken(s.db.QueryRow(`SELECT `+tokenCols+` FROM api_tokens WHERE id=?`, id))
}

func (s *Store) ListAPITokens() ([]APIToken, error) {
	rows, err := s.db.Query(`SELECT ` + tokenCols + ` FROM api_tokens ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// APITokenByHash looks up a token by its SHA-256 hex hash. Expired
// tokens are reported as not found (and lazily deleted).
func (s *Store) APITokenByHash(hash string) (APIToken, error) {
	t, err := scanToken(s.db.QueryRow(`SELECT `+tokenCols+` FROM api_tokens WHERE hash=?`, hash))
	if err == sql.ErrNoRows {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	if t.ExpiresAt != "" {
		if exp, perr := time.Parse(time.RFC3339, t.ExpiresAt); perr == nil && time.Now().UTC().After(exp) {
			s.db.Exec(`DELETE FROM api_tokens WHERE id=?`, t.ID)
			return APIToken{}, ErrNotFound
		}
	}
	return t, nil
}

// TouchAPIToken records last use, throttled to once a minute per token
// so hot paths do not write on every request.
func (s *Store) TouchAPIToken(t APIToken) {
	if t.LastUsedAt != "" {
		if last, err := time.Parse(time.RFC3339, t.LastUsedAt); err == nil &&
			time.Since(last) < time.Minute {
			return
		}
	}
	s.db.Exec(`UPDATE api_tokens SET last_used_at=? WHERE id=?`,
		time.Now().UTC().Format(time.RFC3339), t.ID)
}

func (s *Store) DeleteAPIToken(id int64) error {
	res, err := s.db.Exec(`DELETE FROM api_tokens WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
