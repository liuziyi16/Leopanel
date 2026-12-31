package store

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

// Sessions are hashed at rest; pre-existing plaintext rows no longer
// validate (one forced re-login after upgrade).
func TestSessionTokenHashedAtRest(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	if err := st.CreateSession("plain-token-abc", time.Hour); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := st.db.QueryRow(`SELECT token FROM sessions`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == "plain-token-abc" {
		t.Fatal("session token stored in plaintext")
	}
	if stored != hashSessionToken("plain-token-abc") {
		t.Fatalf("stored session = %q, want sha256 hash", stored)
	}
	if !st.SessionValid("plain-token-abc") {
		t.Fatal("valid session rejected")
	}
	if st.SessionValid("wrong-token") || st.SessionValid("") {
		t.Fatal("invalid session accepted")
	}

	// Legacy plaintext row (pre-upgrade) must not validate.
	expires := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	if _, err := st.db.Exec(
		`INSERT INTO sessions(token, created_at, expires_at) VALUES('legacy-plain', ?, ?)`,
		expires, expires); err != nil {
		t.Fatal(err)
	}
	if st.SessionValid("legacy-plain") {
		t.Fatal("legacy plaintext session still validates")
	}

	// DeleteOtherSessions keeps the named session only.
	if err := st.CreateSession("other-token", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteOtherSessions("plain-token-abc"); err != nil {
		t.Fatal(err)
	}
	if !st.SessionValid("plain-token-abc") || st.SessionValid("other-token") {
		t.Fatal("DeleteOtherSessions kept the wrong sessions")
	}
	if err := st.DeleteSession("plain-token-abc"); err != nil {
		t.Fatal(err)
	}
	if st.SessionValid("plain-token-abc") {
		t.Fatal("deleted session still validates")
	}
}

// Sessions survive a restart (same data dir, no re-login), and
// expired rows are swept on startup and on new logins instead of
// accumulating when their browser never returns.
func TestSessionSurvivesRestartAndExpiredPruned(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession("live-token", time.Hour); err != nil {
		t.Fatal(err)
	}
	// Already-expired row, as a long-gone browser would leave behind.
	past := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	if _, err := st.db.Exec(
		`INSERT INTO sessions(token, created_at, expires_at) VALUES(?, ?, ?)`,
		hashSessionToken("dead-token"), past, past); err != nil {
		t.Fatal(err)
	}
	st.Close()

	// Restart: live session still valid, expired row swept by Open.
	st, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if !st.SessionValid("live-token") {
		t.Fatal("session did not survive restart")
	}
	var n int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("sessions after restart = %d, want 1 (expired pruned)", n)
	}

	// A new login also sweeps expired rows.
	if _, err := st.db.Exec(
		`INSERT INTO sessions(token, created_at, expires_at) VALUES(?, ?, ?)`,
		hashSessionToken("dead-2"), past, past); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession("another-token", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("sessions after login = %d, want 2 (expired pruned)", n)
	}
	if st.SessionValid("dead-token") || st.SessionValid("dead-2") {
		t.Fatal("expired session validates")
	}
}

func TestSetMetaIfAbsentAtomic(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	won, err := st.SetMetaIfAbsent("password_hash", "first")
	if err != nil || !won {
		t.Fatalf("first claim: won=%v err=%v", won, err)
	}
	won, err = st.SetMetaIfAbsent("password_hash", "second")
	if err != nil || won {
		t.Fatalf("second claim: won=%v err=%v", won, err)
	}
	if v, _ := st.Meta("password_hash"); v != "first" {
		t.Fatalf("value overwritten: %q", v)
	}
	// An existing empty value counts as absent.
	if err := st.SetMeta("empty_key", ""); err != nil {
		t.Fatal(err)
	}
	if won, err := st.SetMetaIfAbsent("empty_key", "filled"); err != nil || !won {
		t.Fatalf("empty-value claim: won=%v err=%v", won, err)
	}

	// Concurrent claims: exactly one winner.
	const racers = 8
	results := make([]bool, racers)
	var wg sync.WaitGroup
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			won, err := st.SetMetaIfAbsent("race_key", fmt.Sprintf("v%d", i))
			if err != nil {
				t.Error(err)
			}
			results[i] = won
		}(i)
	}
	wg.Wait()
	wins := 0
	for _, won := range results {
		if won {
			wins++
		}
	}
	if wins != 1 {
		t.Fatalf("concurrent SetMetaIfAbsent winners = %d, want 1", wins)
	}
}
