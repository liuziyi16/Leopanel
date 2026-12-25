package store

import (
	"database/sql"
	"errors"
	"strings"
)

// ErrContainerBound marks a container_name unique-index conflict:
// the container is already bound to another card.
var ErrContainerBound = errors.New("容器已绑定其他卡片")

func wrapContainerConflict(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") &&
		strings.Contains(err.Error(), "container") {
		return ErrContainerBound
	}
	return err
}

var ErrNotFound = errors.New("not found")

type Group struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Sort      int    `json:"sort"`
	Collapsed bool   `json:"collapsed"`
	// Icon/IconStyle mirror the card icon system: '' style = infer from
	// content, 'text' = emoji/short text, 'image'/'online' = image URL
	// (uploaded /api/card-icon/…, Iconify /api/iconify/icon?… or http(s)).
	Icon      string `json:"icon"`
	IconStyle string `json:"iconStyle"`
	// HideTitle shows only the icon in the group header (title text
	// hidden); only takes effect when Icon is non-empty.
	HideTitle bool `json:"hideTitle"`
	// DisplayMode: 'card' = regular card grid, 'compact' = dense
	// bookmark-style list. '' (old rows/backups) normalizes to 'card'.
	DisplayMode string `json:"displayMode"`
}

// NormalizeDisplayMode maps the empty legacy value to 'card'; other
// values pass through (callers validate the enum).
func NormalizeDisplayMode(v string) string {
	if v == "" {
		return "card"
	}
	return v
}

type Card struct {
	ID            int64  `json:"id"`
	GroupID       int64  `json:"groupId"`
	Name          string `json:"name"`
	Icon          string `json:"icon"`
	LanURL        string `json:"lanUrl"`
	WanURL        string `json:"wanUrl"`
	Note          string `json:"note"`
	Sort          int    `json:"sort"`
	ContainerName string `json:"containerName"`
	Size          string `json:"size"`
	IconStyle     string `json:"iconStyle"`
	CustomURL     string `json:"customUrl"`
	// OtherURLs is the full user-managed 其他地址 list (max 8);
	// WanURL/CustomURL mirror its first two for legacy compat.
	OtherURLs []string `json:"otherUrls"`
	// OpenMode: '' = follow the global default, 'new' = new tab,
	// 'current' = same tab, 'window' = in-page small window (iframe).
	OpenMode string `json:"openMode"`
	// HealthCheckOff opts this card out of the homepage health dot
	// probe. Inverted (default false = probe on) so old backups and
	// MCP payloads that omit the field keep the default behavior.
	HealthCheckOff bool `json:"healthCheckOff"`
	// IP-label mode: referencing label ids + shared port/scheme.
	// LabelUrls is computed at read time from the labels' current
	// hosts (never stored), so label edits follow automatically.
	IpLabelIds  []int64  `json:"ipLabelIds"`
	LabelPort   int      `json:"labelPort"`
	LabelScheme string   `json:"labelScheme"`
	LabelUrls   []string `json:"labelUrls"`
}

const groupCols = `id, name, sort, collapsed, icon, icon_style, hide_title, display_mode`

func scanGroup(scan func(...any) error) (Group, error) {
	var g Group
	var collapsed, hideTitle int
	err := scan(&g.ID, &g.Name, &g.Sort, &collapsed, &g.Icon, &g.IconStyle, &hideTitle,
		&g.DisplayMode)
	g.Collapsed = collapsed != 0
	g.HideTitle = hideTitle != 0
	g.DisplayMode = NormalizeDisplayMode(g.DisplayMode)
	return g, err
}

const cardCols = `id, group_id, name, icon, lan_url, wan_url, note, sort,
	container_name, size, icon_style, custom_url, open_mode, health_check_off, other_urls,
	ip_label_ids, label_port, label_scheme`

func scanCard(scan func(...any) error) (Card, error) {
	var c Card
	var healthOff int
	var otherRaw, labelRaw string
	err := scan(&c.ID, &c.GroupID, &c.Name, &c.Icon, &c.LanURL, &c.WanURL,
		&c.Note, &c.Sort, &c.ContainerName, &c.Size, &c.IconStyle, &c.CustomURL,
		&c.OpenMode, &healthOff, &otherRaw, &labelRaw, &c.LabelPort, &c.LabelScheme)
	c.IpLabelIds = ParseIpLabelIds(labelRaw)
	c.LabelUrls = []string{}
	c.HealthCheckOff = healthOff != 0
	c.OtherURLs = ParseOtherURLs(otherRaw, c.WanURL, c.CustomURL)
	c.WanURL, c.CustomURL = LegacyPair(c.OtherURLs)
	return c, err
}

func (s *Store) ListGroups() ([]Group, error) {
	rows, err := s.db.Query(`SELECT ` + groupCols + ` FROM groups ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		g, err := scanGroup(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) CreateGroup(name, icon, iconStyle string, hideTitle bool, displayMode string) (Group, error) {
	hide := 0
	if hideTitle {
		hide = 1
	}
	res, err := s.db.Exec(`INSERT INTO groups(name, sort, icon, icon_style, hide_title, display_mode)
		VALUES(?, (SELECT COALESCE(MAX(sort), -1) + 1 FROM groups), ?, ?, ?, ?)`,
		name, icon, iconStyle, hide, NormalizeDisplayMode(displayMode))
	if err != nil {
		return Group{}, err
	}
	id, _ := res.LastInsertId()
	return s.getGroup(id)
}

func (s *Store) getGroup(id int64) (Group, error) {
	g, err := scanGroup(s.db.QueryRow(
		`SELECT `+groupCols+` FROM groups WHERE id=?`, id).Scan)
	if err == sql.ErrNoRows {
		return g, ErrNotFound
	}
	return g, err
}

// GroupPatch is a partial group update: nil fields stay unchanged.
type GroupPatch struct {
	Name        *string
	Collapsed   *bool
	Icon        *string
	IconStyle   *string
	HideTitle   *bool
	DisplayMode *string
}

// UpdateGroup applies a partial update. Callers validate that at
// least one field is present.
func (s *Store) UpdateGroup(id int64, patch GroupPatch) (Group, error) {
	g, err := s.getGroup(id)
	if err != nil {
		return Group{}, err
	}
	if patch.Name != nil {
		g.Name = *patch.Name
	}
	if patch.Collapsed != nil {
		g.Collapsed = *patch.Collapsed
	}
	if patch.Icon != nil {
		g.Icon = *patch.Icon
	}
	if patch.IconStyle != nil {
		g.IconStyle = *patch.IconStyle
	}
	if patch.HideTitle != nil {
		g.HideTitle = *patch.HideTitle
	}
	if patch.DisplayMode != nil {
		g.DisplayMode = NormalizeDisplayMode(*patch.DisplayMode)
	}
	collapsed, hideTitle := 0, 0
	if g.Collapsed {
		collapsed = 1
	}
	if g.HideTitle {
		hideTitle = 1
	}
	if _, err := s.db.Exec(`UPDATE groups SET name=?, collapsed=?, icon=?, icon_style=?, hide_title=?, display_mode=? WHERE id=?`,
		g.Name, collapsed, g.Icon, g.IconStyle, hideTitle, NormalizeDisplayMode(g.DisplayMode), id); err != nil {
		return Group{}, err
	}
	return s.getGroup(id)
}

// MoveGroup moves a group to position (0-based; negative or past the
// end appends) and renumbers sort for every group.
func (s *Store) MoveGroup(id int64, position int) (Group, error) {
	groups, err := s.ListGroups()
	if err != nil {
		return Group{}, err
	}
	ids := make([]int64, 0, len(groups))
	found := false
	for _, g := range groups {
		if g.ID == id {
			found = true
			continue
		}
		ids = append(ids, g.ID)
	}
	if !found {
		return Group{}, ErrNotFound
	}
	if position < 0 || position > len(ids) {
		position = len(ids)
	}
	ids = append(ids, 0)
	copy(ids[position+1:], ids[position:])
	ids[position] = id
	if err := s.ReorderGroups(ids); err != nil {
		return Group{}, err
	}
	return s.getGroup(id)
}

func (s *Store) RenameGroup(id int64, name string) (Group, error) {
	return s.UpdateGroup(id, GroupPatch{Name: &name})
}

func (s *Store) DeleteGroup(id int64) error {
	// Cards cascade via FK.
	res, err := s.db.Exec(`DELETE FROM groups WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ReorderGroups(ids []int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE groups SET sort=? WHERE id=?`, i, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListCards() ([]Card, error) {
	rows, err := s.db.Query(`SELECT ` + cardCols + `
		FROM cards ORDER BY group_id, sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Card{}
	for rows.Next() {
		c, err := scanCard(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.fillLabelURLs(out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) getCard(id int64) (Card, error) {
	c, err := scanCard(s.db.QueryRow(
		`SELECT `+cardCols+` FROM cards WHERE id=?`, id).Scan)
	if err == sql.ErrNoRows {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	cards := []Card{c}
	if err := s.fillLabelURLs(cards); err != nil {
		return c, err
	}
	return cards[0], nil
}

// GetCard returns one card by id (MCP update/move need the current row).
func (s *Store) GetCard(id int64) (Card, error) { return s.getCard(id) }

// GetGroup returns one group by id.
func (s *Store) GetGroup(id int64) (Group, error) { return s.getGroup(id) }

// MoveCard moves a card into targetGroupID at position (0-based index
// within the target group; negative or past-the-end appends) and
// renumbers sort in both the source and target groups.
func (s *Store) MoveCard(cardID, targetGroupID int64, position int) (Card, error) {
	card, err := s.getCard(cardID)
	if err != nil {
		return Card{}, err
	}
	if _, err := s.getGroup(targetGroupID); err != nil {
		return Card{}, err
	}
	cards, err := s.ListCards()
	if err != nil {
		return Card{}, err
	}
	var sourceIDs, targetIDs []int64
	for _, c := range cards {
		if c.ID == cardID {
			continue
		}
		if c.GroupID == targetGroupID {
			targetIDs = append(targetIDs, c.ID)
		} else if c.GroupID == card.GroupID {
			sourceIDs = append(sourceIDs, c.ID)
		}
	}
	if position < 0 || position > len(targetIDs) {
		position = len(targetIDs)
	}
	targetIDs = append(targetIDs, 0)
	copy(targetIDs[position+1:], targetIDs[position:])
	targetIDs[position] = cardID

	tx, err := s.db.Begin()
	if err != nil {
		return Card{}, err
	}
	defer tx.Rollback()
	for i, id := range sourceIDs {
		if _, err := tx.Exec(`UPDATE cards SET sort=? WHERE id=?`, i, id); err != nil {
			return Card{}, err
		}
	}
	for i, id := range targetIDs {
		if _, err := tx.Exec(`UPDATE cards SET group_id=?, sort=? WHERE id=?`, targetGroupID, i, id); err != nil {
			return Card{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Card{}, err
	}
	return s.getCard(cardID)
}
func (s *Store) CreateCard(c Card) (Card, error) {
	c.NormalizeAddresses()
	if _, err := s.getGroup(c.GroupID); err != nil {
		return Card{}, err
	}
	if c.Size == "" {
		c.Size = "1x2"
	}
	res, err := s.db.Exec(`INSERT INTO cards(group_id, name, icon, lan_url, wan_url, note, sort,
		container_name, size, icon_style, custom_url, open_mode, health_check_off, other_urls,
		ip_label_ids, label_port, label_scheme)
		VALUES(?, ?, ?, ?, ?, ?, (SELECT COALESCE(MAX(sort), -1) + 1 FROM cards WHERE group_id=?),
		?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.GroupID, c.Name, c.Icon, c.LanURL, c.WanURL, c.Note, c.GroupID,
		c.ContainerName, c.Size, c.IconStyle, c.CustomURL, c.OpenMode,
		boolInt(c.HealthCheckOff), MarshalOtherURLs(c.OtherURLs),
		MarshalIpLabelIds(c.IpLabelIds), c.LabelPort, c.LabelScheme)
	if err != nil {
		return Card{}, wrapContainerConflict(err)
	}
	id, _ := res.LastInsertId()
	return s.getCard(id)
}

func (s *Store) UpdateCard(c Card) (Card, error) {
	c.NormalizeAddresses()
	if _, err := s.getGroup(c.GroupID); err != nil {
		return Card{}, err
	}
	if c.Size == "" {
		c.Size = "1x2"
	}
	res, err := s.db.Exec(`UPDATE cards SET group_id=?, name=?, icon=?, lan_url=?, wan_url=?, note=?,
		container_name=?, size=?, icon_style=?, custom_url=?, open_mode=?, health_check_off=?, other_urls=?,
		ip_label_ids=?, label_port=?, label_scheme=?
		WHERE id=?`, c.GroupID, c.Name, c.Icon, c.LanURL, c.WanURL, c.Note,
		c.ContainerName, c.Size, c.IconStyle, c.CustomURL, c.OpenMode,
		boolInt(c.HealthCheckOff), MarshalOtherURLs(c.OtherURLs),
		MarshalIpLabelIds(c.IpLabelIds), c.LabelPort, c.LabelScheme, c.ID)
	if err != nil {
		return Card{}, wrapContainerConflict(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Card{}, ErrNotFound
	}
	return s.getCard(c.ID)
}

func (s *Store) DeleteCard(id int64) error {
	res, err := s.db.Exec(`DELETE FROM cards WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ReorderCards sets sort by position and moves every listed card into
// groupID, which is how cross-group drag is persisted.
func (s *Store) ReorderCards(groupID int64, ids []int64) error {
	if _, err := s.getGroup(groupID); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE cards SET group_id=?, sort=? WHERE id=?`, groupID, i, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DuplicateCard copies a card within its group, inserted directly after
// the original (later cards in the group shift down one sort step).
// The copy's name gets a " 副本" suffix; every other field is preserved
// except the container binding (one container binds to one card).
func (s *Store) DuplicateCard(id int64) (Card, error) {
	orig, err := s.getCard(id)
	if err != nil {
		return Card{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Card{}, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE cards SET sort=sort+1 WHERE group_id=? AND sort>?`,
		orig.GroupID, orig.Sort); err != nil {
		return Card{}, err
	}
	res, err := tx.Exec(`INSERT INTO cards(group_id, name, icon, lan_url, wan_url, note, sort,
		container_name, size, icon_style, custom_url, open_mode, health_check_off, other_urls,
		ip_label_ids, label_port, label_scheme)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		orig.GroupID, orig.Name+" 副本", orig.Icon, orig.LanURL, orig.WanURL,
		orig.Note, orig.Sort+1, "", orig.Size, orig.IconStyle,
		orig.CustomURL, orig.OpenMode, boolInt(orig.HealthCheckOff), MarshalOtherURLs(orig.OtherURLs),
		MarshalIpLabelIds(orig.IpLabelIds), orig.LabelPort, orig.LabelScheme)
	if err != nil {
		return Card{}, err
	}
	newID, _ := res.LastInsertId()
	if err := tx.Commit(); err != nil {
		return Card{}, err
	}
	return s.getCard(newID)
}

// GroupCards is one group plus the cards to append into it, for batch
// imports (bookmark HTML). Group.ID != 0 reuses that existing group;
// ID == 0 creates a new group from the other fields (appended last).
type GroupCards struct {
	Group Group
	Cards []Card
}

// CreateGroupsAndCards inserts batch-import groups/cards in one
// transaction. Card sort continues after each group's existing cards
// (and in slice order within the batch). Returns how many groups were
// newly created and how many cards were inserted.
func (s *Store) CreateGroupsAndCards(items []GroupCards) (groupsCreated, cardsCreated int, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	var nextGroupSort int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(sort), -1) + 1 FROM groups`).
		Scan(&nextGroupSort); err != nil {
		return 0, 0, err
	}
	// Container bindings are unique: a batch card whose container is
	// already bound (existing card or earlier in this batch) is
	// imported unbound instead of failing the whole transaction.
	boundContainers := map[string]bool{}
	rows, err := tx.Query(`SELECT container_name FROM cards WHERE TRIM(container_name) <> ''`)
	if err != nil {
		return 0, 0, err
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return 0, 0, err
		}
		boundContainers[name] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, 0, err
	}
	rows.Close()
	for _, item := range items {
		groupID := item.Group.ID
		if groupID == 0 {
			res, err := tx.Exec(`INSERT INTO groups(name, sort, icon, icon_style, hide_title, display_mode)
				VALUES(?, ?, ?, ?, ?, ?)`,
				item.Group.Name, nextGroupSort, item.Group.Icon, item.Group.IconStyle,
				boolInt(item.Group.HideTitle), NormalizeDisplayMode(item.Group.DisplayMode))
			if err != nil {
				return 0, 0, err
			}
			groupID, _ = res.LastInsertId()
			nextGroupSort++
			groupsCreated++
		}
		var nextCardSort int
		if err := tx.QueryRow(
			`SELECT COALESCE(MAX(sort), -1) + 1 FROM cards WHERE group_id=?`, groupID).
			Scan(&nextCardSort); err != nil {
			return 0, 0, err
		}
		for _, c := range item.Cards {
			if c.ContainerName != "" {
				if boundContainers[c.ContainerName] {
					c.ContainerName = ""
				} else {
					boundContainers[c.ContainerName] = true
				}
			}
			size := c.Size
			if size == "" {
				size = "1x2"
			}
			c.NormalizeAddresses()
			if _, err := tx.Exec(`INSERT INTO cards(group_id, name, icon, lan_url, wan_url, note, sort,
				container_name, size, icon_style, custom_url, open_mode, health_check_off, other_urls,
				ip_label_ids, label_port, label_scheme)
				VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				groupID, c.Name, c.Icon, c.LanURL, c.WanURL, c.Note, nextCardSort,
				c.ContainerName, size, c.IconStyle, c.CustomURL, c.OpenMode,
				boolInt(c.HealthCheckOff), MarshalOtherURLs(c.OtherURLs),
				MarshalIpLabelIds(c.IpLabelIds), c.LabelPort, c.LabelScheme); err != nil {
				return 0, 0, err
			}
			nextCardSort++
			cardsCreated++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return groupsCreated, cardsCreated, nil
}

// BindCardsToContainers sets container_name for the given cards, but
// only where it is still empty (never steals/overwrites an existing
// binding). Returns the updated cards.
func (s *Store) BindCardsToContainers(bindings map[int64]string) ([]Card, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var ids []int64
	for id, name := range bindings {
		res, err := tx.Exec(`UPDATE cards SET container_name=?
			WHERE id=? AND TRIM(container_name)=''
			  AND NOT EXISTS (SELECT 1 FROM cards WHERE container_name=? AND id<>?)`,
			name, id, name, id)
		if err != nil {
			return nil, err
		}
		if c, _ := res.RowsAffected(); c > 0 {
			ids = append(ids, id)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	out := []Card{}
	for _, id := range ids {
		card, err := s.getCard(id)
		if err == nil {
			out = append(out, card)
		}
	}
	return out, nil
}

// --- card usage (最近常用置顶条) ---
//
// Usage lives in its own table, not on cards: it is local behavioral
// data, so it stays out of the Card JSON, backup export/import and MCP
// payloads. Rows cascade-delete with their card/group.

type CardUsage struct {
	CardID     int64  `json:"cardId"`
	ClickCount int    `json:"clickCount"`
	LastUsedAt string `json:"lastUsedAt"`
}

// RecordCardClick increments the card's click count and stamps
// last_used_at. ErrNotFound when the card does not exist (the INSERT
// ... SELECT matches no row), so stale ids cannot create orphans.
func (s *Store) RecordCardClick(cardID int64, now string) (CardUsage, error) {
	res, err := s.db.Exec(`INSERT INTO card_usage(card_id, click_count, last_used_at)
		SELECT id, 1, ? FROM cards WHERE id=?
		ON CONFLICT(card_id) DO UPDATE SET
			click_count = click_count + 1,
			last_used_at = excluded.last_used_at`, now, cardID)
	if err != nil {
		return CardUsage{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return CardUsage{}, ErrNotFound
	}
	var u CardUsage
	err = s.db.QueryRow(`SELECT card_id, click_count, last_used_at
		FROM card_usage WHERE card_id=?`, cardID).
		Scan(&u.CardID, &u.ClickCount, &u.LastUsedAt)
	return u, err
}

// ListCardUsage returns usage rows ranked for the frequent bar:
// most-clicked first, ties broken by most recent use. limit <= 0
// means no limit. Only cards that still exist appear (FK cascade
// already guarantees this; the JOIN is belt-and-braces for databases
// where foreign_keys was off when a card was deleted).
func (s *Store) ListCardUsage(limit int) ([]CardUsage, error) {
	q := `SELECT u.card_id, u.click_count, u.last_used_at
		FROM card_usage u JOIN cards c ON c.id = u.card_id
		WHERE u.click_count > 0
		ORDER BY u.click_count DESC, u.last_used_at DESC, u.card_id`
	args := []any{}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CardUsage{}
	for rows.Next() {
		var u CardUsage
		if err := rows.Scan(&u.CardID, &u.ClickCount, &u.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ResetCardUsage clears all click statistics (frequent bar empties).
func (s *Store) ResetCardUsage() error {
	_, err := s.db.Exec(`DELETE FROM card_usage`)
	return err
}

// RemoveCardUsage drops one card's statistics (edit-mode × on a
// frequent chip) without touching the card itself.
func (s *Store) RemoveCardUsage(cardID int64) error {
	_, err := s.db.Exec(`DELETE FROM card_usage WHERE card_id=?`, cardID)
	return err
}
