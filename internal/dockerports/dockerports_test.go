package dockerports

import (
	"testing"

	"github.com/liuziyi16/leopanel/internal/store"
)

func TestApplyBlocklistAndConflicts(t *testing.T) {
	containers := []Container{
		{Name: "app", State: "running", Ports: []PortMapping{{HostPort: 8080, ContainerPort: 80, Proto: "tcp"}}},
		{Name: "backup", State: "running", Image: "backup:latest", Ports: []PortMapping{{HostPort: 8080, ContainerPort: 8080, Proto: "tcp"}}},
		{Name: "db", State: "running", Ports: []PortMapping{{HostPort: 5432, ContainerPort: 5432, Proto: "tcp"}}},
	}
	visible, blocked := applyBlocklist(containers, []string{"backup", "gone"}, false)
	if len(visible) != 2 {
		t.Fatalf("visible = %d, want 2", len(visible))
	}
	if len(blocked) != 2 || blocked[0].Name != "backup" || !blocked[0].Exists || blocked[0].PortCount != 1 {
		t.Fatalf("blocked = %+v", blocked)
	}
	if blocked[1].Name != "gone" || blocked[1].Exists {
		t.Fatalf("gone entry = %+v", blocked[1])
	}
	// Blocked container sharing 8080 must not create a conflict.
	if c := conflicts(visible, []store.ManualPort{}); len(c) != 0 {
		t.Errorf("conflicts = %v, want none", c)
	}
	// includeBlocked keeps it flagged, still excluded from conflicts.
	visible2, _ := applyBlocklist(containers, []string{"backup"}, true)
	if len(visible2) != 3 {
		t.Fatalf("visible2 = %d, want 3", len(visible2))
	}
	found := false
	for _, c := range visible2 {
		if c.Name == "backup" && c.Blocked {
			found = true
		}
	}
	if !found {
		t.Error("backup not flagged blocked")
	}
	if c := conflicts(visible2, []store.ManualPort{}); len(c) != 0 {
		t.Errorf("conflicts with includeBlocked = %v, want none", c)
	}
	// Sanity: without blocklist the shared port conflicts.
	if c := conflicts(containers, []store.ManualPort{}); len(c) != 1 || c[0] != 8080 {
		t.Errorf("conflicts unblocked = %v, want [8080]", c)
	}
}

func TestConflictsProtoAndIPAware(t *testing.T) {
	containers := []Container{
		{Name: "a", State: "running", Ports: []PortMapping{{HostPort: 53, Proto: "tcp", HostIP: "0.0.0.0"}}},
		{Name: "b", State: "running", Ports: []PortMapping{{HostPort: 53, Proto: "udp", HostIP: "0.0.0.0"}}},
		{Name: "c", State: "running", Ports: []PortMapping{{HostPort: 8080, Proto: "tcp", HostIP: "127.0.0.1"}}},
		{Name: "d", State: "running", Ports: []PortMapping{{HostPort: 8080, Proto: "tcp", HostIP: "192.168.1.2"}}},
		{Name: "e", State: "running", Ports: []PortMapping{{HostPort: 9000, Proto: "tcp", HostIP: "0.0.0.0"}}},
		{Name: "f", State: "running", Ports: []PortMapping{{HostPort: 9000, Proto: "tcp", HostIP: "192.168.1.2"}}},
	}
	got := conflicts(containers, nil)
	if len(got) != 1 || got[0] != 9000 {
		t.Fatalf("conflicts = %v, want [9000] only", got)
	}
}
