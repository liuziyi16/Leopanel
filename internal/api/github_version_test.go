package api

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/liuziyi16/leopanel/internal/store"
)

// fakeDockerSocket serves the two Docker endpoints enrichGithubRepos
// uses: container list and image inspect (labels).
func fakeDockerSocket(t *testing.T) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "docker.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/containers/json", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[
			{"Id":"1","Names":["/magpie"],"Image":"yetone/magpie:0.1.6166","State":"running","Status":"Up","Labels":{},"Ports":[]},
			{"Id":"2","Names":["/ddns-go"],"Image":"jeessy/ddns-go:latest","State":"running","Status":"Up","Labels":{},"Ports":[]},
			{"Id":"3","Names":["/leopanel"],"Image":"ghcr.io/liuziyi16/leopanel:latest","State":"running","Status":"Up","Labels":{},"Ports":[]}
		]`))
	})
	mux.HandleFunc("/images/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/images/jeessy/ddns-go:latest/json":
			w.Write([]byte(`{"Config":{"Labels":{"org.opencontainers.image.version":"v6.13.2"}}}`))
		case "/images/ghcr.io/liuziyi16/leopanel:latest/json":
			w.Write([]byte(`{"Config":{"Labels":{"org.opencontainers.image.revision":"aabfee69b6d0634d3a2edee97574ab0a4f9483ff"}}}`))
		default:
			w.Write([]byte(`{"Config":{"Labels":{}}}`))
		}
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return sock
}

func TestEnrichGithubRepos(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(st, nil, fakeDockerSocket(t))

	repos := []store.GithubRepo{
		{FullName: "yetone/magpie", ContainerName: "magpie", Releases: []store.Release{
			{Tag: "v0.1.6638"}, {Tag: "v0.1.6400"}, {Tag: "v0.1.6166"},
		}},
		{FullName: "jeessy/ddns-go", ContainerName: "ddns-go", Releases: []store.Release{
			{Tag: "v6.13.2"},
		}},
		{FullName: "liuziyi16/Leopanel", ContainerName: "leopanel"},
		{FullName: "hslr-s/sun-panel", VersionOverride: "2.0.2", Releases: []store.Release{
			{Tag: "v2.0.2"},
		}},
		{FullName: "huiyadanli/RevokeMsgPatcher"},
	}
	out := s.enrichGithubRepos(context.Background(), repos)

	if out[0].CurrentVersion != "0.1.6166" || out[0].CurrentSource != "image-tag" ||
		out[0].LagCount == nil || *out[0].LagCount != 2 {
		t.Errorf("magpie enrich = %+v lag=%v", out[0], out[0].LagCount)
	}
	if out[1].CurrentVersion != "v6.13.2" || out[1].CurrentSource != "image-label" ||
		out[1].LagCount == nil || *out[1].LagCount != 0 {
		t.Errorf("ddns-go enrich = %+v", out[1])
	}
	if out[2].CurrentVersion != "aabfee6" || out[2].CurrentSource != "revision" ||
		out[2].LagCount != nil {
		t.Errorf("leopanel enrich = %+v", out[2])
	}
	if out[3].CurrentSource != "manual" || out[3].LagCount == nil || *out[3].LagCount != 0 {
		t.Errorf("manual enrich = %+v", out[3])
	}
	if out[4].CurrentVersion != "" || out[4].LagCount != nil {
		t.Errorf("unbound enrich = %+v", out[4])
	}
}
