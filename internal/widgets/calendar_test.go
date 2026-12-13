package widgets

import (
	"context"
	"testing"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
)

// TestCalendarWidgetCatalogAndParams: registered with contract
// defaults (2x2, refresh 3600, weekStart ” / showLunar 'true').
func TestCalendarWidgetCatalogAndParams(t *testing.T) {
	w, ok := DefaultRegistry().Get("calendar")
	if !ok {
		t.Fatal("calendar widget not in catalog")
	}
	if w.Name != "日历" || w.DefaultSize != "2x2" || w.RefreshSec != 3600 {
		t.Errorf("calendar metadata = %+v", w)
	}
	params, err := ValidateParams(w, nil)
	if err != nil {
		t.Fatal(err)
	}
	if params["weekStart"] != "" || params["showLunar"] != "true" {
		t.Errorf("default params = %v", params)
	}
}

// TestCalendarWidgetFetch: param weekStart overrides the global
// setting, ” falls back to it, invalid values degrade to monday;
// showLunar parses leniently.
func TestCalendarWidgetFetch(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetSetting("calendarWeekStart", "sunday"); err != nil {
		t.Fatal(err)
	}
	w, _ := DefaultRegistry().Get("calendar")
	deps := &Deps{Store: st, Now: func() time.Time {
		return time.Date(2026, 12, 13, 10, 0, 0, 0, time.Local)
	}}
	fetch := func(params map[string]any) calendarData {
		t.Helper()
		validated, err := ValidateParams(w, params)
		if err != nil {
			t.Fatal(err)
		}
		data, err := w.Fetch(context.Background(), deps, validated)
		if err != nil {
			t.Fatal(err)
		}
		return data.(calendarData)
	}

	if got := fetch(nil); got.Today != "2026-12-13" ||
		got.WeekStart != "sunday" || !got.ShowLunar {
		t.Errorf("setting fallback = %+v", got)
	}
	if got := fetch(map[string]any{"weekStart": "monday", "showLunar": "false"}); got.WeekStart != "monday" || got.ShowLunar {
		t.Errorf("param override = %+v", got)
	}
	if got := fetch(map[string]any{"weekStart": "bogus"}); got.WeekStart != "sunday" {
		t.Errorf("invalid param should fall back to setting: %+v", got)
	}
	// No store at all: monday default.
	data, err := w.Fetch(context.Background(),
		&Deps{Now: deps.Now}, map[string]any{"weekStart": "", "showLunar": "true"})
	if err != nil || data.(calendarData).WeekStart != "monday" {
		t.Errorf("no-store fetch = %+v err=%v", data, err)
	}
}
