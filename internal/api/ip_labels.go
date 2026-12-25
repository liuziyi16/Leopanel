package api

import (
	"errors"
	"net/http"

	"github.com/liuziyi16/leopanel/internal/store"
)

// IP labels: named hosts cards reference by id (see store.IpLabel).

func (s *Server) handleListIpLabels(w http.ResponseWriter, r *http.Request) {
	labels, err := s.st.ListIpLabels()
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, labels)
}

type ipLabelRequest struct {
	Name string `json:"name"`
	Host string `json:"host"`
}

func (s *Server) handleCreateIpLabel(w http.ResponseWriter, r *http.Request) {
	var req ipLabelRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	created, err := s.st.CreateIpLabel(store.IpLabel{Name: req.Name, Host: req.Host})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, created)
}

func (s *Server) handleUpdateIpLabel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req ipLabelRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	updated, err := s.st.UpdateIpLabel(store.IpLabel{ID: id, Name: req.Name, Host: req.Host})
	if err != nil {
		if err == store.ErrNotFound {
			storeError(w, err)
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteIpLabel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteIpLabel(id); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleReorderIpLabels(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Ids []int64 `json:"ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.st.ReorderIpLabels(req.Ids); err != nil {
		storeError(w, err)
		return
	}
	labels, err := s.st.ListIpLabels()
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, labels)
}

// checkCardIpLabels rejects references to labels that do not exist,
// so a card never silently loses an address to a stale id.
func (s *Server) checkCardIpLabels(card store.Card) error {
	if len(card.IpLabelIds) == 0 {
		return nil
	}
	labels, err := s.st.ListIpLabels()
	if err != nil {
		return err
	}
	known := map[int64]bool{}
	for _, l := range labels {
		known[l.ID] = true
	}
	for _, id := range card.IpLabelIds {
		if !known[id] {
			return errors.New("IP 标签不存在（可能已被删除），请刷新后重试")
		}
	}
	return nil
}
