package services

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var shanghai = time.FixedZone("CST", 8*3600)

// pt builds a history point at a Shanghai wall-clock time.
func pt(day string, hour, min int, v float64) historyPoint {
	d, _ := time.ParseInLocation("2006-01-02", day, shanghai)
	return historyPoint{
		at:    time.Date(d.Year(), d.Month(), d.Day(), hour, min, 0, 0, shanghai),
		value: v,
	}
}

func dayKwh(t *testing.T, daily []DayEnergy, date string) *float64 {
	t.Helper()
	for _, d := range daily {
		if d.Date == date {
			return d.Kwh
		}
	}
	t.Fatalf("date %s not in daily %+v", date, daily)
	return nil
}

func TestAggregateDailyResetSensor(t *testing.T) {
	// Daily-reset sensor: rises through the day, drops to ~0 at midnight.
	now := time.Date(2026, 12, 14, 14, 49, 0, 0, shanghai)
	points := []historyPoint{
		pt("2026-12-12", 0, 5, 0.10), pt("2026-12-12", 12, 0, 4.20), pt("2026-12-12", 23, 55, 9.60),
		pt("2026-12-13", 0, 3, 0.04), pt("2026-12-13", 18, 0, 7.10), pt("2026-12-13", 23, 58, 10.25),
		pt("2026-12-14", 0, 2, 0.03), pt("2026-12-14", 9, 0, 5.00), pt("2026-12-14", 14, 49, 8.84),
	}
	daily, kind := aggregateDailyEnergy(points, now, 30)
	if kind != "daily-reset" {
		t.Fatalf("kind = %q, want daily-reset", kind)
	}
	if len(daily) != 30 || daily[29].Date != "2026-12-14" || !daily[29].Today {
		t.Fatalf("daily shape wrong: %+v", daily[29])
	}
	for date, want := range map[string]float64{
		"2026-12-12": 9.60, "2026-12-13": 10.25, "2026-12-14": 8.84,
	} {
		got := dayKwh(t, daily, date)
		if got == nil || *got != want {
			t.Errorf("%s = %v, want %v (day max)", date, got, want)
		}
	}
	// Days before recorder retention: null, not zero.
	if got := dayKwh(t, daily, "2026-11-20"); got != nil {
		t.Errorf("pre-retention day = %v, want nil", *got)
	}
}

func TestAggregateCumulativeSensorWithResetAndGap(t *testing.T) {
	now := time.Date(2026, 12, 14, 14, 49, 0, 0, shanghai)
	points := []historyPoint{
		pt("2026-12-11", 23, 50, 1000.00),                                  // baseline for 12-12
		pt("2026-12-12", 8, 0, 1003.50), pt("2026-12-12", 23, 59, 1010.00), // +10
		// 12-13: no readings at all, but spanned -> genuine 0? No:
		// next reading is 12-14 morning already higher, so the +5
		// lands on 12-14 (baseline is still the 12-12 final value).
		pt("2026-12-14", 6, 0, 1015.00), // +5 since baseline
		pt("2026-12-14", 10, 0, 3.00),   // meter reset: drop ignored
		pt("2026-12-14", 14, 49, 6.84),  // +3.84 after reset
	}
	daily, kind := aggregateDailyEnergy(points, now, 30)
	if kind != "cumulative" {
		t.Fatalf("kind = %q, want cumulative (single non-midnight reset)", kind)
	}
	if got := dayKwh(t, daily, "2026-12-12"); got == nil || *got != 10.00 {
		t.Errorf("12-12 = %v, want 10", got)
	}
	if got := dayKwh(t, daily, "2026-12-13"); got == nil || *got != 0 {
		t.Errorf("12-13 spanned gap = %v, want 0", got)
	}
	if got := dayKwh(t, daily, "2026-12-14"); got == nil || *got != 8.84 {
		t.Errorf("12-14 = %v, want 8.84 (5 + 3.84 across reset)", got)
	}
}

func TestAggregateTimezoneDayBoundary(t *testing.T) {
	// A reading at 00:30 Shanghai belongs to the new day even though
	// it is still the previous day in UTC.
	now := time.Date(2026, 12, 14, 1, 0, 0, 0, shanghai)
	points := []historyPoint{
		pt("2026-12-12", 23, 0, 8.00),
		pt("2026-12-13", 0, 30, 0.20), pt("2026-12-13", 23, 30, 9.00),
		pt("2026-12-14", 0, 30, 0.15),
	}
	daily, kind := aggregateDailyEnergy(points, now, 7)
	if kind != "daily-reset" {
		t.Fatalf("kind = %q, want daily-reset", kind)
	}
	if got := dayKwh(t, daily, "2026-12-13"); got == nil || *got != 9.00 {
		t.Errorf("12-13 = %v, want 9", got)
	}
	if got := dayKwh(t, daily, "2026-12-14"); got == nil || *got != 0.15 {
		t.Errorf("today = %v, want 0.15", got)
	}
}

// Energy-only HA (Jackie's setup): no power entity, daily-reset energy
// sensor. Daily bars appear, today tile = aggregated today.
func TestFetchHAEnergyOnlyDaily(t *testing.T) {
	haHistoryCache.Clear()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/states":
			fmt.Fprint(w, `[
				{"entity_id":"sensor.today_energy","state":"8.84","attributes":{"friendly_name":"今日用电","unit_of_measurement":"kWh"}}
			]`)
		case strings.HasPrefix(r.URL.Path, "/api/history/period/"):
			if got := r.URL.Query().Get("filter_entity_id"); got != "sensor.today_energy" {
				t.Errorf("filter_entity_id = %q", got)
			}
			now := time.Now()
			point := func(at time.Time, state string) string {
				return fmt.Sprintf(`{"state":%q,"last_changed":%q}`,
					state, at.UTC().Format(time.RFC3339))
			}
			// Two midnights of resets relative to server-local time.
			midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
			fmt.Fprintf(w, `[[%s,%s,%s,%s,%s]]`,
				point(midnight.Add(-26*time.Hour), "9.10"),
				point(midnight.Add(-23*time.Hour), "0.20"),
				point(midnight.Add(-2*time.Hour), "10.25"),
				point(midnight.Add(5*time.Minute), "0.03"),
				point(now, "8.84"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	res := Fetch(context.Background(), TypeHA, srv.URL, Auth{Token: "hatok"},
		Config{EnergyEntityID: "sensor.today_energy"})
	if !res.Online {
		t.Fatalf("offline: %q", res.Error)
	}
	energy := res.Extra["energy"].(EnergyData)
	if energy.PowerW != nil {
		t.Errorf("powerW = %v, want nil (no power sensor)", *energy.PowerW)
	}
	if energy.EnergyKind != "daily-reset" {
		t.Errorf("energyKind = %q, want daily-reset", energy.EnergyKind)
	}
	if len(energy.Daily) != 30 {
		t.Fatalf("daily days = %d, want 30", len(energy.Daily))
	}
	today := energy.Daily[29]
	if !today.Today || today.Kwh == nil || *today.Kwh != 8.84 {
		t.Errorf("today bar = %+v, want 8.84", today)
	}
	yesterday := energy.Daily[28]
	if yesterday.Kwh == nil || *yesterday.Kwh != 10.25 {
		t.Errorf("yesterday bar = %+v, want 10.25", yesterday)
	}
	if energy.TodayKwh == nil || *energy.TodayKwh != 8.84 || energy.TodayEstimated {
		t.Errorf("todayKwh = %v estimated=%v, want 8.84 measured",
			energy.TodayKwh, energy.TodayEstimated)
	}
	if energy.Error != "" {
		t.Errorf("energy error = %q", energy.Error)
	}
}
