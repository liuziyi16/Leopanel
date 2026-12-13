package services

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// fetchHA pulls all entity states once (GET /api/states) and picks the
// configured entities locally, in configured order.
func fetchHA(ctx context.Context, base string, auth Auth, cfg Config) Result {
	token := firstNonEmpty(auth.Token, auth.APIKey)
	if token == "" {
		return offline(fmt.Errorf("Home Assistant 需要长效访问令牌"))
	}
	var states []struct {
		EntityID   string `json:"entity_id"`
		State      string `json:"state"`
		Attributes struct {
			FriendlyName string `json:"friendly_name"`
			Unit         string `json:"unit_of_measurement"`
		} `json:"attributes"`
	}
	err := doJSON(ctx, client(base, false, nil), http.MethodGet, base+"/api/states",
		map[string]string{"Authorization": "Bearer " + token}, nil, "", &states)
	if err != nil {
		return offline(err)
	}
	byID := make(map[string]int, len(states))
	for i, st := range states {
		byID[st.EntityID] = i
	}
	entities := cfg.Entities
	if len(entities) > MaxHAEntities {
		entities = entities[:MaxHAEntities]
	}
	stats := []Stat{}
	for _, e := range entities {
		id := strings.TrimSpace(e.EntityID)
		label := strings.TrimSpace(e.Label)
		value := "—" // entity not found / unavailable upstream
		if idx, ok := byID[id]; ok {
			st := states[idx]
			if label == "" {
				label = st.Attributes.FriendlyName
			}
			unit := strings.TrimSpace(e.Unit)
			if unit == "" {
				unit = st.Attributes.Unit
			}
			value = st.State
			if unit != "" && value != "" {
				value += " " + unit
			}
		}
		if label == "" {
			label = id
		}
		stats = append(stats, Stat{Label: label, Value: value})
	}
	return Result{Online: true, Stats: stats, Extra: map[string]any{}}
}
