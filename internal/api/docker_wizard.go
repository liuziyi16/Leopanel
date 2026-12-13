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
	Name               string                  `json:"name"`
	Image              string                  `json:"image"`
	State              string                  `json:"state"`
	Status             string                  `json:"status"`
	Ports              []widgets.ContainerPort `json:"ports"`
	WebURL             string                  `json:"webUrl"`
	Icon               string                  `json:"icon"`
	BoundCardID        int64                   `json:"boundCardId"`
	BoundCardName      string                  `json:"boundCardName"`
	SuggestedName      string                  `json:"suggestedName"`
	SuggestedIcon      string                  `json:"suggestedIcon"`
	SuggestedIconStyle string                  `json:"suggestedIconStyle"`
	LanURL             string                  `json:"lanUrl"`
	WanURL             string                  `json:"wanUrl"`
	CustomURL          string                  `json:"customUrl"`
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
func wizardItemOf(c widgets.Container, host string, bound map[string]store.Card) dockerWizardItem {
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
	containers, err := s.listContainersCached(r.Context())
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
	items := make([]dockerWizardItem, 0, len(containers))
	for _, c := range containers {
		items = append(items, wizardItemOf(c, host, bound))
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
		ContainerName string `json:"containerName"`
		Name          string `json:"name"`
		Icon          string `json:"icon"`
		IconStyle     string `json:"iconStyle"`
		LanURL        string `json:"lanUrl"`
		WanURL        string `json:"wanUrl"`
		CustomURL     string `json:"customUrl"`
		Note          string `json:"note"`
	} `json:"items"`
}

type dockerWizardSkipped struct {
	ContainerName string `json:"containerName"`
	Reason        string `json:"reason"`
}

// handleDockerWizardCreate: POST /api/docker/wizard/create — batch
// create container-bound cards. Bound / duplicated / invalid items
// are skipped with a reason instead of failing the whole batch.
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

	var group store.Group
	if newName := strings.TrimSpace(req.NewGroupName); newName != "" {
		created, err := s.st.CreateGroup(newName, "", "", false, "card")
		if err != nil {
			storeError(w, err)
			return
		}
		group = created
	} else {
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

	created := []store.Card{}
	skipped := []dockerWizardSkipped{}
	seen := map[string]bool{}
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
		card, err := validateCardInput(cardRequest{
			GroupID:       group.ID,
			Name:          item.Name,
			Icon:          item.Icon,
			LanURL:        item.LanURL,
			WanURL:        item.WanURL,
			Note:          item.Note,
			ContainerName: containerName,
			Size:          size,
			IconStyle:     item.IconStyle,
			CustomURL:     item.CustomURL,
		})
		if err != nil {
			skip(err.Error())
			continue
		}
		newCard, err := s.st.CreateCard(card)
		if err != nil {
			skip(err.Error())
			continue
		}
		created = append(created, newCard)
		bound[containerName] = newCard
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"created": created,
		"skipped": skipped,
		"group":   group,
	})
}
