package main

import (
	"net/http"
	"testing"
	"time"
)

func TestVersionString(t *testing.T) {
	oldVersion, oldCommit := version, commit
	defer func() { version, commit = oldVersion, oldCommit }()

	version, commit = "dev", ""
	if got := versionString(); got != "leopanel dev" {
		t.Errorf("dev versionString = %q", got)
	}
	version, commit = "", ""
	if got := versionString(); got != "leopanel dev" {
		t.Errorf("empty versionString = %q, want dev fallback", got)
	}
	version, commit = "sha-abc1234", "abc1234deadbeefcafe"
	if got, want := versionString(), "leopanel sha-abc1234 (commit abc1234deadbeefcafe)"; got != want {
		t.Errorf("versionString = %q, want %q", got, want)
	}
	if v, c := buildVersion(); v != "sha-abc1234" || c != "abc1234deadbeefcafe" {
		t.Errorf("buildVersion = %q %q", v, c)
	}
}

func TestHTTPServerTimeouts(t *testing.T) {
	srv := newHTTPServer(":3003", http.NotFoundHandler())
	if srv.ReadHeaderTimeout != 10*time.Second {
		t.Errorf("ReadHeaderTimeout = %v", srv.ReadHeaderTimeout)
	}
	if srv.ReadTimeout <= 0 || srv.ReadTimeout > 5*time.Minute {
		t.Errorf("ReadTimeout = %v", srv.ReadTimeout)
	}
	// Must exceed the slowest legitimate handler (dead-link check,
	// up to ~5 minutes).
	if srv.WriteTimeout < 6*time.Minute {
		t.Errorf("WriteTimeout = %v, want >= 6m", srv.WriteTimeout)
	}
	if srv.IdleTimeout != 120*time.Second {
		t.Errorf("IdleTimeout = %v", srv.IdleTimeout)
	}
}
