package widgets

import (
	"context"
	"testing"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
)

func TestImportantDatesWidget(t *testing.T) {
	reg := DefaultRegistry()
	w, ok := reg.Get("important-dates")
	if !ok {
		t.Fatal("important-dates widget not in catalog")
	}
	if w.DefaultSize != "2x2" {
		t.Fatalf("default size = %s", w.DefaultSize)
	}
	params, err := ValidateParams(w, nil)
	if err != nil {
		t.Fatal(err)
	}
	if params["limit"] != int64(5) || params["windowDays"] != int64(365) {
		t.Fatalf("defaults: %v", params)
	}

	// Nil store degrades to an empty list, not an error.
	data, err := w.Fetch(context.Background(), &Deps{}, params)
	if err != nil {
		t.Fatal(err)
	}
	if items := data.(map[string]any)["items"].([]store.ImportantDate); len(items) != 0 {
		t.Fatalf("nil store items: %v", items)
	}

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.Local)
	month, day := 12, 20
	if _, err := st.CreateImportantDate(store.ImportantDateInput{
		Title: "妈妈生日", Who: "妈妈", Type: "birthday", Kind: "solar",
		Month: &month, Day: &day, Tip: "订蛋糕", RemindDaysBefore: 7,
	}, now); err != nil {
		t.Fatal(err)
	}
	lunarMonth, lunarDay := 8, 15
	if _, err := st.CreateImportantDate(store.ImportantDateInput{
		Title: "中秋节", Type: "festival", Kind: "lunar",
		LunarMonth: &lunarMonth, LunarDay: &lunarDay,
	}, now); err != nil {
		t.Fatal(err)
	}

	deps := &Deps{Store: st, Now: func() time.Time { return now }}
	data, err = w.Fetch(context.Background(), deps, params)
	if err != nil {
		t.Fatal(err)
	}
	items := data.(map[string]any)["items"].([]store.ImportantDate)
	if len(items) != 2 || items[0].Title != "妈妈生日" ||
		items[0].Who != "妈妈" || items[0].Tip != "订蛋糕" ||
		*items[0].DaysRemaining != 6 {
		t.Fatalf("widget items: %+v", items)
	}

	// limit + windowDays are honoured.
	data, err = w.Fetch(context.Background(), deps,
		map[string]any{"limit": int64(1), "windowDays": int64(365)})
	if err != nil {
		t.Fatal(err)
	}
	if items := data.(map[string]any)["items"].([]store.ImportantDate); len(items) != 1 {
		t.Fatalf("limit=1 items: %+v", items)
	}
	data, err = w.Fetch(context.Background(), deps,
		map[string]any{"limit": int64(5), "windowDays": int64(3)})
	if err != nil {
		t.Fatal(err)
	}
	if items := data.(map[string]any)["items"].([]store.ImportantDate); len(items) != 0 {
		t.Fatalf("windowDays=3 items: %+v", items)
	}
}
