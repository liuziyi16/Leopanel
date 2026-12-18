package widgets

import (
	"encoding/json"
	"strings"
	"testing"
)

// Regression (nil-slice JSON audit): an empty registry's Catalog used
// to return a nil slice, so REST/MCP serialized {"widgets":null}
// instead of {"widgets":[]}. A widget declared without ParamsSchema
// must likewise catalog as "paramsSchema":[], never null.
func TestEmptyRegistryCatalogMarshalsEmptyArray(t *testing.T) {
	raw, err := json.Marshal(map[string]any{"widgets": NewRegistry().Catalog()})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"widgets":[]}` {
		t.Errorf("empty catalog = %s, want {\"widgets\":[]}", raw)
	}

	raw, err = json.Marshal(NewRegistry(&Widget{ID: "bare", Name: "Bare"}).Catalog())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"paramsSchema":null`) ||
		!strings.Contains(string(raw), `"paramsSchema":[]`) {
		t.Errorf("bare widget catalog paramsSchema not []: %s", raw)
	}

	raw, err = json.Marshal(DefaultRegistry().Catalog())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "null") {
		t.Errorf("default catalog contains null: %s", raw)
	}
}
