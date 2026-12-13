package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// TestGroupDisplayModeMigrationAndRoundtrip: a pre-display_mode
// database migrates to 'card', and create/update round-trip both
// modes (” normalizes to 'card').
func TestGroupDisplayModeMigrationAndRoundtrip(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "leopanel.db"))
	if err != nil {
		t.Fatal(err)
	}
	oldSchema := `
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL DEFAULT '');
CREATE TABLE groups (
	id   INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	sort INTEGER NOT NULL DEFAULT 0
);
INSERT INTO meta(key, value) VALUES('seeded', '1');
INSERT INTO groups(name, sort) VALUES('旧分组', 0);
`
	if _, err := db.Exec(oldSchema); err != nil {
		t.Fatal(err)
	}
	db.Close()

	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	groups, err := st.ListGroups()
	if err != nil || len(groups) != 1 || groups[0].DisplayMode != "card" {
		t.Fatalf("migrated groups = %+v err=%v", groups, err)
	}

	compact, err := st.CreateGroup("书签组", "", "", false, "compact")
	if err != nil || compact.DisplayMode != "compact" {
		t.Fatalf("create compact = %+v err=%v", compact, err)
	}
	def, err := st.CreateGroup("默认组", "", "", false, "")
	if err != nil || def.DisplayMode != "card" {
		t.Fatalf("create '' = %+v err=%v", def, err)
	}

	mode := "card"
	updated, err := st.UpdateGroup(compact.ID, GroupPatch{DisplayMode: &mode})
	if err != nil || updated.DisplayMode != "card" {
		t.Fatalf("patch to card = %+v err=%v", updated, err)
	}
	mode = "compact"
	updated, err = st.UpdateGroup(compact.ID, GroupPatch{DisplayMode: &mode})
	if err != nil || updated.DisplayMode != "compact" {
		t.Fatalf("patch to compact = %+v err=%v", updated, err)
	}
	// Rename-only patch keeps the mode.
	name := "改名书签组"
	updated, err = st.UpdateGroup(compact.ID, GroupPatch{Name: &name})
	if err != nil || updated.DisplayMode != "compact" {
		t.Fatalf("rename keeps mode = %+v err=%v", updated, err)
	}
}

// TestCreateGroupsAndCardsBatch: new + reused groups in one tx, card
// sort continues after existing cards.
func TestCreateGroupsAndCardsBatch(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	existing, err := st.CreateGroup("已有组", "", "", false, "compact")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateCard(Card{GroupID: existing.ID, Name: "旧卡"}); err != nil {
		t.Fatal(err)
	}

	groupsCreated, cardsCreated, err := st.CreateGroupsAndCards([]GroupCards{
		{Group: existing, Cards: []Card{
			{Name: "A", LanURL: "https://a.example.com", IconStyle: "online"},
			{Name: "B", LanURL: "https://b.example.com", IconStyle: "online"},
		}},
		{Group: Group{Name: "新组", DisplayMode: "compact"}, Cards: []Card{
			{Name: "C", LanURL: "https://c.example.com", IconStyle: "online"},
		}},
	})
	if err != nil || groupsCreated != 1 || cardsCreated != 3 {
		t.Fatalf("batch = %d groups %d cards err=%v", groupsCreated, cardsCreated, err)
	}
	cards, err := st.ListCards()
	if err != nil || len(cards) != 4 {
		t.Fatalf("cards = %+v err=%v", cards, err)
	}
	byName := map[string]Card{}
	for _, c := range cards {
		byName[c.Name] = c
	}
	if byName["A"].Sort != 1 || byName["B"].Sort != 2 {
		t.Errorf("appended sort = A:%d B:%d, want 1/2", byName["A"].Sort, byName["B"].Sort)
	}
	if byName["C"].GroupID == existing.ID || byName["C"].Size != "1x2" {
		t.Errorf("new group card = %+v", byName["C"])
	}
	groups, _ := st.ListGroups()
	found := false
	for _, g := range groups {
		if g.Name == "新组" && g.DisplayMode == "compact" {
			found = true
		}
	}
	if !found {
		t.Errorf("new compact group missing: %+v", groups)
	}
}
