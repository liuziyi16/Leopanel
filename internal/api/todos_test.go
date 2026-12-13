package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
)

func todoTestServer(t *testing.T) (http.Handler, *http.Cookie) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.CreateSession("test-token", time.Hour); err != nil {
		t.Fatal(err)
	}
	srv := New(st, nil, "")
	mux := http.NewServeMux()
	srv.registerTodoRoutes(mux)
	return mux, &http.Cookie{Name: sessionCookie, Value: "test-token"}
}

func todoReq(t *testing.T, h http.Handler, cookie *http.Cookie, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestTodoRoutes(t *testing.T) {
	h, cookie := todoTestServer(t)

	// Unauthenticated is rejected.
	if code, _ := todoReq(t, h, nil, "GET", "/api/todos/lists", nil); code != 401 {
		t.Fatalf("no-auth code = %d, want 401", code)
	}
	// Seed list appears lazily.
	code, body := todoReq(t, h, cookie, "GET", "/api/todos/lists", nil)
	if code != 200 {
		t.Fatalf("lists code = %d body=%v", code, body)
	}
	lists := body["lists"].([]any)
	if len(lists) != 1 || lists[0].(map[string]any)["name"] != "任务" {
		t.Fatalf("lists = %v", lists)
	}
	// Quick-add into My Day.
	code, body = todoReq(t, h, cookie, "POST", "/api/todos",
		map[string]any{"title": "买牛奶", "myDay": true, "important": true})
	if code != 200 || body["myDayDate"] == "" || body["myDayDate"] == nil {
		t.Fatalf("create code=%d body=%v", code, body)
	}
	id := int64(body["id"].(float64))
	// It shows in myday + summary.
	code, body = todoReq(t, h, cookie, "GET", "/api/todos?view=myday", nil)
	if code != 200 || len(body["todos"].([]any)) != 1 {
		t.Fatalf("myday code=%d body=%v", code, body)
	}
	code, body = todoReq(t, h, cookie, "GET", "/api/todos/summary", nil)
	if code != 200 || body["myDayCount"].(float64) != 1 {
		t.Fatalf("summary code=%d body=%v", code, body)
	}
	// Depth overflow via API → 400.
	parentID := id
	for depth := 2; depth <= store.MaxTodoDepth; depth++ {
		code, body = todoReq(t, h, cookie, "POST", "/api/todos",
			map[string]any{"title": "子", "parentId": parentID})
		if code != 200 {
			t.Fatalf("child depth %d code=%d body=%v", depth, code, body)
		}
		parentID = int64(body["id"].(float64))
	}
	code, body = todoReq(t, h, cookie, "POST", "/api/todos",
		map[string]any{"title": "太深", "parentId": parentID})
	if code != 400 {
		t.Fatalf("too deep code=%d body=%v, want 400", code, body)
	}
	// Toggle + trash + restore + purge.
	code, body = todoReq(t, h, cookie, "POST", "/api/todos/1/toggle", nil)
	if code != 200 || body["todo"].(map[string]any)["doneAt"] == "" {
		t.Fatalf("toggle code=%d body=%v", code, body)
	}
	if code, _ := todoReq(t, h, cookie, "DELETE", "/api/todos/1", nil); code != 200 {
		t.Fatalf("trash code=%d", code)
	}
	code, body = todoReq(t, h, cookie, "GET", "/api/todos?view=trash", nil)
	if code != 200 || len(body["todos"].([]any)) != 1 {
		t.Fatalf("trash view code=%d body=%v", code, body)
	}
	if code, _ := todoReq(t, h, cookie, "POST", "/api/todos/1/restore", nil); code != 200 {
		t.Fatalf("restore code=%d", code)
	}
	if code, _ := todoReq(t, h, cookie, "DELETE", "/api/todos/1/purge", nil); code != 400 {
		t.Fatalf("purge live code=%d, want 400", code)
	}
	// Bad view → 400.
	if code, _ := todoReq(t, h, cookie, "GET", "/api/todos?view=nope", nil); code != 400 {
		t.Fatalf("bad view code=%d, want 400", code)
	}
}
