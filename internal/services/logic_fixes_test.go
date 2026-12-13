package services

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Login happens once; the SID session is reused across fetches.
func TestQBSessionReused(t *testing.T) {
	var logins atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			logins.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "abc", Path: "/"})
			fmt.Fprint(w, "Ok.")
		case "/api/v2/transfer/info":
			fmt.Fprint(w, `{"dl_info_speed":1,"up_info_speed":2}`)
		case "/api/v2/torrents/info":
			fmt.Fprint(w, `[]`)
		case "/api/v2/app/version":
			fmt.Fprint(w, "v5.0.0")
		}
	}))
	defer srv.Close()
	auth := Auth{Username: "admin", Password: "pw-reuse"}
	for i := 0; i < 3; i++ {
		if res := Fetch(context.Background(), TypeQB, srv.URL, auth, Config{}); !res.Online {
			t.Fatalf("fetch %d offline: %s", i, res.Error)
		}
	}
	if got := logins.Load(); got != 1 {
		t.Fatalf("logins = %d, want 1 (session cached)", got)
	}
}

// "Fails." body is a login failure even with HTTP 200, and repeated
// failures are negative-cached instead of hammering qB (IP ban).
func TestQBLoginFailsBodyAndNegativeCache(t *testing.T) {
	var logins atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			logins.Add(1)
			fmt.Fprint(w, "Fails.")
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	auth := Auth{Username: "admin", Password: "wrong-pw"}
	for i := 0; i < 3; i++ {
		res := Fetch(context.Background(), TypeQB, srv.URL, auth, Config{})
		if res.Online || !strings.Contains(res.Error, "登录失败") {
			t.Fatalf("fetch %d = %+v, want login failure", i, res)
		}
	}
	if got := logins.Load(); got != 1 {
		t.Fatalf("login attempts = %d, want 1 (negative cache/backoff)", got)
	}
}

// Expired session (403) triggers exactly one re-login and a retry.
func TestQBReloginOn403(t *testing.T) {
	var logins atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			n := logins.Add(1)
			http.SetCookie(w, &http.Cookie{
				Name: "SID", Value: fmt.Sprintf("sid%d", n), Path: "/"})
			fmt.Fprint(w, "Ok.")
		case "/api/v2/transfer/info":
			c, err := r.Cookie("SID")
			if err != nil || c.Value != "sid2" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			fmt.Fprint(w, `{"dl_info_speed":1,"up_info_speed":2}`)
		case "/api/v2/torrents/info":
			fmt.Fprint(w, `[]`)
		case "/api/v2/app/version":
			fmt.Fprint(w, "v5.0.0")
		}
	}))
	defer srv.Close()
	res := Fetch(context.Background(), TypeQB, srv.URL,
		Auth{Username: "admin", Password: "pw-relogin"}, Config{})
	if !res.Online {
		t.Fatalf("offline after relogin: %s", res.Error)
	}
	if got := logins.Load(); got != 2 {
		t.Fatalf("logins = %d, want 2 (initial + one relogin)", got)
	}
}

func TestAuthClearMerge(t *testing.T) {
	stored := Auth{APIKey: "old-key", Username: "u", Password: "p"}
	// Switch from API key to username/password.
	merged := stored.Merge(Auth{ClearAPIKey: true})
	if merged.APIKey != "" || merged.Username != "u" {
		t.Fatalf("merged = %+v, want apiKey cleared, username kept", merged)
	}
	if merged.HasClear() {
		t.Fatal("clear flags must not survive merge (they would persist)")
	}
	// Clear-only payload is an edit, not "empty".
	if (Auth{ClearAll: true}).Empty() {
		t.Fatal("clear-only auth must not be Empty")
	}
	var parsed Auth
	if err := parsed.UnmarshalJSON([]byte(`{"clearApiKey":true,"username":"u2"}`)); err != nil {
		t.Fatal(err)
	}
	if !parsed.ClearAPIKey || parsed.Username != "u2" {
		t.Fatalf("parsed = %+v", parsed)
	}
	// Clear + new value in one payload: new value wins.
	merged = stored.Merge(Auth{ClearAPIKey: true, APIKey: "new-key"})
	if merged.APIKey != "new-key" {
		t.Fatalf("merged = %+v, want new key", merged)
	}
}

func TestMagpieConcurrentFetch(t *testing.T) {
	var inFlight, maxInFlight atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := inFlight.Add(1)
		for {
			m := maxInFlight.Load()
			if n <= m || maxInFlight.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
		inFlight.Add(-1)
		if strings.Contains(r.URL.Path, "quotas") {
			fmt.Fprint(w, `[]`)
		} else {
			fmt.Fprint(w, `{"requests":1}`)
		}
	}))
	defer srv.Close()
	start := time.Now()
	usage := FetchMagpie(context.Background(), srv.URL, "key")
	if !usage.OK || len(usage.Usage) != 4 {
		t.Fatalf("usage = %+v", usage)
	}
	if maxInFlight.Load() < 3 {
		t.Fatalf("max concurrent upstream calls = %d, want >=3", maxInFlight.Load())
	}
	if elapsed := time.Since(start); elapsed > 400*time.Millisecond {
		t.Fatalf("fetch took %v, want concurrent (<400ms)", elapsed)
	}
}

func TestEmbySessionIdentity(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[
			{"Id":"sess1","DeviceId":"dev1","UserName":"u",
			 "NowPlayingItem":{"Id":"item1","Name":"Movie"},
			 "PlayState":{"PositionTicks":10,"IsPaused":false}},
			{"Id":"sess2","DeviceId":"dev2","UserName":"u",
			 "NowPlayingItem":{"Id":"item1","Name":"Movie"},
			 "PlayState":{"PositionTicks":20,"IsPaused":false}}
		]`)
	}))
	defer srv.Close()
	sessions, err := FetchEmbySessions(context.Background(), srv.URL, Auth{APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 || sessions[0].SessionID != "sess1" ||
		sessions[1].DeviceID != "dev2" {
		t.Fatalf("sessions = %+v", sessions)
	}
}
