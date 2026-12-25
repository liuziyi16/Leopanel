package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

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
	CustomURL     string   `json:"customUrl"`
	OtherURLs     []string `json:"otherUrls"`
	OpenMode      string `json:"openMode"`
	// HealthCheckOff: omit/false = homepage health dot probe on.
	HealthCheckOff bool `json:"healthCheckOff"`
	// IP-label mode references (see store.IpLabel).
	IpLabelIds  []int64 `json:"ipLabelIds"`
	LabelPort   int     `json:"labelPort"`
	LabelScheme string  `json:"labelScheme"`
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
		OtherURLs:      req.OtherURLs,
		OpenMode:       strings.TrimSpace(req.OpenMode),
		HealthCheckOff: req.HealthCheckOff,
		IpLabelIds:     store.CleanIpLabelIds(req.IpLabelIds),
		LabelPort:      req.LabelPort,
		LabelScheme:    strings.TrimSpace(req.LabelScheme),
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
	card.NormalizeAddresses()
	return card, nil
}

// maxCardURLLength caps card address/icon fields.
const maxCardURLLength = 2048

// validateCardURL checks one card address field (lan/wan/custom).
// Empty is allowed (address kind unused); non-empty must be an
// http(s) URL with a host and no embedded credentials. Anything else
// (javascript:, data:, file:, ftp:, protocol-relative, userinfo) is
// rejected at write time so a stored card can never become a
// click-jacking/script URL in the panel, whoever wrote it (REST, MCP
// write token, backup import, Docker wizard — all funnel through
// validateCardInput/validateCardExtras).
func validateCardURL(field, value string) error {
	if value == "" {
		return nil
	}
	if len(value) > maxCardURLLength {
		return fmt.Errorf("%s 过长（最多 %d 字符）", field, maxCardURLLength)
	}
	if strings.ContainsAny(value, " \t\r\n") {
		return fmt.Errorf("%s 不是有效的 http(s) 地址", field)
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s 只支持 http(s) 地址", field)
	}
	if u.User != nil {
		return fmt.Errorf("%s 不能包含账号密码", field)
	}
	return nil
}

// validateCardIcon checks the card icon against its style, mirroring
// validatePanelIcon but also allowing the panel's own site-icon
// endpoint (the card editor stores /api/site-icon?url=… references):
//   - text (or inferred text): short emoji/text, never a URL
//   - image/online (or inferred URL): http(s) image URL without
//     userinfo, or a panel-relative /api/… path
func validateCardIcon(icon, style string) error {
	if icon == "" {
		return nil
	}
	if len(icon) > maxCardURLLength {
		return errors.New("图标地址过长")
	}
	isURL := strings.HasPrefix(icon, "/") ||
		strings.HasPrefix(strings.ToLower(icon), "http://") ||
		strings.HasPrefix(strings.ToLower(icon), "https://")
	if style == "text" || (style == "" && !isURL) {
		if len([]rune(icon)) > 16 {
			return errors.New("文字图标最多 16 字")
		}
		for _, r := range icon {
			if r < 0x20 || r == 0x7f {
				return errors.New("文字图标不能包含控制字符")
			}
		}
		return nil
	}
	// image / online (or inferred URL).
	if strings.HasPrefix(icon, "/") {
		if !strings.HasPrefix(icon, "/api/") || hasDotDotSegment(icon) ||
			strings.ContainsAny(icon, "\\\r\n\x00 ") {
			return errors.New("图标地址无效（站内图标须为 /api/… 路径）")
		}
		return nil
	}
	u, err := url.Parse(icon)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Host == "" || u.User != nil || strings.ContainsAny(icon, " \t\r\n") {
		return errors.New("图标地址不是有效的 http(s) 图片地址")
	}
	return nil
}

// hasDotDotSegment reports whether the path part of a panel-relative
// reference contains a ".." segment (browsers would normalize
// /api/../x to /x, escaping the intended prefix). The query string
// is exempt: /api/site-icon?url=… legitimately carries dots.
func hasDotDotSegment(ref string) bool {
	path := ref
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// validateCardExtras checks size/iconStyle enums, address/icon URL
// schemes and field caps. Shared by REST validation (via
// validateCardInput, hence also backup import and the Docker wizard)
// and MCP partial updates, so every write path is covered.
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
	for _, addr := range []struct{ field, value string }{
		{"lanUrl", card.LanURL},
		{"wanUrl", card.WanURL},
		{"customUrl", card.CustomURL},
	} {
		if err := validateCardURL(addr.field, addr.value); err != nil {
			return err
		}
	}
	if len(card.OtherURLs) > store.MaxOtherURLs {
		return fmt.Errorf("其他地址最多 %d 个", store.MaxOtherURLs)
	}
	for i, u := range card.OtherURLs {
		if err := validateCardURL(fmt.Sprintf("otherUrls[%d]", i), strings.TrimSpace(u)); err != nil {
			return err
		}
	}
	if err := validateCardIcon(card.Icon, card.IconStyle); err != nil {
		return err
	}
	if len(card.IpLabelIds) > store.MaxOtherURLs {
		return fmt.Errorf("IP 标签最多勾选 %d 个", store.MaxOtherURLs)
	}
	if card.LabelPort < 0 || card.LabelPort > 65535 {
		return errors.New("labelPort 必须是 0-65535")
	}
	switch card.LabelScheme {
	case "", "http", "https":
	default:
		return errors.New("labelScheme 必须是 http / https 或空")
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
	if err := s.checkCardIpLabels(card); err != nil {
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
	if err := s.checkCardIpLabels(card); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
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

// --- card usage （最近常用） ---

// handleRecordCardClick: POST /api/cards/{id}/click — the panel calls
// this fire-and-forget whenever a card is actually opened (default,
// right-click address, in-page window, search/launcher pick all funnel
// through HomeView's open helpers; edit-mode editor opens do not).
func (s *Server) handleRecordCardClick(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	u, err := s.st.RecordCardClick(id, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

// handleListCardUsage: GET /api/cards/usage — ranked click statistics
// for the frequent bar (most-clicked first, recent breaks ties).
func (s *Server) handleListCardUsage(w http.ResponseWriter, r *http.Request) {
	usage, err := s.st.ListCardUsage(48)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, usage)
}

// handleResetCardUsage: DELETE /api/cards/usage — clear all statistics.
func (s *Server) handleResetCardUsage(w http.ResponseWriter, r *http.Request) {
	if err := s.st.ResetCardUsage(); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}

// handleRemoveCardUsage: DELETE /api/cards/{id}/usage — drop one
// card from the frequent bar (edit-mode x), card itself untouched.
func (s *Server) handleRemoveCardUsage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.RemoveCardUsage(id); err != nil {
		storeError(w, err)
		return
	}
	writeOK(w)
}
