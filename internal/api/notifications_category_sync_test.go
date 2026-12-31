package api

import (
	"testing"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
)

// Category-pin succession for panel-generated notifications: expiry
// rows materialize days ahead and then only dedupe-refresh, so a
// date becoming "today" (or a batch of new rows) must still move
// the category pin to the soonest active row.
func TestCategoryPinSyncSuccession(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := New(st, nil, "/nonexistent/docker.sock")
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	srv.nowFunc = func() time.Time { return now }

	addDate := func(title string, month, day int) {
		t.Helper()
		if _, err := st.CreateImportantDate(store.ImportantDateInput{
			Title: title, Type: "anniversary", Kind: "solar",
			Month: &month, Day: &day, RemindDaysBefore: 7,
		}, now); err != nil {
			t.Fatal(err)
		}
	}
	holderTitle := func() string {
		t.Helper()
		items, _, err := st.ListNotifications(store.NotificationFilter{
			Category: "important-date", PinnedOnly: true, Limit: 10,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range items {
			if n.CategoryPinned {
				return n.Title
			}
		}
		return ""
	}
	rowByTitle := func(title string) store.Notification {
		t.Helper()
		items, _, err := st.ListNotifications(store.NotificationFilter{
			Category: "important-date", Limit: 50,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range items {
			if n.Title == title {
				return n
			}
		}
		t.Fatalf("row %q not found in %+v", title, items)
		return store.Notification{}
	}

	// Dec 30: 元旦 in 2 days, 远期 in 5 days. Both materialize.
	addDate("元旦", 1, 1)
	addDate("远期纪念日", 1, 4)
	if err := srv.syncSystemNotifications(); err != nil {
		t.Fatal(err)
	}
	// Jackie pins the category on the farther row.
	if _, _, err := st.SetCategoryPin(rowByTitle("远期纪念日").ID, true); err != nil {
		t.Fatal(err)
	}
	// Routine sync next day (countdown refresh only): manual holder stays.
	now = time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	if err := srv.syncSystemNotifications(); err != nil {
		t.Fatal(err)
	}
	if got := holderTitle(); got != "远期纪念日" {
		t.Fatalf("routine refresh must keep manual holder, got %q", got)
	}
	// Jan 1: 元旦 becomes today via dedupe refresh — the perceived
	// "new" expiry notification must take the category pin.
	now = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	if err := srv.syncSystemNotifications(); err != nil {
		t.Fatal(err)
	}
	if got := holderTitle(); got != "元旦" {
		t.Fatalf("today transition must take category pin, got %q", got)
	}

	// A newly entering date triggers re-evaluation to the soonest
	// active row, not merely to the newly inserted one.
	addDate("近期纪念日", 1, 2) // tomorrow, newly materialized
	if err := srv.syncSystemNotifications(); err != nil {
		t.Fatal(err)
	}
	if got := holderTitle(); got != "元旦" {
		t.Fatalf("soonest active must hold pin after new arrival, got %q", got)
	}
	// Jan 2: 元旦 leaves the window, 近期 becomes today.
	now = time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	if err := srv.syncSystemNotifications(); err != nil {
		t.Fatal(err)
	}
	if got := holderTitle(); got != "近期纪念日" {
		t.Fatalf("holder must follow to next today date, got %q", got)
	}
}
