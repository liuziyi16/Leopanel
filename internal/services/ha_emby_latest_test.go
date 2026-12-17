package services

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// mockHAEnergy serves states + a step-hold power history: 1000 W for
// the whole window except the last hour at 2000 W.
func mockHAEnergy(t *testing.T, historyHits *atomic.Int32, historyStatus int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer hatok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/api/states":
			fmt.Fprint(w, `[
				{"entity_id":"sensor.power","state":"1.5","attributes":{"friendly_name":"总功率","unit_of_measurement":"kW"}},
				{"entity_id":"sensor.today_energy","state":"12.34","attributes":{"friendly_name":"今日用电","unit_of_measurement":"kWh"}},
				{"entity_id":"sensor.temp","state":"23.5","attributes":{"friendly_name":"温度","unit_of_measurement":"°C"}}
			]`)
		case strings.HasPrefix(r.URL.Path, "/api/history/period/"):
			historyHits.Add(1)
			if historyStatus != 0 {
				w.WriteHeader(historyStatus)
				return
			}
			now := time.Now().UTC()
			point := func(at time.Time, state string) string {
				return fmt.Sprintf(`{"state":%q,"last_changed":%q}`,
					state, at.Format(time.RFC3339))
			}
			if got := r.URL.Query().Get("filter_entity_id"); got == "sensor.today_energy" {
				// Daily-reset energy sensor: yesterday peaked, reset
				// after midnight, today at 12.34 kWh.
				midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
				fmt.Fprintf(w, `[[%s,%s,%s,%s]]`,
					point(midnight.Add(-2*time.Hour), "20"),
					point(midnight.Add(30*time.Minute), "0.5"),
					point(midnight.Add(2*time.Hour), "12.34"),
					point(now, "12.34"))
				return
			} else if got != "sensor.power" {
				t.Errorf("filter_entity_id = %q", got)
			}
			// Power unit is kW in states, so history values are kW too.
			fmt.Fprintf(w, `[[%s,%s,%s]]`,
				point(now.Add(-7*24*time.Hour), "1"),
				point(now.Add(-time.Hour), "2"),
				point(now, "1.5"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFetchHAEnergy(t *testing.T) {
	haHistoryCache.Clear()
	var hits atomic.Int32
	srv := mockHAEnergy(t, &hits, 0)
	cfg := Config{
		Entities:       []EntityConfig{{EntityID: "sensor.temp"}},
		PowerEntityID:  "sensor.power",
		EnergyEntityID: "sensor.today_energy",
	}
	res := Fetch(context.Background(), TypeHA, srv.URL, Auth{Token: "hatok"}, cfg)
	if !res.Online {
		t.Fatalf("offline: %q", res.Error)
	}
	energy, ok := res.Extra["energy"].(EnergyData)
	if !ok {
		t.Fatalf("energy extra = %#v", res.Extra["energy"])
	}
	if energy.PowerW == nil || *energy.PowerW != 1500 {
		t.Errorf("powerW = %v, want 1500 (1.5 kW)", energy.PowerW)
	}
	if energy.TodayKwh == nil || *energy.TodayKwh != 12.34 || energy.TodayEstimated {
		t.Errorf("todayKwh = %v estimated=%v, want 12.34 measured",
			energy.TodayKwh, energy.TodayEstimated)
	}
	if len(energy.Series24h) != 48 {
		t.Errorf("series24h points = %d, want 48 half-hour buckets", len(energy.Series24h))
	}
	if len(energy.Series7d) != 56 {
		t.Errorf("series7d points = %d, want 56 three-hour buckets", len(energy.Series7d))
	}
	// Last 24h bucket: mostly 2000 W (final point only at the edge).
	last := energy.Series24h[len(energy.Series24h)-1]
	if last.V < 1900 || last.V > 2100 {
		t.Errorf("last 24h bucket = %v W, want ~2000", last.V)
	}
	if energy.Error != "" {
		t.Errorf("energy error = %q", energy.Error)
	}

	// Second fetch: history served from the 5-minute cache.
	Fetch(context.Background(), TypeHA, srv.URL, Auth{Token: "hatok"}, cfg)
	if hits.Load() != 2 {
		t.Errorf("history hits = %d, want 2 (power+energy, then cached)", hits.Load())
	}
}

func TestFetchHAEnergyEstimatedToday(t *testing.T) {
	haHistoryCache.Clear()
	var hits atomic.Int32
	srv := mockHAEnergy(t, &hits, 0)
	// No energy entity: today is integrated from power history.
	res := Fetch(context.Background(), TypeHA, srv.URL, Auth{Token: "hatok"},
		Config{PowerEntityID: "sensor.power"})
	energy := res.Extra["energy"].(EnergyData)
	if energy.TodayKwh == nil || !energy.TodayEstimated {
		t.Fatalf("todayKwh = %v estimated=%v, want estimated value",
			energy.TodayKwh, energy.TodayEstimated)
	}
	// ~1 kW since midnight (2 kW for the last hour): between 0 and 48.
	if *energy.TodayKwh <= 0 || *energy.TodayKwh > 48 {
		t.Errorf("estimated today = %v kWh, implausible", *energy.TodayKwh)
	}
}

func TestFetchHAEnergyHistoryFailureDegrades(t *testing.T) {
	haHistoryCache.Clear()
	var hits atomic.Int32
	srv := mockHAEnergy(t, &hits, http.StatusInternalServerError)
	res := Fetch(context.Background(), TypeHA, srv.URL, Auth{Token: "hatok"},
		Config{PowerEntityID: "sensor.power", EnergyEntityID: "sensor.today_energy"})
	if !res.Online {
		t.Fatalf("history failure must not take the card offline: %q", res.Error)
	}
	energy := res.Extra["energy"].(EnergyData)
	if energy.Error == "" || len(energy.Series24h) != 0 {
		t.Errorf("energy = %+v, want error + empty series", energy)
	}
	// Power survives; TodayKwh is dropped — without history the raw
	// energy state may be a lifetime cumulative total, not today.
	if energy.PowerW == nil || energy.TodayKwh != nil {
		t.Errorf("power survives, today dropped on history failure: %+v", energy)
	}
}

func TestEnergyUnitConversion(t *testing.T) {
	if powerToWatts(2, "kW") != 2000 || powerToWatts(500, "W") != 500 ||
		powerToWatts(3, "") != 3 {
		t.Error("power conversion wrong")
	}
	if energyToKwh(1500, "Wh") != 1.5 || energyToKwh(2, "MWh") != 2000 {
		t.Error("energy conversion wrong")
	}
	if err := ValidateConfig(TypeHA, Config{PowerEntityID: "bad id"}); err == nil {
		t.Error("power entity with space should fail validation")
	}
}

func TestFetchEmbyLatestAndPoster(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "embykey" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/emby/Items/Counts":
			fmt.Fprint(w, `{"MovieCount":10,"SeriesCount":3,"EpisodeCount":40,"SongCount":0}`)
		case "/emby/Sessions":
			fmt.Fprint(w, `[]`)
		case "/emby/Users":
			fmt.Fprint(w, `[{"Id":"user1","Name":"jackie"}]`)
		case "/emby/Users/user1/Items/Latest":
			if r.URL.Query().Get("IncludeItemTypes") != "Movie,Series" {
				t.Errorf("latest query = %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `[
				{"Id":"m2","Name":"新电影","Type":"Movie","ProductionYear":2026,
				 "DateCreated":"2026-12-13T10:00:00.0000000Z","ImageTags":{"Primary":"tag2"}},
				{"Id":"s1","Name":"新剧","Type":"Series","ProductionYear":2025,
				 "DateCreated":"2026-12-12T10:00:00.0000000Z","ImageTags":{}}
			]`)
		case "/emby/Items/m2/Images/Primary":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte("\xff\xd8\xff\xe0fake-jpeg"))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	res := Fetch(context.Background(), TypeEmby, srv.URL, Auth{APIKey: "embykey"}, Config{})
	if !res.Online {
		t.Fatalf("offline: %q", res.Error)
	}
	latest, ok := res.Extra["latest"].([]LatestItem)
	if !ok || len(latest) != 2 {
		t.Fatalf("latest = %#v", res.Extra["latest"])
	}
	if latest[0].Title != "新电影" || !latest[0].HasPoster || latest[0].Year != 2026 {
		t.Errorf("latest[0] = %+v", latest[0])
	}
	if latest[1].HasPoster {
		t.Errorf("latest[1] should have no poster: %+v", latest[1])
	}

	body, ct, err := FetchEmbyPoster(context.Background(), srv.URL,
		Auth{APIKey: "embykey"}, "m2")
	if err != nil || ct != "image/jpeg" || len(body) == 0 {
		t.Errorf("poster = %d bytes %q err=%v", len(body), ct, err)
	}
	if _, _, err := FetchEmbyPoster(context.Background(), srv.URL,
		Auth{APIKey: "embykey"}, "../etc"); err == nil {
		t.Error("poster item id traversal should fail")
	}
}

func TestFetchEmbyLatestFallbackToItems(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/emby/Users":
			w.WriteHeader(http.StatusForbidden)
		case "/emby/Items":
			if r.URL.Query().Get("SortBy") != "DateCreated" {
				t.Errorf("items query = %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"Items":[{"Id":"m1","Name":"电影A","Type":"Movie",
				"DateCreated":"2026-12-01T00:00:00Z","ImageTags":{"Primary":"t"}}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	latest, err := FetchEmbyLatest(context.Background(), srv.URL, Auth{APIKey: "k"})
	if err != nil || len(latest) != 1 || latest[0].Title != "电影A" {
		t.Errorf("latest = %+v err=%v", latest, err)
	}
}
