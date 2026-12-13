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
	Name string `json:"name"`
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
	g, err := s.st.CreateGroup(name)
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
	var req groupRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "分组名不能为空")
		return
	}
	g, err := s.st.RenameGroup(id, name)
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
	GroupID int64  `json:"groupId"`
	Name    string `json:"name"`
	Icon    string `json:"icon"`
	LanURL  string `json:"lanUrl"`
	WanURL  string `json:"wanUrl"`
	Note    string `json:"note"`
}

// validateCardInput is shared by the REST handlers and MCP tools.
func validateCardInput(req cardRequest) (store.Card, error) {
	card := store.Card{
		GroupID: req.GroupID,
		Name:    strings.TrimSpace(req.Name),
		Icon:    strings.TrimSpace(req.Icon),
		LanURL:  strings.TrimSpace(req.LanURL),
		WanURL:  strings.TrimSpace(req.WanURL),
		Note:    strings.TrimSpace(req.Note),
	}
	if card.Name == "" {
		return card, errors.New("卡片名不能为空")
	}
	if card.GroupID <= 0 {
		return card, errors.New("groupId 无效")
	}
	return card, nil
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
