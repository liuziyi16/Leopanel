package widgets

import (
	"context"
	"testing"
)

func TestMoviePilotSubscriptionsWidget(t *testing.T) {
	w, ok := DefaultRegistry().Get("moviepilot-subscriptions")
	if !ok {
		t.Fatal("moviepilot-subscriptions not registered")
	}
	if w.RefreshSec != 300 || w.DefaultSize != "2x2" {
		t.Fatalf("widget metadata = %+v", w)
	}
	// Unwired deps degrade to an unconfigured note, not an error.
	data, err := w.Fetch(context.Background(), &Deps{}, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if m := data.(map[string]any); m["configured"] != false || m["note"] == "" {
		t.Fatalf("unwired data = %v", m)
	}
	// Stored limit is ignored (0 = all, card scrolls/searches);
	// type is normalized before the callback.
	var gotLimit int
	var gotType string
	deps := &Deps{MoviePilotSubscriptions: func(ctx context.Context, limit int, typeFilter string) (any, error) {
		gotLimit, gotType = limit, typeFilter
		return map[string]any{"configured": true, "items": []any{}}, nil
	}}
	params, err := ValidateParams(w, map[string]any{"limit": float64(999), "type": "variety"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Fetch(context.Background(), deps, params); err != nil {
		t.Fatal(err)
	}
	if gotLimit != 0 || gotType != "tv" {
		t.Fatalf("callback args = %d %q, want 0 tv", gotLimit, gotType)
	}
	params, _ = ValidateParams(w, map[string]any{"limit": float64(0), "type": "bogus"})
	if _, err := w.Fetch(context.Background(), deps, params); err != nil {
		t.Fatal(err)
	}
	if gotLimit != 0 || gotType != "all" {
		t.Fatalf("callback args = %d %q, want 0 all", gotLimit, gotType)
	}
}
