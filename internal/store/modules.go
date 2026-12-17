package store

import (
	"database/sql"
	"encoding/json"
	"math"
	"time"
)

// Cert is a monitored TLS endpoint plus its last check snapshot.
type Cert struct {
	ID        int64    `json:"id"`
	Domain    string   `json:"domain"`
	Label     string   `json:"label"`
	Port      int      `json:"port"`
	NotAfter  string   `json:"notAfter"`
	Issuer    string   `json:"issuer"`
	Subject   string   `json:"subject"`
	SAN       []string `json:"san"`
	DaysLeft  *int     `json:"daysLeft"`
	LastError string   `json:"lastError"`
	CheckedAt string   `json:"checkedAt"`
}

// DaysLeft computes days until expiry, rounded up (ceil): a cert
// expiring in 23 hours has 1 day left, not 0 — floor would report
// "0 days" for almost a full day before actual expiry and trigger
// the expiring-soon alert a day early. Negative once expired
// (ceil: expired an hour ago is 0, a day ago is -1... exactly -24h
// is -1).
func DaysLeft(notAfter, now time.Time) int {
	return int(math.Ceil(notAfter.Sub(now).Hours() / 24))
}

func (c *Cert) fillDaysLeft(now time.Time) {
	c.DaysLeft = nil
	if c.NotAfter == "" {
		return
	}
	if t, err := time.Parse(time.RFC3339, c.NotAfter); err == nil {
		d := DaysLeft(t, now)
		c.DaysLeft = &d
	}
}

func scanCert(rows interface{ Scan(...any) error }) (Cert, error) {
	var c Cert
	var sanJSON string
	err := rows.Scan(&c.ID, &c.Domain, &c.Label, &c.Port, &c.NotAfter,
		&c.Issuer, &c.Subject, &sanJSON, &c.LastError, &c.CheckedAt)
	if err != nil {
		return c, err
	}
	c.SAN = []string{}
	json.Unmarshal([]byte(sanJSON), &c.SAN)
	if c.SAN == nil {
		c.SAN = []string{}
	}
	c.fillDaysLeft(time.Now().UTC())
	return c, nil
}

const certCols = `id, domain, label, port, not_after, issuer, subject, san_json, last_error, checked_at`

func (s *Store) ListCerts() ([]Cert, error) {
	rows, err := s.db.Query(`SELECT ` + certCols + ` FROM certs ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Cert{}
	for rows.Next() {
		c, err := scanCert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetCert(id int64) (Cert, error) {
	c, err := scanCert(s.db.QueryRow(`SELECT `+certCols+` FROM certs WHERE id=?`, id))
	if err == sql.ErrNoRows {
		return c, ErrNotFound
	}
	return c, err
}

func (s *Store) CreateCert(domain, label string, port int) (Cert, error) {
	res, err := s.db.Exec(`INSERT INTO certs(domain, label, port) VALUES(?, ?, ?)`, domain, label, port)
	if err != nil {
		return Cert{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetCert(id)
}

func (s *Store) DeleteCert(id int64) error {
	res, err := s.db.Exec(`DELETE FROM certs WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SaveCertSnapshot stores a successful (or verify-failed but readable)
// check. An empty NotAfter keeps the previous snapshot fields and only
// records the error, so a transient network failure never looks like expiry.
func (s *Store) SaveCertSnapshot(c Cert) error {
	sanJSON, _ := json.Marshal(c.SAN)
	checkedAt := time.Now().UTC().Format(time.RFC3339)
	if c.NotAfter == "" {
		_, err := s.db.Exec(`UPDATE certs SET last_error=?, checked_at=? WHERE id=?`,
			c.LastError, checkedAt, c.ID)
		return err
	}
	_, err := s.db.Exec(`UPDATE certs SET not_after=?, issuer=?, subject=?, san_json=?,
		last_error=?, checked_at=? WHERE id=?`,
		c.NotAfter, c.Issuer, c.Subject, string(sanJSON), c.LastError, checkedAt, c.ID)
	return err
}

// --- GitHub release monitoring ---

type Release struct {
	Tag         string `json:"tag"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	PublishedAt string `json:"publishedAt"`
	Prerelease  bool   `json:"prerelease"`
	Body        string `json:"body"`
}

type GithubRepo struct {
	ID         int64     `json:"id"`
	FullName   string    `json:"fullName"`
	Enabled    bool      `json:"enabled"`
	Sort       int       `json:"sort"`
	IsNew      bool      `json:"isNew"`
	LatestTag  string    `json:"latestTag"`
	LatestName string    `json:"latestName"`
	LatestURL  string    `json:"latestUrl"`
	LatestAt   string    `json:"latestAt"`
	LastError  string    `json:"lastError"`
	Releases   []Release `json:"releases"`
	// ContainerName optionally binds the repo to a Docker container
	// whose image identifies the running version; VersionOverride is
	// a manual current-version that wins over image detection.
	ContainerName   string `json:"containerName"`
	VersionOverride string `json:"versionOverride"`
	// Computed at read time by the API layer (not stored): the
	// resolved running version, where it came from
	// (manual|image-tag|image-label|revision), and how many formal
	// releases are newer (nil = cannot determine).
	CurrentVersion string `json:"currentVersion"`
	CurrentSource  string `json:"currentSource"`
	LagCount       *int   `json:"lagCount"`
	LagCapped      bool   `json:"lagCapped"`

	BaselineAt string `json:"-"`
	CheckedAt  string `json:"checkedAt"`
}

const repoCols = `id, full_name, enabled, releases_json, latest_tag, latest_name,
	latest_url, latest_at, last_error, baseline_at, checked_at, sort,
	container_name, version_override`

func scanRepo(rows interface{ Scan(...any) error }) (GithubRepo, error) {
	var r GithubRepo
	var enabled int
	var releasesJSON string
	err := rows.Scan(&r.ID, &r.FullName, &enabled, &releasesJSON, &r.LatestTag,
		&r.LatestName, &r.LatestURL, &r.LatestAt, &r.LastError, &r.BaselineAt, &r.CheckedAt, &r.Sort,
		&r.ContainerName, &r.VersionOverride)
	if err != nil {
		return r, err
	}
	r.Enabled = enabled != 0
	r.Releases = []Release{}
	json.Unmarshal([]byte(releasesJSON), &r.Releases)
	if r.Releases == nil {
		r.Releases = []Release{}
	}
	return r, nil
}

// fillIsNew: a repo is "new" when its latest release was published after
// both the repo's first-fetch baseline (first pull never counts) and the
// last time the user marked everything seen.
func (r *GithubRepo) fillIsNew(seenAt string) {
	r.IsNew = false
	if r.LatestAt == "" || r.BaselineAt == "" {
		return
	}
	latest, err := time.Parse(time.RFC3339, r.LatestAt)
	if err != nil {
		return
	}
	if base, err := time.Parse(time.RFC3339, r.BaselineAt); err == nil && !latest.After(base) {
		return
	}
	if seenAt != "" {
		if seen, err := time.Parse(time.RFC3339, seenAt); err == nil && !latest.After(seen) {
			return
		}
	}
	r.IsNew = true
}

func (s *Store) ListGithubRepos() ([]GithubRepo, error) {
	seenAt, err := s.Meta("github_seen_at")
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT ` + repoCols + ` FROM github_repos ORDER BY sort, full_name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GithubRepo{}
	for rows.Next() {
		r, err := scanRepo(rows)
		if err != nil {
			return nil, err
		}
		r.fillIsNew(seenAt)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetGithubRepo(id int64) (GithubRepo, error) {
	r, err := scanRepo(s.db.QueryRow(`SELECT `+repoCols+` FROM github_repos WHERE id=?`, id))
	if err == sql.ErrNoRows {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	seenAt, _ := s.Meta("github_seen_at")
	r.fillIsNew(seenAt)
	return r, nil
}

func (s *Store) CreateGithubRepo(fullName string) (GithubRepo, error) {
	res, err := s.db.Exec(`INSERT INTO github_repos(full_name, sort) VALUES(?, (SELECT COALESCE(MAX(sort),-1)+1 FROM github_repos))`, fullName)
	if err != nil {
		return GithubRepo{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetGithubRepo(id)
}

func (s *Store) DeleteGithubRepo(id int64) error {
	res, err := s.db.Exec(`DELETE FROM github_repos WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetGithubRepoEnabled(id int64, enabled bool) (GithubRepo, error) {
	v := 0
	if enabled {
		v = 1
	}
	res, err := s.db.Exec(`UPDATE github_repos SET enabled=? WHERE id=?`, v, id)
	if err != nil {
		return GithubRepo{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return GithubRepo{}, ErrNotFound
	}
	return s.GetGithubRepo(id)
}

// UpdateGithubRepoBinding sets the container binding and/or manual
// version override; nil leaves a field unchanged, "" clears it.
func (s *Store) UpdateGithubRepoBinding(id int64, containerName, versionOverride *string) (GithubRepo, error) {
	if containerName != nil {
		if _, err := s.db.Exec(`UPDATE github_repos SET container_name=? WHERE id=?`,
			*containerName, id); err != nil {
			return GithubRepo{}, err
		}
	}
	if versionOverride != nil {
		if _, err := s.db.Exec(`UPDATE github_repos SET version_override=? WHERE id=?`,
			*versionOverride, id); err != nil {
			return GithubRepo{}, err
		}
	}
	return s.GetGithubRepo(id)
}

// ReorderGithubRepos persists the monitor list order (ids in display order).
func (s *Store) ReorderGithubRepos(ids []int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE github_repos SET sort=? WHERE id=?`, i, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SaveGithubSnapshot stores a fetch result. BaselineAt is set on the first
// successful fetch only. On error (LastError set, Releases nil) the previous
// snapshot is kept.
func (s *Store) SaveGithubSnapshot(r GithubRepo) error {
	now := time.Now().UTC().Format(time.RFC3339)
	if r.Releases == nil {
		_, err := s.db.Exec(`UPDATE github_repos SET last_error=?, checked_at=? WHERE id=?`,
			r.LastError, now, r.ID)
		return err
	}
	releasesJSON, _ := json.Marshal(r.Releases)
	_, err := s.db.Exec(`UPDATE github_repos SET releases_json=?, latest_tag=?, latest_name=?,
		latest_url=?, latest_at=?, last_error=?, checked_at=?,
		baseline_at=CASE WHEN baseline_at='' THEN ? ELSE baseline_at END
		WHERE id=?`,
		string(releasesJSON), r.LatestTag, r.LatestName, r.LatestURL, r.LatestAt,
		r.LastError, now, now, r.ID)
	return err
}

// --- manual ports ---

type ManualPort struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Port  int    `json:"port"`
	Proto string `json:"proto"`
	Note  string `json:"note"`
}

func (s *Store) ListManualPorts() ([]ManualPort, error) {
	rows, err := s.db.Query(`SELECT id, name, port, proto, note FROM manual_ports ORDER BY port, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ManualPort{}
	for rows.Next() {
		var m ManualPort
		if err := rows.Scan(&m.ID, &m.Name, &m.Port, &m.Proto, &m.Note); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) getManualPort(id int64) (ManualPort, error) {
	var m ManualPort
	err := s.db.QueryRow(`SELECT id, name, port, proto, note FROM manual_ports WHERE id=?`, id).
		Scan(&m.ID, &m.Name, &m.Port, &m.Proto, &m.Note)
	if err == sql.ErrNoRows {
		return m, ErrNotFound
	}
	return m, err
}

func (s *Store) CreateManualPort(m ManualPort) (ManualPort, error) {
	res, err := s.db.Exec(`INSERT INTO manual_ports(name, port, proto, note) VALUES(?, ?, ?, ?)`,
		m.Name, m.Port, m.Proto, m.Note)
	if err != nil {
		return ManualPort{}, err
	}
	id, _ := res.LastInsertId()
	return s.getManualPort(id)
}

func (s *Store) UpdateManualPort(m ManualPort) (ManualPort, error) {
	res, err := s.db.Exec(`UPDATE manual_ports SET name=?, port=?, proto=?, note=? WHERE id=?`,
		m.Name, m.Port, m.Proto, m.Note, m.ID)
	if err != nil {
		return ManualPort{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ManualPort{}, ErrNotFound
	}
	return s.getManualPort(m.ID)
}

func (s *Store) DeleteManualPort(id int64) error {
	res, err := s.db.Exec(`DELETE FROM manual_ports WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- port list blocklist (containers hidden from the ports console) ---

// BlockedContainer is one container name hidden from the port list.
type BlockedContainer struct {
	Name      string `json:"name"`
	CreatedAt string `json:"createdAt"`
}

func (s *Store) ListBlockedContainers() ([]BlockedContainer, error) {
	rows, err := s.db.Query(`SELECT name, created_at FROM port_blocked_containers ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BlockedContainer{}
	for rows.Next() {
		var b BlockedContainer
		if err := rows.Scan(&b.Name, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// BlockContainer hides a container (by name, stable across recreation)
// from the port list. Idempotent.
func (s *Store) BlockContainer(name string) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO port_blocked_containers(name, created_at)
		VALUES(?, ?)`, name, time.Now().UTC().Format(time.RFC3339))
	return err
}

// UnblockContainer restores a blocked container to the port list.
func (s *Store) UnblockContainer(name string) error {
	res, err := s.db.Exec(`DELETE FROM port_blocked_containers WHERE name=?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// BlockContainers hides many containers at once (batch block from the
// ports console). Idempotent; returns how many were newly blocked.
func (s *Store) BlockContainers(names []string) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339)
	n := 0
	for _, name := range names {
		res, err := tx.Exec(`INSERT OR IGNORE INTO port_blocked_containers(name, created_at)
			VALUES(?, ?)`, name, now)
		if err != nil {
			return 0, err
		}
		if c, _ := res.RowsAffected(); c > 0 {
			n++
		}
	}
	return n, tx.Commit()
}

// UnblockContainers restores many blocked containers at once.
// Missing names are ignored; returns how many were restored.
func (s *Store) UnblockContainers(names []string) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n := 0
	for _, name := range names {
		res, err := tx.Exec(`DELETE FROM port_blocked_containers WHERE name=?`, name)
		if err != nil {
			return 0, err
		}
		if c, _ := res.RowsAffected(); c > 0 {
			n++
		}
	}
	return n, tx.Commit()
}
