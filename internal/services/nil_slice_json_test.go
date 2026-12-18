package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Regression (nil-slice JSON audit): upstream {"cards":null} used to
// pass the raw "null" through as quotas, so MagpieUsage marshaled as
// "quotas":null and frontend .length reads crashed — the same class
// as the ports-tab white screen. Quotas must always be a JSON array.
func TestNormalizeQuotasNeverNull(t *testing.T) {
	cases := []struct{ in, want string }{
		{`[{"plan":"a"}]`, `[{"plan":"a"}]`},
		{`[]`, `[]`},
		{`{"cards":[{"plan":"a"}]}`, `[{"plan":"a"}]`},
		{`{"cards":[]}`, `[]`},
		{`{"cards":null}`, `[]`},
		{`{"cards":{}}`, `[]`},
		{`{"cards":"x"}`, `[]`},
		{`null`, `[]`},
		{``, `[]`},
		{`{"plan":"a"}`, `[{"plan":"a"}]`},
	}
	for _, c := range cases {
		if got := string(normalizeQuotas(json.RawMessage(c.in))); got != c.want {
			t.Errorf("normalizeQuotas(%s) = %s, want %s", c.in, got, c.want)
		}
	}
}

// A period endpoint answering 200 "null" must surface as {}, not
// "usage":{"today":null}; a null-cards quotas endpoint as [].
func TestFetchMagpieNullPayloadsMarshalNonNull(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/magpie/usage" && r.URL.Query().Get("period") == "today":
			fmt.Fprint(w, `null`)
		case r.URL.Path == "/v1/magpie/usage":
			fmt.Fprint(w, `{"input":1,"output":2}`)
		case r.URL.Path == "/v1/magpie/quotas/cards":
			fmt.Fprint(w, `{"cards":null}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	usage := FetchMagpie(context.Background(), srv.URL, "gwkey")
	raw, err := json.Marshal(usage)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`"quotas":null`, `"today":null`, `"usage":null`} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("marshaled usage contains %s: %s", bad, raw)
		}
	}
	for _, want := range []string{`"quotas":[]`, `"today":{}`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("marshaled usage missing %s: %s", want, raw)
		}
	}
}
