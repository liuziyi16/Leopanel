package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestCardUsageEndpoints(t *testing.T) {
	ts, cookie := testServer(t)
	h := map[string]string{"Cookie": cookie}

	_, groups := doReq(t, "GET", ts.URL+"/api/groups", "", h)
	_ = groups
	// Create a card in the seeded group (id 1).
	code, card := doReq(t, "POST", ts.URL+"/api/cards",
		`{"groupId":1,"name":"Emby","lanUrl":"http://192.168.1.10:8096"}`, h)
	if code != http.StatusOK {
		t.Fatalf("create card: %d %+v", code, card)
	}
	id := int64(card["id"].(float64))

	// Unauthenticated click is rejected.
	if code, _ := doReq(t, "POST", fmt.Sprintf("%s/api/cards/%d/click", ts.URL, id), "", nil); code != http.StatusUnauthorized {
		t.Fatalf("unauth click = %d, want 401", code)
	}
	for i := 1; i <= 2; i++ {
		code, u := doReq(t, "POST", fmt.Sprintf("%s/api/cards/%d/click", ts.URL, id), "", h)
		if code != http.StatusOK || int(u["clickCount"].(float64)) != i {
			t.Fatalf("click %d: %d %+v", i, code, u)
		}
	}
	if code, _ := doReq(t, "POST", ts.URL+"/api/cards/99999/click", "", h); code != http.StatusNotFound {
		t.Fatalf("unknown card click = %d, want 404", code)
	}

	req, _ := http.NewRequest("GET", ts.URL+"/api/cards/usage", nil)
	req.Header.Set("Cookie", cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var usage []map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&usage); err != nil {
		t.Fatal(err)
	}
	if len(usage) != 1 || int64(usage[0]["cardId"].(float64)) != id ||
		int(usage[0]["clickCount"].(float64)) != 2 || usage[0]["lastUsedAt"] == "" {
		t.Fatalf("usage = %+v", usage)
	}

	if code, _ := doReq(t, "DELETE", ts.URL+"/api/cards/usage", "", h); code != http.StatusOK {
		t.Fatalf("reset = %d", code)
	}
	code, u := doReq(t, "POST", fmt.Sprintf("%s/api/cards/%d/click", ts.URL, id), "", h)
	if code != http.StatusOK || int(u["clickCount"].(float64)) != 1 {
		t.Fatalf("click after reset: %d %+v", code, u)
	}
	if code, _ := doReq(t, "DELETE", fmt.Sprintf("%s/api/cards/%d/usage", ts.URL, id), "", h); code != http.StatusOK {
		t.Fatalf("remove one = %d", code)
	}
}
