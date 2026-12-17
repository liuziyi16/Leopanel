package githubmon

import (
	"fmt"
	"testing"

	"github.com/liuziyi16/leopanel/internal/store"
)

func TestParseVersion(t *testing.T) {
	ok := map[string][]int{
		"3.2.17":        {3, 2, 17},
		"v0.1.6638":     {0, 1, 6638},
		"4.10.2.0-amd64": {4, 10, 2, 0},
		"2026.12.2":     {2026, 12, 2},
		"2.0.2":         {2, 0, 2},
		"v3":            {3},
	}
	for in, want := range ok {
		got, isOK := ParseVersion(in)
		if !isOK || fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("ParseVersion(%q) = %v,%v want %v", in, got, isOK, want)
		}
	}
	for _, in := range []string{"latest", "canary", "aabfee6", "17", "", "v1.2-beta x"} {
		if _, isOK := ParseVersion(in); isOK {
			t.Errorf("ParseVersion(%q) unexpectedly ok", in)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.1.6638", "0.1.6166", 1},
		{"2.0.2", "2.0.2", 0},
		{"2.0", "2.0.0", 0},
		{"2026.12.2", "2026.9.30", 1},
		{"3.2.17", "3.10.0", -1},
	}
	for _, c := range cases {
		got, ok := CompareVersions(c.a, c.b)
		if !ok || got != c.want {
			t.Errorf("CompareVersions(%q,%q)=%d,%v want %d", c.a, c.b, got, ok, c.want)
		}
	}
	if _, ok := CompareVersions("latest", "1.0.0"); ok {
		t.Error("latest should not compare")
	}
}

func TestResolveCurrentVersion(t *testing.T) {
	labels := map[string]string{
		"org.opencontainers.image.version":  "1.9.0",
		"org.opencontainers.image.revision": "aabfee69b6d0634d3a2edee97574ab0a4f9483ff",
	}
	cases := []struct {
		override, image string
		labels          map[string]string
		wantV, wantSrc  string
	}{
		{"2.0.2", "x/y:latest", labels, "2.0.2", SourceManual},
		{"", "jxxghp/moviepilot-v3:3.2.17", labels, "3.2.17", SourceImageTag},
		{"", "emby/embyserver:4.10.2.0-amd64", nil, "4.10.2.0-amd64", SourceImageTag},
		{"", "jeessy/ddns-go:latest", labels, "1.9.0", SourceLabel},
		{"", "ghcr.io/liuziyi16/leopanel:latest",
			map[string]string{"org.opencontainers.image.revision": labels["org.opencontainers.image.revision"]},
			"aabfee6", SourceRevision},
		{"", "linuxserver/qbittorrent:latest", nil, "", ""},
		{"", "localhost:5000/x", nil, "", ""},
		{"", "x/y@sha256:deadbeef", nil, "", ""},
	}
	for _, c := range cases {
		v, src := ResolveCurrentVersion(c.override, c.image, c.labels)
		if v != c.wantV || src != c.wantSrc {
			t.Errorf("Resolve(%q,%q) = %q,%q want %q,%q",
				c.override, c.image, v, src, c.wantV, c.wantSrc)
		}
	}
}

func rel(tag string, pre bool) store.Release {
	return store.Release{Tag: tag, Prerelease: pre}
}

func TestLag(t *testing.T) {
	releases := []store.Release{
		rel("v0.1.6638", false),
		rel("v0.1.6600-canary", false),
		rel("v0.1.6500", true),
		rel("v0.1.6400", false),
		rel("v0.1.6166", false),
		rel("v0.1.6000", false),
	}
	if n, known, capped := Lag(releases, "0.1.6166"); !known || capped || n != 2 {
		t.Errorf("lag = %d known=%v capped=%v, want 2,true,false", n, known, capped)
	}
	if n, known, _ := Lag(releases, "v0.1.6638"); !known || n != 0 {
		t.Errorf("up-to-date lag = %d known=%v, want 0,true", n, known)
	}
	if _, known, _ := Lag(releases, "aabfee6"); known {
		t.Error("revision current must be unknown lag")
	}
	if _, known, _ := Lag(nil, "1.0.0"); known {
		t.Error("no releases must be unknown lag")
	}
	// Full retained window all newer -> capped floor.
	many := make([]store.Release, ReleaseRetention)
	for i := range many {
		many[i] = rel(fmt.Sprintf("v2.0.%d", ReleaseRetention-i), false)
	}
	if n, known, capped := Lag(many, "1.0.0"); !known || !capped || n != ReleaseRetention {
		t.Errorf("capped lag = %d known=%v capped=%v", n, known, capped)
	}
}
