package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// applyBackupV2 writes the v2 backup categories inside ApplyBackup's
// transaction. Semantics mirror the v1 categories: a nil slice (old
// backup) leaves existing data untouched in both modes; merge
// appends with identity dedupe (existing rows are never updated, so
// re-importing the panel's own export is a no-op); replace swaps the
// whole set. Within-file duplicates dedupe in both modes and count
// toward SkippedDuplicates.
func applyBackupV2(tx *sql.Tx, data BackupData, replace bool, result *BackupResult) error {
	if err := applyBackupTodos(tx, data, replace, result); err != nil {
		return err
	}
	if err := applyBackupIntegrations(tx, data, replace, result); err != nil {
		return err
	}
	if err := applyBackupCerts(tx, data, replace, result); err != nil {
		return err
	}
	if err := applyBackupGithubRepos(tx, data, replace, result); err != nil {
		return err
	}
	if err := applyBackupPorts(tx, data, replace, result); err != nil {
		return err
	}
	return applyBackupNotifications(tx, data, replace, result)
}

// maxSortPlusOne is the merge sort offset for a table (append after
// existing rows); 0 in replace mode / on an empty table.
func maxSortPlusOne(tx *sql.Tx, table string) (int, error) {
	var maxSort int
	err := tx.QueryRow(`SELECT COALESCE(MAX(sort), -1) FROM ` + table).Scan(&maxSort)
	return maxSort + 1, err
}

// --- todos ---

// backupTodoKey is the merge-dedupe identity of a todo: its list
// name, its parent's identity (recursive), title, due/my-day and
// creation time. Two distinct tasks that share all of these are
// indistinguishable in a backup and dedupe to one; editing a task
// after export keeps its identity, so re-importing the old file
// never resurrects the pre-edit copy.
func backupTodoKey(listName, parentKey string, t BackupTodo) string {
	return strings.Join([]string{
		listName, parentKey, t.Title, t.DueAt, t.MyDayDate, t.CreatedAt,
	}, "\x00")
}

func applyBackupTodos(tx *sql.Tx, data BackupData, replace bool, result *BackupResult) error {
	if data.TodoLists == nil {
		return nil
	}
	if replace {
		if _, err := tx.Exec(`DELETE FROM todos`); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM todo_lists`); err != nil {
			return err
		}
	}

	// Existing lists by name (merge dedupe + todo identity).
	listIDByName := map[string]int64{}
	listNameByID := map[int64]string{}
	if !replace {
		rows, err := tx.Query(`SELECT id, name FROM todo_lists ORDER BY sort, id`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				rows.Close()
				return err
			}
			listNameByID[id] = name
			if _, ok := listIDByName[name]; !ok {
				listIDByName[name] = id
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}

	sortOffset := 0
	if !replace {
		var err error
		if sortOffset, err = maxSortPlusOne(tx, "todo_lists"); err != nil {
			return err
		}
	}
	listIDs := map[int64]int64{} // file list id -> row id
	fileListName := map[int64]string{}
	for _, l := range data.TodoLists {
		fileListName[l.ID] = l.Name
		if id, ok := listIDByName[l.Name]; ok {
			listIDs[l.ID] = id
			result.SkippedDuplicates++
			continue
		}
		res, err := tx.Exec(`INSERT INTO todo_lists(name, color, sort) VALUES(?, ?, ?)`,
			l.Name, l.Color, l.Sort+sortOffset)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		listIDs[l.ID] = id
		listIDByName[l.Name] = id
		listNameByID[id] = l.Name
		result.TodoLists++
	}

	if data.Todos != nil {
		// Identity of existing todos (merge): parent chains resolve
		// through existing rows; a parent outside the loaded set
		// (corrupt data) keys as root.
		existingByKey := map[string]int64{}
		if !replace {
			type row struct {
				todo     BackupTodo
				listName string
			}
			existing := map[int64]row{}
			rows, err := tx.Query(`SELECT id, list_id, parent_id, title, due_at,
				my_day_date, created_at FROM todos`)
			if err != nil {
				return err
			}
			for rows.Next() {
				var t BackupTodo
				if err := rows.Scan(&t.ID, &t.ListID, &t.ParentID, &t.Title,
					&t.DueAt, &t.MyDayDate, &t.CreatedAt); err != nil {
					rows.Close()
					return err
				}
				existing[t.ID] = row{todo: t, listName: listNameByID[t.ListID]}
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			rows.Close()
			keyMemo := map[int64]string{}
			var keyOf func(id int64, depth int) string
			keyOf = func(id int64, depth int) string {
				if k, ok := keyMemo[id]; ok {
					return k
				}
				r, ok := existing[id]
				if !ok || depth > MaxTodoDepth+1 {
					return ""
				}
				parentKey := ""
				if r.todo.ParentID != 0 {
					parentKey = keyOf(r.todo.ParentID, depth+1)
				}
				k := backupTodoKey(r.listName, parentKey, r.todo)
				keyMemo[id] = k
				return k
			}
			for id := range existing {
				existingByKey[keyOf(id, 0)] = id
			}
		}

		// File-side identity keys (parent chain within the file).
		fileByID := map[int64]BackupTodo{}
		for _, t := range data.Todos {
			fileByID[t.ID] = t
		}
		fileKeyMemo := map[int64]string{}
		var fileKeyOf func(t BackupTodo, depth int) string
		fileKeyOf = func(t BackupTodo, depth int) string {
			if k, ok := fileKeyMemo[t.ID]; ok {
				return k
			}
			parentKey := ""
			if t.ParentID != 0 && depth <= MaxTodoDepth+1 {
				if parent, ok := fileByID[t.ParentID]; ok {
					parentKey = fileKeyOf(parent, depth+1)
				}
			}
			k := backupTodoKey(fileListName[t.ListID], parentKey, t)
			fileKeyMemo[t.ID] = k
			return k
		}

		// Insert parents before children (file order is sort order,
		// which need not be topological). The api layer validated
		// the tree (parents exist, same list, depth, no cycles);
		// the pass cap is a defensive bound.
		todoIDs := map[int64]int64{} // file todo id -> row id
		pending := append([]BackupTodo{}, data.Todos...)
		for len(pending) > 0 {
			progressed := false
			rest := pending[:0]
			for _, t := range pending {
				if t.ParentID != 0 {
					if _, done := todoIDs[t.ParentID]; !done {
						rest = append(rest, t)
						continue
					}
				}
				progressed = true
				key := fileKeyOf(t, 0)
				if existingID, dup := existingByKey[key]; dup {
					todoIDs[t.ID] = existingID
					result.SkippedDuplicates++
					continue
				}
				listID, ok := listIDs[t.ListID]
				if !ok {
					return fmt.Errorf("todo %q references unknown list %d", t.Title, t.ListID)
				}
				createdAt := t.CreatedAt
				if createdAt == "" {
					createdAt = time.Now().UTC().Format(time.RFC3339)
				}
				res, err := tx.Exec(`INSERT INTO todos
					(list_id, parent_id, title, note, important, my_day_date,
					 due_at, repeat_rule, remind, done_at, deleted_at, sort,
					 created_at, spawned_from)
					VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
					listID, todoIDs[t.ParentID], t.Title, t.Note,
					boolInt(t.Important), t.MyDayDate, t.DueAt, t.RepeatRule,
					boolInt(t.Remind), t.DoneAt, t.DeletedAt, t.Sort, createdAt)
				if err != nil {
					return err
				}
				id, _ := res.LastInsertId()
				todoIDs[t.ID] = id
				existingByKey[key] = id
				result.Todos++
			}
			pending = rest
			if !progressed {
				return fmt.Errorf("todos contain a parent cycle or missing parent")
			}
		}
		// Repeat-rule bookkeeping: point spawned_from at the imported
		// occurrence when it came along, else leave 0.
		for _, t := range data.Todos {
			if t.SpawnedFrom == 0 {
				continue
			}
			if from, ok := todoIDs[t.SpawnedFrom]; ok {
				if _, err := tx.Exec(`UPDATE todos SET spawned_from=? WHERE id=?`,
					from, todoIDs[t.ID]); err != nil {
					return err
				}
			}
		}
	}

	// The panel must never have zero lists (the last list cannot be
	// deleted in the UI): a replace with an empty list set re-seeds
	// the default.
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM todo_lists`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if _, err := tx.Exec(`INSERT INTO todo_lists(name, color, sort)
			VALUES('任务', '#2563eb', 0)`); err != nil {
			return err
		}
	}
	return nil
}

// --- integrations ---

func applyBackupIntegrations(tx *sql.Tx, data BackupData, replace bool, result *BackupResult) error {
	if data.Integrations == nil {
		return nil
	}
	if replace {
		// Play history references integration ids; with the
		// integrations swapped it is orphaned runtime data.
		if _, err := tx.Exec(`DELETE FROM emby_play_history`); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM integrations`); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	existingCount := 0
	if !replace {
		rows, err := tx.Query(`SELECT type, url, name FROM integrations`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var typ, url, name string
			if err := rows.Scan(&typ, &url, &name); err != nil {
				rows.Close()
				return err
			}
			seen[typ+"\x00"+url+"\x00"+name] = true
			existingCount++
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	sortOffset := 0
	if !replace {
		var err error
		if sortOffset, err = maxSortPlusOne(tx, "integrations"); err != nil {
			return err
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, in := range data.Integrations {
		key := in.Type + "\x00" + in.URL + "\x00" + in.Name
		if seen[key] {
			result.SkippedDuplicates++
			continue
		}
		if existingCount+result.Integrations >= MaxBackupIntegrations {
			return fmt.Errorf("合并后服务集成将超过上限 %d 个，请改用覆盖导入或先删除现有集成",
				MaxBackupIntegrations)
		}
		seen[key] = true
		cfg := string(in.Config)
		if cfg == "" {
			cfg = "{}"
		}
		// Credentials are never in the backup: auth_enc starts
		// empty and the import response lists the refill.
		if _, err := tx.Exec(`INSERT INTO integrations
			(type, name, url, open_url, open_url_wan, open_url_custom,
			 open_other_urls, enabled, sort, auth_enc, config_json,
			 created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?, ?)`,
			in.Type, in.Name, in.URL, in.OpenURL, in.OpenURLWan,
			in.OpenURLCustom, MarshalOtherURLs(in.OpenOtherURLs),
			boolInt(in.Enabled), in.Sort+sortOffset, cfg, now, now); err != nil {
			return err
		}
		result.Integrations++
	}
	return nil
}

// --- certs ---

func applyBackupCerts(tx *sql.Tx, data BackupData, replace bool, result *BackupResult) error {
	if data.Certs == nil {
		return nil
	}
	if replace {
		if _, err := tx.Exec(`DELETE FROM certs`); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	if !replace {
		rows, err := tx.Query(`SELECT domain, port FROM certs`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var domain string
			var port int
			if err := rows.Scan(&domain, &port); err != nil {
				rows.Close()
				return err
			}
			seen[fmt.Sprintf("%s\x00%d", strings.ToLower(domain), port)] = true
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	for _, c := range data.Certs {
		key := fmt.Sprintf("%s\x00%d", strings.ToLower(c.Domain), c.Port)
		if seen[key] {
			result.SkippedDuplicates++
			continue
		}
		seen[key] = true
		// Snapshot fields stay empty until the next check/poll.
		if _, err := tx.Exec(`INSERT INTO certs(domain, label, port) VALUES(?, ?, ?)`,
			c.Domain, c.Label, c.Port); err != nil {
			return err
		}
		result.Certs++
	}
	return nil
}

// --- github repos ---

func applyBackupGithubRepos(tx *sql.Tx, data BackupData, replace bool, result *BackupResult) error {
	if data.GithubRepos == nil {
		return nil
	}
	if replace {
		if _, err := tx.Exec(`DELETE FROM github_repos`); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	if !replace {
		rows, err := tx.Query(`SELECT full_name FROM github_repos`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				rows.Close()
				return err
			}
			seen[strings.ToLower(name)] = true
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	sortOffset := 0
	if !replace {
		var err error
		if sortOffset, err = maxSortPlusOne(tx, "github_repos"); err != nil {
			return err
		}
	}
	for _, r := range data.GithubRepos {
		key := strings.ToLower(r.FullName)
		if seen[key] {
			result.SkippedDuplicates++
			continue
		}
		seen[key] = true
		// Release snapshot stays empty until the next refresh.
		if _, err := tx.Exec(`INSERT INTO github_repos
			(full_name, enabled, sort, container_name, version_override)
			VALUES(?, ?, ?, ?, ?)`,
			r.FullName, boolInt(r.Enabled), r.Sort+sortOffset,
			r.ContainerName, r.VersionOverride); err != nil {
			return err
		}
		result.GithubRepos++
	}
	return nil
}

// --- manual ports + blocked containers ---

func applyBackupPorts(tx *sql.Tx, data BackupData, replace bool, result *BackupResult) error {
	if data.ManualPorts != nil {
		if replace {
			if _, err := tx.Exec(`DELETE FROM manual_ports`); err != nil {
				return err
			}
		}
		seen := map[string]bool{}
		if !replace {
			rows, err := tx.Query(`SELECT name, port, proto FROM manual_ports`)
			if err != nil {
				return err
			}
			for rows.Next() {
				var name, proto string
				var port int
				if err := rows.Scan(&name, &port, &proto); err != nil {
					rows.Close()
					return err
				}
				seen[fmt.Sprintf("%s\x00%d\x00%s", name, port, proto)] = true
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			rows.Close()
		}
		for _, m := range data.ManualPorts {
			key := fmt.Sprintf("%s\x00%d\x00%s", m.Name, m.Port, m.Proto)
			if seen[key] {
				result.SkippedDuplicates++
				continue
			}
			seen[key] = true
			if _, err := tx.Exec(`INSERT INTO manual_ports(name, port, proto, note)
				VALUES(?, ?, ?, ?)`, m.Name, m.Port, m.Proto, m.Note); err != nil {
				return err
			}
			result.ManualPorts++
		}
	}
	if data.BlockedContainers != nil {
		if replace {
			if _, err := tx.Exec(`DELETE FROM port_blocked_containers`); err != nil {
				return err
			}
		}
		now := time.Now().UTC().Format(time.RFC3339)
		seen := map[string]bool{}
		for _, name := range data.BlockedContainers {
			if seen[name] {
				result.SkippedDuplicates++
				continue
			}
			seen[name] = true
			res, err := tx.Exec(`INSERT OR IGNORE INTO port_blocked_containers(name, created_at)
				VALUES(?, ?)`, name, now)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				result.BlockedContainers++
			} else {
				result.SkippedDuplicates++
			}
		}
	}
	return nil
}

// --- notifications + mutes ---

func backupNotificationKey(n BackupNotification) string {
	if n.DedupeKey != "" {
		return "dedupe\x00" + n.DedupeKey
	}
	return strings.Join([]string{
		"identity", n.Category, n.Source, n.Title, n.Body, n.CreatedAt,
	}, "\x00")
}

func applyBackupNotifications(tx *sql.Tx, data BackupData, replace bool, result *BackupResult) error {
	if data.Notifications != nil {
		if replace {
			if _, err := tx.Exec(`DELETE FROM notifications`); err != nil {
				return err
			}
		}
		// Existing identities + occupied category-pin slots (merge).
		existingByKey := map[string]int64{}
		pinOccupied := map[string]bool{}
		if !replace {
			rows, err := tx.Query(`SELECT id, category, source, title, body,
				dedupe_key, category_pinned, created_at FROM notifications`)
			if err != nil {
				return err
			}
			for rows.Next() {
				var n BackupNotification
				var categoryPinned int
				if err := rows.Scan(&n.ID, &n.Category, &n.Source, &n.Title,
					&n.Body, &n.DedupeKey, &categoryPinned, &n.CreatedAt); err != nil {
					rows.Close()
					return err
				}
				existingByKey[backupNotificationKey(n)] = n.ID
				if categoryPinned != 0 {
					pinOccupied[n.Category] = true
				}
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			rows.Close()
		}
		// Category-pin winners are applied after all inserts (the
		// unique index allows one holder per category; inserting a
		// pinned row while a holder exists would fail the import).
		// In merge mode an occupied slot keeps its holder — the
		// imported row arrives unpinned rather than stealing it.
		pinWinners := map[string]int64{} // category -> row id
		now := time.Now().UTC().Format(time.RFC3339)
		for _, n := range data.Notifications {
			key := backupNotificationKey(n)
			if existingID, dup := existingByKey[key]; dup {
				result.SkippedDuplicates++
				if n.CategoryPinned && !pinOccupied[n.Category] {
					if _, taken := pinWinners[n.Category]; !taken {
						pinWinners[n.Category] = existingID
					}
				}
				continue
			}
			createdAt := n.CreatedAt
			if createdAt == "" {
				createdAt = now
			}
			// Pins/read/archive state import as exported (a danger
			// row the user unpinned stays unpinned); category pin
			// is deferred to pinWinners below.
			res, err := tx.Exec(`INSERT INTO notifications
				(category, source, title, body, image_url, link, level,
				 dedupe_key, pinned, category_pinned, read_at, archived_at,
				 created_at)
				VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)`,
				n.Category, n.Source, n.Title, n.Body, n.ImageURL, n.Link,
				n.Level, n.DedupeKey, boolInt(n.Pinned), n.ReadAt,
				n.ArchivedAt, createdAt)
			if err != nil {
				return err
			}
			id, _ := res.LastInsertId()
			existingByKey[key] = id
			result.Notifications++
			if n.CategoryPinned && !pinOccupied[n.Category] {
				if _, taken := pinWinners[n.Category]; !taken {
					pinWinners[n.Category] = id
				}
			}
		}
		for _, id := range pinWinners {
			if _, err := tx.Exec(`UPDATE notifications SET category_pinned=1
				WHERE id=?`, id); err != nil {
				return err
			}
		}
	}
	if data.NotificationMutes != nil {
		if replace {
			if _, err := tx.Exec(`DELETE FROM notification_mutes`); err != nil {
				return err
			}
		}
		seen := map[string]bool{}
		for _, m := range data.NotificationMutes {
			key := m.Kind + "\x00" + m.Value
			if seen[key] {
				result.SkippedDuplicates++
				continue
			}
			seen[key] = true
			res, err := tx.Exec(`INSERT OR IGNORE INTO notification_mutes(kind, value)
				VALUES(?, ?)`, m.Kind, m.Value)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				result.NotificationMutes++
			} else {
				result.SkippedDuplicates++
			}
		}
	}
	return nil
}

// NotificationImageURLs lists distinct non-empty notification image
// URLs (for image-cache cleanup after a replace import).
func (s *Store) NotificationImageURLs() ([]string, error) {
	if err := s.EnsureNotificationTables(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT DISTINCT image_url FROM notifications
		WHERE image_url <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
