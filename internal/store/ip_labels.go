package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// IpLabel is a named host (LAN / Tailscale / domain) that cards can
// reference instead of hand-writing the same IP on every card. Cards
// store label ids + port; generated URLs are computed at read time
// from the label's current host, so editing a label's IP updates
// every referencing card (single source of truth).
type IpLabel struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Host string `json:"host"`
	Sort int    `json:"sort"`
}

const ipLabelSchema = `
CREATE TABLE IF NOT EXISTS ip_labels (
	id   INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	host TEXT NOT NULL,
	sort INTEGER NOT NULL DEFAULT 0
);
`

// ValidateIpLabelHost accepts an IP literal (v4/v6, no brackets) or a
// hostname. No scheme, port, path or credentials — those belong to
// the card (scheme/port fields).
func ValidateIpLabelHost(host string) error {
	h := strings.TrimSpace(host)
	if h == "" {
		return fmt.Errorf("IP/主机不能为空")
	}
	if len(h) > 253 || strings.ContainsAny(h, " \t/\\:@?#[]") {
		return fmt.Errorf("IP/主机格式不正确: %s", host)
	}
	if ip := net.ParseIP(h); ip != nil {
		return nil
	}
	// Hostname: labels of letters/digits/hyphens, not all-numeric
	// dotted (that would be a malformed IPv4 like 999.1.1.1).
	labels := strings.Split(h, ".")
	allNumeric := true
	for _, l := range labels {
		if l == "" || len(l) > 63 || strings.HasPrefix(l, "-") || strings.HasSuffix(l, "-") {
			return fmt.Errorf("IP/主机格式不正确: %s", host)
		}
		for _, r := range l {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return fmt.Errorf("IP/主机格式不正确: %s", host)
			}
			if r < '0' || r > '9' {
				allNumeric = false
			}
		}
	}
	if allNumeric && len(labels) > 1 {
		return fmt.Errorf("IP 地址不正确: %s", host)
	}
	return nil
}

func (s *Store) EnsureIpLabelTable() error {
	_, err := s.db.Exec(ipLabelSchema)
	return err
}

func (s *Store) ListIpLabels() ([]IpLabel, error) {
	if err := s.EnsureIpLabelTable(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, name, host, sort FROM ip_labels ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []IpLabel{}
	for rows.Next() {
		var l IpLabel
		if err := rows.Scan(&l.ID, &l.Name, &l.Host, &l.Sort); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) getIpLabel(id int64) (IpLabel, error) {
	if err := s.EnsureIpLabelTable(); err != nil {
		return IpLabel{}, err
	}
	var l IpLabel
	err := s.db.QueryRow(`SELECT id, name, host, sort FROM ip_labels WHERE id=?`, id).
		Scan(&l.ID, &l.Name, &l.Host, &l.Sort)
	if err == sql.ErrNoRows {
		return l, ErrNotFound
	}
	return l, err
}

func cleanIpLabel(l IpLabel) (IpLabel, error) {
	l.Name = strings.TrimSpace(l.Name)
	l.Host = strings.TrimSpace(l.Host)
	if l.Name == "" {
		return l, fmt.Errorf("标签名称不能为空")
	}
	if len([]rune(l.Name)) > 32 {
		return l, fmt.Errorf("标签名称最多 32 个字")
	}
	if err := ValidateIpLabelHost(l.Host); err != nil {
		return l, err
	}
	return l, nil
}

func (s *Store) CreateIpLabel(l IpLabel) (IpLabel, error) {
	l, err := cleanIpLabel(l)
	if err != nil {
		return l, err
	}
	if err := s.EnsureIpLabelTable(); err != nil {
		return l, err
	}
	res, err := s.db.Exec(`INSERT INTO ip_labels(name, host, sort)
		VALUES(?, ?, (SELECT COALESCE(MAX(sort), -1) + 1 FROM ip_labels))`, l.Name, l.Host)
	if err != nil {
		return l, err
	}
	id, _ := res.LastInsertId()
	return s.getIpLabel(id)
}

func (s *Store) UpdateIpLabel(l IpLabel) (IpLabel, error) {
	l, err := cleanIpLabel(l)
	if err != nil {
		return l, err
	}
	if err := s.EnsureIpLabelTable(); err != nil {
		return l, err
	}
	res, err := s.db.Exec(`UPDATE ip_labels SET name=?, host=? WHERE id=?`, l.Name, l.Host, l.ID)
	if err != nil {
		return l, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return l, ErrNotFound
	}
	return s.getIpLabel(l.ID)
}

// DeleteIpLabel removes a label and strips its id from every card
// referencing it, so cards never point at a dead label.
func (s *Store) DeleteIpLabel(id int64) error {
	if err := s.EnsureIpLabelTable(); err != nil {
		return err
	}
	cards, err := s.ListCards()
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, c := range cards {
		kept := c.IpLabelIds[:0:0]
		changed := false
		for _, lid := range c.IpLabelIds {
			if lid == id {
				changed = true
				continue
			}
			kept = append(kept, lid)
		}
		if changed {
			if _, err := tx.Exec(`UPDATE cards SET ip_label_ids=? WHERE id=?`,
				MarshalIpLabelIds(kept), c.ID); err != nil {
				return err
			}
		}
	}
	res, err := tx.Exec(`DELETE FROM ip_labels WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func (s *Store) ReorderIpLabels(ids []int64) error {
	if err := s.EnsureIpLabelTable(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE ip_labels SET sort=? WHERE id=?`, i, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// --- card label references ---

func MarshalIpLabelIds(ids []int64) string {
	clean := CleanIpLabelIds(ids)
	b, err := json.Marshal(clean)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func ParseIpLabelIds(raw string) []int64 {
	var ids []int64
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &ids)
	}
	return CleanIpLabelIds(ids)
}

func CleanIpLabelIds(ids []int64) []int64 {
	out := []int64{}
	seen := map[int64]bool{}
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) >= MaxOtherURLs {
			break
		}
	}
	return out
}

// LabelURL builds scheme://host[:port] for one label. IPv6 hosts get
// brackets. Port 0 omits the port.
func LabelURL(scheme, host string, port int) string {
	if scheme != "https" {
		scheme = "http"
	}
	h := strings.TrimSpace(host)
	if strings.Contains(h, ":") && !strings.HasPrefix(h, "[") {
		h = "[" + h + "]"
	}
	u := scheme + "://" + h
	if port > 0 {
		u += ":" + strconv.Itoa(port)
	}
	return u
}

// fillLabelURLs computes Card.LabelUrls from the current labels.
// Called on every card read so label edits propagate immediately.
func (s *Store) fillLabelURLs(cards []Card) error {
	need := false
	for _, c := range cards {
		if len(c.IpLabelIds) > 0 {
			need = true
			break
		}
	}
	if !need {
		for i := range cards {
			if cards[i].LabelUrls == nil {
				cards[i].LabelUrls = []string{}
			}
			if cards[i].IpLabelIds == nil {
				cards[i].IpLabelIds = []int64{}
			}
		}
		return nil
	}
	labels, err := s.ListIpLabels()
	if err != nil {
		return err
	}
	byID := map[int64]IpLabel{}
	for _, l := range labels {
		byID[l.ID] = l
	}
	for i := range cards {
		urls := []string{}
		for _, id := range cards[i].IpLabelIds {
			if l, ok := byID[id]; ok {
				urls = append(urls, LabelURL(cards[i].LabelScheme, l.Host, cards[i].LabelPort))
			}
		}
		cards[i].LabelUrls = urls
		if cards[i].IpLabelIds == nil {
			cards[i].IpLabelIds = []int64{}
		}
	}
	return nil
}

// AllURLs is every address a card can be reached at: hand-written
// 局域网 + 其他 + label-generated, deduped, hand-written first.
func (c Card) AllURLs() []string {
	out := []string{}
	seen := map[string]bool{}
	for _, u := range append(append([]string{c.LanURL}, c.OtherURLs...), c.LabelUrls...) {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out
}
