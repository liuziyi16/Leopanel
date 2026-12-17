package store

import (
	"errors"
	"testing"
	"time"
)

func openTodoStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.EnsureTodoTables(); err != nil {
		t.Fatalf("EnsureTodoTables: %v", err)
	}
	// Idempotent: second call must not duplicate the seed list.
	if err := st.EnsureTodoTables(); err != nil {
		t.Fatalf("EnsureTodoTables again: %v", err)
	}
	return st
}

func mustCreate(t *testing.T, st *Store, in TodoCreate) Todo {
	t.Helper()
	todo, err := st.CreateTodo(in)
	if err != nil {
		t.Fatalf("CreateTodo(%+v): %v", in, err)
	}
	return todo
}

func TestTodoSeedAndLists(t *testing.T) {
	st := openTodoStore(t)
	lists, smart, err := st.TodoListsWithCounts("2026-12-13")
	if err != nil {
		t.Fatal(err)
	}
	if len(lists) != 1 || lists[0].Name != "任务" {
		t.Fatalf("seed lists = %+v, want one 「任务」", lists)
	}
	if smart != (SmartCounts{}) {
		t.Fatalf("smart = %+v, want zero", smart)
	}
	// Last list cannot be deleted.
	if err := st.DeleteTodoList(lists[0].ID); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("delete last list err = %v, want ErrTodoInvalid", err)
	}
	work, err := st.CreateTodoList("工作", "#16a34a")
	if err != nil {
		t.Fatal(err)
	}
	task := mustCreate(t, st, TodoCreate{Title: "写周报", ListID: work.ID})
	if err := st.DeleteTodoList(work.ID); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetTodo(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ListID != lists[0].ID {
		t.Fatalf("task list after delete = %d, want default %d", got.ListID, lists[0].ID)
	}
}

func TestTodoDepthLimit(t *testing.T) {
	st := openTodoStore(t)
	parent := mustCreate(t, st, TodoCreate{Title: "L1"})
	for depth := 2; depth <= MaxTodoDepth; depth++ {
		parent = mustCreate(t, st, TodoCreate{Title: "child", ParentID: parent.ID})
	}
	if _, err := st.CreateTodo(TodoCreate{Title: "too deep", ParentID: parent.ID}); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("depth %d create err = %v, want ErrTodoInvalid", MaxTodoDepth+1, err)
	}

	// Moving a 2-level subtree under a depth-4 node would reach 6.
	root := mustCreate(t, st, TodoCreate{Title: "subtree"})
	mustCreate(t, st, TodoCreate{Title: "subtree child", ParentID: root.ID})
	deep := mustCreate(t, st, TodoCreate{Title: "d1"})
	for i := 0; i < 3; i++ {
		deep = mustCreate(t, st, TodoCreate{Title: "d", ParentID: deep.ID})
	}
	if _, err := st.UpdateTodo(root.ID, TodoPatch{ParentID: &deep.ID}); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("move too deep err = %v, want ErrTodoInvalid", err)
	}
	// Cycle: move root under its own child.
	kids, err := st.ListTodos("list", root.ListID, "2026-12-13")
	if err != nil {
		t.Fatal(err)
	}
	var childID int64
	for _, r := range kids {
		if r.ID == root.ID && len(r.Children) == 1 {
			childID = r.Children[0].ID
		}
	}
	if childID == 0 {
		t.Fatal("subtree child not found in tree")
	}
	if _, err := st.UpdateTodo(root.ID, TodoPatch{ParentID: &childID}); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("cycle move err = %v, want ErrTodoInvalid", err)
	}
}

func TestNextRepeatTime(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	cases := []struct {
		rule string
		from time.Time
		want string
	}{
		{"daily", time.Date(2026, 12, 13, 9, 0, 0, 0, loc), "2026-12-14 09:00"},
		{"weekly", time.Date(2026, 12, 13, 9, 0, 0, 0, loc), "2026-12-20 09:00"},
		{"monthly", time.Date(2026, 1, 31, 9, 0, 0, 0, loc), "2026-02-28 09:00"},
		{"monthly", time.Date(2024, 1, 31, 9, 0, 0, 0, loc), "2024-02-29 09:00"},
		{"yearly", time.Date(2024, 2, 29, 9, 0, 0, 0, loc), "2025-02-28 09:00"},
		{"every:3:day", time.Date(2026, 12, 13, 9, 0, 0, 0, loc), "2026-12-16 09:00"},
		{"every:2:week", time.Date(2026, 12, 13, 9, 0, 0, 0, loc), "2026-12-27 09:00"},
		{"every:2:month", time.Date(2026, 12, 31, 9, 0, 0, 0, loc), "2027-02-28 09:00"},
	}
	for _, c := range cases {
		got, err := NextRepeatTime(c.rule, c.from)
		if err != nil {
			t.Errorf("NextRepeatTime(%s): %v", c.rule, err)
			continue
		}
		if s := got.Format("2006-01-02 15:04"); s != c.want {
			t.Errorf("NextRepeatTime(%s, %v) = %s, want %s", c.rule, c.from, s, c.want)
		}
	}
	for _, bad := range []string{"hourly", "every:0:day", "every:x:day", "every:2:hour"} {
		if _, _, _, err := ParseRepeatRule(bad); err == nil {
			t.Errorf("ParseRepeatRule(%q) should fail", bad)
		}
	}
}

func TestToggleRepeatSpawnsNext(t *testing.T) {
	st := openTodoStore(t)
	loc := time.FixedZone("CST", 8*3600)
	due := time.Date(2026, 1, 31, 9, 0, 0, 0, loc)
	task := mustCreate(t, st, TodoCreate{
		Title: "交房租", Important: true, MyDayDate: "2026-01-31",
		DueAt: due.UTC().Format(time.RFC3339), RepeatRule: "monthly",
	})
	done, next, err := st.ToggleTodo(task.ID, time.Date(2026, 1, 31, 10, 0, 0, 0, loc))
	if err != nil {
		t.Fatal(err)
	}
	if done.DoneAt == "" {
		t.Fatal("done task has no doneAt")
	}
	if next == nil {
		t.Fatal("repeating task did not spawn next occurrence")
	}
	wantDue := time.Date(2026, 2, 28, 9, 0, 0, 0, loc).UTC().Format(time.RFC3339)
	if next.DueAt != wantDue {
		t.Fatalf("next due = %s, want %s (month-end clamp)", next.DueAt, wantDue)
	}
	if next.MyDayDate != "2026-02-28" || !next.Important || next.RepeatRule != "monthly" {
		t.Fatalf("next = %+v, want myDay moved + important + rule kept", next)
	}
	// Un-completing does not spawn.
	undone, next2, err := st.ToggleTodo(task.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if undone.DoneAt != "" || next2 != nil {
		t.Fatalf("uncomplete = %+v next=%v, want cleared + no spawn", undone, next2)
	}
	// Non-repeating completion spawns nothing.
	plain := mustCreate(t, st, TodoCreate{Title: "一次性"})
	if _, n, err := st.ToggleTodo(plain.ID, time.Now()); err != nil || n != nil {
		t.Fatalf("plain toggle next=%v err=%v", n, err)
	}
}

func TestTodoTrashRestorePurge(t *testing.T) {
	st := openTodoStore(t)
	root := mustCreate(t, st, TodoCreate{Title: "父任务"})
	child := mustCreate(t, st, TodoCreate{Title: "子任务", ParentID: root.ID})

	if err := st.TrashTodo(root.ID); err != nil {
		t.Fatal(err)
	}
	_, smart, err := st.TodoListsWithCounts("2026-12-13")
	if err != nil {
		t.Fatal(err)
	}
	if smart.Trash != 2 {
		t.Fatalf("trash count = %d, want 2 (subtree)", smart.Trash)
	}
	trash, err := st.ListTodos("trash", 0, "2026-12-13")
	if err != nil {
		t.Fatal(err)
	}
	if len(trash) != 1 || len(trash[0].Children) != 1 {
		t.Fatalf("trash tree = %+v, want root with 1 child", trash)
	}
	// Purge only works from trash.
	live := mustCreate(t, st, TodoCreate{Title: "活着的"})
	if err := st.PurgeTodo(live.ID); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("purge live err = %v, want ErrTodoInvalid", err)
	}
	// Restore child while parent stays trashed → detached to root.
	restored, err := st.RestoreTodo(child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restored.ParentID != 0 || restored.DeletedAt != "" {
		t.Fatalf("restored child = %+v, want root + not deleted", restored)
	}
	// Purge the trashed root for good.
	if err := st.PurgeTodo(root.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetTodo(root.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("purged root err = %v, want ErrNotFound", err)
	}
}

func TestTodoViewsAndCounts(t *testing.T) {
	st := openTodoStore(t)
	today := "2026-12-13"
	mine := mustCreate(t, st, TodoCreate{Title: "今天的事", MyDayDate: today, Important: true})
	mustCreate(t, st, TodoCreate{Title: "子任务", ParentID: mine.ID})
	mustCreate(t, st, TodoCreate{Title: "有截止", DueAt: "2026-12-20T01:00:00Z"})
	doneTask := mustCreate(t, st, TodoCreate{Title: "做完了", MyDayDate: today})
	if _, _, err := st.ToggleTodo(doneTask.ID, time.Now()); err != nil {
		t.Fatal(err)
	}

	_, smart, err := st.TodoListsWithCounts(today)
	if err != nil {
		t.Fatal(err)
	}
	// myDay/important/planned count unfinished only; done separate.
	if smart.MyDay != 1 || smart.Important != 1 || smart.Planned != 1 || smart.Done != 1 {
		t.Fatalf("smart = %+v, want myDay/important/planned/done = 1/1/1/1", smart)
	}
	myDay, err := st.ListTodos("myday", 0, today)
	if err != nil {
		t.Fatal(err)
	}
	// Done task included for the folded section; child nests under parent
	// even though the child itself is not in My Day.
	if len(myDay) != 2 {
		t.Fatalf("myday roots = %d, want 2 (open + done)", len(myDay))
	}
	foundChild := false
	for _, r := range myDay {
		if r.ID == mine.ID && len(r.Children) == 1 {
			foundChild = true
		}
	}
	if !foundChild {
		t.Fatalf("myday tree missing nested child: %+v", myDay)
	}
	doneView, err := st.ListTodos("done", 0, today)
	if err != nil {
		t.Fatal(err)
	}
	if len(doneView) != 1 || doneView[0].ID != doneTask.ID {
		t.Fatalf("done view = %+v", doneView)
	}
}

func TestTodoSummary(t *testing.T) {
	st := openTodoStore(t)
	today := time.Now().Format("2006-01-02")
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	mustCreate(t, st, TodoCreate{Title: "逾期的", DueAt: yesterday + "T01:00:00Z"})
	mustCreate(t, st, TodoCreate{Title: "今天的", MyDayDate: today, Important: true})
	mustCreate(t, st, TodoCreate{Title: "无关的"})
	sum, err := st.TodoHomeSummaryData(today)
	if err != nil {
		t.Fatal(err)
	}
	if sum.MyDayCount != 1 || sum.OverdueCount != 1 {
		t.Fatalf("summary counts = %+v, want myDay 1 overdue 1", sum)
	}
	if len(sum.Items) != 2 || sum.Items[0].Title != "逾期的" {
		t.Fatalf("summary items = %+v, want overdue first", sum.Items)
	}
}

func TestTodoUpdatePartialAndListMove(t *testing.T) {
	st := openTodoStore(t)
	work, err := st.CreateTodoList("工作", "")
	if err != nil {
		t.Fatal(err)
	}
	root := mustCreate(t, st, TodoCreate{Title: "根"})
	child := mustCreate(t, st, TodoCreate{Title: "子", ParentID: root.ID})
	important := true
	updated, err := st.UpdateTodo(root.ID, TodoPatch{Important: &important, ListID: &work.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.Important || updated.ListID != work.ID || updated.Title != "根" {
		t.Fatalf("updated = %+v", updated)
	}
	gotChild, err := st.GetTodo(child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotChild.ListID != work.ID {
		t.Fatalf("child list = %d, want %d (follows root)", gotChild.ListID, work.ID)
	}
	if _, err := st.UpdateTodo(99999, TodoPatch{Important: &important}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing err = %v, want ErrNotFound", err)
	}
}

// Home TodoWidget summary and todo-summary widget must agree on 今日:
// due-today (no myDay) counts as today; myDay-today + due-yesterday
// counts only as overdue.
func TestTodoSummaryMatchesWidgetDefinition(t *testing.T) {
	st := openTodoStore(t)
	now := time.Now()
	today := now.Format("2006-01-02")
	dueToday := time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, now.Location()).UTC().Format(time.RFC3339)
	dueYesterday := time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, now.Location()).AddDate(0, 0, -1).UTC().Format(time.RFC3339)
	mustCreate(t, st, TodoCreate{Title: "今天截止", DueAt: dueToday})
	mustCreate(t, st, TodoCreate{Title: "我的一天但已逾期", MyDayDate: today, DueAt: dueYesterday})
	sum, err := st.TodoHomeSummaryData(today)
	if err != nil {
		t.Fatal(err)
	}
	widget, err := st.WidgetTodoSummary(now)
	if err != nil {
		t.Fatal(err)
	}
	if sum.MyDayCount != widget.TodayCount || sum.OverdueCount != widget.OverdueCount {
		t.Fatalf("home summary today/overdue = %d/%d, widget = %d/%d",
			sum.MyDayCount, sum.OverdueCount, widget.TodayCount, widget.OverdueCount)
	}
	if sum.MyDayCount != 1 || sum.OverdueCount != 1 {
		t.Fatalf("counts = %+v, want today 1 overdue 1", sum)
	}
}
