package certs

import "testing"

func TestNormalizeDomainPort(t *testing.T) {
	cases := []struct {
		in   string
		host string
		port int
	}{
		{"example.com", "example.com", 0},
		{"https://example.com/path", "example.com", 0},
		{"example.com:8443", "example.com", 8443},
		{"https://nas.local:5001/", "nas.local", 5001},
		{"ds923plus", "ds923plus", 0}, // single-label intranet name
		{"nas:5001", "nas", 5001},
		{"192.168.1.10:8443", "192.168.1.10", 8443},
		{"localhost", "localhost", 0},
		{"", "", 0},
		{"not a host!", "", 0},
		{"example.com:99999", "", 0},
		{"-bad-.com", "", 0},
	}
	for _, c := range cases {
		host, port := NormalizeDomainPort(c.in)
		if host != c.host || port != c.port {
			t.Errorf("NormalizeDomainPort(%q) = %q,%d want %q,%d",
				c.in, host, port, c.host, c.port)
		}
	}
	if got := NormalizeDomain("example.com:8443"); got != "example.com:8443" {
		t.Errorf("NormalizeDomain dropped port: %q", got)
	}
}
