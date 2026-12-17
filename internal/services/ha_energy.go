package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// HA energy: current power + today's energy + 24h/7d power series, or —
// when there is no usable power sensor — per-day energy bars derived
// from the energy sensor alone.
//
// Config (both optional, at least one enables the block):
//   - PowerEntityID: instantaneous power sensor (unit W or kW). Drives
//     the current-power readout and both trend series (history API).
//   - EnergyEntityID: energy sensor in kWh, either a *daily* sensor
//     that resets at midnight (utility-meter daily cycle, inverter
//     "today" sensor) or a lifetime cumulative total. The kind is
//     auto-detected from history (repeated near-midnight drops to ~0
//     mean daily-reset); per-day kWh is the day's max for daily-reset
//     sensors and the sum of positive increments for cumulative ones
//     (which also tolerates rare meter resets).
//
// Without an energy entity, today's kWh is estimated by integrating the
// power history since local midnight (step-hold) and flagged estimated.
// Without a power entity (or with power unavailable), the energy
// history (31 days) is aggregated into per-day kWh for the bar chart;
// days beyond HA recorder retention (default 10 days) come back null.
//
// History is cached 5 minutes: the status cards poll every 30s and HA
// recorder queries are comparatively heavy. A history failure degrades
// to current values + Error, never offline.

type EnergyPoint struct {
	T string  `json:"t"` // RFC3339, bucket start
	V float64 `json:"v"` // time-weighted average power, W
}

// DayEnergy is one calendar day's consumption (local timezone).
type DayEnergy struct {
	Date  string   `json:"date"` // 2006-01-02, local
	Kwh   *float64 `json:"kwh"`  // nil = no data that day (recorder gap/retention)
	Today bool     `json:"today,omitempty"`
}

type EnergyData struct {
	Configured     bool          `json:"configured"`
	PowerEntityID  string        `json:"powerEntityId,omitempty"`
	EnergyEntityID string        `json:"energyEntityId,omitempty"`
	PowerW         *float64      `json:"powerW"`   // nil = unknown/unavailable
	TodayKwh       *float64      `json:"todayKwh"` // nil = unknown
	TodayEstimated bool          `json:"todayEstimated"`
	Series24h      []EnergyPoint `json:"series24h"`
	Series7d       []EnergyPoint `json:"series7d"`
	// Daily holds the last 30 calendar days (oldest first, today last)
	// when per-day mode applies (energy entity set, power missing or
	// unavailable); empty otherwise. EnergyKind is "daily-reset" or
	// "cumulative" as auto-detected from the energy history.
	Daily      []DayEnergy `json:"daily,omitempty"`
	EnergyKind string      `json:"energyKind,omitempty"`
	Error      string      `json:"error,omitempty"`
}

type haState struct {
	EntityID   string `json:"entity_id"`
	State      string `json:"state"`
	Attributes struct {
		FriendlyName string `json:"friendly_name"`
		Unit         string `json:"unit_of_measurement"`
	} `json:"attributes"`
}

// parseNumericState converts a HA state string to a float; unavailable /
// unknown / non-numeric states report ok=false.
func parseNumericState(state string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(state), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// powerToWatts normalizes a power reading to W. Unknown/missing units
// are assumed to already be watts (the common HA convention).
func powerToWatts(v float64, unit string) float64 {
	switch strings.TrimSpace(unit) {
	case "kW":
		return v * 1000
	case "MW":
		return v * 1e6
	case "mW":
		return v / 1000
	default: // W, VA, "" …
		return v
	}
}

// energyToKwh normalizes an energy reading to kWh.
func energyToKwh(v float64, unit string) float64 {
	switch strings.TrimSpace(unit) {
	case "Wh":
		return v / 1000
	case "MWh":
		return v * 1000
	default: // kWh, "" …
		return v
	}
}

type historyPoint struct {
	at    time.Time
	value float64 // watts
}

type haHistoryResult struct {
	points []historyPoint
	err    string
}

var haHistoryCache = NewCache[haHistoryResult](5 * time.Minute)

// ClearHAHistoryCache drops cached HA history (config edits).
func ClearHAHistoryCache() { haHistoryCache.Clear() }

func tokenFingerprint(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:6])
}

// fetchHAHistory returns an entity's numeric history for the last
// `days` days (step-hold semantics: each point holds until the next
// change), values normalized by convert (power→W, energy→kWh).
func fetchHAHistory(ctx context.Context, base, token, entityID, unit string, now time.Time, days int, convert func(float64, string) float64) haHistoryResult {
	key := base + "|" + entityID + "|" + strconv.Itoa(days) + "|" + unit + "|" + tokenFingerprint(token)
	if cached, ok := haHistoryCache.Get(key); ok {
		return cached
	}
	start := now.Add(-time.Duration(days) * 24 * time.Hour)
	q := url.Values{}
	q.Set("filter_entity_id", entityID)
	q.Set("end_time", now.UTC().Format(time.RFC3339))
	q.Set("minimal_response", "")
	q.Set("no_attributes", "")
	// Timestamp stays unescaped in the path (HA's documented shape;
	// UTC "Z" form needs no escaping).
	rawURL := base + "/api/history/period/" +
		start.UTC().Format(time.RFC3339) + "?" + q.Encode()
	var raw [][]struct {
		State       string `json:"state"`
		LastChanged string `json:"last_changed"`
		LastUpdated string `json:"last_updated"`
	}
	err := doJSON(ctx, client(base, false, nil), http.MethodGet, rawURL,
		map[string]string{"Authorization": "Bearer " + token}, nil, "", &raw)
	if err != nil {
		res := haHistoryResult{err: "历史数据获取失败：" + err.Error()}
		haHistoryCache.SetWithTTL(key, res, 30*time.Second)
		return res
	}
	points := []historyPoint{}
	if len(raw) > 0 {
		for _, p := range raw[0] {
			v, ok := parseNumericState(p.State)
			if !ok {
				continue
			}
			ts := p.LastChanged
			if ts == "" {
				ts = p.LastUpdated
			}
			at, perr := time.Parse(time.RFC3339, ts)
			if perr != nil {
				continue
			}
			points = append(points, historyPoint{at: at, value: convert(v, unit)})
		}
	}
	sort.Slice(points, func(i, j int) bool { return points[i].at.Before(points[j].at) })
	res := haHistoryResult{points: points}
	haHistoryCache.Set(key, res)
	return res
}

// valueAt returns the step-hold value at t (last point at or before t),
// falling back to the first point when history starts after t.
func valueAt(points []historyPoint, t time.Time) (float64, bool) {
	if len(points) == 0 {
		return 0, false
	}
	v := points[0].value
	for _, p := range points {
		if p.at.After(t) {
			break
		}
		v = p.value
	}
	return v, true
}

// integrateKwh integrates step-hold power (W) over [from, to] into kWh.
func integrateKwh(points []historyPoint, from, to time.Time) (float64, bool) {
	if len(points) == 0 || !to.After(from) {
		return 0, false
	}
	cur, ok := valueAt(points, from)
	if !ok {
		return 0, false
	}
	wh := 0.0
	segStart := from
	for _, p := range points {
		if !p.at.After(from) {
			continue
		}
		if !p.at.Before(to) {
			break
		}
		wh += cur * p.at.Sub(segStart).Hours()
		cur = p.value
		segStart = p.at
	}
	wh += cur * to.Sub(segStart).Hours()
	return wh / 1000, true
}

// bucketSeries reduces step-hold history to fixed buckets of
// time-weighted average power over [from, to]. Buckets with no history
// coverage at all are omitted; partial coverage still averages over the
// covered part (the first point back-fills to the bucket start).
func bucketSeries(points []historyPoint, from, to time.Time, bucket time.Duration) []EnergyPoint {
	out := []EnergyPoint{}
	if len(points) == 0 {
		return out
	}
	for start := from; start.Before(to); start = start.Add(bucket) {
		end := start.Add(bucket)
		if end.After(to) {
			end = to
		}
		kwh, ok := integrateKwh(points, start, end)
		if !ok {
			continue
		}
		avgW := kwh * 1000 / end.Sub(start).Hours()
		out = append(out, EnergyPoint{
			T: start.UTC().Format(time.RFC3339),
			V: math.Round(avgW*10) / 10,
		})
	}
	return out
}

// buildEnergy assembles the energy block from current states + history.
// states is keyed by entity_id. now is injected for tests.
func buildEnergy(ctx context.Context, base, token string, cfg Config,
	states map[string]haState, now time.Time) EnergyData {
	powerID := strings.TrimSpace(cfg.PowerEntityID)
	energyID := strings.TrimSpace(cfg.EnergyEntityID)
	data := EnergyData{
		Configured:     true,
		PowerEntityID:  powerID,
		EnergyEntityID: energyID,
		Series24h:      []EnergyPoint{},
		Series7d:       []EnergyPoint{},
	}
	powerUnit := "W"
	if st, ok := states[powerID]; ok && powerID != "" {
		powerUnit = st.Attributes.Unit
		if v, ok := parseNumericState(st.State); ok {
			w := math.Round(powerToWatts(v, powerUnit)*10) / 10
			data.PowerW = &w
		}
	}
	if st, ok := states[energyID]; ok && energyID != "" {
		if v, ok := parseNumericState(st.State); ok {
			kwh := math.Round(energyToKwh(v, st.Attributes.Unit)*100) / 100
			data.TodayKwh = &kwh
		}
	}
	// Always aggregate the energy history when an energy entity is
	// configured — even with a live power reading. The raw state may
	// be a lifetime cumulative total; showing it as "today" (the old
	// power-present shortcut) flips the tile between lifetime and
	// real today as the power sensor drops in/out.
	if energyID != "" {
		unit := ""
		if st, ok := states[energyID]; ok {
			unit = st.Attributes.Unit
		}
		hist := fetchHAHistory(ctx, base, token, energyID, unit, now, 31, energyToKwh)
		switch {
		case hist.err != "":
			data.Error = "每日电量" + hist.err
			data.TodayKwh = nil // raw state may be lifetime cumulative
		case len(hist.points) == 0:
			data.Error = "电量实体暂无历史数据（recorder 可能未记录该实体）"
			data.TodayKwh = nil
		default:
			points := hist.points
			// Fold the live state in so today's bar/tile are current
			// even if recorder lags a poll behind.
			if data.TodayKwh != nil {
				points = append(append([]historyPoint{}, points...),
					historyPoint{at: now, value: *data.TodayKwh})
				sort.Slice(points, func(i, j int) bool { return points[i].at.Before(points[j].at) })
			}
			data.Daily, data.EnergyKind = aggregateDailyEnergy(points, now, 30)
			if n := len(data.Daily); n > 0 && data.Daily[n-1].Kwh != nil {
				data.TodayKwh = data.Daily[n-1].Kwh
				data.TodayEstimated = false
			}
		}
	}
	if powerID == "" {
		return data
	}
	hist := fetchHAHistory(ctx, base, token, powerID, powerUnit, now, 7, powerToWatts)
	if hist.err != "" {
		if data.Error == "" {
			data.Error = "功率" + hist.err
		}
		return data
	}
	if len(hist.points) == 0 {
		if data.Error == "" {
			data.Error = "功率实体暂无历史数据（recorder 可能未记录该实体）"
		}
		return data
	}
	data.Series24h = bucketSeries(hist.points, now.Add(-24*time.Hour), now, 30*time.Minute)
	data.Series7d = bucketSeries(hist.points, now.Add(-7*24*time.Hour), now, 3*time.Hour)
	if data.TodayKwh == nil {
		midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		if kwh, ok := integrateKwh(hist.points, midnight, now); ok {
			kwh = math.Round(kwh*100) / 100
			data.TodayKwh = &kwh
			data.TodayEstimated = true
		}
	}
	return data
}

// detectEnergyKind classifies an energy sensor from its history:
// repeated large drops (value falls by >0.5 kWh to under half) mean a
// daily-reset sensor; a single such drop shortly after local midnight
// to a near-zero value also counts (short history). Anything else is a
// cumulative total, where a rare drop is a meter reset.
func detectEnergyKind(points []historyPoint, loc *time.Location) string {
	drops := 0
	midnightDrop := false
	for i := 1; i < len(points); i++ {
		prev, cur := points[i-1].value, points[i].value
		if prev-cur > 0.5 && cur < prev*0.5 {
			drops++
			at := points[i].at.In(loc)
			if at.Hour() < 2 && cur < 1 {
				midnightDrop = true
			}
		}
	}
	if drops >= 2 || (drops == 1 && midnightDrop) {
		return "daily-reset"
	}
	return "cumulative"
}

// aggregateDailyEnergy reduces energy history (kWh, step-hold) to the
// last `days` calendar days in now's timezone, oldest first, today
// last. Daily-reset sensors: a day's kWh is its maximum reading.
// Cumulative sensors: sum of positive increments within the day
// (baseline = last reading before midnight; drops from meter resets
// are ignored, increments after them still count). Days with no
// readings are null, except a cumulative day spanned by readings on
// both sides, which is a genuine 0 (value never changed).
func aggregateDailyEnergy(points []historyPoint, now time.Time, days int) ([]DayEnergy, string) {
	loc := now.Location()
	kind := detectEnergyKind(points, loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	out := make([]DayEnergy, 0, days)
	for d := days - 1; d >= 0; d-- {
		dayStart := today.AddDate(0, 0, -d)
		dayEnd := dayStart.AddDate(0, 0, 1)
		entry := DayEnergy{Date: dayStart.Format("2006-01-02"), Today: d == 0}
		var baseline *float64
		var inDay []historyPoint
		spannedAfter := false
		for _, pt := range points {
			switch {
			case pt.at.Before(dayStart):
				v := pt.value
				baseline = &v
			case pt.at.Before(dayEnd):
				inDay = append(inDay, pt)
			default:
				spannedAfter = true
			}
		}
		switch {
		case len(inDay) == 0:
			if kind == "cumulative" && baseline != nil && spannedAfter {
				zero := 0.0
				entry.Kwh = &zero
			}
		case kind == "daily-reset":
			max := inDay[0].value
			for _, pt := range inDay[1:] {
				if pt.value > max {
					max = pt.value
				}
			}
			if max < 0 {
				max = 0
			}
			max = math.Round(max*100) / 100
			entry.Kwh = &max
		default: // cumulative
			total := 0.0
			prev := baseline
			for _, pt := range inDay {
				if prev != nil && pt.value > *prev {
					total += pt.value - *prev
				}
				v := pt.value
				prev = &v
			}
			total = math.Round(total*100) / 100
			entry.Kwh = &total
		}
		out = append(out, entry)
	}
	return out, kind
}
