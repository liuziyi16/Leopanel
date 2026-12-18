package store

import (
	"database/sql"
	"encoding/json"
	"sort"
	"time"
)

func substr10(s string) string {
	if len(s) > 10 {
		return s[:10]
	}
	return s
}

// localDayOf converts an RFC3339 (UTC) timestamp to its local calendar
// day; a bare YYYY-MM-DD passes through. "" when unparsable/empty.
func localDayOf(v string, loc *time.Location) string {
	if v == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.In(loc).Format("2006-01-02")
	}
	if _, err := time.Parse("2006-01-02", substr10(v)); err == nil {
		return substr10(v)
	}
	return ""
}

// WidgetInstance is one placed widget on the homepage. Params is the
// free-form per-instance configuration (validated against the widget's
// params schema in the api/widgets layer before it reaches the store).
type WidgetInstance struct {
	ID       int64          `json:"id"`
	WidgetID string         `json:"widgetId"`
	Params   map[string]any `json:"params"`
	Sort     int            `json:"sort"`
	Enabled  bool           `json:"enabled"`
	Size     string         `json:"size"` // 1x1 | 2x1 | 2x2
}

const widgetSchema = `
CREATE TABLE IF NOT EXISTS widget_instances (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	widget_id   TEXT NOT NULL,
	params_json TEXT NOT NULL DEFAULT '{}',
	sort        INTEGER NOT NULL DEFAULT 0,
	enabled     INTEGER NOT NULL DEFAULT 1,
	size        TEXT NOT NULL DEFAULT '1x1'
);
`

// seedWidgetInstances is the first-run homepage layout. The health-check
// URLs point at the NAS hostname (the panel runs in a container, so
// 127.0.0.1 would be the container itself); both are editable per instance.
var seedWidgetInstances = []struct {
	widgetID string
	params   map[string]any
	size     string
}{
	{"nas-status", map[string]any{}, "2x1"},
	{"docker-containers", map[string]any{}, "2x1"},
	{"health-check", map[string]any{"name": "NocoDB", "url": "http://ds923plus:8090/api/v1/health"}, "1x1"},
	{"health-check", map[string]any{"name": "记账同步 sidecar", "url": "http://ds923plus:8091/"}, "1x1"},
	{"todo-summary", map[string]any{}, "2x1"},
	{"magpie-usage", map[string]any{}, "2x1"},
}

// EnsureWidgetTables creates the widget tables and seeds the default
// instances exactly once (meta flag, so deleting them all later does not
// resurrect them). Safe to call on every startup / route registration.
func (s *Store) EnsureWidgetTables() error {
	if _, err := s.db.Exec(widgetSchema); err != nil {
		return err
	}
	if err := addMissingColumns(s.db, "widget_instances"); err != nil {
		return err
	}
	seeded, err := s.Meta("widgets_seeded")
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
	for i, seed := range seedWidgetInstances {
		paramsJSON, _ := json.Marshal(seed.params)
		if _, err := tx.Exec(`INSERT INTO widget_instances(widget_id, params_json, sort, enabled, size)
			VALUES(?, ?, ?, 1, ?)`, seed.widgetID, string(paramsJSON), i, seed.size); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO meta(key, value) VALUES('widgets_seeded', '1')
		ON CONFLICT(key) DO UPDATE SET value='1'`); err != nil {
		return err
	}
	return tx.Commit()
}

const widgetInstanceCols = `id, widget_id, params_json, sort, enabled, size`

func scanWidgetInstance(rows interface{ Scan(...any) error }) (WidgetInstance, error) {
	var inst WidgetInstance
	var paramsJSON string
	var enabled int
	err := rows.Scan(&inst.ID, &inst.WidgetID, &paramsJSON, &inst.Sort, &enabled, &inst.Size)
	if err != nil {
		return inst, err
	}
	inst.Enabled = enabled != 0
	inst.Params = map[string]any{}
	json.Unmarshal([]byte(paramsJSON), &inst.Params)
	if inst.Params == nil {
		inst.Params = map[string]any{}
	}
	if inst.Size == "" {
		inst.Size = "1x1"
	}
	return inst, nil
}

func (s *Store) ListWidgetInstances() ([]WidgetInstance, error) {
	rows, err := s.db.Query(`SELECT ` + widgetInstanceCols + ` FROM widget_instances ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WidgetInstance{}
	for rows.Next() {
		inst, err := scanWidgetInstance(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inst)
	}
	return out, rows.Err()
}

func (s *Store) GetWidgetInstance(id int64) (WidgetInstance, error) {
	inst, err := scanWidgetInstance(s.db.QueryRow(
		`SELECT `+widgetInstanceCols+` FROM widget_instances WHERE id=?`, id))
	if err == sql.ErrNoRows {
		return inst, ErrNotFound
	}
	return inst, err
}

func (s *Store) CreateWidgetInstance(inst WidgetInstance) (WidgetInstance, error) {
	paramsJSON, _ := json.Marshal(inst.Params)
	enabled := 0
	if inst.Enabled {
		enabled = 1
	}
	res, err := s.db.Exec(`INSERT INTO widget_instances(widget_id, params_json, sort, enabled, size)
		VALUES(?, ?, (SELECT COALESCE(MAX(sort), -1) + 1 FROM widget_instances), ?, ?)`,
		inst.WidgetID, string(paramsJSON), enabled, inst.Size)
	if err != nil {
		return WidgetInstance{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetWidgetInstance(id)
}

// UpdateWidgetInstance replaces params/enabled/size (widget_id is immutable).
func (s *Store) UpdateWidgetInstance(inst WidgetInstance) (WidgetInstance, error) {
	paramsJSON, _ := json.Marshal(inst.Params)
	enabled := 0
	if inst.Enabled {
		enabled = 1
	}
	res, err := s.db.Exec(`UPDATE widget_instances SET params_json=?, enabled=?, size=? WHERE id=?`,
		string(paramsJSON), enabled, inst.Size, inst.ID)
	if err != nil {
		return WidgetInstance{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return WidgetInstance{}, ErrNotFound
	}
	return s.GetWidgetInstance(inst.ID)
}

func (s *Store) DeleteWidgetInstance(id int64) error {
	res, err := s.db.Exec(`DELETE FROM widget_instances WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ReorderWidgetInstances(ids []int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE widget_instances SET sort=? WHERE id=?`, i, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// --- cross-module reads for widgets (todo / magpie) ---
//
// These read tables owned by other modules defensively: the table may not
// exist yet (module not merged / not seeded), in which case the widget
// renders an empty/unconfigured state instead of erroring.

func (s *Store) tableExists(name string) bool {
	var n int
	err := s.db.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n)
	return err == nil && n > 0
}

// TodoSummaryData backs the todo-summary widget. "Today" is my_day_date or
// a due date of today (local time); overdue is a past due date. Done and
// soft-deleted rows never count.
type TodoSummaryData struct {
	Available    bool              `json:"available"`
	TodayCount   int               `json:"todayCount"`
	OverdueCount int               `json:"overdueCount"`
	Items        []TodoSummaryItem `json:"items"`
}

type TodoSummaryItem struct {
	Title     string `json:"title"`
	Important bool   `json:"important"`
	DueAt     string `json:"dueAt"`
	MyDayDate string `json:"myDayDate"`
	Overdue   bool   `json:"overdue"`
}

func (s *Store) WidgetTodoSummary(now time.Time) (TodoSummaryData, error) {
	out := TodoSummaryData{Items: []TodoSummaryItem{}}
	if !s.tableExists("todos") {
		return out, nil
	}
	out.Available = true
	today := now.Format("2006-01-02")
	// due_at is RFC3339 UTC while my_day_date is a local calendar date, so
	// day classification happens in Go after converting due_at to local
	// time — substr() on the UTC string would misclassify near midnight.
	rows, err := s.db.Query(`SELECT title, COALESCE(important,0),
			COALESCE(due_at,''), COALESCE(my_day_date,'')
		FROM todos
		WHERE COALESCE(done_at,'')='' AND COALESCE(deleted_at,'')=''
			AND (substr(COALESCE(my_day_date,''),1,10)=? OR COALESCE(due_at,'')<>'')
		ORDER BY id LIMIT 1000`, today)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	type candidate struct {
		item   TodoSummaryItem
		dueDay string
	}
	var candidates []candidate
	for rows.Next() {
		var item TodoSummaryItem
		var important int
		if err := rows.Scan(&item.Title, &important, &item.DueAt, &item.MyDayDate); err != nil {
			return out, err
		}
		item.Important = important != 0
		dueDay := localDayOf(item.DueAt, now.Location())
		isToday := substr10(item.MyDayDate) == today || dueDay == today
		item.Overdue = dueDay != "" && dueDay < today
		if item.Overdue {
			out.OverdueCount++
		}
		if isToday && !item.Overdue {
			out.TodayCount++
		}
		if isToday || item.Overdue {
			candidates = append(candidates, candidate{item, dueDay})
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.item.Overdue != b.item.Overdue {
			return a.item.Overdue
		}
		if a.item.Important != b.item.Important {
			return a.item.Important
		}
		ad, bd := a.dueDay, b.dueDay
		if ad == "" {
			ad = "9999-99-99"
		}
		if bd == "" {
			bd = "9999-99-99"
		}
		return ad < bd
	})
	for i, c := range candidates {
		if i >= 5 {
			break
		}
		out.Items = append(out.Items, c.item)
	}
	return out, nil
}

// MagpieCacheData backs the magpie-usage widget. The usage module owns the
// magpie_cache(key, value, fetched_at) table; until it writes rows (or the
// table exists at all) the widget reports configured=false. Value is the
// parsed JSON payload when it parses, else the raw string.
type MagpieCacheData struct {
	Configured bool   `json:"configured"`
	FetchedAt  string `json:"fetchedAt"`
	// Stale: the newest snapshot is older than the usage cache TTL
	// would allow, i.e. nobody has refreshed it recently (console
	// tab not opened / magpie down) — the widget should say so
	// instead of presenting old numbers as current.
	Stale   bool                        `json:"stale"`
	Entries map[string]MagpieCacheEntry `json:"entries"`
}

type MagpieCacheEntry struct {
	Value     any    `json:"value"`
	FetchedAt string `json:"fetchedAt"`
}

func (s *Store) WidgetMagpieCache() (MagpieCacheData, error) {
	out := MagpieCacheData{Entries: map[string]MagpieCacheEntry{}}
	if !s.tableExists("magpie_cache") {
		return out, nil
	}
	rows, err := s.db.Query(`SELECT key, COALESCE(value,''), COALESCE(fetched_at,'') FROM magpie_cache`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, raw, fetchedAt string
		if err := rows.Scan(&key, &raw, &fetchedAt); err != nil {
			return out, err
		}
		var parsed any
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			parsed = raw
		}
		if key == "usage" {
			parsed = normalizeMagpieSnapshot(parsed)
		}
		out.Entries[key] = MagpieCacheEntry{Value: parsed, FetchedAt: fetchedAt}
		if fetchedAt > out.FetchedAt {
			out.FetchedAt = fetchedAt
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	out.Configured = len(out.Entries) > 0
	if out.Configured {
		if fetched, err := time.Parse(time.RFC3339, out.FetchedAt); err != nil ||
			time.Since(fetched) > 15*time.Minute {
			out.Stale = true
		}
	}
	return out, nil
}

// normalizeMagpieSnapshot repairs a persisted magpie usage snapshot
// written before the fetch path guaranteed non-null quotas/usage:
// a stale fallback must not keep serving "quotas":null (frontend
// .length crash) just because magpie is down and nothing overwrites
// the row. quotas becomes [] and null usage periods become {}.
func normalizeMagpieSnapshot(parsed any) any {
	obj, ok := parsed.(map[string]any)
	if !ok {
		if parsed == nil {
			return map[string]any{"usage": map[string]any{}, "quotas": []any{}}
		}
		return parsed
	}
	if _, isArray := obj["quotas"].([]any); !isArray {
		obj["quotas"] = []any{}
	}
	usage, ok := obj["usage"].(map[string]any)
	if !ok {
		obj["usage"] = map[string]any{}
		return obj
	}
	for period, value := range usage {
		if value == nil {
			usage[period] = map[string]any{}
		}
	}
	return obj
}
