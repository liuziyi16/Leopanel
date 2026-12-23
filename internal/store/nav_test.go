package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// TestMigrationFromOldSchema builds a pre-optimization database (old
// groups/cards columns only) and verifies Open adds the new columns
// with defaults, preserving existing rows.
func TestMigrationFromOldSchema(t *testing.T) {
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
CREATE TABLE cards (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	group_id INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
	name     TEXT NOT NULL,
	icon     TEXT NOT NULL DEFAULT '',
	lan_url  TEXT NOT NULL DEFAULT '',
	wan_url  TEXT NOT NULL DEFAULT '',
	note     TEXT NOT NULL DEFAULT '',
	sort     INTEGER NOT NULL DEFAULT 0
);
INSERT INTO meta(key, value) VALUES('seeded', '1');
INSERT INTO groups(name, sort) VALUES('旧分组', 0), ('第二组', 1);
INSERT INTO cards(group_id, name, icon, lan_url, sort)
	VALUES(1, '旧卡片', '🗂️', 'http://192.168.1.10:8090', 0);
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
	if err != nil || len(groups) != 2 {
		t.Fatalf("groups = %+v err=%v", groups, err)
	}
	if groups[0].Collapsed {
		t.Error("migrated group should default collapsed=false")
	}
	if groups[0].Icon != "" || groups[0].IconStyle != "" || groups[0].HideTitle {
		t.Errorf("migrated group icon defaults = %+v", groups[0])
	}
	cards, err := st.ListCards()
	if err != nil || len(cards) != 1 {
		t.Fatalf("cards = %+v err=%v", cards, err)
	}
	c := cards[0]
	if c.Name != "旧卡片" || c.Size != "1x2" || c.ContainerName != "" ||
		c.IconStyle != "" || c.CustomURL != "" {
		t.Errorf("migrated card = %+v", c)
	}

	// New fields round-trip through CRUD.
	c.ContainerName = "nocodb"
	c.Size = "2x2"
	c.IconStyle = "image"
	c.CustomURL = "/api/card-icon/abc.png"
	updated, err := st.UpdateCard(c)
	if err != nil {
		t.Fatal(err)
	}
	// custom-only legacy address normalizes into otherUrls[0]/wanUrl mirror
	if updated.ContainerName != "nocodb" || updated.Size != "2x2" ||
		updated.IconStyle != "image" || len(updated.OtherURLs) != 1 ||
		updated.OtherURLs[0] != "/api/card-icon/abc.png" || updated.WanURL != "/api/card-icon/abc.png" {
		t.Errorf("updated card = %+v", updated)
	}
	created, err := st.CreateCard(Card{GroupID: 1, Name: "新卡", Size: "1x1",
		IconStyle: "text", ContainerName: "emby"})
	if err != nil || created.Size != "1x1" || created.ContainerName != "emby" {
		t.Errorf("created = %+v err=%v", created, err)
	}
	def, err := st.CreateCard(Card{GroupID: 1, Name: "默认尺寸"})
	if err != nil || def.Size != "1x2" {
		t.Errorf("default size = %+v err=%v", def, err)
	}

	// Partial group update: collapsed only, then name only.
	yes := true
	g, err := st.UpdateGroup(1, GroupPatch{Collapsed: &yes})
	if err != nil || !g.Collapsed || g.Name != "旧分组" {
		t.Errorf("collapse = %+v err=%v", g, err)
	}
	name := "改名组"
	g, err = st.UpdateGroup(1, GroupPatch{Name: &name})
	if err != nil || g.Name != "改名组" || !g.Collapsed {
		t.Errorf("rename keeps collapsed = %+v err=%v", g, err)
	}
	if _, err := st.UpdateGroup(9999, GroupPatch{Collapsed: &yes}); err != ErrNotFound {
		t.Errorf("update missing group err = %v", err)
	}

	// Group icon + hide-title round-trip; partial update keeps the rest.
	icon, iconStyle := "🐳", "text"
	g, err = st.UpdateGroup(1, GroupPatch{Icon: &icon, IconStyle: &iconStyle, HideTitle: &yes})
	if err != nil || g.Icon != "🐳" || g.IconStyle != "text" || !g.HideTitle || g.Name != "改名组" {
		t.Errorf("group icon = %+v err=%v", g, err)
	}
	createdGroup, err := st.CreateGroup("图标组", "/api/iconify/icon?name=mdi%3Ahome", "online", true, "compact")
	if err != nil || createdGroup.IconStyle != "online" || !createdGroup.HideTitle ||
		createdGroup.DisplayMode != "compact" {
		t.Errorf("created group = %+v err=%v", createdGroup, err)
	}

	// MoveGroup reorders and persists sort.
	moved, err := st.MoveGroup(2, 0)
	if err != nil || moved.Sort != 0 {
		t.Fatalf("move = %+v err=%v", moved, err)
	}
	groups, _ = st.ListGroups()
	if groups[0].ID != 2 || groups[1].ID != 1 ||
		groups[0].Sort != 0 || groups[1].Sort != 1 {
		t.Errorf("order after move = %+v", groups)
	}
	if _, err := st.MoveGroup(9999, 0); err != ErrNotFound {
		t.Errorf("move missing group err = %v", err)
	}

	// Reopening is idempotent (columns already exist).
	st.Close()
	st2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if cards, err := st2.ListCards(); err != nil || len(cards) != 3 {
		t.Errorf("after reopen cards = %d err=%v", len(cards), err)
	}
}
