package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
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
	// ImportantDates is nil when the backup file has no
	// importantDates field (backups from before the feature):
	// import then leaves existing entries untouched in both modes.
	// A non-nil (possibly empty) slice is authoritative: merge
	// appends with dedupe, replace swaps the whole set.
	ImportantDates []ImportantDate
	// IpLabels nil = old backup, leave existing labels (card label
	// references are dropped); non-nil is authoritative with id
	// remapping onto existing same name+host labels in merge mode.
	IpLabels []IpLabel
}

// BackupSnapshot reads groups/cards/widget instances in a single
// read transaction so an export cannot mix states from before and
// after a concurrent edit (e.g. a card pointing at a group that is
// not in the export).
func (s *Store) BackupSnapshot() (groups []Group, cards []Card, widgets []WidgetInstance, dates []ImportantDate, err error) {
	if err := s.EnsureWidgetTables(); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := s.EnsureImportantDateTables(); err != nil {
		return nil, nil, nil, nil, err
	}
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		// Some drivers reject options; fall back to a plain tx,
		// which still gives one consistent snapshot in SQLite.
		tx, err = s.db.Begin()
		if err != nil {
			return nil, nil, nil, nil, err
		}
	}
	defer tx.Rollback()

	groups = []Group{}
	rows, err := tx.Query(`SELECT ` + groupCols + ` FROM groups ORDER BY sort, id`)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for rows.Next() {
		g, err := scanGroup(rows.Scan)
		if err != nil {
			rows.Close()
			return nil, nil, nil, nil, err
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, nil, nil, err
	}
	rows.Close()

	cards = []Card{}
	rows, err = tx.Query(`SELECT ` + cardCols + ` FROM cards ORDER BY group_id, sort, id`)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for rows.Next() {
		c, err := scanCard(rows.Scan)
		if err != nil {
			rows.Close()
			return nil, nil, nil, nil, err
		}
		cards = append(cards, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, nil, nil, err
	}
	rows.Close()

	widgets = []WidgetInstance{}
	rows, err = tx.Query(`SELECT ` + widgetInstanceCols + ` FROM widget_instances ORDER BY sort, id`)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for rows.Next() {
		inst, err := scanWidgetInstance(rows)
		if err != nil {
			rows.Close()
			return nil, nil, nil, nil, err
		}
		widgets = append(widgets, inst)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, nil, nil, err
	}
	rows.Close()

	dates = []ImportantDate{}
	rows, err = tx.Query(`SELECT ` + importantDateCols + ` FROM important_dates ORDER BY id`)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for rows.Next() {
		d, err := scanImportantDate(rows.Scan)
		if err != nil {
			rows.Close()
			return nil, nil, nil, nil, err
		}
		// Computed fields are export-time decoration; import
		// recomputes them and ignores the file's values.
		d.computeNext(time.Now())
		dates = append(dates, d)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, nil, nil, err
	}
	rows.Close()
	return groups, cards, widgets, dates, tx.Commit()
}

// BackupResult reports what an import actually wrote.
type BackupResult struct {
	Groups            int
	Cards             int
	Widgets           int
	ImportantDates    int
	IpLabels          int
	SkippedDuplicates int
}

// backupCardKey is the merge-dedupe identity of a card within its
// group: container binding wins, then the first non-empty URL
// (normalized), then the name for URL-less cards.
func backupCardKey(groupName string, c Card) string {
	if name := strings.TrimSpace(c.ContainerName); name != "" {
		return groupName + "\x00container\x00" + name
	}
	for _, raw := range append([]string{c.LanURL, c.WanURL, c.CustomURL}, c.LabelUrls...) {
		if u := strings.TrimSpace(raw); u != "" {
			return groupName + "\x00url\x00" +
				strings.TrimSuffix(strings.ToLower(u), "/")
		}
	}
	return groupName + "\x00name\x00" + strings.TrimSpace(c.Name)
}

// ApplyBackup writes a backup in one transaction. In replace mode the
// existing groups/cards/widgets are deleted first; in merge mode
// imported groups reuse a same-name existing group and cards that
// duplicate an existing (or earlier-in-file) card — same group name +
// container/URL — are skipped and counted instead of piling up on
// every re-import. Important dates follow the same idea (dedupe by
// title+kind+rule); a nil ImportantDates (old backup) leaves the
// existing entries untouched in both modes. Settings are upserted in
// both modes. Card.GroupID must reference an exported group id;
// anything else aborts the whole import.
func (s *Store) ApplyBackup(data BackupData, replace bool) (BackupResult, error) {
	var result BackupResult
	if err := s.EnsureWidgetTables(); err != nil {
		return result, err
	}
	if err := s.EnsureImportantDateTables(); err != nil {
		return result, err
	}
	if err := s.EnsureIpLabelTable(); err != nil {
		return result, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	groupSortOffset, widgetSortOffset := 0, 0
	existingGroupByName := map[string]int64{}
	seenCards := map[string]bool{}
	boundContainers := map[string]bool{}
	if replace {
		// Cards cascade with groups, but delete explicitly so the
		// intent survives any future FK change.
		stmts := []string{
			`DELETE FROM cards`,
			`DELETE FROM groups`,
			`DELETE FROM widget_instances`,
		}
		if data.IpLabels != nil {
			stmts = append(stmts, `DELETE FROM ip_labels`)
		}
		if data.ImportantDates != nil {
			// Only a backup that carries the field may wipe the
			// existing entries; old backups leave them alone.
			stmts = append(stmts, `DELETE FROM important_dates`)
		}
		for _, stmt := range stmts {
			if _, err := tx.Exec(stmt); err != nil {
				return result, err
			}
		}
	} else {
		var maxSort int
		if err := tx.QueryRow(
			`SELECT COALESCE(MAX(sort), -1) FROM groups`).Scan(&maxSort); err != nil {
			return result, err
		}
		groupSortOffset = maxSort + 1
		if err := tx.QueryRow(
			`SELECT COALESCE(MAX(sort), -1) FROM widget_instances`).Scan(&maxSort); err != nil {
			return result, err
		}
		widgetSortOffset = maxSort + 1

		rows, err := tx.Query(`SELECT id, name FROM groups ORDER BY sort, id`)
		if err != nil {
			return result, err
		}
		groupNameByID := map[int64]string{}
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				rows.Close()
				return result, err
			}
			groupNameByID[id] = name
			if _, ok := existingGroupByName[name]; !ok {
				existingGroupByName[name] = id
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return result, err
		}
		rows.Close()

		rows, err = tx.Query(`SELECT ` + cardCols + ` FROM cards`)
		if err != nil {
			return result, err
		}
		for rows.Next() {
			c, err := scanCard(rows.Scan)
			if err != nil {
				rows.Close()
				return result, err
			}
			seenCards[backupCardKey(groupNameByID[c.GroupID], c)] = true
			if name := strings.TrimSpace(c.ContainerName); name != "" {
				boundContainers[name] = true
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return result, err
		}
		rows.Close()
	}

	// IP labels: remap file ids to row ids. Merge reuses an existing
	// same name+host label; replace starts from an empty table.
	labelIDs := map[int64]int64{}
	if data.IpLabels != nil {
		existing := map[string]int64{}
		if !replace {
			rows, err := tx.Query(`SELECT id, name, host FROM ip_labels`)
			if err != nil {
				return result, err
			}
			for rows.Next() {
				var id int64
				var name, host string
				if err := rows.Scan(&id, &name, &host); err != nil {
					rows.Close()
					return result, err
				}
				existing[name+"\x00"+host] = id
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return result, err
			}
			rows.Close()
		}
		for _, l := range data.IpLabels {
			if id, ok := existing[l.Name+"\x00"+l.Host]; ok {
				labelIDs[l.ID] = id
				continue
			}
			res, err := tx.Exec(`INSERT INTO ip_labels(name, host, sort) VALUES(?, ?, ?)`,
				l.Name, l.Host, l.Sort)
			if err != nil {
				return result, err
			}
			id, _ := res.LastInsertId()
			labelIDs[l.ID] = id
			existing[l.Name+"\x00"+l.Host] = id
			result.IpLabels++
		}
	}

	groupIDs := make(map[int64]int64, len(data.Groups))
	groupNames := make(map[int64]string, len(data.Groups))
	for _, g := range data.Groups {
		groupNames[g.ID] = g.Name
		if existingID, ok := existingGroupByName[g.Name]; ok && !replace {
			groupIDs[g.ID] = existingID
			continue
		}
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
			return result, err
		}
		id, _ := res.LastInsertId()
		groupIDs[g.ID] = id
		if !replace {
			existingGroupByName[g.Name] = id
		}
		result.Groups++
	}

	for _, c := range data.Cards {
		groupID, ok := groupIDs[c.GroupID]
		if !ok {
			return result, fmt.Errorf("card %q references unknown group %d", c.Name, c.GroupID)
		}
		key := backupCardKey(groupNames[c.GroupID], c)
		container := strings.TrimSpace(c.ContainerName)
		if seenCards[key] || (container != "" && boundContainers[container]) {
			result.SkippedDuplicates++
			continue
		}
		seenCards[key] = true
		if container != "" {
			boundContainers[container] = true
		}
		size := c.Size
		if size == "" {
			size = "1x2"
		}
		c.NormalizeAddresses()
		remapped := []int64{}
		for _, lid := range c.IpLabelIds {
			if nid, ok := labelIDs[lid]; ok {
				remapped = append(remapped, nid)
			}
		}
		if _, err := tx.Exec(`INSERT INTO cards(group_id, name, icon, lan_url, wan_url, note, sort,
			container_name, size, icon_style, custom_url, open_mode, health_check_off, other_urls,
			ip_label_ids, label_port, label_scheme)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			groupID, c.Name, c.Icon, c.LanURL, c.WanURL, c.Note, c.Sort,
			c.ContainerName, size, c.IconStyle, c.CustomURL, c.OpenMode,
			boolInt(c.HealthCheckOff), MarshalOtherURLs(c.OtherURLs),
			MarshalIpLabelIds(remapped), c.LabelPort, c.LabelScheme); err != nil {
			return result, err
		}
		result.Cards++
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
			return result, err
		}
		result.Widgets++
	}

	if data.ImportantDates != nil {
		// Merge dedupe identity: title + kind + rule (same rule in
		// replace mode for duplicates inside the file itself).
		seen := map[string]bool{}
		if !replace {
			rows, err := tx.Query(`SELECT ` + importantDateCols + ` FROM important_dates`)
			if err != nil {
				return result, err
			}
			for rows.Next() {
				d, err := scanImportantDate(rows.Scan)
				if err != nil {
					rows.Close()
					return result, err
				}
				if in, verr := ValidateImportantDateInput(d.input()); verr == nil {
					seen[importantDateRuleKey(in)] = true
				}
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return result, err
			}
			rows.Close()
		}
		now := time.Now().UTC().Format(time.RFC3339)
		for _, d := range data.ImportantDates {
			in, err := ValidateImportantDateInput(d.input())
			if err != nil {
				return result, err
			}
			key := importantDateRuleKey(in)
			if seen[key] {
				result.SkippedDuplicates++
				continue
			}
			seen[key] = true
			createdAt, updatedAt := d.CreatedAt, d.UpdatedAt
			if createdAt == "" {
				createdAt = now
			}
			if updatedAt == "" {
				updatedAt = createdAt
			}
			if _, err := tx.Exec(`INSERT INTO important_dates
				(title, who, type, kind, recurrence, year, month, day,
				 lunar_month, lunar_day, lunar_leap, weekday, nth, jieqi_name,
				 note, tip, remind_days_before, created_at, updated_at)
				VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				in.Title, in.Who, in.Type, in.Kind, in.Recurrence,
				nullInt(in.Year), nullInt(in.Month), nullInt(in.Day),
				nullInt(in.LunarMonth), nullInt(in.LunarDay), boolInt(in.LunarLeap),
				nullInt(in.Weekday), nullInt(in.Nth), in.JieqiName,
				in.Note, in.Tip, in.RemindDaysBefore, createdAt, updatedAt); err != nil {
				return result, err
			}
			result.ImportantDates++
		}
	}

	for key, value := range data.Settings {
		if _, err := tx.Exec(`INSERT INTO settings(key, value) VALUES(?, ?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value); err != nil {
			return result, err
		}
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}
