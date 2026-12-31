package store

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func mkNotify(t *testing.T, st *Store, cat, src, title, level, dedupe string) Notification {
	t.Helper()
	n, _, err := st.CreateNotification(Notification{
		Category: cat, Source: src, Title: title, Level: level, DedupeKey: dedupe,
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Category pin succession: a newer non-muted row of the category
// takes the slot; the old holder keeps item pin + read state.
func TestCategoryPinSuccession(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first := mkNotify(t, st, "important-date", "重要日期", "妈妈生日还有 3 天", "info", "d1")
	if _, replaced, err := st.SetCategoryPin(first.ID, true); err != nil || replaced != nil {
		t.Fatalf("set category pin: replaced=%v err=%v", replaced, err)
	}
	// Item-pin + read the holder; succession must preserve both.
	if _, err := st.PinNotifications([]int64{first.ID}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MarkNotificationsRead([]int64{first.ID}, false, ""); err != nil {
		t.Fatal(err)
	}
	second := mkNotify(t, st, "important-date", "重要日期", "姐姐生日还有 5 天", "info", "d2")
	if !second.CategoryPinned {
		t.Fatalf("new row must take category pin: %+v", second)
	}
	old, _ := st.GetNotification(first.ID)
	if old.CategoryPinned || !old.Pinned || !old.Read {
		t.Fatalf("old holder keeps item pin + read, loses category pin: %+v", old)
	}
	// Other categories do not steal the slot.
	other := mkNotify(t, st, "github", "GitHub", "vuejs/core 发布了 v1", "info", "g1")
	if other.CategoryPinned {
		t.Fatalf("no holder in github, no auto category pin: %+v", other)
	}
	if got, _ := st.GetNotification(second.ID); !got.CategoryPinned {
		t.Fatalf("holder unchanged by other category: %+v", got)
	}
}

// Muted arrivals never steal; dedupe refresh never steals; the
// holder's own dedupe refresh keeps the slot.
func TestCategoryPinMutedAndDedupeDoNotSteal(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	holder := mkNotify(t, st, "external", "服务A", "第一条", "info", "a1")
	if _, _, err := st.SetCategoryPin(holder.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetNotificationMute("source", "吵闹服务", true); err != nil {
		t.Fatal(err)
	}
	muted := mkNotify(t, st, "external", "吵闹服务", "静音新消息", "info", "b1")
	if muted.CategoryPinned {
		t.Fatalf("muted arrival must not steal: %+v", muted)
	}
	if got, _ := st.GetNotification(holder.ID); !got.CategoryPinned {
		t.Fatalf("holder lost slot to muted row: %+v", got)
	}
	// Dedupe refresh of a non-holder does not steal.
	plain := mkNotify(t, st, "github", "GitHub", "占位", "info", "g0")
	_ = plain
	ghHolder := mkNotify(t, st, "github", "GitHub", "a/b v1", "info", "g1")
	// ghHolder just took github slot? No holder existed, so no.
	if ghHolder.CategoryPinned {
		t.Fatalf("first github row must not auto-pin: %+v", ghHolder)
	}
	if _, _, err := st.SetCategoryPin(ghHolder.ID, true); err != nil {
		t.Fatal(err)
	}
	again, created, err := st.CreateNotification(Notification{
		Category: "github", Source: "GitHub", Title: "占位（刷新）", DedupeKey: "g0",
	})
	if err != nil || created {
		t.Fatalf("dedupe refresh: created=%v err=%v", created, err)
	}
	if again.CategoryPinned {
		t.Fatalf("dedupe refresh must not steal: %+v", again)
	}
	// Holder's own refresh keeps the slot and updates text.
	refresh, created, err := st.CreateNotification(Notification{
		Category: "github", Source: "GitHub", Title: "a/b v1（更新）", DedupeKey: "g1",
	})
	if err != nil || created || !refresh.CategoryPinned || refresh.Title != "a/b v1（更新）" {
		t.Fatalf("holder refresh: %+v created=%v err=%v", refresh, created, err)
	}
}

// danger auto item-pin coexists with taking the category slot;
// the two pins cancel independently.
func TestDangerPinCoexistsAndIndependentCancel(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	holder := mkNotify(t, st, "cert", "证书监控", "a.com 还有 7 天", "warn", "c1")
	if _, _, err := st.SetCategoryPin(holder.ID, true); err != nil {
		t.Fatal(err)
	}
	danger := mkNotify(t, st, "cert", "证书监控", "b.com 已过期", "danger", "c2")
	if !danger.Pinned || !danger.CategoryPinned {
		t.Fatalf("danger must hold both pins: %+v", danger)
	}
	// Cancel item pin only: category pin stays.
	if _, err := st.PinNotifications([]int64{danger.ID}, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetNotification(danger.ID); got.Pinned || !got.CategoryPinned {
		t.Fatalf("item cancel must keep category pin: %+v", got)
	}
	// Re-item-pin, cancel category only.
	if _, err := st.PinNotifications([]int64{danger.ID}, true); err != nil {
		t.Fatal(err)
	}
	if n, _, err := st.SetCategoryPin(danger.ID, false); err != nil || n != 1 {
		t.Fatalf("category cancel: n=%d err=%v", n, err)
	}
	if got, _ := st.GetNotification(danger.ID); !got.Pinned || got.CategoryPinned {
		t.Fatalf("category cancel must keep item pin: %+v", got)
	}
	// Manual category pin displaces and reports the previous holder.
	if _, _, err := st.SetCategoryPin(holder.ID, true); err != nil {
		t.Fatal(err)
	}
	_, replaced, err := st.SetCategoryPin(danger.ID, true)
	if err != nil || replaced == nil || replaced.ID != holder.ID {
		t.Fatalf("displaced holder: %+v err=%v", replaced, err)
	}
	if got, _ := st.GetNotification(holder.ID); got.CategoryPinned {
		t.Fatalf("displaced holder still category-pinned: %+v", got)
	}
	// Unknown id is ErrNotFound.
	if _, _, err := st.SetCategoryPin(99999, true); err != ErrNotFound {
		t.Fatalf("unknown id err=%v", err)
	}
}

// Pinned rows are exempt from age archive, read-cap archive,
// manual archive-read, archive-cap deletion and month deletion;
// after unpinning, normal rules apply again.
func TestPinnedArchiveExemption(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().Add(-40 * 24 * time.Hour).Format(time.RFC3339)
	mkOld := func(title string) Notification {
		n, _, err := st.CreateNotification(Notification{
			Category: "external", Source: "s", Title: title, CreatedAt: old,
		})
		if err != nil {
			t.Fatal(err)
		}
		st.MarkNotificationsRead([]int64{n.ID}, false, "")
		st.db.Exec(`UPDATE notifications SET read_at=? WHERE id=?`, old, n.ID)
		return n
	}
	itemPinned := mkOld("本条置顶旧已读")
	catPinned := mkOld("本类置顶旧已读")
	plain := mkOld("普通旧已读")
	st.PinNotifications([]int64{itemPinned.ID}, true)
	st.SetCategoryPin(catPinned.ID, true)

	archived, _, err := st.ArchiveNotifications(30*24*time.Hour, 0, 0)
	if err != nil || archived != 1 {
		t.Fatalf("age archive must take only plain: archived=%d err=%v", archived, err)
	}
	if n, _ := st.GetNotification(plain.ID); !n.Archived {
		t.Fatal("plain old read should archive")
	}
	for _, id := range []int64{itemPinned.ID, catPinned.ID} {
		if n, _ := st.GetNotification(id); n.Archived {
			t.Fatalf("pinned %d must not auto-archive", id)
		}
	}
	// Read-cap of 0 kept rows still cannot archive pinned; manual neither.
	if archived, _, _ := st.ArchiveNotifications(0, 1, 0); archived != 0 {
		t.Fatalf("read-cap archive took pinned: %d", archived)
	}
	if n, _ := st.ArchiveReadNotifications(); n != 0 {
		t.Fatalf("manual archive took pinned: %d", n)
	}
	// Archive-cap deletion + month delete spare a legacy pinned
	// archived row (force archived_at by hand).
	st.db.Exec(`UPDATE notifications SET archived_at=? WHERE id=?`, old, itemPinned.ID)
	month := old[:7]
	if n, _, err := st.DeleteArchivedMonth(month); err != nil || n != 1 {
		t.Fatalf("month delete must spare pinned, take plain: n=%d err=%v", n, err)
	}
	if _, _, err := st.ArchiveNotifications(0, 0, 1); err != nil {
		t.Fatal(err)
	}
	if n, err := st.GetNotification(itemPinned.ID); err != nil || !n.Archived {
		t.Fatalf("pinned archived row must survive cap: %+v %v", n, err)
	}
	// Pinning an archived row returns it to the inbox.
	if _, err := st.PinNotifications([]int64{itemPinned.ID}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PinNotifications([]int64{itemPinned.ID}, true); err != nil {
		t.Fatal(err)
	}
	if n, _ := st.GetNotification(itemPinned.ID); n.Archived {
		t.Fatal("re-pin must unarchive")
	}
	// Unpin both: normal archive rules apply again.
	st.PinNotifications([]int64{itemPinned.ID}, false)
	st.SetCategoryPin(catPinned.ID, false)
	if n, _ := st.ArchiveReadNotifications(); n != 2 {
		t.Fatalf("after unpin both archive: n=%d", n)
	}
}

// Old database without category_pinned: migration adds it, existing
// item pins survive as item pins, succession works afterwards.
func TestCategoryPinOldDatabaseMigration(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "leopanel.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE notifications (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		category TEXT NOT NULL DEFAULT 'external',
		source TEXT NOT NULL DEFAULT '',
		title TEXT NOT NULL DEFAULT '',
		body TEXT NOT NULL DEFAULT '',
		image_url TEXT NOT NULL DEFAULT '',
		link TEXT NOT NULL DEFAULT '',
		level TEXT NOT NULL DEFAULT 'info',
		dedupe_key TEXT NOT NULL DEFAULT '',
		pinned INTEGER NOT NULL DEFAULT 0,
		read_at TEXT NOT NULL DEFAULT '',
		archived_at TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT ''
	);
	INSERT INTO notifications(category, source, title, pinned, created_at)
		VALUES('github', 'GitHub', '旧置顶', 1, '2026-12-20T00:00:00Z');`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	items, total, err := st.ListNotifications(NotificationFilter{PinnedOnly: true})
	if err != nil || total != 1 || !items[0].Pinned || items[0].CategoryPinned {
		t.Fatalf("migrated row: %v total=%d err=%v", items, total, err)
	}
	if _, _, err := st.SetCategoryPin(items[0].ID, true); err != nil {
		t.Fatal(err)
	}
	next := mkNotify(t, st, "github", "GitHub", "新版本", "info", "g-new")
	if !next.CategoryPinned {
		t.Fatalf("succession after migration: %+v", next)
	}
	// Duplicate holders (hand-edited) collapse to the newest on ensure.
	st.db.Exec(`DROP INDEX idx_notifications_category_pin`)
	st.db.Exec(`UPDATE notifications SET category_pinned=1 WHERE id=?`, items[0].ID)
	if err := st.EnsureNotificationTables(); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetNotification(items[0].ID); got.CategoryPinned {
		t.Fatal("duplicate holder must lose category pin")
	}
	if got, _ := st.GetNotification(next.ID); !got.CategoryPinned {
		t.Fatal("newest holder must keep category pin")
	}
}

// An archived row re-materializing (same dedupe key) returns to the
// inbox and takes the category pin like a new arrival.
func TestCategoryPinArchivedReactivation(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	holder := mkNotify(t, st, "important-date", "重要日期", "当前条", "info", "h1")
	if _, _, err := st.SetCategoryPin(holder.ID, true); err != nil {
		t.Fatal(err)
	}
	old := mkNotify(t, st, "important-date", "重要日期", "旧事件", "info", "old1")
	// Archive the old row directly (pin exemption would block the
	// normal path only while pinned; it is not).
	if _, err := st.MarkNotificationsRead([]int64{old.ID}, false, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE notifications SET archived_at='2026-12-01T00:00:00Z' WHERE id=?`, old.ID); err != nil {
		t.Fatal(err)
	}
	again, created, err := st.CreateNotification(Notification{
		Category: "important-date", Source: "重要日期", Title: "旧事件",
		Body: "就是今天", Level: "warn", DedupeKey: "old1",
	})
	if err != nil || created {
		t.Fatalf("reactivation: created=%v err=%v", created, err)
	}
	if again.Archived || !again.CategoryPinned {
		t.Fatalf("reactivated row must be inbox + category pinned: %+v", again)
	}
	if got, _ := st.GetNotification(holder.ID); got.CategoryPinned {
		t.Fatalf("previous holder must lose slot: %+v", got)
	}
}
