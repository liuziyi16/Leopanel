package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// Corrupt parent cycle must not crash ListTodos and tasks stay visible.
func TestTodoCycleDoesNotCrash(t *testing.T) {
	st := openTodoStore(t)
	a := mustCreate(t, st, TodoCreate{Title: "A"})
	b := mustCreate(t, st, TodoCreate{Title: "B", ParentID: a.ID})
	// Corrupt the tree directly, bypassing UpdateTodo validation.
	if _, err := st.db.Exec(`UPDATE todos SET parent_id=? WHERE id=?`, b.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	roots, err := st.ListTodos("list", a.ListID, "2026-12-13")
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) != 1 {
		t.Fatalf("roots = %+v, want the cycle surfaced as one root", roots)
	}
}

func TestToggleOverdueDailyAdvancesToFuture(t *testing.T) {
	st := openTodoStore(t)
	loc := time.FixedZone("CST", 8*3600)
	due := time.Date(2026, 12, 1, 9, 0, 0, 0, loc) // 12 days overdue
	task := mustCreate(t, st, TodoCreate{
		Title: "日报", DueAt: due.UTC().Format(time.RFC3339), RepeatRule: "daily",
	})
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, loc)
	_, next, err := st.ToggleTodo(task.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if next == nil {
		t.Fatal("no next occurrence spawned")
	}
	want := time.Date(2026, 12, 14, 9, 0, 0, 0, loc).UTC().Format(time.RFC3339)
	if next.DueAt != want {
		t.Fatalf("next due = %s, want %s (first future occurrence)", next.DueAt, want)
	}
	// Un-complete removes the untouched spawned occurrence.
	if _, _, err := st.ToggleTodo(task.ID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetTodo(next.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("spawned after un-complete err = %v, want not found", err)
	}
}

func TestToggleMonthEndAnchorPreserved(t *testing.T) {
	st := openTodoStore(t)
	loc := time.FixedZone("CST", 8*3600)
	task := mustCreate(t, st, TodoCreate{
		Title: "交房租", RepeatRule: "monthly",
		DueAt: time.Date(2026, 1, 31, 9, 0, 0, 0, loc).UTC().Format(time.RFC3339),
	})
	_, feb, err := st.ToggleTodo(task.ID, time.Date(2026, 1, 31, 10, 0, 0, 0, loc))
	if err != nil || feb == nil {
		t.Fatalf("toggle jan: next=%v err=%v", feb, err)
	}
	if want := time.Date(2026, 2, 28, 9, 0, 0, 0, loc).UTC().Format(time.RFC3339); feb.DueAt != want {
		t.Fatalf("feb due = %s, want %s", feb.DueAt, want)
	}
	_, mar, err := st.ToggleTodo(feb.ID, time.Date(2026, 2, 28, 10, 0, 0, 0, loc))
	if err != nil || mar == nil {
		t.Fatalf("toggle feb: next=%v err=%v", mar, err)
	}
	if want := time.Date(2026, 3, 31, 9, 0, 0, 0, loc).UTC().Format(time.RFC3339); mar.DueAt != want {
		t.Fatalf("mar due = %s, want %s (anchor 31 preserved)", mar.DueAt, want)
	}
}

func TestToggleConcurrentSpawnsOnce(t *testing.T) {
	st := openTodoStore(t)
	task := mustCreate(t, st, TodoCreate{
		Title: "周报", RepeatRule: "weekly",
		DueAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
	})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st.ToggleTodo(task.ID, time.Now())
		}()
	}
	wg.Wait()
	all, err := st.loadAllTodos()
	if err != nil {
		t.Fatal(err)
	}
	spawned := 0
	for _, todo := range all {
		if todo.SpawnedFrom == task.ID {
			spawned++
		}
	}
	// Note: concurrent toggles may also un-complete; the invariant is
	// at most one live spawned occurrence at the end if done, and
	// never a pile of duplicates.
	if spawned > 1 {
		t.Fatalf("spawned %d occurrences, want at most 1", spawned)
	}
}

func TestRestoreOnlySameBatch(t *testing.T) {
	st := openTodoStore(t)
	root := mustCreate(t, st, TodoCreate{Title: "父"})
	child := mustCreate(t, st, TodoCreate{Title: "子", ParentID: root.ID})
	// Child trashed separately first, then the root.
	if err := st.TrashTodo(child.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond) // deleted_at has second resolution
	if err := st.TrashTodo(root.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RestoreTodo(root.ID); err != nil {
		t.Fatal(err)
	}
	gotChild, err := st.GetTodo(child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotChild.DeletedAt == "" {
		t.Fatal("separately-trashed child was restored with the root batch")
	}
}

func TestMoveAcrossListsDetachesAndResetsSort(t *testing.T) {
	st := openTodoStore(t)
	work, err := st.CreateTodoList("工作", "")
	if err != nil {
		t.Fatal(err)
	}
	parent := mustCreate(t, st, TodoCreate{Title: "父"})
	child := mustCreate(t, st, TodoCreate{Title: "子", ParentID: parent.ID})
	grand := mustCreate(t, st, TodoCreate{Title: "孙", ParentID: child.ID})
	mustCreate(t, st, TodoCreate{Title: "工作已有", ListID: work.ID})

	moved, err := st.UpdateTodo(child.ID, TodoPatch{ListID: &work.ID})
	if err != nil {
		t.Fatal(err)
	}
	if moved.ParentID != 0 || moved.ListID != work.ID {
		t.Fatalf("moved = %+v, want detached root in work list", moved)
	}
	if moved.Sort != 1 {
		t.Fatalf("moved sort = %d, want 1 (appended after existing)", moved.Sort)
	}
	gotGrand, err := st.GetTodo(grand.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotGrand.ListID != work.ID {
		t.Fatalf("grandchild list = %d, want %d", gotGrand.ListID, work.ID)
	}
}

func TestReorderValidation(t *testing.T) {
	st := openTodoStore(t)
	a := mustCreate(t, st, TodoCreate{Title: "A"})
	b := mustCreate(t, st, TodoCreate{Title: "B"})
	child := mustCreate(t, st, TodoCreate{Title: "子", ParentID: a.ID})
	if err := st.ReorderTodos([]int64{a.ID, a.ID}); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("dup reorder err = %v", err)
	}
	if err := st.ReorderTodos([]int64{a.ID, child.ID}); !errors.Is(err, ErrTodoInvalid) {
		t.Fatalf("cross-parent reorder err = %v", err)
	}
	if err := st.ReorderTodos([]int64{99999}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing reorder err = %v", err)
	}
	if err := st.ReorderTodos([]int64{b.ID, a.ID}); err != nil {
		t.Fatalf("valid reorder: %v", err)
	}
}

func TestContainerUniqueIndexAndDuplicate(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	groups, err := st.ListGroups()
	if err != nil || len(groups) == 0 {
		t.Fatalf("groups = %v err=%v", groups, err)
	}
	card, err := st.CreateCard(Card{GroupID: groups[0].ID, Name: "NocoDB", ContainerName: "nocodb"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateCard(Card{GroupID: groups[0].ID, Name: "Dup", ContainerName: "nocodb"}); !errors.Is(err, ErrContainerBound) {
		t.Fatalf("second bind err = %v, want ErrContainerBound", err)
	}
	dup, err := st.DuplicateCard(card.ID)
	if err != nil {
		t.Fatal(err)
	}
	if dup.ContainerName != "" {
		t.Fatalf("duplicate kept container binding %q", dup.ContainerName)
	}
}

func TestBackupMergeDedupe(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	data := BackupData{
		Groups: []Group{{ID: 1, Name: "常用服务"}},
		Cards: []Card{
			{GroupID: 1, Name: "A", LanURL: "http://a.local/"},
			{GroupID: 1, Name: "A again", LanURL: "http://a.local"},
			{GroupID: 1, Name: "B", ContainerName: "jellyfin"},
		},
	}
	res, err := st.ApplyBackup(data, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Cards != 2 || res.SkippedDuplicates != 1 {
		t.Fatalf("first import = %+v, want 2 cards 1 skipped", res)
	}
	// Re-importing the same backup adds nothing.
	res, err = st.ApplyBackup(data, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Cards != 0 || res.Groups != 0 || res.SkippedDuplicates != 3 {
		t.Fatalf("re-import = %+v, want all skipped", res)
	}
	groups, cards, _, _, err := st.BackupSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(cards) != 2 {
		t.Fatalf("snapshot groups=%d cards=%d", len(groups), len(cards))
	}
}

// Old-shape tables (missing newer columns) gain them via additive
// migration instead of failing every query.
func TestAdditiveMigrationOldTables(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "leopanel.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
CREATE TABLE todos (id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT NOT NULL);
CREATE TABLE integrations (id INTEGER PRIMARY KEY AUTOINCREMENT, type TEXT NOT NULL, name TEXT NOT NULL, url TEXT NOT NULL);
CREATE TABLE widget_instances (id INTEGER PRIMARY KEY AUTOINCREMENT, widget_id TEXT NOT NULL);
INSERT INTO todos(title) VALUES('旧任务');`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()

	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.EnsureTodoTables(); err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureServiceTables(); err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureWidgetTables(); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ListIntegrations(); err != nil {
		t.Fatalf("ListIntegrations on migrated table: %v", err)
	}
	if _, err := st.ListWidgetInstances(); err != nil {
		t.Fatalf("ListWidgetInstances on migrated table: %v", err)
	}
	task := mustCreate(t, st, TodoCreate{Title: "新任务", RepeatRule: "daily",
		DueAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
	if _, next, err := st.ToggleTodo(task.ID, time.Now()); err != nil || next == nil {
		t.Fatalf("toggle on migrated table: next=%v err=%v", next, err)
	}
}

func TestPlayHistoryTotalsAndPrune(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.EnsureServiceTables(); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	// 60 distinct titles: item list caps at 50, totals must not.
	for i := 0; i < 60; i++ {
		rowID, err := st.StartPlaySession(1, "u", "title-"+time.Duration(i).String(), now)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.AddPlaySeconds(rowID, 10, now); err != nil {
			t.Fatal(err)
		}
	}
	items, err := st.PlayHistory(30)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 50 {
		t.Fatalf("items = %d, want capped 50", len(items))
	}
	secs, plays, err := st.PlayHistoryTotals(30)
	if err != nil {
		t.Fatal(err)
	}
	if secs != 600 || plays != 60 {
		t.Fatalf("totals = %ds/%d plays, want 600/60", secs, plays)
	}
	// Ancient row pruned on next insert.
	oldID, err := st.StartPlaySession(1, "u", "ancient", now.AddDate(-2, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	_ = oldID
	if _, err := st.StartPlaySession(1, "u", "fresh", now); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.db.QueryRow(
		`SELECT COUNT(*) FROM emby_play_history WHERE title='ancient'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatal("ancient history row not pruned")
	}
}
