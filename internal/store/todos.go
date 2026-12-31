package store

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Todo module (MS To Do lite): smart lists + custom lists, subtasks
// nested up to MaxTodoDepth levels via parent_id self-reference,
// repeat rules that spawn the next occurrence on completion, and a
// trash bin (deleted_at) with restore/purge. Reminders are in-panel
// only (the remind flag just marks the task); no external sync.
//
// Time conventions follow the rest of the store: due_at/done_at/
// deleted_at/created_at are RFC3339 UTC strings, empty = unset.
// my_day_date is a local calendar date "2006-01-02" (the user's day,
// not UTC's), so callers pass "today" in local time where needed.

const MaxTodoDepth = 5

// ErrTodoInvalid marks caller-fixable input (bad title/date/rule,
// depth overflow, cycle, deleting the last list). The API maps it to
// 400 with the wrapped message.
var ErrTodoInvalid = errors.New("invalid todo")

func todoInvalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrTodoInvalid, fmt.Sprintf(format, args...))
}

type TodoList struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
	Sort  int    `json:"sort"`
	Count int    `json:"count"` // unfinished, non-deleted tasks in the list
}

type Todo struct {
	ID         int64  `json:"id"`
	ListID     int64  `json:"listId"`
	ParentID   int64  `json:"parentId"` // 0 = root
	Title      string `json:"title"`
	Note       string `json:"note"`
	Important  bool   `json:"important"`
	MyDayDate  string `json:"myDayDate"` // "2006-01-02" local date or ""
	DueAt      string `json:"dueAt"`     // RFC3339 UTC or ""
	RepeatRule string `json:"repeatRule"`
	Remind     bool   `json:"remind"`
	DoneAt     string `json:"doneAt"`
	DeletedAt  string `json:"deletedAt"`
	Sort       int    `json:"sort"`
	CreatedAt  string `json:"createdAt"`
	// SpawnedFrom is the id of the completed occurrence that spawned
	// this one via its repeat rule (0 = not spawned). Internal
	// bookkeeping for un-complete cleanup; not serialized.
	SpawnedFrom int64  `json:"-"`
	Children    []Todo `json:"children"`
}

// SmartCounts feeds the sidebar badges. myDay/important/planned count
// unfinished tasks; done/trash count everything in that state.
type SmartCounts struct {
	MyDay     int `json:"myDay"`
	Important int `json:"important"`
	Planned   int `json:"planned"`
	Done      int `json:"done"`
	Trash     int `json:"trash"`
}

type TodoHomeSummaryItem struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	DueAt     string `json:"dueAt"`
	Important bool   `json:"important"`
}

type TodoHomeSummary struct {
	MyDayCount   int                   `json:"myDayCount"`
	OverdueCount int                   `json:"overdueCount"`
	Items        []TodoHomeSummaryItem `json:"items"`
}

const todoSchema = `
CREATE TABLE IF NOT EXISTS todo_lists (
	id    INTEGER PRIMARY KEY AUTOINCREMENT,
	name  TEXT NOT NULL,
	color TEXT NOT NULL DEFAULT '#2563eb',
	sort  INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS todos (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	list_id     INTEGER NOT NULL REFERENCES todo_lists(id),
	parent_id   INTEGER NOT NULL DEFAULT 0,
	title       TEXT NOT NULL,
	note        TEXT NOT NULL DEFAULT '',
	important   INTEGER NOT NULL DEFAULT 0,
	my_day_date TEXT NOT NULL DEFAULT '',
	due_at      TEXT NOT NULL DEFAULT '',
	repeat_rule TEXT NOT NULL DEFAULT '',
	remind      INTEGER NOT NULL DEFAULT 0,
	done_at     TEXT NOT NULL DEFAULT '',
	deleted_at  TEXT NOT NULL DEFAULT '',
	sort        INTEGER NOT NULL DEFAULT 0,
	created_at  TEXT NOT NULL DEFAULT '',
	spawned_from INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_todos_list ON todos(list_id);
CREATE INDEX IF NOT EXISTS idx_todos_parent ON todos(parent_id);
`

// EnsureTodoTables creates the todo tables if needed and seeds the
// default list 「任务」 exactly once (meta-guarded, so deleting every
// list later does not resurrect it — though the last list cannot be
// deleted anyway). Idempotent; safe to call on every request until
// the integrator wires it into store.Open.
func (s *Store) EnsureTodoTables() error {
	if _, err := s.db.Exec(todoSchema); err != nil {
		return fmt.Errorf("apply todo schema: %w", err)
	}
	if err := addMissingColumns(s.db, "todos", "todo_lists"); err != nil {
		return err
	}
	seeded, err := s.Meta("todo_seeded")
	if err != nil {
		return err
	}
	if seeded == "1" {
		return nil
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM todo_lists`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if _, err := s.db.Exec(
			`INSERT INTO todo_lists(name, color, sort) VALUES('任务', '#2563eb', 0)`); err != nil {
			return err
		}
	}
	return s.SetMeta("todo_seeded", "1")
}

// --- validation helpers ---

func validTodoTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return "", todoInvalid("任务标题不能为空")
	}
	if len([]rune(title)) > 500 {
		return "", todoInvalid("任务标题过长（上限 500 字）")
	}
	return title, nil
}

func validListName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", todoInvalid("清单名不能为空")
	}
	if len([]rune(name)) > 100 {
		return "", todoInvalid("清单名过长（上限 100 字）")
	}
	return name, nil
}

func validColor(color string) (string, error) {
	color = strings.TrimSpace(color)
	if color == "" {
		return "#2563eb", nil
	}
	if len(color) != 7 || color[0] != '#' {
		return "", todoInvalid("颜色需为 #rrggbb 格式")
	}
	for _, c := range color[1:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return "", todoInvalid("颜色需为 #rrggbb 格式")
		}
	}
	return strings.ToLower(color), nil
}

func validMyDayDate(d string) (string, error) {
	d = strings.TrimSpace(d)
	if d == "" {
		return "", nil
	}
	if _, err := time.Parse("2006-01-02", d); err != nil {
		return "", todoInvalid("myDayDate 需为 YYYY-MM-DD 格式")
	}
	return d, nil
}

// validDueAt normalizes to RFC3339 UTC.
func validDueAt(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return "", todoInvalid("dueAt 需为 RFC3339 时间")
	}
	return t.UTC().Format(time.RFC3339), nil
}

// ParseRepeatRule parses "", "daily|weekly|monthly|yearly" and
// "every:N:day|week|month|year" into (n, unit). ok=false for "".
func ParseRepeatRule(rule string) (n int, unit string, ok bool, err error) {
	rule = strings.TrimSpace(strings.ToLower(rule))
	switch rule {
	case "":
		return 0, "", false, nil
	case "daily":
		return 1, "day", true, nil
	case "weekly":
		return 1, "week", true, nil
	case "monthly":
		return 1, "month", true, nil
	case "yearly":
		return 1, "year", true, nil
	}
	parts := strings.Split(rule, ":")
	if len(parts) == 3 && parts[0] == "every" {
		n, convErr := strconv.Atoi(parts[1])
		if convErr != nil || n < 1 || n > 365 {
			return 0, "", false, todoInvalid("重复间隔 N 需为 1–365 的整数")
		}
		switch parts[2] {
		case "day", "week", "month", "year":
			return n, parts[2], true, nil
		}
	}
	return 0, "", false, todoInvalid("重复规则无效：%s", rule)
}

func validRepeatRule(rule string) (string, error) {
	rule = strings.TrimSpace(strings.ToLower(rule))
	if _, _, _, err := ParseRepeatRule(rule); err != nil {
		return "", err
	}
	return rule, nil
}

// NextRepeatTime advances from by one repeat interval, in from's
// location. Month/year steps clamp to the target month's last day
// (Jan 31 → Feb 28, Feb 29 → Feb 28 next year).
func NextRepeatTime(rule string, from time.Time) (time.Time, error) {
	n, unit, ok, err := ParseRepeatRule(rule)
	if err != nil {
		return time.Time{}, err
	}
	if !ok {
		return time.Time{}, todoInvalid("没有重复规则")
	}
	switch unit {
	case "day":
		return from.AddDate(0, 0, n), nil
	case "week":
		return from.AddDate(0, 0, 7*n), nil
	case "month":
		return addMonthsClamped(from, n), nil
	case "year":
		return addMonthsClamped(from, 12*n), nil
	}
	return time.Time{}, todoInvalid("重复规则无效：%s", rule)
}

func addMonthsClamped(t time.Time, months int) time.Time {
	y, m, d := t.Date()
	total := int(m) - 1 + months
	y += total / 12
	m = time.Month(total%12 + 1)
	// Last day of target month: day 0 of the following month.
	last := time.Date(y, m+1, 0, 0, 0, 0, 0, t.Location()).Day()
	if d > last {
		d = last
	}
	return time.Date(y, m, d, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
}

// nextRepeatAfter advances base by the repeat rule until the result is
// strictly after now, so completing a long-overdue daily task spawns
// tomorrow's occurrence, not one still in the past (which would need
// one completion per missed day to catch up). anchorDay preserves the
// month-end anchor across clamped months (Jan 31 → Feb 28 → Mar 31):
// pass the original due day-of-month, 0 = use base's day.
func nextRepeatAfter(rule string, base, now time.Time, anchorDay int) (time.Time, error) {
	n, unit, ok, err := ParseRepeatRule(rule)
	if err != nil {
		return time.Time{}, err
	}
	if !ok {
		return time.Time{}, todoInvalid("没有重复规则")
	}
	switch unit {
	case "day", "week":
		step := n
		if unit == "week" {
			step = 7 * n
		}
		next := base.AddDate(0, 0, step)
		if !next.After(now) {
			// Jump arithmetically instead of iterating per missed day.
			missed := int(now.Sub(next).Hours()) / (24 * step)
			next = next.AddDate(0, 0, missed*step)
			for !next.After(now) {
				next = next.AddDate(0, 0, step)
			}
		}
		return next, nil
	case "month", "year":
		stepMonths := n
		if unit == "year" {
			stepMonths = 12 * n
		}
		if anchorDay < 1 || anchorDay > 31 {
			anchorDay = base.Day()
		}
		for total := stepMonths; ; total += stepMonths {
			y, m, _ := base.Date()
			idx := int(m) - 1 + total
			y += idx / 12
			m = time.Month(idx%12 + 1)
			last := time.Date(y, m+1, 0, 0, 0, 0, 0, base.Location()).Day()
			d := anchorDay
			if d > last {
				d = last
			}
			next := time.Date(y, m, d, base.Hour(), base.Minute(),
				base.Second(), base.Nanosecond(), base.Location())
			if next.After(now) {
				return next, nil
			}
			if total > 12*200 { // 200 years of catch-up: give up, use it
				return next, nil
			}
		}
	}
	return time.Time{}, todoInvalid("重复规则无效：%s", rule)
}

// ValidateTodoListInput normalizes a backup-imported todo list
// (same rules as CreateTodoList).
func ValidateTodoListInput(name, color string) (string, string, error) {
	name, err := validListName(name)
	if err != nil {
		return "", "", err
	}
	color, err = validColor(color)
	return name, color, err
}

// ValidateBackupTodo normalizes one backup-imported todo with the
// same field rules as create/update (title/my-day/due/repeat), plus
// timestamp parsing for the lifecycle fields a backup carries.
// Tree shape (parent exists, same list, depth, cycles) is validated
// by the caller, which sees the whole file.
func ValidateBackupTodo(t BackupTodo) (BackupTodo, error) {
	var err error
	if t.Title, err = validTodoTitle(t.Title); err != nil {
		return t, err
	}
	if len([]rune(t.Note)) > 100000 {
		return t, todoInvalid("任务备注过长（上限 100000 字）")
	}
	if t.MyDayDate, err = validMyDayDate(t.MyDayDate); err != nil {
		return t, err
	}
	if t.DueAt, err = validDueAt(t.DueAt); err != nil {
		return t, err
	}
	if t.RepeatRule, err = validRepeatRule(t.RepeatRule); err != nil {
		return t, err
	}
	for _, f := range []struct {
		name string
		dst  *string
	}{
		{"doneAt", &t.DoneAt}, {"deletedAt", &t.DeletedAt}, {"createdAt", &t.CreatedAt},
	} {
		v := strings.TrimSpace(*f.dst)
		if v == "" {
			*f.dst = ""
			continue
		}
		parsed, perr := time.Parse(time.RFC3339, v)
		if perr != nil {
			return t, todoInvalid("%s 需为 RFC3339 时间", f.name)
		}
		*f.dst = parsed.UTC().Format(time.RFC3339)
	}
	return t, nil
}

// --- row loading / tree helpers ---

const todoCols = `id, list_id, parent_id, title, note, important, my_day_date,
	due_at, repeat_rule, remind, done_at, deleted_at, sort, created_at, spawned_from`

func scanTodo(rows interface{ Scan(...any) error }) (Todo, error) {
	var t Todo
	var important, remind int
	err := rows.Scan(&t.ID, &t.ListID, &t.ParentID, &t.Title, &t.Note,
		&important, &t.MyDayDate, &t.DueAt, &t.RepeatRule, &remind,
		&t.DoneAt, &t.DeletedAt, &t.Sort, &t.CreatedAt, &t.SpawnedFrom)
	t.Important = important != 0
	t.Remind = remind != 0
	t.Children = []Todo{}
	return t, err
}

func (s *Store) loadAllTodos() ([]Todo, error) {
	rows, err := s.db.Query(`SELECT ` + todoCols + ` FROM todos ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Todo{}
	for rows.Next() {
		t, err := scanTodo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) getTodo(id int64) (Todo, error) {
	t, err := scanTodo(s.db.QueryRow(`SELECT `+todoCols+` FROM todos WHERE id=?`, id))
	if err == sql.ErrNoRows {
		return t, ErrNotFound
	}
	return t, err
}

// GetTodo returns one todo without children populated.
func (s *Store) GetTodo(id int64) (Todo, error) { return s.getTodo(id) }

func indexTodos(all []Todo) map[int64]*Todo {
	byID := make(map[int64]*Todo, len(all))
	for i := range all {
		byID[all[i].ID] = &all[i]
	}
	return byID
}

// depthOf: root = 1. Guards against corrupt cycles.
func depthOf(id int64, byID map[int64]*Todo) int {
	depth := 0
	for cur := byID[id]; cur != nil && depth <= MaxTodoDepth+1; cur = byID[cur.ParentID] {
		depth++
		if cur.ParentID == 0 {
			break
		}
	}
	return depth
}

func childrenMap(all []Todo) map[int64][]int64 {
	kids := map[int64][]int64{}
	for _, t := range all {
		if t.ParentID != 0 {
			kids[t.ParentID] = append(kids[t.ParentID], t.ID)
		}
	}
	return kids
}

// subtreeIDs returns id plus all descendant ids (cycle-safe).
func subtreeIDs(id int64, kids map[int64][]int64) []int64 {
	out := []int64{}
	seen := map[int64]bool{}
	stack := []int64{id}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[cur] {
			continue
		}
		seen[cur] = true
		out = append(out, cur)
		stack = append(stack, kids[cur]...)
	}
	return out
}

// heightOf: longest downward chain starting at id (leaf = 1).
func heightOf(id int64, kids map[int64][]int64, seen map[int64]bool) int {
	if seen[id] {
		return 0
	}
	seen[id] = true
	defer delete(seen, id)
	max := 0
	for _, c := range kids[id] {
		if h := heightOf(c, kids, seen); h > max {
			max = h
		}
	}
	return max + 1
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func idsToArgs(ids []int64) []any {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return args
}

// --- lists ---

func (s *Store) getTodoList(id int64) (TodoList, error) {
	var l TodoList
	err := s.db.QueryRow(`SELECT id, name, color, sort FROM todo_lists WHERE id=?`, id).
		Scan(&l.ID, &l.Name, &l.Color, &l.Sort)
	if err == sql.ErrNoRows {
		return l, ErrNotFound
	}
	return l, err
}

func (s *Store) listTodoLists() ([]TodoList, error) {
	rows, err := s.db.Query(`SELECT id, name, color, sort FROM todo_lists ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TodoList{}
	for rows.Next() {
		var l TodoList
		if err := rows.Scan(&l.ID, &l.Name, &l.Color, &l.Sort); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// TodoListsWithCounts returns custom lists (with unfinished counts)
// plus the smart-list badges for the given local today.
func (s *Store) TodoListsWithCounts(today string) ([]TodoList, SmartCounts, error) {
	lists, err := s.listTodoLists()
	if err != nil {
		return nil, SmartCounts{}, err
	}
	all, err := s.loadAllTodos()
	if err != nil {
		return nil, SmartCounts{}, err
	}
	var smart SmartCounts
	countByList := map[int64]int{}
	for _, t := range all {
		if t.DeletedAt != "" {
			smart.Trash++
			continue
		}
		if t.DoneAt != "" {
			smart.Done++
			continue
		}
		countByList[t.ListID]++
		if t.MyDayDate == today {
			smart.MyDay++
		}
		if t.Important {
			smart.Important++
		}
		if t.DueAt != "" {
			smart.Planned++
		}
	}
	for i := range lists {
		lists[i].Count = countByList[lists[i].ID]
	}
	return lists, smart, nil
}

func (s *Store) CreateTodoList(name, color string) (TodoList, error) {
	name, err := validListName(name)
	if err != nil {
		return TodoList{}, err
	}
	color, err = validColor(color)
	if err != nil {
		return TodoList{}, err
	}
	res, err := s.db.Exec(`INSERT INTO todo_lists(name, color, sort)
		VALUES(?, ?, (SELECT COALESCE(MAX(sort), -1) + 1 FROM todo_lists))`, name, color)
	if err != nil {
		return TodoList{}, err
	}
	id, _ := res.LastInsertId()
	return s.getTodoList(id)
}

// UpdateTodoList patches name/color; empty string keeps the old value
// for name, color "" also keeps (use a real color to change it).
func (s *Store) UpdateTodoList(id int64, name, color string) (TodoList, error) {
	cur, err := s.getTodoList(id)
	if err != nil {
		return TodoList{}, err
	}
	if strings.TrimSpace(name) != "" {
		if cur.Name, err = validListName(name); err != nil {
			return TodoList{}, err
		}
	}
	if strings.TrimSpace(color) != "" {
		if cur.Color, err = validColor(color); err != nil {
			return TodoList{}, err
		}
	}
	if _, err := s.db.Exec(`UPDATE todo_lists SET name=?, color=? WHERE id=?`,
		cur.Name, cur.Color, id); err != nil {
		return TodoList{}, err
	}
	return s.getTodoList(id)
}

// DeleteTodoList removes a list and moves its tasks (including
// trashed ones, so restore still works) into the earliest remaining
// list — normally the seeded 「任务」. The last remaining list cannot
// be deleted, so tasks always have a home.
func (s *Store) DeleteTodoList(id int64) error {
	if _, err := s.getTodoList(id); err != nil {
		return err
	}
	lists, err := s.listTodoLists()
	if err != nil {
		return err
	}
	if len(lists) <= 1 {
		return todoInvalid("至少保留一个清单，不能删除最后一个")
	}
	var target int64
	for _, l := range lists {
		if l.ID != id {
			target = l.ID
			break
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE todos SET list_id=? WHERE list_id=?`, target, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM todo_lists WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// --- todos CRUD ---

type TodoCreate struct {
	Title      string
	ListID     int64 // 0 = default (earliest) list; ignored when ParentID set
	ParentID   int64
	Note       string
	Important  bool
	MyDayDate  string
	DueAt      string
	RepeatRule string
	Remind     bool
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) CreateTodo(in TodoCreate) (Todo, error) {
	title, err := validTodoTitle(in.Title)
	if err != nil {
		return Todo{}, err
	}
	myDay, err := validMyDayDate(in.MyDayDate)
	if err != nil {
		return Todo{}, err
	}
	dueAt, err := validDueAt(in.DueAt)
	if err != nil {
		return Todo{}, err
	}
	rule, err := validRepeatRule(in.RepeatRule)
	if err != nil {
		return Todo{}, err
	}

	// Validation (parent depth/list) and the insert share one
	// transaction so a concurrent move cannot invalidate the checks
	// between reading the tree and writing the row.
	tx, err := s.db.Begin()
	if err != nil {
		return Todo{}, err
	}
	defer tx.Rollback()

	listID := in.ListID
	if in.ParentID != 0 {
		all, err := s.loadAllTodosTx(tx)
		if err != nil {
			return Todo{}, err
		}
		parent, ok := indexTodos(all)[in.ParentID]
		if !ok {
			return Todo{}, ErrNotFound
		}
		if parent.DeletedAt != "" {
			return Todo{}, todoInvalid("父任务在回收站中，不能添加子任务")
		}
		if depthOf(parent.ID, indexTodos(all))+1 > MaxTodoDepth {
			return Todo{}, todoInvalid("子任务最多嵌套 %d 级", MaxTodoDepth)
		}
		listID = parent.ListID // subtasks live in the parent's list
	} else if listID == 0 {
		err := tx.QueryRow(`SELECT id FROM todo_lists ORDER BY sort, id LIMIT 1`).Scan(&listID)
		if err == sql.ErrNoRows {
			return Todo{}, todoInvalid("还没有清单，请先创建一个清单")
		}
		if err != nil {
			return Todo{}, err
		}
	} else {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM todo_lists WHERE id=?`, listID).Scan(&n); err != nil {
			return Todo{}, err
		}
		if n == 0 {
			return Todo{}, ErrNotFound
		}
	}

	res, err := tx.Exec(`INSERT INTO todos
		(list_id, parent_id, title, note, important, my_day_date, due_at,
		 repeat_rule, remind, sort, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?,
		 (SELECT COALESCE(MAX(sort), -1) + 1 FROM todos
		  WHERE parent_id=? AND (parent_id<>0 OR list_id=?)), ?)`,
		listID, in.ParentID, title, in.Note, boolInt(in.Important), myDay,
		dueAt, rule, boolInt(in.Remind), in.ParentID, listID,
		time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return Todo{}, err
	}
	id, _ := res.LastInsertId()
	if err := tx.Commit(); err != nil {
		return Todo{}, err
	}
	return s.getTodo(id)
}

// TodoPatch is a partial update; nil fields stay unchanged. Empty
// string clears myDayDate/dueAt/repeatRule/note.
type TodoPatch struct {
	Title      *string
	Note       *string
	ListID     *int64
	ParentID   *int64 // move within tree (0 = make root)
	Important  *bool
	MyDayDate  *string
	DueAt      *string
	RepeatRule *string
	Remind     *bool
}

func (s *Store) UpdateTodo(id int64, p TodoPatch) (Todo, error) {
	// The whole read-validate-write cycle runs in one transaction
	// with the tree re-read inside it: two concurrent moves (A under
	// B, B under A) can no longer both validate against a stale tree
	// and commit a parent cycle.
	tx, err := s.db.Begin()
	if err != nil {
		return Todo{}, err
	}
	defer tx.Rollback()
	all, err := s.loadAllTodosTx(tx)
	if err != nil {
		return Todo{}, err
	}
	byID := indexTodos(all)
	curPtr, ok := byID[id]
	if !ok {
		return Todo{}, ErrNotFound
	}
	cur := *curPtr
	if cur.DeletedAt != "" {
		return Todo{}, todoInvalid("任务在回收站中，请先恢复再编辑")
	}
	next := cur
	if p.Title != nil {
		if next.Title, err = validTodoTitle(*p.Title); err != nil {
			return Todo{}, err
		}
	}
	if p.Note != nil {
		next.Note = *p.Note
	}
	if p.Important != nil {
		next.Important = *p.Important
	}
	if p.Remind != nil {
		next.Remind = *p.Remind
	}
	if p.MyDayDate != nil {
		if next.MyDayDate, err = validMyDayDate(*p.MyDayDate); err != nil {
			return Todo{}, err
		}
	}
	if p.DueAt != nil {
		if next.DueAt, err = validDueAt(*p.DueAt); err != nil {
			return Todo{}, err
		}
	}
	if p.RepeatRule != nil {
		if next.RepeatRule, err = validRepeatRule(*p.RepeatRule); err != nil {
			return Todo{}, err
		}
	}

	listChanged := false
	reparented := false
	if p.ListID != nil && *p.ListID != cur.ListID {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM todo_lists WHERE id=?`, *p.ListID).Scan(&n); err != nil {
			return Todo{}, err
		}
		if n == 0 {
			return Todo{}, ErrNotFound
		}
		next.ListID = *p.ListID
		listChanged = true
	}

	kids := childrenMap(all)
	if p.ParentID != nil && *p.ParentID != cur.ParentID {
		newParent := *p.ParentID
		for _, sub := range subtreeIDs(id, kids) {
			if sub == newParent {
				return Todo{}, todoInvalid("不能把任务移动到自己或自己的子任务下面")
			}
		}
		parentDepth := 0
		if newParent != 0 {
			parent, ok := byID[newParent]
			if !ok {
				return Todo{}, ErrNotFound
			}
			if parent.DeletedAt != "" {
				return Todo{}, todoInvalid("父任务在回收站中")
			}
			parentDepth = depthOf(newParent, byID)
			// Adopt the new parent's list for the whole subtree.
			if parent.ListID != next.ListID {
				next.ListID = parent.ListID
				listChanged = true
			}
		}
		if parentDepth+heightOf(id, kids, map[int64]bool{}) > MaxTodoDepth {
			return Todo{}, todoInvalid("子任务最多嵌套 %d 级，移动后会超限", MaxTodoDepth)
		}
		next.ParentID = newParent
		reparented = true
	} else if listChanged && cur.ParentID != 0 {
		// Moving to another list without a new parent detaches the
		// task to that list's root — otherwise it would keep a parent
		// in the old list while its subtree moved.
		next.ParentID = 0
		reparented = true
	}

	if reparented {
		// Append at the end of the new sibling group instead of
		// keeping a sort value from the old group.
		sub := map[int64]bool{}
		for _, subID := range subtreeIDs(id, kids) {
			sub[subID] = true
		}
		maxSort := -1
		for _, t := range all {
			if sub[t.ID] || t.DeletedAt != "" {
				continue
			}
			if t.ParentID == next.ParentID && (next.ParentID != 0 || t.ListID == next.ListID) {
				if t.Sort > maxSort {
					maxSort = t.Sort
				}
			}
		}
		next.Sort = maxSort + 1
	}

	if _, err := tx.Exec(`UPDATE todos SET list_id=?, parent_id=?, title=?, note=?,
		important=?, my_day_date=?, due_at=?, repeat_rule=?, remind=?, sort=? WHERE id=?`,
		next.ListID, next.ParentID, next.Title, next.Note, boolInt(next.Important),
		next.MyDayDate, next.DueAt, next.RepeatRule, boolInt(next.Remind), next.Sort, id); err != nil {
		return Todo{}, err
	}
	if listChanged {
		// Subtasks follow their root into the new list.
		sub := subtreeIDs(id, kids)
		if len(sub) > 1 {
			if _, err := tx.Exec(`UPDATE todos SET list_id=? WHERE id IN (`+
				placeholders(len(sub))+`)`,
				append([]any{next.ListID}, idsToArgs(sub)...)...); err != nil {
				return Todo{}, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return Todo{}, err
	}
	return s.getTodo(id)
}

// loadAllTodosTx reads within a transaction (single-conn pool would
// deadlock on a second query outside the tx).
func (s *Store) loadAllTodosTx(tx *sql.Tx) ([]Todo, error) {
	rows, err := tx.Query(`SELECT ` + todoCols + ` FROM todos ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Todo{}
	for rows.Next() {
		t, err := scanTodo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ToggleTodo flips done state. Completing a repeating task spawns
// the next occurrence (returned as next, nil otherwise): same list/
// parent/title/note/important/repeat/remind, due advanced by the
// rule to the first occurrence still in the future (from the old due,
// or from now when no due was set), and my_day moved to the new due
// date when the task was in My Day. Children are not copied.
// Un-completing removes the spawned next occurrence again when it is
// still untouched (not done/trashed/edited/parented); an edited one
// is kept and merely unlinked.
//
// The state flip is a conditional UPDATE inside one transaction with
// the spawn, so concurrent toggles cannot double-spawn: only the
// caller that actually flips done_at=” -> set inserts the next row.
func (s *Store) ToggleTodo(id int64, now time.Time) (todo Todo, next *Todo, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Todo{}, nil, err
	}
	defer tx.Rollback()
	all, err := s.loadAllTodosTx(tx)
	if err != nil {
		return Todo{}, nil, err
	}
	byID := indexTodos(all)
	curPtr, ok := byID[id]
	if !ok {
		return Todo{}, nil, ErrNotFound
	}
	cur := *curPtr
	if cur.DeletedAt != "" {
		return Todo{}, nil, todoInvalid("任务在回收站中，请先恢复")
	}

	if cur.DoneAt != "" {
		// Un-complete.
		res, err := tx.Exec(`UPDATE todos SET done_at='' WHERE id=? AND done_at<>''`, id)
		if err != nil {
			return Todo{}, nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			// Lost a race: someone else already un-completed it.
			if err := tx.Commit(); err != nil {
				return Todo{}, nil, err
			}
			todo, err = s.getTodo(id)
			return todo, nil, err
		}
		// Remove/unlink the occurrence this completion spawned.
		kids := childrenMap(all)
		for _, t := range all {
			if t.SpawnedFrom != id {
				continue
			}
			untouched := t.DoneAt == "" && t.DeletedAt == "" &&
				t.Title == cur.Title && t.Note == cur.Note &&
				t.ListID == cur.ListID && t.ParentID == cur.ParentID &&
				len(kids[t.ID]) == 0
			if untouched {
				if _, err := tx.Exec(`DELETE FROM todos WHERE id=?`, t.ID); err != nil {
					return Todo{}, nil, err
				}
			} else if _, err := tx.Exec(
				`UPDATE todos SET spawned_from=0 WHERE id=?`, t.ID); err != nil {
				return Todo{}, nil, err
			}
		}
		if err := tx.Commit(); err != nil {
			return Todo{}, nil, err
		}
		todo, err = s.getTodo(id)
		return todo, nil, err
	}

	doneAt := now.UTC().Format(time.RFC3339)
	res, err := tx.Exec(`UPDATE todos SET done_at=? WHERE id=? AND done_at=''`, doneAt, id)
	if err != nil {
		return Todo{}, nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Lost a race: already completed (and spawned) elsewhere.
		if err := tx.Commit(); err != nil {
			return Todo{}, nil, err
		}
		todo, err = s.getTodo(id)
		return todo, nil, err
	}
	cur.DoneAt = doneAt
	todo = cur
	if cur.RepeatRule == "" {
		if err := tx.Commit(); err != nil {
			return Todo{}, nil, err
		}
		return todo, nil, nil
	}
	base := now
	anchorDay := 0
	if cur.DueAt != "" {
		if due, perr := time.Parse(time.RFC3339, cur.DueAt); perr == nil {
			base = due.Local()
			anchorDay = base.Day()
			// Preserve the month-end anchor through the spawn chain:
			// Feb 28 spawned from Jan 31 keeps anchoring on 31.
			seen := map[int64]bool{id: true}
			for from := cur.SpawnedFrom; from != 0 && !seen[from]; {
				seen[from] = true
				ancestor, ok := byID[from]
				if !ok {
					break
				}
				if ancestor.DueAt != "" {
					if adue, perr := time.Parse(time.RFC3339, ancestor.DueAt); perr == nil {
						if d := adue.Local().Day(); d > anchorDay {
							anchorDay = d
						}
					}
				}
				from = ancestor.SpawnedFrom
			}
		}
	}
	nextDue, err := nextRepeatAfter(cur.RepeatRule, base, now, anchorDay)
	if err != nil {
		// Rule was validated on write; never block completion.
		if err := tx.Commit(); err != nil {
			return Todo{}, nil, err
		}
		return todo, nil, nil
	}
	myDay := ""
	if cur.MyDayDate != "" {
		myDay = nextDue.Format("2006-01-02")
	}
	spawnRes, err := tx.Exec(`INSERT INTO todos
		(list_id, parent_id, title, note, important, my_day_date, due_at,
		 repeat_rule, remind, sort, created_at, spawned_from)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?,
		 (SELECT COALESCE(MAX(sort), -1) + 1 FROM todos
		  WHERE parent_id=? AND (parent_id<>0 OR list_id=?)), ?, ?)`,
		cur.ListID, cur.ParentID, cur.Title, cur.Note, boolInt(cur.Important),
		myDay, nextDue.UTC().Format(time.RFC3339), cur.RepeatRule,
		boolInt(cur.Remind), cur.ParentID, cur.ListID,
		time.Now().UTC().Format(time.RFC3339), id)
	if err != nil {
		return Todo{}, nil, err
	}
	spawnID, _ := spawnRes.LastInsertId()
	if err := tx.Commit(); err != nil {
		return Todo{}, nil, err
	}
	created, err := s.getTodo(spawnID)
	if err != nil {
		return todo, nil, err
	}
	return todo, &created, nil
}

// TrashTodo moves a task and its whole subtree to the trash.
func (s *Store) TrashTodo(id int64) error {
	cur, err := s.getTodo(id)
	if err != nil {
		return err
	}
	if cur.DeletedAt != "" {
		return nil // already trashed
	}
	all, err := s.loadAllTodos()
	if err != nil {
		return err
	}
	sub := subtreeIDs(id, childrenMap(all))
	_, err = s.db.Exec(`UPDATE todos SET deleted_at=? WHERE deleted_at='' AND id IN (`+
		placeholders(len(sub))+`)`,
		append([]any{time.Now().UTC().Format(time.RFC3339)}, idsToArgs(sub)...)...)
	return err
}

// RestoreTodo brings a task back from the trash, together with the
// descendants that were trashed in the same batch (identical
// deleted_at — TrashTodo stamps the whole subtree at once). A
// descendant trashed separately earlier stays in the trash. When the
// parent is still trashed the task is detached to root level of its
// list so it becomes visible again.
func (s *Store) RestoreTodo(id int64) (Todo, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Todo{}, err
	}
	defer tx.Rollback()
	all, err := s.loadAllTodosTx(tx)
	if err != nil {
		return Todo{}, err
	}
	byID := indexTodos(all)
	curPtr, ok := byID[id]
	if !ok {
		return Todo{}, ErrNotFound
	}
	cur := *curPtr
	if cur.DeletedAt == "" {
		return cur, nil
	}
	var restore []int64
	for _, subID := range subtreeIDs(id, childrenMap(all)) {
		if t := byID[subID]; t != nil && t.DeletedAt == cur.DeletedAt {
			restore = append(restore, subID)
		}
	}
	if _, err := tx.Exec(`UPDATE todos SET deleted_at='' WHERE id IN (`+
		placeholders(len(restore))+`)`, idsToArgs(restore)...); err != nil {
		return Todo{}, err
	}
	if cur.ParentID != 0 {
		if parent, ok := byID[cur.ParentID]; !ok || parent.DeletedAt != "" {
			if _, err := tx.Exec(`UPDATE todos SET parent_id=0 WHERE id=?`, id); err != nil {
				return Todo{}, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return Todo{}, err
	}
	return s.getTodo(id)
}

// PurgeTodo permanently deletes a trashed task and its subtree.
func (s *Store) PurgeTodo(id int64) error {
	cur, err := s.getTodo(id)
	if err != nil {
		return err
	}
	if cur.DeletedAt == "" {
		return todoInvalid("只能彻底删除回收站中的任务")
	}
	all, err := s.loadAllTodos()
	if err != nil {
		return err
	}
	sub := subtreeIDs(id, childrenMap(all))
	_, err = s.db.Exec(`DELETE FROM todos WHERE id IN (`+placeholders(len(sub))+`)`,
		idsToArgs(sub)...)
	return err
}

// ReorderTodos sets sort by position for the given sibling ids. All
// ids must exist, be distinct, and share one parent and list —
// otherwise the reorder is rejected instead of silently renumbering
// tasks across groups.
func (s *Store) ReorderTodos(ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	all, err := s.loadAllTodosTx(tx)
	if err != nil {
		return err
	}
	byID := indexTodos(all)
	seen := map[int64]bool{}
	var parentID, listID int64
	for i, id := range ids {
		if seen[id] {
			return todoInvalid("排序列表中有重复任务")
		}
		seen[id] = true
		t, ok := byID[id]
		if !ok {
			return ErrNotFound
		}
		if t.DeletedAt != "" {
			return todoInvalid("回收站中的任务不能排序")
		}
		if i == 0 {
			parentID, listID = t.ParentID, t.ListID
		} else if t.ParentID != parentID || t.ListID != listID {
			return todoInvalid("只能对同一父任务、同一清单下的任务排序")
		}
	}
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE todos SET sort=? WHERE id=?`, i, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// --- views ---

// isCycleRoot reports whether t sits on a parent cycle (following
// visible, matching parents loops back) and is the smallest id on
// that cycle.
func isCycleRoot(t Todo, byID map[int64]*Todo, visible map[int64]bool, match func(Todo) bool) bool {
	seen := map[int64]bool{t.ID: true}
	cycle := []int64{t.ID}
	cur := t
	for cur.ParentID != 0 {
		parent, ok := byID[cur.ParentID]
		if !ok || !visible[parent.ID] || !match(*parent) {
			return false
		}
		if seen[parent.ID] {
			min := cycle[0]
			for _, id := range cycle {
				if id < min {
					min = id
				}
			}
			return t.ID == min
		}
		seen[parent.ID] = true
		cycle = append(cycle, parent.ID)
		cur = *parent
	}
	return false
}

// ListTodos returns the tree for a view: "myday", "important",
// "planned", "done", "trash", or "list" (with listID). Roots are the
// tasks matching the view whose parent does not match (or is gone);
// children always nest under their parent regardless of whether they
// match the view, so subtasks stay visible in context. Done tasks
// are included in myday/important/planned/list so the UI can fold
// them into a 已完成 section; trash shows deleted trees.
func (s *Store) ListTodos(view string, listID int64, today string) ([]Todo, error) {
	all, err := s.loadAllTodos()
	if err != nil {
		return nil, err
	}
	match := func(t Todo) bool {
		switch view {
		case "myday":
			return t.DeletedAt == "" && t.MyDayDate == today
		case "important":
			return t.DeletedAt == "" && t.Important
		case "planned":
			return t.DeletedAt == "" && t.DueAt != ""
		case "done":
			return t.DeletedAt == "" && t.DoneAt != ""
		case "trash":
			return t.DeletedAt != ""
		case "list":
			return t.DeletedAt == "" && t.ListID == listID
		}
		return false
	}
	// Nodes eligible to appear at all: trash view shows deleted
	// trees; every other view hides deleted nodes entirely.
	visible := map[int64]bool{}
	byID := indexTodos(all)
	for _, t := range all {
		if view == "trash" {
			visible[t.ID] = t.DeletedAt != ""
		} else {
			visible[t.ID] = t.DeletedAt == ""
		}
	}
	// build recurses with a visited-path set and a depth cap so a
	// corrupt parent cycle in the DB can never stack-overflow the
	// process; the repeated node is simply not descended into again.
	var build func(t Todo, path map[int64]bool, depth int) Todo
	build = func(t Todo, path map[int64]bool, depth int) Todo {
		out := t
		out.Children = []Todo{}
		if depth > 64 {
			return out
		}
		path[t.ID] = true
		defer delete(path, t.ID)
		for _, c := range all {
			if c.ParentID == t.ID && visible[c.ID] && !path[c.ID] {
				out.Children = append(out.Children, build(c, path, depth+1))
			}
		}
		sort.SliceStable(out.Children, func(i, j int) bool {
			if out.Children[i].Sort != out.Children[j].Sort {
				return out.Children[i].Sort < out.Children[j].Sort
			}
			return out.Children[i].ID < out.Children[j].ID
		})
		return out
	}
	roots := []Todo{}
	for _, t := range all {
		if !match(t) {
			continue
		}
		if parent, ok := byID[t.ParentID]; t.ParentID != 0 && ok && visible[parent.ID] && match(*parent) {
			// Normally nested under its matching parent. In a corrupt
			// parent cycle every node has a matching parent, so none
			// would surface: let the smallest id in the cycle be a
			// root so the tasks stay visible (and deletable).
			if !isCycleRoot(t, byID, visible, match) {
				continue
			}
		}
		roots = append(roots, build(t, map[int64]bool{}, 0))
	}
	sort.SliceStable(roots, func(i, j int) bool {
		if roots[i].Sort != roots[j].Sort {
			return roots[i].Sort < roots[j].Sort
		}
		return roots[i].ID < roots[j].ID
	})
	return roots, nil
}

// TodoHomeSummaryData feeds the home widget: today + overdue counts and
// up to 5 unfinished tasks (overdue first by due date, then today
// tasks, important first). "Today" matches WidgetTodoSummary exactly:
// myDay=today OR due=today, excluding overdue — the two home surfaces
// must never show different 今日 numbers.
func (s *Store) TodoHomeSummaryData(today string) (TodoHomeSummary, error) {
	all, err := s.loadAllTodos()
	if err != nil {
		return TodoHomeSummary{}, err
	}
	sum := TodoHomeSummary{Items: []TodoHomeSummaryItem{}}
	type cand struct {
		t       Todo
		overdue bool
	}
	var cands []cand
	for _, t := range all {
		if t.DeletedAt != "" || t.DoneAt != "" {
			continue
		}
		dueDay := ""
		if t.DueAt != "" {
			if due, err := time.Parse(time.RFC3339, t.DueAt); err == nil {
				dueDay = due.Local().Format("2006-01-02")
			}
		}
		overdue := dueDay != "" && dueDay < today
		isToday := t.MyDayDate == today || dueDay == today
		if overdue {
			sum.OverdueCount++
		}
		if isToday && !overdue {
			sum.MyDayCount++
		}
		if overdue || isToday {
			cands = append(cands, cand{t, overdue})
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.overdue != b.overdue {
			return a.overdue
		}
		if a.t.Important != b.t.Important {
			return a.t.Important
		}
		// Earlier due first; no due date last.
		if (a.t.DueAt == "") != (b.t.DueAt == "") {
			return b.t.DueAt == ""
		}
		if a.t.DueAt != b.t.DueAt {
			return a.t.DueAt < b.t.DueAt
		}
		if a.t.Sort != b.t.Sort {
			return a.t.Sort < b.t.Sort
		}
		return a.t.ID < b.t.ID
	})
	for i, c := range cands {
		if i >= 5 {
			break
		}
		sum.Items = append(sum.Items, TodoHomeSummaryItem{
			ID: c.t.ID, Title: c.t.Title, DueAt: c.t.DueAt, Important: c.t.Important,
		})
	}
	return sum, nil
}
