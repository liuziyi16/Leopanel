package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/liuziyi16/leopanel/internal/store"
)

// --- groups ---

func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := s.st.ListGroups()
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, groups)
}

type groupRequest struct {
	Name        string `json:"name"`
	Icon        string `json:"icon"`
	IconStyle   string `json:"iconStyle"`
	HideTitle   bool   `json:"hideTitle"`
	DisplayMode string `json:"displayMode"` // card | compact, '' = card
}

// validateDisplayMode normalizes ” to 'card' and rejects other
// values. Shared by REST group create/update and MCP group tools.
func validateDisplayMode(v string) (string, error) {
	switch strings.TrimSpace(v) {
	case "", "card":
		return "card", nil
	case "compact":
		return "compact", nil
	}
	return "", errors.New("displayMode 必须是 card / compact")
}

// groupUpdateRequest is the partial PUT /api/groups/{id} body: at
// least one field must be present. Legacy rename callers send {name}
// only and keep working.
type groupUpdateRequest struct {
	Name        *string `json:"name"`
	Collapsed   *bool   `json:"collapsed"`
	Icon        *string `json:"icon"`
	IconStyle   *string `json:"iconStyle"`
	HideTitle   *bool   `json:"hideTitle"`
	DisplayMode *string `json:"displayMode"`
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var req groupRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "分组名不能为空")
		return
	}
	icon, iconStyle, err := validatePanelIcon(req.Icon, req.IconStyle)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	displayMode, err := validateDisplayMode(req.DisplayMode)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	g, err := s.st.CreateGroup(name, icon, iconStyle, req.HideTitle, displayMode)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (s *Server) handleRenameGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req groupUpdateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Name == nil && req.Collapsed == nil && req.Icon == nil &&
		req.IconStyle == nil && req.HideTitle == nil && req.DisplayMode == nil {
		writeError(w, http.StatusBadRequest, "至少提供 name / collapsed / icon / iconStyle / hideTitle / displayMode 之一")
		return
	}
	if req.DisplayMode != nil {
		displayMode, err := validateDisplayMode(*req.DisplayMode)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		req.DisplayMode = &displayMode
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			writeError(w, http.StatusBadRequest, "分组名不能为空")
			return
		}
		req.Name = &name
	}
	if req.Icon != nil || req.IconStyle != nil {
		// Validate the pair as it will be stored: an omitted half
		// keeps its current value.
		current, err := s.st.GetGroup(id)
		if err != nil {
			storeError(w, err)
			return
		}
		icon, iconStyle := current.Icon, current.IconStyle
		if req.Icon != nil {
			icon = *req.Icon
		}
		if req.IconStyle != nil {
			iconStyle = *req.IconStyle
		}
		icon, iconStyle, err = validatePanelIcon(icon, iconStyle)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		req.Icon, req.IconStyle = &icon, &iconStyle
	}
	g, err := s.st.UpdateGroup(id, store.GroupPatch{
		Name: req.Name, Collapsed: req.Collapsed,
		Icon: req.Icon, IconStyle: req.IconStyle, HideTitle: req.HideTitle,
		DisplayMode: req.DisplayMode,
	})
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteGroup(id); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}

func (s *Server) handleReorderGroups(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.st.ReorderGroups(req.IDs); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}

// --- cards ---

func (s *Server) handleListCards(w http.ResponseWriter, r *http.Request) {
	cards, err := s.st.ListCards()
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cards)
}

type cardRequest struct {
	GroupID       int64  `json:"groupId"`
	Name          string `json:"name"`
	Icon          string `json:"icon"`
	LanURL        string `json:"lanUrl"`
	WanURL        string `json:"wanUrl"`
	Note          string `json:"note"`
	ContainerName string `json:"containerName"`
	Size          string `json:"size"`
	IconStyle     string `json:"iconStyle"`
	CustomURL     string `json:"customUrl"`
	OpenMode      string `json:"openMode"`
	// HealthCheckOff: omit/false = homepage health dot probe on.
	HealthCheckOff bool `json:"healthCheckOff"`
}

// validateCardInput is shared by the REST handlers and MCP tools.
func validateCardInput(req cardRequest) (store.Card, error) {
	card := store.Card{
		GroupID:        req.GroupID,
		Name:           strings.TrimSpace(req.Name),
		Icon:           strings.TrimSpace(req.Icon),
		LanURL:         strings.TrimSpace(req.LanURL),
		WanURL:         strings.TrimSpace(req.WanURL),
		Note:           strings.TrimSpace(req.Note),
		ContainerName:  strings.TrimSpace(req.ContainerName),
		Size:           strings.TrimSpace(req.Size),
		IconStyle:      strings.TrimSpace(req.IconStyle),
		CustomURL:      strings.TrimSpace(req.CustomURL),
		OpenMode:       strings.TrimSpace(req.OpenMode),
		HealthCheckOff: req.HealthCheckOff,
	}
	if card.Name == "" {
		return card, errors.New("卡片名不能为空")
	}
	if card.GroupID <= 0 {
		return card, errors.New("groupId 无效")
	}
	if card.Size == "" {
		card.Size = "1x2"
	}
	if err := validateCardExtras(card); err != nil {
		return card, err
	}
	return card, nil
}

// validateCardExtras checks size/iconStyle enums and field caps.
// Shared by REST validation and MCP partial updates.
func validateCardExtras(card store.Card) error {
	switch card.Size {
	case "", "1x1", "1x2", "2x2":
	default:
		return errors.New("size 必须是 1x1 / 1x2 / 2x2")
	}
	switch card.IconStyle {
	case "", "text", "image", "online":
	default:
		return errors.New("iconStyle 必须是 text / image / online 或空")
	}
	if len([]rune(card.ContainerName)) > 128 {
		return errors.New("containerName 过长（最多 128 字）")
	}
	if len(card.CustomURL) > 2048 {
		return errors.New("customUrl 过长")
	}
	if !validCardOpenMode(card.OpenMode) {
		return errors.New("openMode 必须是 new / current / window 或空（跟随全局）")
	}
	return nil
}

func (s *Server) handleCreateCard(w http.ResponseWriter, r *http.Request) {
	var req cardRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	card, err := validateCardInput(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := s.st.CreateCard(card)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, created)
}

func (s *Server) handleUpdateCard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req cardRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	card, err := validateCardInput(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	card.ID = id
	updated, err := s.st.UpdateCard(card)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteCard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteCard(id); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}

func (s *Server) handleReorderCards(w http.ResponseWriter, r *http.Request) {
	var req struct {
		GroupID int64   `json:"groupId"`
		IDs     []int64 `json:"ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.GroupID <= 0 {
		writeError(w, http.StatusBadRequest, "groupId 无效")
		return
	}
	if err := s.st.ReorderCards(req.GroupID, req.IDs); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}

// handleDuplicateCard: POST /api/cards/{id}/duplicate — copy the card
// right after the original in the same group (" 副本" suffix).
func (s *Server) handleDuplicateCard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	created, err := s.st.DuplicateCard(id)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, created)
}
