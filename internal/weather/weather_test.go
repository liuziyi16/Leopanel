package weather

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func hourlySeries(days int) ([]string, []float64, []int, []*float64, []*float64) {
	var times []string
	var temps []float64
	var codes []int
	var probs, mms []*float64
	for d := 0; d < days; d++ {
		for h := 0; h < 24; h++ {
			times = append(times, fmt.Sprintf("2026-12-%02dT%02d:00", 13+d, h))
			temps = append(temps, float64(h))
			codes = append(codes, 0)
			if h%2 == 0 {
				p := float64(h * 2)
				probs = append(probs, &p)
				mm := 0.1 * float64(h)
				mms = append(mms, &mm)
			} else {
				probs = append(probs, nil)
				mms = append(mms, nil)
			}
		}
	}
	return times, temps, codes, probs, mms
}

// TestSliceOpenMeteoHourly: next 24h from the current local hour,
// crossing midnight, labels and nil precip preserved.
func TestSliceOpenMeteoHourly(t *testing.T) {
	times, temps, codes, probs, mms := hourlySeries(3)
	out := sliceOpenMeteoHourly(times, temps, codes, probs, mms,
		"2026-12-13T15:37", time.Now(), "Asia/Shanghai")
	if len(out) != 24 {
		t.Fatalf("len = %d, want 24", len(out))
	}
	if out[0].Time != "2026-12-13T15:00" || out[0].Label != "15时" || out[0].TempC != 15 {
		t.Errorf("first = %+v", out[0])
	}
	if out[9].Time != "2026-12-14T00:00" || out[9].Label != "0时" {
		t.Errorf("midnight = %+v", out[9])
	}
	if out[23].Time != "2026-12-14T14:00" {
		t.Errorf("last = %+v", out[23])
	}
	if out[0].PrecipProb != nil { // 15 is odd -> nil in fixture
		t.Errorf("odd hour precipProb should stay nil: %+v", out[0])
	}
	if out[1].PrecipProb == nil || *out[1].PrecipProb != 32 ||
		out[1].PrecipMm == nil || *out[1].PrecipMm != 1.6 {
		t.Errorf("even hour precip = %+v", out[1])
	}
	if out[0].Text != "晴" || out[0].Code != 0 {
		t.Errorf("text/code = %+v", out[0])
	}
}

// TestSliceOpenMeteoHourlyFallbacks: no current.time -> now in the
// forecast timezone; empty input -> non-nil empty slice.
func TestSliceOpenMeteoHourlyFallbacks(t *testing.T) {
	times, temps, codes, probs, mms := hourlySeries(3)
	// 2026-12-13 08:20 UTC = 16:20 Asia/Shanghai.
	now := time.Date(2026, 12, 13, 8, 20, 0, 0, time.UTC)
	out := sliceOpenMeteoHourly(times, temps, codes, probs, mms, "", now, "Asia/Shanghai")
	if len(out) == 0 || out[0].Time != "2026-12-13T16:00" {
		t.Fatalf("tz fallback first = %+v", out)
	}
	empty := sliceOpenMeteoHourly(nil, nil, nil, nil, nil, "", now, "")
	if empty == nil || len(empty) != 0 {
		t.Fatalf("empty = %#v, want non-nil []", empty)
	}
}

// TestParseQweatherHourly: fxTime/temp/icon/text/pop/precip mapping,
// empty pop/precip stay nil, cap 24.
func TestParseQweatherHourly(t *testing.T) {
	entries := []qweatherHourlyEntry{
		{FxTime: "2026-12-13T20:00+08:00", Temp: "3", Icon: "305", Text: "小雨", Pop: "80", Precip: "0.4"},
		{FxTime: "2026-12-13T21:00+08:00", Temp: "2", Icon: "100", Text: "晴", Pop: "", Precip: ""},
	}
	out := parseQweatherHourly(entries)
	if len(out) != 2 {
		t.Fatalf("len = %d", len(out))
	}
	if out[0].Time != "2026-12-13T20:00+08:00" || out[0].Label != "20时" ||
		out[0].TempC != 3 || out[0].Code != 61 || out[0].Text != "小雨" ||
		out[0].PrecipProb == nil || *out[0].PrecipProb != 80 ||
		out[0].PrecipMm == nil || *out[0].PrecipMm != 0.4 {
		t.Errorf("first = %+v", out[0])
	}
	if out[1].PrecipProb != nil || out[1].PrecipMm != nil {
		t.Errorf("empty pop/precip must stay nil: %+v", out[1])
	}
	if got := parseQweatherHourly(nil); got == nil || len(got) != 0 {
		t.Errorf("nil entries = %#v, want non-nil []", got)
	}
}

// TestResultHourlyJSON: hourly serializes as [] (never null) when set
// to the empty slice every provider now guarantees.
func TestResultHourlyJSON(t *testing.T) {
	raw, err := json.Marshal(Result{Daily: []Daily{}, Hourly: []Hourly{}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"hourly":[]`) {
		t.Errorf("hourly JSON = %s", raw)
	}
}
