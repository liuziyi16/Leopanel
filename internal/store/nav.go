package store

import (
	"database/sql"
	"errors"
)

var ErrNotFound = errors.New("not found")

type Group struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Sort int    `json:"sort"`
}

type Card struct {
	ID      int64  `json:"id"`
	GroupID int64  `json:"groupId"`
	Name    string `json:"name"`
	Icon    string `json:"icon"`
	LanURL  string `json:"lanUrl"`
	WanURL  string `json:"wanUrl"`
	Note    string `json:"note"`
	Sort    int    `json:"sort"`
}

func (s *Store) ListGroups() ([]Group, error) {
	rows, err := s.db.Query(`SELECT id, name, sort FROM groups ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Name, &g.Sort); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) CreateGroup(name string) (Group, error) {
	res, err := s.db.Exec(`INSERT INTO groups(name, sort)
		VALUES(?, (SELECT COALESCE(MAX(sort), -1) + 1 FROM groups))`, name)
	if err != nil {
		return Group{}, err
	}
	id, _ := res.LastInsertId()
	return s.getGroup(id)
}

func (s *Store) getGroup(id int64) (Group, error) {
	var g Group
	err := s.db.QueryRow(`SELECT id, name, sort FROM groups WHERE id=?`, id).
		Scan(&g.ID, &g.Name, &g.Sort)
	if err == sql.ErrNoRows {
		return g, ErrNotFound
	}
	return g, err
}

func (s *Store) RenameGroup(id int64, name string) (Group, error) {
	res, err := s.db.Exec(`UPDATE groups SET name=? WHERE id=?`, name, id)
	if err != nil {
		return Group{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Group{}, ErrNotFound
	}
	return s.getGroup(id)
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
	rows, err := s.db.Query(`SELECT id, group_id, name, icon, lan_url, wan_url, note, sort
		FROM cards ORDER BY group_id, sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Card{}
	for rows.Next() {
		var c Card
		if err := rows.Scan(&c.ID, &c.GroupID, &c.Name, &c.Icon, &c.LanURL, &c.WanURL, &c.Note, &c.Sort); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) getCard(id int64) (Card, error) {
	var c Card
	err := s.db.QueryRow(`SELECT id, group_id, name, icon, lan_url, wan_url, note, sort
		FROM cards WHERE id=?`, id).
		Scan(&c.ID, &c.GroupID, &c.Name, &c.Icon, &c.LanURL, &c.WanURL, &c.Note, &c.Sort)
	if err == sql.ErrNoRows {
		return c, ErrNotFound
	}
	return c, err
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
	if _, err := s.getGroup(c.GroupID); err != nil {
		return Card{}, err
	}
	res, err := s.db.Exec(`INSERT INTO cards(group_id, name, icon, lan_url, wan_url, note, sort)
		VALUES(?, ?, ?, ?, ?, ?, (SELECT COALESCE(MAX(sort), -1) + 1 FROM cards WHERE group_id=?))`,
		c.GroupID, c.Name, c.Icon, c.LanURL, c.WanURL, c.Note, c.GroupID)
	if err != nil {
		return Card{}, err
	}
	id, _ := res.LastInsertId()
	return s.getCard(id)
}

func (s *Store) UpdateCard(c Card) (Card, error) {
	if _, err := s.getGroup(c.GroupID); err != nil {
		return Card{}, err
	}
	res, err := s.db.Exec(`UPDATE cards SET group_id=?, name=?, icon=?, lan_url=?, wan_url=?, note=?
		WHERE id=?`, c.GroupID, c.Name, c.Icon, c.LanURL, c.WanURL, c.Note, c.ID)
	if err != nil {
		return Card{}, err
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
