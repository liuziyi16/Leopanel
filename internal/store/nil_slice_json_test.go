package store

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Regression (nil-slice JSON audit): a magpie snapshot persisted
// before the fetch path guaranteed non-null quotas/usage must not
// keep serving "quotas":null / "today":null from the stale fallback
// while magpie is down. The read path repairs it.
func TestWidgetMagpieCacheRepairsNullSnapshot(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	fetchedAt := time.Now().UTC().Format(time.RFC3339)
	snapshot := `{"ok":true,"fetchedAt":"` + fetchedAt +
		`","usage":{"today":null,"7d":{"input":1}},"quotas":null}`
	if err := st.SaveMagpieCache("usage", snapshot, fetchedAt); err != nil {
		t.Fatal(err)
	}
	data, err := st.WidgetMagpieCache()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`"quotas":null`, `"today":null`, `"usage":null`, `"value":null`} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("magpie cache contains %s: %s", bad, raw)
		}
	}
	for _, want := range []string{`"quotas":[]`, `"today":{}`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("magpie cache missing %s: %s", want, raw)
		}
	}

	// A wholly-null stored snapshot degrades to an empty usage object.
	if err := st.SaveMagpieCache("usage", `null`, fetchedAt); err != nil {
		t.Fatal(err)
	}
	data, err = st.WidgetMagpieCache()
	if err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "null") {
		t.Errorf("null snapshot not repaired: %s", raw)
	}
}
