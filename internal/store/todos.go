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
	Children   []Todo `json:"children"`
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
	created_at  TEXT NOT NULL DEFAULT ''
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

// --- row loading / tree helpers ---

const todoCols = `id, list_id, parent_id, title, note, important, my_day_date,
	due_at, repeat_rule, remind, done_at, deleted_at, sort, created_at`

func scanTodo(rows interface{ Scan(...any) error }) (Todo, error) {
	var t Todo
	var important, remind int
	err := rows.Scan(&t.ID, &t.ListID, &t.ParentID, &t.Title, &t.Note,
		&important, &t.MyDayDate, &t.DueAt, &t.RepeatRule, &remind,
		&t.DoneAt, &t.DeletedAt, &t.Sort, &t.CreatedAt)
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

	listID := in.ListID
	if in.ParentID != 0 {
		parent, err := s.getTodo(in.ParentID)
		if err != nil {
			return Todo{}, err
		}
		if parent.DeletedAt != "" {
			return Todo{}, todoInvalid("父任务在回收站中，不能添加子任务")
		}
		all, err := s.loadAllTodos()
		if err != nil {
			return Todo{}, err
		}
		if depthOf(parent.ID, indexTodos(all))+1 > MaxTodoDepth {
			return Todo{}, todoInvalid("子任务最多嵌套 %d 级", MaxTodoDepth)
		}
		listID = parent.ListID // subtasks live in the parent's list
	} else if listID == 0 {
		lists, err := s.listTodoLists()
		if err != nil {
			return Todo{}, err
		}
		if len(lists) == 0 {
			return Todo{}, todoInvalid("还没有清单，请先创建一个清单")
		}
		listID = lists[0].ID
	} else if _, err := s.getTodoList(listID); err != nil {
		return Todo{}, err
	}

	res, err := s.db.Exec(`INSERT INTO todos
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
	cur, err := s.getTodo(id)
	if err != nil {
		return Todo{}, err
	}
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
	if p.ListID != nil && *p.ListID != cur.ListID {
		if _, err := s.getTodoList(*p.ListID); err != nil {
			return Todo{}, err
		}
		next.ListID = *p.ListID
		listChanged = true
	}

	if p.ParentID != nil && *p.ParentID != cur.ParentID {
		newParent := *p.ParentID
		all, err := s.loadAllTodos()
		if err != nil {
			return Todo{}, err
		}
		byID := indexTodos(all)
		kids := childrenMap(all)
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
	}

	tx, err := s.db.Begin()
	if err != nil {
		return Todo{}, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE todos SET list_id=?, parent_id=?, title=?, note=?,
		important=?, my_day_date=?, due_at=?, repeat_rule=?, remind=? WHERE id=?`,
		next.ListID, next.ParentID, next.Title, next.Note, boolInt(next.Important),
		next.MyDayDate, next.DueAt, next.RepeatRule, boolInt(next.Remind), id); err != nil {
		return Todo{}, err
	}
	if listChanged {
		// Subtasks follow their root into the new list.
		all, err := s.loadAllTodosTx(tx)
		if err != nil {
			return Todo{}, err
		}
		sub := subtreeIDs(id, childrenMap(all))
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
// rule from the old due (or from now when no due was set), and
// my_day moved to the new due date when the task was in My Day.
// Children are not copied. Un-completing never spawns or removes.
func (s *Store) ToggleTodo(id int64, now time.Time) (todo Todo, next *Todo, err error) {
	cur, err := s.getTodo(id)
	if err != nil {
		return Todo{}, nil, err
	}
	if cur.DeletedAt != "" {
		return Todo{}, nil, todoInvalid("任务在回收站中，请先恢复")
	}
	if cur.DoneAt != "" {
		if _, err := s.db.Exec(`UPDATE todos SET done_at='' WHERE id=?`, id); err != nil {
			return Todo{}, nil, err
		}
		todo, err = s.getTodo(id)
		return todo, nil, err
	}
	doneAt := now.UTC().Format(time.RFC3339)
	if _, err := s.db.Exec(`UPDATE todos SET done_at=? WHERE id=?`, doneAt, id); err != nil {
		return Todo{}, nil, err
	}
	todo, err = s.getTodo(id)
	if err != nil {
		return Todo{}, nil, err
	}
	if cur.RepeatRule == "" {
		return todo, nil, nil
	}
	base := now
	if cur.DueAt != "" {
		if due, perr := time.Parse(time.RFC3339, cur.DueAt); perr == nil {
			base = due.Local()
		}
	}
	nextDue, err := NextRepeatTime(cur.RepeatRule, base)
	if err != nil {
		return todo, nil, nil // rule was validated on write; never block completion
	}
	myDay := ""
	if cur.MyDayDate != "" {
		myDay = nextDue.Format("2006-01-02")
	}
	created, err := s.CreateTodo(TodoCreate{
		Title:      cur.Title,
		ListID:     cur.ListID,
		ParentID:   cur.ParentID,
		Note:       cur.Note,
		Important:  cur.Important,
		MyDayDate:  myDay,
		DueAt:      nextDue.UTC().Format(time.RFC3339),
		RepeatRule: cur.RepeatRule,
		Remind:     cur.Remind,
	})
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

// RestoreTodo brings a task and its subtree back from the trash.
// When the parent is still trashed the task is detached to root
// level of its list so it becomes visible again.
func (s *Store) RestoreTodo(id int64) (Todo, error) {
	cur, err := s.getTodo(id)
	if err != nil {
		return Todo{}, err
	}
	if cur.DeletedAt == "" {
		return cur, nil
	}
	all, err := s.loadAllTodos()
	if err != nil {
		return Todo{}, err
	}
	byID := indexTodos(all)
	sub := subtreeIDs(id, childrenMap(all))
	tx, err := s.db.Begin()
	if err != nil {
		return Todo{}, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE todos SET deleted_at='' WHERE id IN (`+
		placeholders(len(sub))+`)`, idsToArgs(sub)...); err != nil {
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

// ReorderTodos sets sort by position for the given sibling ids.
func (s *Store) ReorderTodos(ids []int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE todos SET sort=? WHERE id=?`, i, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// --- views ---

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
	var build func(t Todo) Todo
	build = func(t Todo) Todo {
		out := t
		out.Children = []Todo{}
		for _, c := range all {
			if c.ParentID == t.ID && visible[c.ID] {
				out.Children = append(out.Children, build(c))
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
			continue // nested under its matching parent instead
		}
		roots = append(roots, build(t))
	}
	sort.SliceStable(roots, func(i, j int) bool {
		if roots[i].Sort != roots[j].Sort {
			return roots[i].Sort < roots[j].Sort
		}
		return roots[i].ID < roots[j].ID
	})
	return roots, nil
}

// TodoHomeSummaryData feeds the home widget: My Day + overdue counts and
// up to 5 unfinished tasks (overdue first by due date, then My Day
// tasks, important first). Overdue = due date before local today.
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
		overdue := false
		if t.DueAt != "" {
			if due, err := time.Parse(time.RFC3339, t.DueAt); err == nil {
				overdue = due.Local().Format("2006-01-02") < today
			}
		}
		if overdue {
			sum.OverdueCount++
		}
		if t.MyDayDate == today {
			sum.MyDayCount++
		}
		if overdue || t.MyDayDate == today {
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
