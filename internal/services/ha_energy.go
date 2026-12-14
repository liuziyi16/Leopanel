package services

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// HA energy trend: current power + today's energy + 24h/7d power series.
//
// Config (both optional, at least one enables the block):
//   - PowerEntityID: instantaneous power sensor (unit W or kW). Drives
//     the current-power readout and both trend series (history API).
//   - EnergyEntityID: *daily* energy sensor in kWh (e.g. a utility-meter
//     daily cycle or an inverter's "today" sensor). Its current state is
//     shown as today's consumption. A lifetime-total sensor would show
//     the lifetime value, so the settings UI says "今日电量" explicitly.
//
// Without an energy entity, today's kWh is estimated by integrating the
// power history since local midnight (step-hold) and flagged estimated.
//
// History is fetched once for 7 days and cached 5 minutes: the status
// cards poll every 30s and HA recorder queries are comparatively heavy.
// A history failure degrades to current values + Error, never offline.

type EnergyPoint struct {
	T string  `json:"t"` // RFC3339, bucket start
	V float64 `json:"v"` // time-weighted average power, W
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
	Error          string        `json:"error,omitempty"`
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

// fetchHAHistory returns the power entity's numeric history for the last
// 7 days (step-hold semantics: each point holds until the next change).
func fetchHAHistory(ctx context.Context, base, token, entityID, unit string, now time.Time) haHistoryResult {
	key := base + "|" + entityID
	if cached, ok := haHistoryCache.Get(key); ok {
		return cached
	}
	start := now.Add(-7 * 24 * time.Hour)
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
		res := haHistoryResult{err: "用电历史获取失败：" + err.Error()}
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
			points = append(points, historyPoint{at: at, value: powerToWatts(v, unit)})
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
	if powerID == "" {
		return data
	}
	hist := fetchHAHistory(ctx, base, token, powerID, powerUnit, now)
	if hist.err != "" {
		data.Error = hist.err
		return data
	}
	if len(hist.points) == 0 {
		data.Error = "功率实体暂无历史数据（recorder 可能未记录该实体）"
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
