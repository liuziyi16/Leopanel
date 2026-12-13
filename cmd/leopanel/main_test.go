package main

import (
	"net/http"
	"testing"
	"time"
)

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
