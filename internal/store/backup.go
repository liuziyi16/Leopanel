package store

import (
	"encoding/json"
	"fmt"
)

// BackupData is the validated payload of a config export/import
// (groups + cards + widget instances + non-secret settings).
// Settings is a raw key/value map; the api layer decides which keys
// are exportable (never secrets/keys/tokens/password) and validates
// values before they reach the store.
type BackupData struct {
	Groups   []Group
	Cards    []Card
	Widgets  []WidgetInstance
	Settings map[string]string
}

// ApplyBackup writes a backup in one transaction. In replace mode the
// existing groups/cards/widgets are deleted first; in merge mode the
// imported rows are appended with fresh ids (group references are
// remapped, sort order preserved after the existing rows). Settings
// are upserted in both modes. Card.GroupID must reference an exported
// group id; anything else aborts the whole import.
func (s *Store) ApplyBackup(data BackupData, replace bool) error {
	if err := s.EnsureWidgetTables(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	groupSortOffset, widgetSortOffset := 0, 0
	if replace {
		// Cards cascade with groups, but delete explicitly so the
		// intent survives any future FK change.
		for _, stmt := range []string{
			`DELETE FROM cards`,
			`DELETE FROM groups`,
			`DELETE FROM widget_instances`,
		} {
			if _, err := tx.Exec(stmt); err != nil {
				return err
			}
		}
	} else {
		var maxSort int
		if err := tx.QueryRow(
			`SELECT COALESCE(MAX(sort), -1) FROM groups`).Scan(&maxSort); err != nil {
			return err
		}
		groupSortOffset = maxSort + 1
		if err := tx.QueryRow(
			`SELECT COALESCE(MAX(sort), -1) FROM widget_instances`).Scan(&maxSort); err != nil {
			return err
		}
		widgetSortOffset = maxSort + 1
	}

	groupIDs := make(map[int64]int64, len(data.Groups))
	for _, g := range data.Groups {
		collapsed, hideTitle := 0, 0
		if g.Collapsed {
			collapsed = 1
		}
		if g.HideTitle {
			hideTitle = 1
		}
		res, err := tx.Exec(`INSERT INTO groups(name, sort, collapsed, icon, icon_style, hide_title, display_mode)
			VALUES(?, ?, ?, ?, ?, ?, ?)`,
			g.Name, g.Sort+groupSortOffset, collapsed, g.Icon, g.IconStyle, hideTitle,
			NormalizeDisplayMode(g.DisplayMode))
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		groupIDs[g.ID] = id
	}

	for _, c := range data.Cards {
		groupID, ok := groupIDs[c.GroupID]
		if !ok {
			return fmt.Errorf("card %q references unknown group %d", c.Name, c.GroupID)
		}
		size := c.Size
		if size == "" {
			size = "1x2"
		}
		if _, err := tx.Exec(`INSERT INTO cards(group_id, name, icon, lan_url, wan_url, note, sort,
			container_name, size, icon_style, custom_url, open_mode, health_check_off)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			groupID, c.Name, c.Icon, c.LanURL, c.WanURL, c.Note, c.Sort,
			c.ContainerName, size, c.IconStyle, c.CustomURL, c.OpenMode,
			boolInt(c.HealthCheckOff)); err != nil {
			return err
		}
	}

	for _, inst := range data.Widgets {
		params := inst.Params
		if params == nil {
			params = map[string]any{}
		}
		paramsJSON, _ := json.Marshal(params)
		enabled := 0
		if inst.Enabled {
			enabled = 1
		}
		size := inst.Size
		if size == "" {
			size = "1x1"
		}
		if _, err := tx.Exec(`INSERT INTO widget_instances(widget_id, params_json, sort, enabled, size)
			VALUES(?, ?, ?, ?, ?)`,
			inst.WidgetID, string(paramsJSON), inst.Sort+widgetSortOffset, enabled, size); err != nil {
			return err
		}
	}

	for key, value := range data.Settings {
		if _, err := tx.Exec(`INSERT INTO settings(key, value) VALUES(?, ?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value); err != nil {
			return err
		}
	}
	return tx.Commit()
}
