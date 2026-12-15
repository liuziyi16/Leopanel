package store

import (
	"errors"
	"testing"
)

func TestCardUsageRankingAndReset(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	groups, _ := st.ListGroups()
	gid := groups[0].ID
	a, _ := st.CreateCard(Card{GroupID: gid, Name: "A", LanURL: "http://a.local"})
	b, _ := st.CreateCard(Card{GroupID: gid, Name: "B", LanURL: "http://b.local"})
	c, _ := st.CreateCard(Card{GroupID: gid, Name: "C", LanURL: "http://c.local"})

	if usage, err := st.ListCardUsage(48); err != nil || len(usage) != 0 {
		t.Fatalf("empty usage = %+v err=%v", usage, err)
	}
	// B clicked twice (older), A twice (newer), C once.
	st.RecordCardClick(b.ID, "2026-12-15T01:00:00Z")
	st.RecordCardClick(b.ID, "2026-12-15T02:00:00Z")
	st.RecordCardClick(a.ID, "2026-12-15T03:00:00Z")
	u, err := st.RecordCardClick(a.ID, "2026-12-15T04:00:00Z")
	if err != nil || u.ClickCount != 2 || u.LastUsedAt != "2026-12-15T04:00:00Z" {
		t.Fatalf("record A = %+v err=%v", u, err)
	}
	st.RecordCardClick(c.ID, "2026-12-15T05:00:00Z")

	usage, err := st.ListCardUsage(48)
	if err != nil || len(usage) != 3 {
		t.Fatalf("usage = %+v err=%v", usage, err)
	}
	// Count desc; A/B tie at 2 broken by recency (A newer); C last.
	if usage[0].CardID != a.ID || usage[1].CardID != b.ID || usage[2].CardID != c.ID {
		t.Fatalf("ranking = %+v, want A,B,C", usage)
	}
	if limited, _ := st.ListCardUsage(2); len(limited) != 2 {
		t.Fatalf("limit 2 = %+v", limited)
	}

	// Unknown card: no orphan row.
	if _, err := st.RecordCardClick(99999, "2026-12-15T06:00:00Z"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown card err = %v, want ErrNotFound", err)
	}

	// Per-card removal, then card deletion cascades, then full reset.
	if err := st.RemoveCardUsage(c.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteCard(b.ID); err != nil {
		t.Fatal(err)
	}
	usage, _ = st.ListCardUsage(48)
	if len(usage) != 1 || usage[0].CardID != a.ID {
		t.Fatalf("after remove+delete = %+v, want only A", usage)
	}
	if err := st.ResetCardUsage(); err != nil {
		t.Fatal(err)
	}
	if usage, _ := st.ListCardUsage(48); len(usage) != 0 {
		t.Fatalf("after reset = %+v", usage)
	}
}
