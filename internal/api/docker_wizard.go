package api

import (
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/liuziyi16/leopanel/internal/store"
	"github.com/liuziyi16/leopanel/internal/widgets"
)

// Docker one-click card wizard: list containers with ready-made card
// suggestions (prettified name, label icon, LAN URL from the request
// host + first published TCP port), then batch-create bound cards
// into an existing or brand-new group. Already-bound containers are
// reported (and skipped on create) so re-running the wizard is safe.

type dockerWizardItem struct {
	Name          string                  `json:"name"`
	Image         string                  `json:"image"`
	State         string                  `json:"state"`
	Status        string                  `json:"status"`
	Ports         []widgets.ContainerPort `json:"ports"`
	WebURL        string                  `json:"webUrl"`
	Icon          string                  `json:"icon"`
	BoundCardID   int64                   `json:"boundCardId"`
	BoundCardName string                  `json:"boundCardName"`
	// NameMatch*: an existing UNBOUND card whose name exactly equals
	// this container — the wizard/autobind can bind it instead of
	// creating a duplicate card.
	NameMatchCardID    int64  `json:"nameMatchCardId"`
	NameMatchCardName  string `json:"nameMatchCardName"`
	SuggestedName      string `json:"suggestedName"`
	SuggestedIcon      string `json:"suggestedIcon"`
	SuggestedIconStyle string `json:"suggestedIconStyle"`
	LanURL             string `json:"lanUrl"`
	WanURL             string `json:"wanUrl"`
	CustomURL          string `json:"customUrl"`
}

// requestHostname is the hostname part of the request Host header
// (no port), used to build LAN URLs the browser can actually reach.
func requestHostname(r *http.Request) string {
	host := strings.TrimSpace(r.Host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.Trim(host, "[]")
}

// prettifyContainerName turns "01-movie_pilot" into "Movie Pilot":
// separators become spaces, a leading all-numeric token is dropped,
// each word's first letter is upper-cased (the rest is left as-is so
// names like "1panel" or "nocodb" stay recognizable).
func prettifyContainerName(name string) string {
	parts := strings.FieldsFunc(name, func(r rune) bool {
		return r == '-' || r == '_' || r == '.' || r == ' '
	})
	for len(parts) > 1 && isAllDigits(parts[0]) {
		parts = parts[1:]
	}
	for i, p := range parts {
		runes := []rune(p)
		if len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
		}
		parts[i] = string(runes)
	}
	if joined := strings.Join(parts, " "); joined != "" {
		return joined
	}
	return name
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// wizardItemOf builds the suggestion for one container. bound maps
// container name -> the card already bound to it (if any).
func wizardItemOf(c widgets.Container, host string, bound map[string]store.Card, nameMatch ...map[string]store.Card) dockerWizardItem {
	item := dockerWizardItem{
		Name:               c.Name,
		Image:              c.Image,
		State:              c.State,
		Status:             c.Status,
		Ports:              c.Ports,
		WebURL:             c.WebURL,
		Icon:               c.Icon,
		SuggestedName:      prettifyContainerName(c.Name),
		SuggestedIcon:      c.Icon,
		SuggestedIconStyle: "online", // '' icon = frontend favicon logic
	}
	if item.Ports == nil {
		item.Ports = []widgets.ContainerPort{}
	}
	if card, ok := bound[c.Name]; ok {
		item.BoundCardID = card.ID
		item.BoundCardName = card.Name
	} else if len(nameMatch) > 0 {
		if card, ok := nameMatch[0][c.Name]; ok {
			item.NameMatchCardID = card.ID
			item.NameMatchCardName = card.Name
		}
	}
	portURL := ""
	if host != "" {
		for _, p := range c.Ports {
			if p.HostPort > 0 && (p.Proto == "" || strings.EqualFold(p.Proto, "tcp")) {
				h := host
				if strings.Contains(h, ":") { // IPv6 literal
					h = "[" + h + "]"
				}
				portURL = "http://" + h + ":" + strconv.Itoa(p.HostPort)
				break
			}
		}
	}
	switch {
	case c.WebURL != "" && portURL != "" && c.WebURL != portURL:
		// Label URL is probably the public/custom address; the port
		// URL is the LAN one.
		item.LanURL = portURL
		item.CustomURL = c.WebURL
	case c.WebURL != "":
		item.LanURL = c.WebURL
	default:
		item.LanURL = portURL
	}
	return item
}

// boundCardsByContainer maps container name -> first card bound to it.
func boundCardsByContainer(cards []store.Card) map[string]store.Card {
	bound := map[string]store.Card{}
	for _, c := range cards {
		name := strings.TrimSpace(c.ContainerName)
		if name == "" {
			continue
		}
		if _, exists := bound[name]; !exists {
			bound[name] = c
		}
	}
	return bound
}

// handleDockerWizard: GET /api/docker/wizard. Degrades to
// available:false (HTTP 200) when docker.sock is not mounted, like
// the containers/ports endpoints.
func (s *Server) handleDockerWizard(w http.ResponseWriter, r *http.Request) {
	host := requestHostname(r)
	// Authoritative: wizard choices must not be made on stale state.
	containers, err := s.listContainersFreshList(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"available": false,
			"error":     err.Error(),
			"host":      host,
			"items":     []dockerWizardItem{},
		})
		return
	}
	cards, err := s.st.ListCards()
	if err != nil {
		storeError(w, err)
		return
	}
	bound := boundCardsByContainer(cards)
	matches, _ := autobindMatches(cards, containers)
	nameMatch := map[string]store.Card{}
	byID := map[int64]store.Card{}
	for _, c := range cards {
		byID[c.ID] = c
	}
	for _, m := range matches {
		nameMatch[m.ContainerName] = byID[m.CardID]
	}
	items := make([]dockerWizardItem, 0, len(containers))
	for _, c := range containers {
		items = append(items, wizardItemOf(c, host, bound, nameMatch))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"available": true,
		"error":     "",
		"host":      host,
		"items":     items,
	})
}

const maxWizardItems = 200

type dockerWizardCreateRequest struct {
	GroupID      int64  `json:"groupId"`
	NewGroupName string `json:"newGroupName"`
	Size         string `json:"size"`
	Items        []struct {
		ContainerName  string   `json:"containerName"`
		Name           string   `json:"name"`
		Icon           string   `json:"icon"`
		IconStyle      string   `json:"iconStyle"`
		LanURL         string   `json:"lanUrl"`
		WanURL         string   `json:"wanUrl"`
		CustomURL      string   `json:"customUrl"`
		OtherURLs      []string `json:"otherUrls"`
		HealthCheckOff bool     `json:"healthCheckOff"`
		Note           string   `json:"note"`
		IpLabelIds     []int64  `json:"ipLabelIds"`
		LabelPort      int      `json:"labelPort"`
		LabelScheme    string   `json:"labelScheme"`
	} `json:"items"`
}

type dockerWizardSkipped struct {
	ContainerName string `json:"containerName"`
	Reason        string `json:"reason"`
}

// handleDockerWizardCreate: POST /api/docker/wizard/create — batch
// create container-bound cards. Bound / duplicated / invalid items
// are skipped with a reason instead of failing the whole batch. A
// requested new group is only created once at least one item is
// known to be creatable, so an all-skipped batch leaves no orphan
// empty group behind.
func (s *Server) handleDockerWizardCreate(w http.ResponseWriter, r *http.Request) {
	var req dockerWizardCreateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Items) > maxWizardItems {
		writeError(w, http.StatusBadRequest,
			fmt.Sprintf("一次最多导入 %d 个容器", maxWizardItems))
		return
	}
	size := strings.TrimSpace(req.Size)
	if size == "" {
		size = "1x2"
	}
	if err := validateCardExtras(store.Card{Size: size}); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	newGroupName := strings.TrimSpace(req.NewGroupName)
	var group store.Group
	if newGroupName == "" {
		if req.GroupID <= 0 {
			writeError(w, http.StatusBadRequest, "groupId 无效（或填写 newGroupName 新建分组）")
			return
		}
		existing, err := s.st.GetGroup(req.GroupID)
		if err != nil {
			storeError(w, err)
			return
		}
		group = existing
	}

	cards, err := s.st.ListCards()
	if err != nil {
		storeError(w, err)
		return
	}
	bound := boundCardsByContainer(cards)
	// Same-name unbound cards: creating would duplicate them; the
	// user should one-click bind the existing card instead.
	nameMatch := map[string]store.Card{}
	if containers, err := s.listContainersFreshList(r.Context()); err == nil {
		matches, _ := autobindMatches(cards, containers)
		byID := map[int64]store.Card{}
		for _, c := range cards {
			byID[c.ID] = c
		}
		for _, m := range matches {
			nameMatch[m.ContainerName] = byID[m.CardID]
		}
	}

	// First pass: decide skips and validate, without writing anything.
	skipped := []dockerWizardSkipped{}
	seen := map[string]bool{}
	var pending []store.Card
	for _, item := range req.Items {
		containerName := strings.TrimSpace(item.ContainerName)
		skip := func(reason string) {
			skipped = append(skipped, dockerWizardSkipped{
				ContainerName: containerName, Reason: reason})
		}
		if containerName == "" {
			skip("containerName 不能为空")
			continue
		}
		if seen[containerName] {
			skip("本批次内重复")
			continue
		}
		seen[containerName] = true
		if card, ok := bound[containerName]; ok {
			skip(fmt.Sprintf("已绑定卡片「%s」", card.Name))
			continue
		}
		if card, ok := nameMatch[containerName]; ok {
			skip(fmt.Sprintf("已有同名卡片「%s」，请回首页一键绑定", card.Name))
			continue
		}
		groupID := group.ID
		if groupID == 0 {
			groupID = 1 // placeholder until the new group exists
		}
		card, err := validateCardInput(cardRequest{
			GroupID:        groupID,
			Name:           item.Name,
			Icon:           item.Icon,
			LanURL:         item.LanURL,
			WanURL:         item.WanURL,
			Note:           item.Note,
			ContainerName:  containerName,
			Size:           size,
			IconStyle:      item.IconStyle,
			CustomURL:      item.CustomURL,
			OtherURLs:      item.OtherURLs,
			HealthCheckOff: item.HealthCheckOff,
			IpLabelIds:     item.IpLabelIds,
			LabelPort:      item.LabelPort,
			LabelScheme:    item.LabelScheme,
		})
		if err != nil {
			skip(err.Error())
			continue
		}
		if err := s.checkCardIpLabels(card); err != nil {
			skip(err.Error())
			continue
		}
		pending = append(pending, card)
	}

	created := []store.Card{}
	if len(pending) > 0 {
		createdGroup := false
		if newGroupName != "" {
			createdGroupRow, err := s.st.CreateGroup(newGroupName, "", "", false, "card")
			if err != nil {
				storeError(w, err)
				return
			}
			group = createdGroupRow
			createdGroup = true
		}
		for _, card := range pending {
			card.GroupID = group.ID
			newCard, err := s.st.CreateCard(card)
			if err != nil {
				// Unique-index conflict = bound concurrently.
				reason := err.Error()
				if strings.Contains(reason, "UNIQUE") || strings.Contains(reason, "已绑定") {
					reason = "容器已绑定其他卡片"
				}
				skipped = append(skipped, dockerWizardSkipped{
					ContainerName: card.ContainerName, Reason: reason})
				continue
			}
			created = append(created, newCard)
		}
		if createdGroup && len(created) == 0 {
			// Every insert lost a race: remove the just-created
			// group rather than leaving an orphan.
			_ = s.st.DeleteGroup(group.ID)
			group = store.Group{Name: newGroupName, DisplayMode: "card"}
		}
	} else if newGroupName != "" {
		group = store.Group{Name: newGroupName, DisplayMode: "card"}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"created": created,
		"skipped": skipped,
		"group":   group,
	})
}

// --- auto-bind same-name cards ---
//
// Cards created before the container-binding feature (or imported)
// have an empty containerName, so they show a health dot instead of
// CPU/RAM. When an unbound card's name exactly equals a container
// name, offer one-click binding (preview + confirm in the UI; never
// applied silently).

type autobindMatch struct {
	CardID        int64  `json:"cardId"`
	CardName      string `json:"cardName"`
	GroupID       int64  `json:"groupId"`
	ContainerName string `json:"containerName"`
	State         string `json:"state"`
}

type autobindSkipped struct {
	CardID        int64  `json:"cardId"`
	CardName      string `json:"cardName"`
	ContainerName string `json:"containerName"`
	Reason        string `json:"reason"`
}

// autobindMatches is the pure matching rule: unbound card name
// (trimmed) exactly equals a container name, the container is not
// already bound to another card, and no second unbound card shares
// the name (ambiguous duplicates are skipped, not guessed).
func autobindMatches(cards []store.Card, containers []widgets.Container) ([]autobindMatch, []autobindSkipped) {
	bound := boundCardsByContainer(cards)
	byContainer := map[string]widgets.Container{}
	for _, c := range containers {
		byContainer[c.Name] = c
	}
	unboundByName := map[string][]store.Card{}
	for _, c := range cards {
		if strings.TrimSpace(c.ContainerName) != "" {
			continue
		}
		name := strings.TrimSpace(c.Name)
		if _, ok := byContainer[name]; ok {
			unboundByName[name] = append(unboundByName[name], c)
		}
	}
	matches := []autobindMatch{}
	skipped := []autobindSkipped{}
	for name, group := range unboundByName {
		if owner, ok := bound[name]; ok {
			for _, c := range group {
				skipped = append(skipped, autobindSkipped{
					CardID: c.ID, CardName: c.Name, ContainerName: name,
					Reason: fmt.Sprintf("容器已绑定卡片「%s」", owner.Name)})
			}
			continue
		}
		if len(group) > 1 {
			for _, c := range group {
				skipped = append(skipped, autobindSkipped{
					CardID: c.ID, CardName: c.Name, ContainerName: name,
					Reason: "多张未绑定卡片同名，请在卡片编辑器里手动绑定"})
			}
			continue
		}
		c := group[0]
		matches = append(matches, autobindMatch{
			CardID: c.ID, CardName: c.Name, GroupID: c.GroupID,
			ContainerName: name, State: byContainer[name].State})
	}
	return matches, skipped
}

func (s *Server) autobindPreview(r *http.Request) (bool, string, []autobindMatch, []autobindSkipped, error) {
	// Authoritative: preview and apply share this; binding decisions
	// must not be made on stale state.
	containers, err := s.listContainersFreshList(r.Context())
	if err != nil {
		return false, err.Error(), []autobindMatch{}, []autobindSkipped{}, nil
	}
	cards, err := s.st.ListCards()
	if err != nil {
		return true, "", nil, nil, err
	}
	matches, skipped := autobindMatches(cards, containers)
	return true, "", matches, skipped, nil
}

// handleDockerAutobindPreview: GET /api/docker/autobind
func (s *Server) handleDockerAutobindPreview(w http.ResponseWriter, r *http.Request) {
	available, errText, matches, skipped, err := s.autobindPreview(r)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"available": available, "error": errText,
		"matches": matches, "skipped": skipped,
	})
}

// handleDockerAutobindApply: POST /api/docker/autobind {cardIds?}
// Recomputes matches server-side (never trusts client pairings);
// empty cardIds binds all current matches.
func (s *Server) handleDockerAutobindApply(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CardIDs []int64 `json:"cardIds"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	available, errText, matches, skipped, err := s.autobindPreview(r)
	if err != nil {
		storeError(w, err)
		return
	}
	if !available {
		writeError(w, http.StatusServiceUnavailable, "Docker 不可用："+errText)
		return
	}
	want := map[int64]bool{}
	for _, id := range req.CardIDs {
		want[id] = true
	}
	bindings := map[int64]string{}
	for _, m := range matches {
		if len(want) == 0 || want[m.CardID] {
			bindings[m.CardID] = m.ContainerName
		}
	}
	boundCards, err := s.st.BindCardsToContainers(bindings)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"bound": boundCards, "count": len(boundCards), "skipped": skipped,
	})
}
