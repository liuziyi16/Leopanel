package netmode

import (
	"net/netip"
	"testing"
)

func TestDetect(t *testing.T) {
	custom, err := ParseCIDRs("203.0.113.0/24, 198.51.100.7")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		ip     string
		custom bool
		want   string
	}{
		{"192.168.1.10", false, LAN},
		{"10.0.0.5", false, LAN},
		{"172.16.0.1", false, LAN},
		{"172.31.255.254", false, LAN},
		{"172.32.0.1", false, WAN},
		{"127.0.0.1", false, LAN},
		{"::1", false, LAN},
		{"fd00::1", false, LAN},
		{"fe80::1", false, LAN},
		{"100.64.0.1", false, WAN}, // Tailscale
		{"100.82.1.2", false, WAN}, // Tailscale client (Jackie's PC)
		{"100.127.255.1", false, WAN},
		{"100.128.0.1", false, WAN}, // just outside CGNAT, still public
		{"8.8.8.8", false, WAN},
		{"::ffff:192.168.1.10", false, LAN}, // v4-mapped
		{"203.0.113.9", true, LAN},          // custom CIDR
		{"198.51.100.7", true, LAN},         // custom bare IP
		{"198.51.100.8", true, WAN},
	}
	for _, c := range cases {
		var cust []netip.Prefix
		if c.custom {
			cust = custom
		}
		got := Detect(netip.MustParseAddr(c.ip), cust)
		if got != c.want {
			t.Errorf("Detect(%s, custom=%v) = %s, want %s", c.ip, c.custom, got, c.want)
		}
	}
}

func TestDetectCustomOverridesTailscale(t *testing.T) {
	custom, _ := ParseCIDRs("100.64.0.0/10")
	if got := Detect(netip.MustParseAddr("100.100.1.2"), custom); got != LAN {
		t.Fatalf("custom CIDR should override Tailscale WAN, got %s", got)
	}
}

func TestParseCIDRsInvalid(t *testing.T) {
	if _, err := ParseCIDRs("192.168.1.0/24,bogus"); err == nil {
		t.Fatal("expected error for bogus CIDR")
	}
	if got, err := ParseCIDRs(""); err != nil || len(got) != 0 {
		t.Fatalf("empty input: %v %v", got, err)
	}
}

func TestClientIP(t *testing.T) {
	ip, ok := ClientIP("192.168.1.10:54321")
	if !ok || ip.String() != "192.168.1.10" {
		t.Fatalf("got %v %v", ip, ok)
	}
	ip, ok = ClientIP("[100.64.1.2]:443")
	if !ok || ip.String() != "100.64.1.2" {
		t.Fatalf("got %v %v", ip, ok)
	}
	if _, ok = ClientIP("garbage"); ok {
		t.Fatal("garbage should not parse")
	}
}
