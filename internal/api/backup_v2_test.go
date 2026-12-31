package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/liuziyi16/leopanel/internal/secret"
	"github.com/liuziyi16/leopanel/internal/store"
)

// backupTestServer is mediaTestServer with a master key box, so
// tests can store real encrypted fake secrets.
func backupTestServer(t *testing.T) (*Server, *httptest.Server, string) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, err := secret.NewBox("test-master-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	srv := New(st, box, "/nonexistent/docker.sock")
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
			cookie = c.Name + "=" + c.Value
		}
	}
	if cookie == "" {
		t.Fatal("no session cookie")
	}
	return srv, ts, cookie
}

func exportBackup(t *testing.T, ts *httptest.Server, cookie string) []byte {
	t.Helper()
	code, body, _ := getWithCookie(t, ts.URL+"/api/backup/export", cookie)
	if code != http.StatusOK {
		t.Fatalf("export: %d %s", code, body)
	}
	return body
}

func importBackup(t *testing.T, ts *httptest.Server, cookie, mode string, data []byte) (int, map[string]any) {
	t.Helper()
	body := `{"mode":"` + mode + `","data":` + string(data) + `}`
	return doJSON(t, http.MethodPost, ts.URL+"/api/backup/import", cookie, body)
}

func needsRefillKinds(out map[string]any) map[string]bool {
	kinds := map[string]bool{}
	list, _ := out["needsRefill"].([]any)
	for _, raw := range list {
		if item, ok := raw.(map[string]any); ok {
			kinds[item["kind"].(string)] = true
		}
	}
	return kinds
}

// seedBackupV2Data fills a panel with one of everything v2 covers,
// including real encrypted fake secrets that must never export.
func seedBackupV2Data(t *testing.T, srv *Server) {
	t.Helper()
	st := srv.st
	enc := func(plain string) string {
		v, err := srv.box.Encrypt(plain)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	settings := map[string]string{
		setWeatherProvider:  "qweather",
		setQweatherHost:     "devapi.qweather.com",
		setGaodeKeyEnc:      enc("FAKE-GAODE-KEY"),
		setQweatherKeyEnc:   enc("FAKE-QWEATHER-KEY"),
		setTMDBKeyEnc:       enc("FAKE-TMDB-KEY"),
		setProxyURLEnc:      enc("http://user:FAKE-PROXY-PASS@192.168.1.2:7890"),
		setMagpieURL:        "http://192.168.1.10:8080",
		setMagpieKeyEnc:     enc("FAKE-MAGPIE-KEY"),
		setMoviePilotURL:    "http://192.168.1.10:3003",
		setMoviePilotKeyEnc: enc("FAKE-MOVIEPILOT-TOKEN"),
	}
	for k, v := range settings {
		if err := st.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.CreateIntegration(store.Integration{
		Type: "ha", Name: "Home Assistant", URL: "http://192.168.1.10:8123",
		OpenOtherURLs: []string{"https://ha.example.com"},
		Enabled:       true,
		AuthEnc:       enc(`{"token":"FAKE-HA-TOKEN"}`),
		ConfigJSON:    `{"entities":[{"entityId":"sensor.temp","label":"温度"}]}`,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureTodoTables(); err != nil {
		t.Fatal(err)
	}
	list, err := st.CreateTodoList("家里", "#ff0000")
	if err != nil {
		t.Fatal(err)
	}
	parent, err := st.CreateTodo(store.TodoCreate{
		Title: "买菜", ListID: list.ID, Important: true, Note: "周末",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTodo(store.TodoCreate{Title: "买鸡蛋", ParentID: parent.ID}); err != nil {
		t.Fatal(err)
	}
	done, err := st.CreateTodo(store.TodoCreate{Title: "已完成的事", ListID: list.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.ToggleTodo(done.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	trashed, err := st.CreateTodo(store.TodoCreate{Title: "不要了", ListID: list.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.TrashTodo(trashed.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateCert("example.com", "主站", 443); err != nil {
		t.Fatal(err)
	}
	// vuejs/core is in the seeded watchlist; bind it instead of
	// creating a duplicate.
	repos, err := st.ListGithubRepos()
	if err != nil {
		t.Fatal(err)
	}
	var repo store.GithubRepo
	for _, r := range repos {
		if r.FullName == "vuejs/core" {
			repo = r
		}
	}
	if repo.ID == 0 {
		t.Fatal("seeded vuejs/core not found")
	}
	cn, vo := "leopanel", "v1.2.3"
	if _, err := st.UpdateGithubRepoBinding(repo.ID, &cn, &vo); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateManualPort(store.ManualPort{
		Name: "SSH", Port: 22, Proto: "tcp", Note: "nas",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.BlockContainer("noisy-container"); err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureNotificationTables(); err != nil {
		t.Fatal(err)
	}
	pinned, _, err := st.CreateNotification(store.Notification{
		Category: "external", Source: "MoviePilot", Title: "订阅完成",
		Body: "某剧已入库", Level: "info", DedupeKey: "external:MoviePilot:sub-1",
		Pinned: true, CategoryPinned: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = pinned
	archived, _, err := st.CreateNotification(store.Notification{
		Category: "system", Source: "系统", Title: "旧消息", Level: "info",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.MarkNotificationsRead([]int64{archived.ID}, false, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ArchiveReadNotifications(); err != nil {
		t.Fatal(err)
	}
	if err := st.SetNotificationMute("source", "Noisy", true); err != nil {
		t.Fatal(err)
	}
}

var fakeSecrets = []string{
	"FAKE-GAODE-KEY", "FAKE-QWEATHER-KEY", "FAKE-TMDB-KEY",
	"FAKE-PROXY-PASS", "FAKE-MAGPIE-KEY", "FAKE-MOVIEPILOT-TOKEN",
	"FAKE-HA-TOKEN", "authEnc", "KeyEnc", "proxyUrlEnc",
}

func TestBackupV2ExportNoSecretsAndRoundTrip(t *testing.T) {
	srv, ts, cookie := backupTestServer(t)
	seedBackupV2Data(t, srv)

	exported := exportBackup(t, ts, cookie)
	for _, secret := range fakeSecrets {
		if bytes.Contains(exported, []byte(secret)) {
			t.Fatalf("export leaks %q", secret)
		}
	}
	var file map[string]any
	if err := json.Unmarshal(exported, &file); err != nil {
		t.Fatal(err)
	}
	if file["version"].(float64) != 2 {
		t.Fatalf("version = %v, want 2", file["version"])
	}
	for field, want := range map[string]int{
		"todoLists": 2, "todos": 4, "integrations": 1, "certs": 1,
		"manualPorts": 1, "blockedContainers": 1, "notifications": 2,
		"notificationMutes": 1,
	} {
		if got := len(file[field].([]any)); got != want {
			t.Fatalf("export %s = %d, want %d", field, got, want)
		}
	}
	// Seeded watchlist (8) + vuejs/core already in it = 8.
	if got := len(file["githubRepos"].([]any)); got != 8 {
		t.Fatalf("export githubRepos = %d, want 8", got)
	}
	hints := file["hasSecrets"].(map[string]any)
	for _, k := range []string{"gaodeKey", "qweatherKey", "tmdbKey", "proxy", "magpieKey", "moviepilotKey"} {
		if hints[k] != true {
			t.Fatalf("hasSecrets.%s = %v, want true", k, hints[k])
		}
	}
	integration := file["integrations"].([]any)[0].(map[string]any)
	if integration["hasAuth"] != true {
		t.Fatalf("integration hasAuth: %v", integration)
	}
	if file["settings"].(map[string]any)["magpieUrl"] != "http://192.168.1.10:8080" {
		t.Fatalf("magpieUrl not exported: %v", file["settings"])
	}

	// Merge into the same panel: everything dedupes, secrets stay,
	// nothing needs refill.
	code, out := importBackup(t, ts, cookie, "merge", exported)
	if code != http.StatusOK {
		t.Fatalf("merge own export: %d %v", code, out)
	}
	for _, field := range []string{"todos", "integrations", "certs", "githubRepos", "notifications", "manualPorts"} {
		if int(out[field].(float64)) != 0 {
			t.Fatalf("merge own export inserted %s=%v, want 0 (%v)", field, out[field], out)
		}
	}
	if kinds := needsRefillKinds(out); len(kinds) != 0 {
		t.Fatalf("merge own export needsRefill = %v, want empty", out["needsRefill"])
	}

	// Replace into a fresh panel: data lands, every secret refills.
	srv2, ts2, cookie2 := backupTestServer(t)
	code, out = importBackup(t, ts2, cookie2, "replace", exported)
	if code != http.StatusOK {
		t.Fatalf("replace into fresh: %d %v", code, out)
	}
	for field, want := range map[string]int{
		"todoLists": 2, "todos": 4, "integrations": 1, "certs": 1,
		"githubRepos": 8, "manualPorts": 1, "blockedContainers": 1,
		"notifications": 2, "notificationMutes": 1,
	} {
		if got := int(out[field].(float64)); got != want {
			t.Fatalf("import count %s = %d, want %d (%v)", field, got, want, out)
		}
	}
	kinds := needsRefillKinds(out)
	for _, kind := range []string{"gaode-key", "qweather-key", "tmdb-key", "proxy",
		"magpie-key", "moviepilot-key", "integration"} {
		if !kinds[kind] {
			t.Fatalf("needsRefill missing %s: %v", kind, out["needsRefill"])
		}
	}
	// Restored state spot checks.
	lists, _, err := srv2.st.TodoListsWithCounts("2026-12-31")
	if err != nil || len(lists) != 2 {
		t.Fatalf("restored lists: %v %v", lists, err)
	}
	integrations, err := srv2.st.ListIntegrations()
	if err != nil || len(integrations) != 1 || integrations[0].AuthEnc != "" ||
		integrations[0].Name != "Home Assistant" {
		t.Fatalf("restored integration: %+v %v", integrations, err)
	}
	if !strings.Contains(integrations[0].ConfigJSON, "sensor.temp") {
		t.Fatalf("integration config lost: %s", integrations[0].ConfigJSON)
	}
	repos, err := srv2.st.ListGithubRepos()
	if err != nil {
		t.Fatal(err)
	}
	foundBinding := false
	for _, r := range repos {
		if r.FullName == "vuejs/core" && r.ContainerName == "leopanel" &&
			r.VersionOverride == "v1.2.3" {
			foundBinding = true
		}
	}
	if !foundBinding {
		t.Fatalf("github binding not restored: %+v", repos)
	}
	holder, ok, err := srv2.st.CategoryPinHolder("external")
	if err != nil || !ok || !holder.Pinned || holder.Title != "订阅完成" {
		t.Fatalf("category pin not restored: %+v ok=%v err=%v", holder, ok, err)
	}
	mutes, err := srv2.st.ListNotificationMutes()
	if err != nil || len(mutes) != 1 || mutes[0].Value != "Noisy" {
		t.Fatalf("mutes not restored: %v %v", mutes, err)
	}
	if v := srv2.settingOr(setMagpieURL, ""); v != "http://192.168.1.10:8080" {
		t.Fatalf("magpieUrl not restored: %q", v)
	}

	// Merge the same file again into the restored panel: dedupe
	// across every v2 category, refill list unchanged.
	code, out = importBackup(t, ts2, cookie2, "merge", exported)
	if code != http.StatusOK {
		t.Fatalf("merge into restored: %d %v", code, out)
	}
	for _, field := range []string{"todoLists", "todos", "integrations", "certs",
		"githubRepos", "manualPorts", "blockedContainers", "notifications",
		"notificationMutes"} {
		if int(out[field].(float64)) != 0 {
			t.Fatalf("merge re-import inserted %s=%v, want 0", field, out[field])
		}
	}
	if int(out["skippedDuplicates"].(float64)) == 0 {
		t.Fatalf("merge re-import skippedDuplicates = 0: %v", out)
	}

	// Replace into the original panel: settings secrets survive
	// (same origins), but the integration credential is gone with
	// the replaced row and must be reported.
	code, out = importBackup(t, ts, cookie, "replace", exported)
	if code != http.StatusOK {
		t.Fatalf("replace into original: %d %v", code, out)
	}
	kinds = needsRefillKinds(out)
	if len(kinds) != 1 || !kinds["integration"] {
		t.Fatalf("replace own export needsRefill = %v, want only integration", out["needsRefill"])
	}
	if v, _ := srv.st.Setting(setGaodeKeyEnc); v == "" {
		t.Fatal("gaode key clobbered by replace import")
	}
}

// A v1 file imports into a v2 panel: categories it lacks stay
// untouched even in replace mode; an origin change still clears the
// bound key and reports the refill.
func TestBackupV1ImportLeavesV2DataUntouched(t *testing.T) {
	srv, ts, cookie := backupTestServer(t)
	seedBackupV2Data(t, srv)

	v1 := []byte(`{
		"app": "leopanel", "version": 1, "exportedAt": "2026-01-01T00:00:00Z",
		"groups": [{"id": 1, "name": "旧分组", "sort": 0}],
		"cards": [], "widgets": [],
		"importantDates": [], "ipLabels": [],
		"settings": {"weatherCity": "北京", "qweatherHost": "other.qweather.com"}
	}`)
	code, out := importBackup(t, ts, cookie, "replace", v1)
	if code != http.StatusOK {
		t.Fatalf("v1 replace import: %d %v", code, out)
	}
	// Groups replaced; v2 categories untouched.
	groups, err := srv.st.ListGroups()
	if err != nil || len(groups) != 1 || groups[0].Name != "旧分组" {
		t.Fatalf("groups after v1 replace: %+v %v", groups, err)
	}
	if lists, _, err := srv.st.TodoListsWithCounts("2026-12-31"); err != nil || len(lists) != 2 {
		t.Fatalf("todo lists touched by v1 import: %v %v", lists, err)
	}
	if certs, err := srv.st.ListCerts(); err != nil || len(certs) != 1 {
		t.Fatalf("certs touched by v1 import: %v %v", certs, err)
	}
	if integrations, err := srv.st.ListIntegrations(); err != nil ||
		len(integrations) != 1 || integrations[0].AuthEnc == "" {
		t.Fatalf("integrations touched by v1 import: %+v %v", integrations, err)
	}
	if mutes, err := srv.st.ListNotificationMutes(); err != nil || len(mutes) != 1 {
		t.Fatalf("mutes touched by v1 import: %v %v", mutes, err)
	}
	// qweatherHost changed origin: stored key cleared + reported.
	if v, _ := srv.st.Setting(setQweatherKeyEnc); v != "" {
		t.Fatal("qweather key survived origin change")
	}
	if kinds := needsRefillKinds(out); !kinds["qweather-key"] || len(kinds) != 1 {
		t.Fatalf("v1 needsRefill = %v, want only qweather-key", out["needsRefill"])
	}
	for _, field := range []string{"todos", "integrations", "certs", "notifications"} {
		if int(out[field].(float64)) != 0 {
			t.Fatalf("v1 import count %s = %v, want 0", field, out[field])
		}
	}
}

func TestBackupV2Validation(t *testing.T) {
	srv, _, _ := backupTestServer(t)
	base := func() backupFile {
		return backupFile{
			App: "leopanel", Version: 2,
			Groups: []store.Group{}, Cards: []store.Card{},
			Widgets: []store.WidgetInstance{},
		}
	}
	cases := []struct {
		name   string
		mutate func(*backupFile)
	}{
		{"version 3", func(f *backupFile) { f.Version = 3 }},
		{"version 0", func(f *backupFile) { f.Version = 0 }},
		{"todos without lists", func(f *backupFile) {
			f.Todos = []store.BackupTodo{{ID: 1, ListID: 1, Title: "x"}}
		}},
		{"todo parent cycle", func(f *backupFile) {
			f.TodoLists = []store.BackupTodoList{{ID: 1, Name: "L", Color: "#2563eb"}}
			f.Todos = []store.BackupTodo{
				{ID: 1, ListID: 1, ParentID: 2, Title: "a"},
				{ID: 2, ListID: 1, ParentID: 1, Title: "b"},
			}
		}},
		{"todo parent in other list", func(f *backupFile) {
			f.TodoLists = []store.BackupTodoList{
				{ID: 1, Name: "L1", Color: "#2563eb"},
				{ID: 2, Name: "L2", Color: "#2563eb"},
			}
			f.Todos = []store.BackupTodo{
				{ID: 1, ListID: 1, Title: "a"},
				{ID: 2, ListID: 2, ParentID: 1, Title: "b"},
			}
		}},
		{"bad integration type", func(f *backupFile) {
			f.Integrations = []store.BackupIntegration{
				{ID: 1, Type: "nope", Name: "x", URL: "http://192.168.1.1"},
			}
		}},
		{"integration url with credentials", func(f *backupFile) {
			f.Integrations = []store.BackupIntegration{
				{ID: 1, Type: "ha", Name: "x", URL: "http://user:pass@192.168.1.1:8123"},
			}
		}},
		{"bad cert domain", func(f *backupFile) {
			f.Certs = []store.BackupCert{{ID: 1, Domain: "not a domain!", Port: 443}}
		}},
		{"bad github repo", func(f *backupFile) {
			f.GithubRepos = []store.BackupGithubRepo{{ID: 1, FullName: "justname"}}
		}},
		{"bad notification category", func(f *backupFile) {
			f.Notifications = []store.BackupNotification{
				{ID: 1, Category: "forged", Title: "x", Level: "info"},
			}
		}},
		{"bad notification level", func(f *backupFile) {
			f.Notifications = []store.BackupNotification{
				{ID: 1, Category: "external", Title: "x", Level: "critical"},
			}
		}},
		{"bad mute kind", func(f *backupFile) {
			f.NotificationMutes = []store.NotificationMute{{Kind: "user", Value: "x"}}
		}},
		{"too many notifications", func(f *backupFile) {
			f.Notifications = make([]store.BackupNotification, maxBackupNotifications+1)
			for i := range f.Notifications {
				f.Notifications[i] = store.BackupNotification{
					ID: int64(i + 1), Category: "external", Title: "x", Level: "info",
				}
			}
		}},
		{"too many integrations", func(f *backupFile) {
			for i := 0; i < 9; i++ {
				f.Integrations = append(f.Integrations, store.BackupIntegration{
					ID: int64(i + 1), Type: "ha",
					Name: fmt.Sprintf("HA%d", i), URL: "http://192.168.1.1:8123",
				})
			}
		}},
	}
	for _, tc := range cases {
		file := base()
		tc.mutate(&file)
		if _, _, err := srv.validateBackup(file); err == nil {
			t.Errorf("%s: validateBackup succeeded, want error", tc.name)
		}
	}

	// Duplicate category pins in one file: newest wins, other demoted.
	file := base()
	file.Notifications = []store.BackupNotification{
		{ID: 1, Category: "external", Title: "old", Level: "info",
			CategoryPinned: true, CreatedAt: "2026-01-01T00:00:00Z"},
		{ID: 2, Category: "external", Title: "new", Level: "info",
			CategoryPinned: true, CreatedAt: "2026-01-02T00:00:00Z"},
	}
	data, _, err := srv.validateBackup(file)
	if err != nil {
		t.Fatal(err)
	}
	if data.Notifications[0].CategoryPinned || !data.Notifications[1].CategoryPinned {
		t.Fatalf("category pin demotion: %+v", data.Notifications)
	}
}

// Merge import that would exceed the integration cap is a clean 400
// and writes nothing.
func TestBackupMergeIntegrationCap(t *testing.T) {
	srv, ts, cookie := backupTestServer(t)
	for i := 0; i < 8; i++ {
		if _, err := srv.st.CreateIntegration(store.Integration{
			Type: "ha", Name: fmt.Sprintf("HA%d", i),
			URL: "http://192.168.1.1:8123", Enabled: true, ConfigJSON: "{}",
		}); err != nil {
			t.Fatal(err)
		}
	}
	file := []byte(`{
		"app": "leopanel", "version": 2,
		"groups": [{"id": 1, "name": "不应导入", "sort": 0}],
		"cards": [], "widgets": [],
		"integrations": [{"id": 1, "type": "emby", "name": "Emby",
			"url": "http://192.168.1.9:8096", "enabled": true, "config": {}}],
		"settings": {}
	}`)
	code, out := importBackup(t, ts, cookie, "merge", file)
	if code != http.StatusBadRequest {
		t.Fatalf("merge over cap want 400, got %d %v", code, out)
	}
	groups, err := srv.st.ListGroups()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range groups {
		if g.Name == "不应导入" {
			t.Fatal("group imported despite cap rejection")
		}
	}
}

// Replace with an empty todo-list set re-seeds the default list.
func TestBackupReplaceEmptyTodoListsReseeds(t *testing.T) {
	srv, ts, cookie := backupTestServer(t)
	seedBackupV2Data(t, srv)
	file := []byte(`{
		"app": "leopanel", "version": 2,
		"groups": [], "cards": [], "widgets": [],
		"todoLists": [], "todos": [],
		"settings": {}
	}`)
	code, out := importBackup(t, ts, cookie, "replace", file)
	if code != http.StatusOK {
		t.Fatalf("replace empty todos: %d %v", code, out)
	}
	lists, _, err := srv.st.TodoListsWithCounts("2026-12-31")
	if err != nil || len(lists) != 1 || lists[0].Name != "任务" {
		t.Fatalf("lists after empty replace: %+v %v", lists, err)
	}
}
