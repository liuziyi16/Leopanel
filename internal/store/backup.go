package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// BackupData is the validated payload of a config export/import.
// Settings is a raw key/value map; the api layer decides which keys
// are exportable (never secrets/keys/tokens/password) and validates
// values before they reach the store.
//
// Nil-vs-empty semantics for every category added after v1
// (ImportantDates, IpLabels, and all v2 categories): nil means the
// backup file has no such field (older backup) and import leaves the
// existing data untouched in both modes; a non-nil (possibly empty)
// slice is authoritative — merge appends with dedupe, replace swaps
// the whole set. Groups/Cards/Widgets predate the rule and always
// apply.
type BackupData struct {
	Groups   []Group
	Cards    []Card
	Widgets  []WidgetInstance
	Settings map[string]string
	// ImportantDates: dedupe by title+kind+rule.
	ImportantDates []ImportantDate
	// IpLabels: id remapping onto existing same name+host labels in
	// merge mode; nil also drops card label references.
	IpLabels []IpLabel
	// TodoLists/Todos (v2): lists dedupe by name, todos by
	// list+parent+title+due/my-day+created identity. Todos present
	// without TodoLists is rejected by the api layer (list ids are
	// file-local). Replace with no resulting list re-seeds the
	// default list so the panel never has zero lists.
	TodoLists []BackupTodoList
	Todos     []BackupTodo
	// Integrations (v2): non-secret config only, never credentials
	// (HasAuth is a hint for the import needsRefill report). Dedupe
	// by type+url+name; merge may not push the total past
	// MaxBackupIntegrations.
	Integrations []BackupIntegration
	// Certs (v2): monitored endpoints only, no check snapshot.
	// Dedupe by domain+port.
	Certs []BackupCert
	// GithubRepos (v2): watchlist + binding only, no release
	// snapshot. Dedupe by fullName (case-insensitive).
	GithubRepos []BackupGithubRepo
	// ManualPorts (v2): dedupe by name+port+proto.
	ManualPorts []ManualPort
	// BlockedContainers (v2): container names hidden from the port
	// list; merge unions, replace sets exactly.
	BlockedContainers []string
	// Notifications (v2): full inbox+archive rows incl. pins and
	// read/archive timestamps. Dedupe by dedupeKey, else by
	// category+source+title+body+createdAt. An imported category
	// pin only claims a free slot in merge mode.
	Notifications []BackupNotification
	// NotificationMutes (v2): merge unions, replace sets exactly.
	NotificationMutes []NotificationMute
}

// MaxBackupIntegrations mirrors services.MaxIntegrations (the store
// cannot import services); the api layer enforces the same cap on
// the file, ApplyBackup enforces it on the merged total.
const MaxBackupIntegrations = 8

// BackupTodoList is one todo list in a backup file.
type BackupTodoList struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
	Sort  int    `json:"sort"`
}

// BackupTodo is one todo (flat; parentId links subtasks, spawnedFrom
// preserves repeat-rule un-complete bookkeeping when its target is
// also imported).
type BackupTodo struct {
	ID          int64  `json:"id"`
	ListID      int64  `json:"listId"`
	ParentID    int64  `json:"parentId"`
	Title       string `json:"title"`
	Note        string `json:"note"`
	Important   bool   `json:"important"`
	MyDayDate   string `json:"myDayDate"`
	DueAt       string `json:"dueAt"`
	RepeatRule  string `json:"repeatRule"`
	Remind      bool   `json:"remind"`
	DoneAt      string `json:"doneAt"`
	DeletedAt   string `json:"deletedAt"`
	Sort        int    `json:"sort"`
	CreatedAt   string `json:"createdAt"`
	SpawnedFrom int64  `json:"spawnedFrom,omitempty"`
}

// BackupIntegration is one service integration without credentials:
// config is the non-secret options object, HasAuth only reports that
// credentials existed at export time (they are never exported).
type BackupIntegration struct {
	ID            int64           `json:"id"`
	Type          string          `json:"type"`
	Name          string          `json:"name"`
	URL           string          `json:"url"`
	OpenURL       string          `json:"openUrl"`
	OpenURLWan    string          `json:"openUrlWan"`
	OpenURLCustom string          `json:"openUrlCustom"`
	OpenOtherURLs []string        `json:"openOtherUrls"`
	Enabled       bool            `json:"enabled"`
	Sort          int             `json:"sort"`
	Config        json.RawMessage `json:"config"`
	HasAuth       bool            `json:"hasAuth"`
}

// BackupCert is one monitored TLS endpoint (no check snapshot; the
// next poll or a manual check refills it).
type BackupCert struct {
	ID     int64  `json:"id"`
	Domain string `json:"domain"`
	Label  string `json:"label"`
	Port   int    `json:"port"`
}

// BackupGithubRepo is one monitored repo (no release snapshot).
type BackupGithubRepo struct {
	ID              int64  `json:"id"`
	FullName        string `json:"fullName"`
	Enabled         bool   `json:"enabled"`
	Sort            int    `json:"sort"`
	ContainerName   string `json:"containerName"`
	VersionOverride string `json:"versionOverride"`
}

// BackupNotification is one notification row incl. pin/read/archive
// state and its dedupe key (so system-generated rows keep their
// identity and do not re-post after a restore).
type BackupNotification struct {
	ID             int64  `json:"id"`
	Category       string `json:"category"`
	Source         string `json:"source"`
	Title          string `json:"title"`
	Body           string `json:"body"`
	ImageURL       string `json:"imageUrl"`
	Link           string `json:"link"`
	Level          string `json:"level"`
	DedupeKey      string `json:"dedupeKey,omitempty"`
	Pinned         bool   `json:"pinned"`
	CategoryPinned bool   `json:"categoryPinned"`
	ReadAt         string `json:"readAt"`
	ArchivedAt     string `json:"archivedAt"`
	CreatedAt      string `json:"createdAt"`
}

// BackupSnapshot reads groups/cards/widget instances/important dates
// in a single read transaction. Kept for existing callers/tests;
// BackupSnapshotAll is the full v2 export read.
func (s *Store) BackupSnapshot() (groups []Group, cards []Card, widgets []WidgetInstance, dates []ImportantDate, err error) {
	all, err := s.BackupSnapshotAll()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return all.Groups, all.Cards, all.Widgets, all.ImportantDates, nil
}

// BackupSnapshotAll reads every backup category in a single read
// transaction so an export cannot mix states from before and after a
// concurrent edit (e.g. a card pointing at a group that is not in
// the export, or a todo whose list is missing). Settings are filled
// by the api layer (allowlist + secret hints); integration
// credentials never leave the store through here (HasAuth only).
func (s *Store) BackupSnapshotAll() (BackupData, error) {
	var out BackupData
	for _, ensure := range []func() error{
		s.EnsureWidgetTables, s.EnsureImportantDateTables,
		s.EnsureIpLabelTable, s.EnsureTodoTables,
		s.EnsureServiceTables, s.EnsureNotificationTables,
	} {
		if err := ensure(); err != nil {
			return out, err
		}
	}
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		// Some drivers reject options; fall back to a plain tx,
		// which still gives one consistent snapshot in SQLite.
		tx, err = s.db.Begin()
		if err != nil {
			return out, err
		}
	}
	defer tx.Rollback()

	// queryAll runs one SELECT and scans each row with scan.
	queryAll := func(query string, scan func(rows *sql.Rows) error) error {
		rows, err := tx.Query(query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}

	out.Groups = []Group{}
	if err := queryAll(`SELECT `+groupCols+` FROM groups ORDER BY sort, id`,
		func(rows *sql.Rows) error {
			g, err := scanGroup(rows.Scan)
			out.Groups = append(out.Groups, g)
			return err
		}); err != nil {
		return out, err
	}
	out.Cards = []Card{}
	if err := queryAll(`SELECT `+cardCols+` FROM cards ORDER BY group_id, sort, id`,
		func(rows *sql.Rows) error {
			c, err := scanCard(rows.Scan)
			out.Cards = append(out.Cards, c)
			return err
		}); err != nil {
		return out, err
	}
	out.Widgets = []WidgetInstance{}
	if err := queryAll(`SELECT `+widgetInstanceCols+` FROM widget_instances ORDER BY sort, id`,
		func(rows *sql.Rows) error {
			inst, err := scanWidgetInstance(rows)
			out.Widgets = append(out.Widgets, inst)
			return err
		}); err != nil {
		return out, err
	}
	out.ImportantDates = []ImportantDate{}
	if err := queryAll(`SELECT `+importantDateCols+` FROM important_dates ORDER BY id`,
		func(rows *sql.Rows) error {
			d, err := scanImportantDate(rows.Scan)
			if err == nil {
				// Computed fields are export-time decoration;
				// import recomputes and ignores the file's.
				d.computeNext(time.Now())
				out.ImportantDates = append(out.ImportantDates, d)
			}
			return err
		}); err != nil {
		return out, err
	}
	out.IpLabels = []IpLabel{}
	if err := queryAll(`SELECT id, name, host, sort FROM ip_labels ORDER BY sort, id`,
		func(rows *sql.Rows) error {
			var l IpLabel
			err := rows.Scan(&l.ID, &l.Name, &l.Host, &l.Sort)
			out.IpLabels = append(out.IpLabels, l)
			return err
		}); err != nil {
		return out, err
	}
	out.TodoLists = []BackupTodoList{}
	if err := queryAll(`SELECT id, name, color, sort FROM todo_lists ORDER BY sort, id`,
		func(rows *sql.Rows) error {
			var l BackupTodoList
			err := rows.Scan(&l.ID, &l.Name, &l.Color, &l.Sort)
			out.TodoLists = append(out.TodoLists, l)
			return err
		}); err != nil {
		return out, err
	}
	out.Todos = []BackupTodo{}
	if err := queryAll(`SELECT id, list_id, parent_id, title, note, important,
			my_day_date, due_at, repeat_rule, remind, done_at, deleted_at,
			sort, created_at, spawned_from FROM todos ORDER BY sort, id`,
		func(rows *sql.Rows) error {
			var t BackupTodo
			var important, remind int
			err := rows.Scan(&t.ID, &t.ListID, &t.ParentID, &t.Title, &t.Note,
				&important, &t.MyDayDate, &t.DueAt, &t.RepeatRule, &remind,
				&t.DoneAt, &t.DeletedAt, &t.Sort, &t.CreatedAt, &t.SpawnedFrom)
			t.Important = important != 0
			t.Remind = remind != 0
			out.Todos = append(out.Todos, t)
			return err
		}); err != nil {
		return out, err
	}
	out.Integrations = []BackupIntegration{}
	if err := queryAll(`SELECT `+integrationCols+` FROM integrations ORDER BY sort, id`,
		func(rows *sql.Rows) error {
			in, err := scanIntegration(rows)
			if err != nil {
				return err
			}
			cfg := json.RawMessage(in.ConfigJSON)
			if len(cfg) == 0 {
				cfg = json.RawMessage("{}")
			}
			out.Integrations = append(out.Integrations, BackupIntegration{
				ID: in.ID, Type: in.Type, Name: in.Name, URL: in.URL,
				OpenURL: in.OpenURL, OpenURLWan: in.OpenURLWan,
				OpenURLCustom: in.OpenURLCustom, OpenOtherURLs: in.OpenOtherURLs,
				Enabled: in.Enabled, Sort: in.Sort, Config: cfg,
				HasAuth: in.AuthEnc != "",
			})
			return nil
		}); err != nil {
		return out, err
	}
	out.Certs = []BackupCert{}
	if err := queryAll(`SELECT id, domain, label, port FROM certs ORDER BY id`,
		func(rows *sql.Rows) error {
			var c BackupCert
			err := rows.Scan(&c.ID, &c.Domain, &c.Label, &c.Port)
			out.Certs = append(out.Certs, c)
			return err
		}); err != nil {
		return out, err
	}
	out.GithubRepos = []BackupGithubRepo{}
	if err := queryAll(`SELECT id, full_name, enabled, sort, container_name,
			version_override FROM github_repos ORDER BY sort, full_name COLLATE NOCASE`,
		func(rows *sql.Rows) error {
			var r BackupGithubRepo
			var enabled int
			err := rows.Scan(&r.ID, &r.FullName, &enabled, &r.Sort,
				&r.ContainerName, &r.VersionOverride)
			r.Enabled = enabled != 0
			out.GithubRepos = append(out.GithubRepos, r)
			return err
		}); err != nil {
		return out, err
	}
	out.ManualPorts = []ManualPort{}
	if err := queryAll(`SELECT id, name, port, proto, note FROM manual_ports ORDER BY port, id`,
		func(rows *sql.Rows) error {
			var m ManualPort
			err := rows.Scan(&m.ID, &m.Name, &m.Port, &m.Proto, &m.Note)
			out.ManualPorts = append(out.ManualPorts, m)
			return err
		}); err != nil {
		return out, err
	}
	out.BlockedContainers = []string{}
	if err := queryAll(`SELECT name FROM port_blocked_containers ORDER BY name`,
		func(rows *sql.Rows) error {
			var name string
			err := rows.Scan(&name)
			out.BlockedContainers = append(out.BlockedContainers, name)
			return err
		}); err != nil {
		return out, err
	}
	out.Notifications = []BackupNotification{}
	if err := queryAll(`SELECT id, category, source, title, body, image_url, link,
			level, dedupe_key, pinned, category_pinned, read_at, archived_at,
			created_at FROM notifications ORDER BY id`,
		func(rows *sql.Rows) error {
			var n BackupNotification
			var pinned, categoryPinned int
			err := rows.Scan(&n.ID, &n.Category, &n.Source, &n.Title, &n.Body,
				&n.ImageURL, &n.Link, &n.Level, &n.DedupeKey, &pinned,
				&categoryPinned, &n.ReadAt, &n.ArchivedAt, &n.CreatedAt)
			n.Pinned = pinned != 0
			n.CategoryPinned = categoryPinned != 0
			out.Notifications = append(out.Notifications, n)
			return err
		}); err != nil {
		return out, err
	}
	out.NotificationMutes = []NotificationMute{}
	if err := queryAll(`SELECT kind, value FROM notification_mutes ORDER BY kind, value`,
		func(rows *sql.Rows) error {
			var m NotificationMute
			err := rows.Scan(&m.Kind, &m.Value)
			out.NotificationMutes = append(out.NotificationMutes, m)
			return err
		}); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

// BackupResult reports what an import actually wrote (newly inserted
// rows per category; SkippedDuplicates totals merge/within-file
// dedupe skips across all categories).
type BackupResult struct {
	Groups            int
	Cards             int
	Widgets           int
	ImportantDates    int
	IpLabels          int
	TodoLists         int
	Todos             int
	Integrations      int
	Certs             int
	GithubRepos       int
	ManualPorts       int
	BlockedContainers int
	Notifications     int
	NotificationMutes int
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
	for _, ensure := range []func() error{
		s.EnsureTodoTables, s.EnsureServiceTables, s.EnsureNotificationTables,
	} {
		if err := ensure(); err != nil {
			return result, err
		}
	}
	if data.Todos != nil && data.TodoLists == nil {
		return result, fmt.Errorf("todos without todoLists: list ids are file-local")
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

	if err := applyBackupV2(tx, data, replace, &result); err != nil {
		return result, err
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
