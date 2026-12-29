package store

import (
	"testing"
	"time"
)

func TestNotificationDedupeRefreshKeepsReadState(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	n, created, err := st.CreateNotification(Notification{
		Category: "github", Source: "GitHub", Title: "a/b 发布了 v1",
		DedupeKey: "github:a/b:v1",
	})
	if err != nil || !created {
		t.Fatalf("create: %v created=%v", err, created)
	}
	if _, err := st.MarkNotificationsRead([]int64{n.ID}, false, ""); err != nil {
		t.Fatal(err)
	}
	again, created, err := st.CreateNotification(Notification{
		Category: "github", Source: "GitHub", Title: "a/b 发布了 v1（更新）",
		DedupeKey: "github:a/b:v1",
	})
	if err != nil || created {
		t.Fatalf("dedupe: %v created=%v", err, created)
	}
	if again.ID != n.ID || !again.Read || again.Title != "a/b 发布了 v1（更新）" {
		t.Fatalf("dedupe row: %+v", again)
	}
	_, total, err := st.ListNotifications(NotificationFilter{})
	if err != nil || total != 1 {
		t.Fatalf("total=%d err=%v", total, err)
	}
}

func TestNotificationArchiveKeepsUnread(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().Add(-40 * 24 * time.Hour).Format(time.RFC3339)
	readOld, _, _ := st.CreateNotification(Notification{
		Category: "external", Source: "s", Title: "旧已读", CreatedAt: old,
	})
	unreadOld, _, _ := st.CreateNotification(Notification{
		Category: "external", Source: "s", Title: "旧未读", CreatedAt: old,
	})
	st.MarkNotificationsRead([]int64{readOld.ID}, false, "")
	// Backdate read_at beyond retention.
	st.db.Exec(`UPDATE notifications SET read_at=? WHERE id=?`, old, readOld.ID)

	archived, _, err := st.ArchiveNotifications(30*24*time.Hour, 1000, 5000)
	if err != nil || archived != 1 {
		t.Fatalf("archived=%d err=%v", archived, err)
	}
	if n, err := st.GetNotification(unreadOld.ID); err != nil || n.Archived {
		t.Fatalf("unread must stay in inbox: %+v %v", n, err)
	}
	if n, err := st.GetNotification(readOld.ID); err != nil || !n.Archived {
		t.Fatalf("old read should be archived, not deleted: %+v %v", n, err)
	}
	// Inbox list excludes archive; archive list + month bucket find it.
	if _, total, _ := st.ListNotifications(NotificationFilter{}); total != 1 {
		t.Fatalf("inbox total=%d", total)
	}
	month := old[:7]
	items, total, err := st.ListNotifications(NotificationFilter{Archived: true, Month: month})
	if err != nil || total != 1 || items[0].ID != readOld.ID {
		t.Fatalf("archive month list: %v %d %v", items, total, err)
	}
	months, err := st.NotificationArchiveMonths()
	if err != nil || len(months) != 1 || months[0].Month != month || months[0].Total != 1 {
		t.Fatalf("archive months: %v %v", months, err)
	}
	// Empty list is [] not nil (JSON null guard).
	items, _, err = st.ListNotifications(NotificationFilter{Category: "cert"})
	if err != nil || items == nil || len(items) != 0 {
		t.Fatalf("empty list: %v %v", items, err)
	}
	cats, sources, unread, err := st.NotificationCounts()
	if err != nil || cats == nil || sources == nil || unread != 1 {
		t.Fatalf("counts: %v %v unread=%d err=%v", cats, sources, unread, err)
	}
}

func TestNotificationMuteCountsAndPinOrder(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mk := func(cat, src, title, level string) Notification {
		n, _, err := st.CreateNotification(Notification{
			Category: cat, Source: src, Title: title, Level: level,
		})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	mk("external", "吵闹服务", "普通", "info")
	danger := mk("external", "吵闹服务", "危险", "danger")
	mk("github", "GitHub", "新版", "info")
	if !danger.Pinned {
		t.Fatal("danger must auto-pin on create")
	}
	// Mute the noisy source: stored + listable, but no badge count.
	if err := st.SetNotificationMute("source", "吵闹服务", true); err != nil {
		t.Fatal(err)
	}
	_, sources, unread, err := st.NotificationCounts()
	if err != nil || unread != 1 {
		t.Fatalf("unread after mute=%d err=%v", unread, err)
	}
	for _, sc := range sources {
		if sc.Source == "吵闹服务" && (sc.Unread != 0 || sc.MutedUnread != 2) {
			t.Fatalf("muted source counts: %+v", sc)
		}
	}
	items, total, err := st.ListNotifications(NotificationFilter{})
	if err != nil || total != 3 {
		t.Fatalf("muted still listable: total=%d err=%v", total, err)
	}
	if items[0].ID != danger.ID || !items[0].Pinned || !items[0].Muted {
		t.Fatalf("pinned first + muted flag: %+v", items[0])
	}
	// Summary surface excludes muted entirely.
	latest, _, err := st.ListNotifications(NotificationFilter{
		UnreadOnly: true, ExcludeMuted: true, Limit: 3,
	})
	if err != nil || len(latest) != 1 || latest[0].Category != "github" {
		t.Fatalf("exclude muted: %v %v", latest, err)
	}
	// Category mute + unmute round trip.
	st.SetNotificationMute("category", "github", true)
	if _, _, unread, _ := st.NotificationCounts(); unread != 0 {
		t.Fatalf("all muted unread=%d", unread)
	}
	st.SetNotificationMute("category", "github", false)
	st.SetNotificationMute("source", "吵闹服务", false)
	if _, _, unread, _ := st.NotificationCounts(); unread != 3 {
		t.Fatalf("unmuted unread=%d", unread)
	}
	// Manual pin/unpin; unpinning danger sticks across dedupe refresh.
	if n, err := st.PinNotifications([]int64{danger.ID}, false); err != nil || n != 1 {
		t.Fatalf("unpin: %d %v", n, err)
	}
	if got, _ := st.GetNotification(danger.ID); got.Pinned {
		t.Fatal("manual unpin must stick")
	}
}

func TestNotificationArchiveCapDeletesOldest(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		n, _, _ := st.CreateNotification(Notification{
			Category: "external", Source: "s", Title: "t",
			ImageURL: "http://192.168.1.10/a.png",
		})
		st.MarkNotificationsRead([]int64{n.ID}, false, "")
	}
	if n, err := st.ArchiveReadNotifications(); err != nil || n != 3 {
		t.Fatalf("archive read: %d %v", n, err)
	}
	// Archive cap 2: oldest archived row deleted, image URL reported.
	_, urls, err := st.ArchiveNotifications(30*24*time.Hour, 1000, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(urls) != 1 || urls[0] != "http://192.168.1.10/a.png" {
		t.Fatalf("deleted image urls: %v", urls)
	}
	months, _ := st.NotificationArchiveMonths()
	total := 0
	for _, m := range months {
		total += m.Total
	}
	if total != 2 {
		t.Fatalf("archive total after cap=%d", total)
	}
}

func TestMarkNotificationsUnread(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mk := func(title string) Notification {
		n, _, err := st.CreateNotification(Notification{
			Category: "external", Source: "s", Title: title,
		})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	a, b, c := mk("a"), mk("b"), mk("c")
	if _, err := st.MarkNotificationsRead([]int64{a.ID, b.ID, c.ID}, false, ""); err != nil {
		t.Fatal(err)
	}
	// Archive all three, then restore one: back in inbox, unread,
	// read_at + archived_at both cleared.
	if n, err := st.ArchiveReadNotifications(); err != nil || n != 3 {
		t.Fatalf("archive: %d %v", n, err)
	}
	if n, err := st.MarkNotificationsUnread([]int64{a.ID}); err != nil || n != 1 {
		t.Fatalf("restore archived: %d %v", n, err)
	}
	got, err := st.GetNotification(a.ID)
	if err != nil || got.Read || got.ReadAt != "" || got.Archived {
		t.Fatalf("restored archived row: %+v %v", got, err)
	}
	if _, total, _ := st.ListNotifications(NotificationFilter{}); total != 1 {
		t.Fatalf("inbox total after restore=%d", total)
	}
	// Already unread in inbox: not counted again.
	if n, err := st.MarkNotificationsUnread([]int64{a.ID}); err != nil || n != 0 {
		t.Fatalf("already unread recount: %d %v", n, err)
	}
	// Batch: b,c archived + a already unread -> only 2 changed.
	if n, err := st.MarkNotificationsUnread([]int64{a.ID, b.ID, c.ID}); err != nil || n != 2 {
		t.Fatalf("batch restore: %d %v", n, err)
	}
	// Plain read (not archived) restore, and empty ids no-op.
	st.MarkNotificationsRead([]int64{b.ID}, false, "")
	if n, err := st.MarkNotificationsUnread([]int64{b.ID}); err != nil || n != 1 {
		t.Fatalf("restore read: %d %v", n, err)
	}
	if n, err := st.MarkNotificationsUnread(nil); err != nil || n != 0 {
		t.Fatalf("empty ids: %d %v", n, err)
	}
	if _, _, unread, _ := st.NotificationCounts(); unread != 3 {
		t.Fatalf("unread after restores=%d", unread)
	}
}

// Summary surface regression （首页入口）: pinned rows (read or
// unread) surface in their own list, latest is unread non-pinned,
// muted never appears. (Store-level halves of the summary queries.)
func TestNotificationSummaryOrderPinnedUnreadFirst(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mk := func(src, title, created string, pinned bool) Notification {
		n, _, err := st.CreateNotification(Notification{
			Category: "external", Source: src, Title: title,
			CreatedAt: created, Pinned: pinned,
		})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	oldPinned := mk("s", "旧置顶未读", "2026-12-20T00:00:00Z", true)
	newer := mk("s", "更新普通未读", "2026-12-25T00:00:00Z", false)
	readPinned := mk("s", "已读置顶", "2026-12-26T00:00:00Z", true)
	muted := mk("吵闹", "静音未读", "2026-12-27T00:00:00Z", false)
	st.MarkNotificationsRead([]int64{readPinned.ID}, false, "")
	if err := st.SetNotificationMute("source", "吵闹", true); err != nil {
		t.Fatal(err)
	}
	_ = muted
	pinned, pinnedTotal, err := st.ListNotifications(NotificationFilter{
		PinnedOnly: true, ExcludeMuted: true, Limit: 5,
	})
	if err != nil || pinnedTotal != 2 || len(pinned) != 2 {
		t.Fatalf("summary pinned: total=%d len=%d err=%v", pinnedTotal, len(pinned), err)
	}
	if pinned[0].ID != oldPinned.ID || pinned[1].ID != readPinned.ID || !pinned[1].Read {
		t.Fatalf("unread pinned first, read pinned still listed: %+v", pinned)
	}
	latest, total, err := st.ListNotifications(NotificationFilter{
		UnreadOnly: true, ExcludeMuted: true, ExcludePinned: true, Limit: 3,
	})
	if err != nil || total != 1 || len(latest) != 1 || latest[0].ID != newer.ID {
		t.Fatalf("summary latest must be plain unread only: %v total=%d err=%v", latest, total, err)
	}
	for _, n := range append(pinned, latest...) {
		if n.ID == muted.ID {
			t.Fatalf("muted leaked into summary: %+v", n)
		}
	}
}
