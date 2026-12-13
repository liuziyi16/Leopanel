package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/liuziyi16/leopanel/internal/store"
	"github.com/liuziyi16/leopanel/internal/widgets"
)

// TestWizardSuggestion: name prettify, icon suggestion, LAN/custom
// URL derivation, bound marking.
func TestWizardSuggestion(t *testing.T) {
	bound := map[string]store.Card{
		"nocodb": {ID: 7, Name: "NocoDB 卡", ContainerName: "nocodb"},
	}
	cases := []struct {
		name      string
		container widgets.Container
		host      string
		want      dockerWizardItem
	}{
		{
			name: "label url + port differ",
			container: widgets.Container{Name: "01-movie_pilot", WebURL: "https://mp.example.com",
				Ports: []widgets.ContainerPort{{HostPort: 3003, ContainerPort: 3003, Proto: "tcp"}}},
			host: "192.168.1.10",
			want: dockerWizardItem{SuggestedName: "Movie Pilot",
				LanURL: "http://192.168.1.10:3003", CustomURL: "https://mp.example.com"},
		},
		{
			name:      "label url only",
			container: widgets.Container{Name: "jellyfin", WebURL: "http://nas.local:8096"},
			host:      "192.168.1.10",
			want:      dockerWizardItem{SuggestedName: "Jellyfin", LanURL: "http://nas.local:8096"},
		},
		{
			name: "port only, udp skipped, icon label",
			container: widgets.Container{Name: "qbittorrent", Icon: "https://cdn.example.com/qb.png",
				Ports: []widgets.ContainerPort{
					{HostPort: 6881, ContainerPort: 6881, Proto: "udp"},
					{HostPort: 8080, ContainerPort: 8080, Proto: "tcp"}}},
			host: "ds923plus",
			want: dockerWizardItem{SuggestedName: "Qbittorrent",
				SuggestedIcon: "https://cdn.example.com/qb.png",
				LanURL:        "http://ds923plus:8080"},
		},
		{
			name:      "no port no label, empty host",
			container: widgets.Container{Name: "1panel"},
			host:      "",
			want:      dockerWizardItem{SuggestedName: "1panel", LanURL: ""},
		},
		{
			name:      "bound container",
			container: widgets.Container{Name: "nocodb"},
			host:      "192.168.1.10",
			want: dockerWizardItem{SuggestedName: "Nocodb",
				BoundCardID: 7, BoundCardName: "NocoDB 卡"},
		},
	}
	for _, tc := range cases {
		got := wizardItemOf(tc.container, tc.host, bound)
		if got.SuggestedName != tc.want.SuggestedName ||
			got.SuggestedIcon != tc.want.SuggestedIcon ||
			got.SuggestedIconStyle != "online" ||
			got.LanURL != tc.want.LanURL || got.WanURL != "" ||
			got.CustomURL != tc.want.CustomURL ||
			got.BoundCardID != tc.want.BoundCardID ||
			got.BoundCardName != tc.want.BoundCardName ||
			got.Ports == nil {
			t.Errorf("%s: got %+v", tc.name, got)
		}
	}
}

// wizardTestServer builds a Server with an injected container list.
func wizardTestServer(t *testing.T, fetch func(ctx context.Context, socket string) ([]widgets.Container, error)) (*httptest.Server, string) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := New(st, nil, "/nonexistent/docker.sock")
	srv.containersFetch = fetch
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	resp, err := http.Post(ts.URL+"/api/auth/setup", "application/json",
		strings.NewReader(`{"password":"test-password"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	var cookie string
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie {
			cookie = sessionCookie + "=" + c.Value
		}
	}
	if cookie == "" {
		t.Fatal("no session cookie")
	}
	return ts, cookie
}

// TestDockerWizardEndpoints: GET suggestions + host, POST create
// with bound/duplicate/invalid skips into a new group; docker
// unavailable degrades to available:false.
func TestDockerWizardEndpoints(t *testing.T) {
	containers := []widgets.Container{
		{Name: "jellyfin", Image: "jellyfin/jellyfin", State: "running", Status: "Up 2 days",
			Ports: []widgets.ContainerPort{{HostIP: "0.0.0.0", HostPort: 8096, ContainerPort: 8096, Proto: "tcp"}}},
		{Name: "nocodb", Image: "nocodb/nocodb", State: "running", Status: "Up 2 days",
			Ports: []widgets.ContainerPort{{HostPort: 8090, ContainerPort: 8080, Proto: "tcp"}}},
	}
	ts, cookie := wizardTestServer(t, func(context.Context, string) ([]widgets.Container, error) {
		return containers, nil
	})
	auth := map[string]string{"Cookie": cookie}

	if code, _ := doReq(t, "GET", ts.URL+"/api/docker/wizard", "", nil); code != 401 {
		t.Fatalf("wizard unauth want 401, got %d", code)
	}

	// Bind nocodb first.
	_, groups := doReqList(t, ts.URL+"/api/groups", auth)
	gid := int(groups[0]["id"].(float64))
	if code, out := doReq(t, "POST", ts.URL+"/api/cards",
		`{"groupId":`+itoa(gid)+`,"name":"NocoDB","containerName":"nocodb"}`, auth); code != 200 {
		t.Fatalf("bind card: %d %v", code, out)
	}

	code, out := doReq(t, "GET", ts.URL+"/api/docker/wizard", "", auth)
	if code != 200 || out["available"] != true || out["host"] != "127.0.0.1" {
		t.Fatalf("wizard GET = %d %v", code, out)
	}
	items := out["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items = %v", items)
	}
	jelly := items[0].(map[string]any)
	if jelly["suggestedName"] != "Jellyfin" ||
		jelly["lanUrl"] != "http://127.0.0.1:8096" ||
		jelly["suggestedIconStyle"] != "online" ||
		jelly["boundCardId"] != float64(0) {
		t.Errorf("jellyfin suggestion = %v", jelly)
	}
	noco := items[1].(map[string]any)
	if noco["boundCardName"] != "NocoDB" || noco["boundCardId"] == float64(0) {
		t.Errorf("nocodb bound = %v", noco)
	}

	// Create into a new group: 1 created, bound + duplicate + invalid skipped.
	code, out = doReq(t, "POST", ts.URL+"/api/docker/wizard/create", `{
		"newGroupName":"Docker 服务","size":"1x2","items":[
			{"containerName":"jellyfin","name":"Jellyfin","icon":"","iconStyle":"online","lanUrl":"http://127.0.0.1:8096"},
			{"containerName":"nocodb","name":"NocoDB","iconStyle":"online","lanUrl":"http://127.0.0.1:8090"},
			{"containerName":"jellyfin","name":"Jellyfin 2","iconStyle":"online"},
			{"containerName":"ghost","name":"","iconStyle":"online"},
			{"containerName":"badstyle","name":"Bad","iconStyle":"sparkle"}
		]}`, auth)
	if code != 200 {
		t.Fatalf("wizard create: %d %v", code, out)
	}
	created := out["created"].([]any)
	skipped := out["skipped"].([]any)
	group := out["group"].(map[string]any)
	if len(created) != 1 || len(skipped) != 4 ||
		group["name"] != "Docker 服务" || group["displayMode"] != "card" {
		t.Fatalf("create result = %v", out)
	}
	card := created[0].(map[string]any)
	if card["containerName"] != "jellyfin" || card["groupId"] != group["id"] {
		t.Errorf("created card = %v", card)
	}
	reasons := map[string]string{}
	for _, raw := range skipped {
		s := raw.(map[string]any)
		reasons[s["containerName"].(string)] = s["reason"].(string)
	}
	if !strings.Contains(reasons["nocodb"], "已绑定") ||
		!strings.Contains(reasons["jellyfin"], "重复") ||
		reasons["ghost"] == "" || reasons["badstyle"] == "" {
		t.Errorf("skip reasons = %v", reasons)
	}

	// Existing-group create + validation errors.
	if code, out := doReq(t, "POST", ts.URL+"/api/docker/wizard/create",
		`{"items":[]}`, auth); code != 400 {
		t.Errorf("no group want 400, got %d %v", code, out)
	}
	if code, out := doReq(t, "POST", ts.URL+"/api/docker/wizard/create",
		`{"groupId":`+itoa(gid)+`,"size":"3x3","items":[]}`, auth); code != 400 {
		t.Errorf("bad size want 400, got %d %v", code, out)
	}
	if code, out := doReq(t, "POST", ts.URL+"/api/docker/wizard/create",
		`{"groupId":99999,"items":[]}`, auth); code != 404 {
		t.Errorf("missing group want 404, got %d %v", code, out)
	}

	// Docker unavailable: available:false, still 200.
	ts2, cookie2 := wizardTestServer(t, func(context.Context, string) ([]widgets.Container, error) {
		return nil, errors.New("docker socket 不可用")
	})
	code, out = doReq(t, "GET", ts2.URL+"/api/docker/wizard", "",
		map[string]string{"Cookie": cookie2})
	if code != 200 || out["available"] != false || out["error"] == "" ||
		len(out["items"].([]any)) != 0 {
		t.Fatalf("wizard unavailable = %d %v", code, out)
	}
}

func TestAutobindMatches(t *testing.T) {
	cards := []store.Card{
		{ID: 1, Name: "02qbittorrent"},                              // exact match
		{ID: 2, Name: "04pt-nexus", ContainerName: "other"},        // already bound
		{ID: 3, Name: "dup"}, {ID: 4, Name: "dup"},                 // ambiguous
		{ID: 5, Name: "taken"},                                      // container bound elsewhere
		{ID: 6, Name: "owner", ContainerName: "taken"},
		{ID: 7, Name: "nope"},                                       // no container
		{ID: 8, Name: "  spaced  "},                                 // trimmed match
	}
	containers := []widgets.Container{
		{Name: "02qbittorrent", State: "running"},
		{Name: "04pt-nexus", State: "running"},
		{Name: "dup", State: "running"},
		{Name: "taken", State: "running"},
		{Name: "spaced", State: "exited"},
	}
	matches, skipped := autobindMatches(cards, containers)
	got := map[int64]string{}
	for _, m := range matches {
		got[m.CardID] = m.ContainerName
	}
	if len(matches) != 2 || got[1] != "02qbittorrent" || got[8] != "spaced" {
		t.Fatalf("matches = %+v", matches)
	}
	if len(skipped) != 3 { // dup x2 + taken
		t.Fatalf("skipped = %+v", skipped)
	}
}
