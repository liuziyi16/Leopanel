package api

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
)

// Todo module routes. Integrator: call s.registerTodoRoutes(mux)
// inside Handler() (before the webui catch-all). Table creation is
// lazy + idempotent per request until store.Open learns about it.

func (s *Server) registerTodoRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/todos/lists", s.requireAuth(s.handleTodoLists))
	mux.Handle("POST /api/todos/lists", s.requireAuth(s.handleCreateTodoList))
	mux.Handle("PUT /api/todos/lists/{id}", s.requireAuth(s.handleUpdateTodoList))

	mux.Handle("GET /api/todos", s.requireAuth(s.handleListTodos))
	mux.Handle("POST /api/todos", s.requireAuth(s.handleCreateTodo))
	mux.Handle("POST /api/todos/reorder", s.requireAuth(s.handleReorderTodos))
	mux.Handle("GET /api/todos/summary", s.requireAuth(s.handleTodoSummary))
	mux.Handle("PUT /api/todos/{id}", s.requireAuth(s.handleUpdateTodo))
	mux.Handle("POST /api/todos/{id}/toggle", s.requireAuth(s.handleToggleTodo))
	mux.Handle("POST /api/todos/{id}/restore", s.requireAuth(s.handleRestoreTodo))

	// DELETE routes share one dispatch entry: ServeMux rejects
	// "DELETE /api/todos/{id}/purge" alongside
	// "DELETE /api/todos/lists/{id}" (both match /api/todos/lists/purge,
	// neither is more specific). The public paths are unchanged:
	//   DELETE /api/todos/lists/{id}  delete list
	//   DELETE /api/todos/{id}        trash task
	//   DELETE /api/todos/{id}/purge  purge task
	mux.Handle("DELETE /api/todos/{rest...}", s.requireAuth(s.handleTodoDelete))
}

// handleTodoDelete dispatches the three DELETE shapes above.
func (s *Server) handleTodoDelete(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.PathValue("rest"), "/"), "/")
	switch {
	case len(parts) == 2 && parts[0] == "lists":
		r.SetPathValue("id", parts[1])
		s.handleDeleteTodoList(w, r)
	case len(parts) == 1 && parts[0] != "":
		r.SetPathValue("id", parts[0])
		s.handleTrashTodo(w, r)
	case len(parts) == 2 && parts[1] == "purge":
		r.SetPathValue("id", parts[0])
		s.handlePurgeTodo(w, r)
	default:
		writeError(w, http.StatusNotFound, "not_found")
	}
}

// ensureTodos lazily creates tables + seed list. Returns false after
// writing the error response.
func (s *Server) ensureTodos(w http.ResponseWriter) bool {
	if err := s.st.EnsureTodoTables(); err != nil {
		log.Printf("ensure todo tables: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error")
		return false
	}
	return true
}

// todoError maps store errors: invalid input → 400 with message,
// not found → 404, anything else → 500.
func todoError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrTodoInvalid) {
		msg := strings.TrimPrefix(err.Error(), store.ErrTodoInvalid.Error()+": ")
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	storeError(w, err)
}

func todayLocal() string {
	return time.Now().Format("2006-01-02")
}

// --- lists ---

func (s *Server) handleTodoLists(w http.ResponseWriter, r *http.Request) {
	if !s.ensureTodos(w) {
		return
	}
	lists, smart, err := s.st.TodoListsWithCounts(todayLocal())
	if err != nil {
		todoError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lists": lists, "smart": smart})
}

type todoListRequest struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

func (s *Server) handleCreateTodoList(w http.ResponseWriter, r *http.Request) {
	if !s.ensureTodos(w) {
		return
	}
	var req todoListRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	list, err := s.st.CreateTodoList(req.Name, req.Color)
	if err != nil {
		todoError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleUpdateTodoList(w http.ResponseWriter, r *http.Request) {
	if !s.ensureTodos(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req todoListRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	list, err := s.st.UpdateTodoList(id, req.Name, req.Color)
	if err != nil {
		todoError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleDeleteTodoList(w http.ResponseWriter, r *http.Request) {
	if !s.ensureTodos(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	// Tasks move into the earliest remaining list; the last list
	// cannot be deleted (400 from the store).
	if err := s.st.DeleteTodoList(id); err != nil {
		todoError(w, err)
		return
	}
	writeOK(w)
}

// --- todos ---

func (s *Server) handleListTodos(w http.ResponseWriter, r *http.Request) {
	if !s.ensureTodos(w) {
		return
	}
	view := r.URL.Query().Get("view")
	if view == "" {
		view = "myday"
	}
	var listID int64
	switch {
	case view == "myday" || view == "important" || view == "planned" ||
		view == "done" || view == "trash":
	case strings.HasPrefix(view, "list:"):
		id, err := strconv.ParseInt(strings.TrimPrefix(view, "list:"), 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusBadRequest, "view 参数无效")
			return
		}
		view, listID = "list", id
	default:
		writeError(w, http.StatusBadRequest, "view 参数无效")
		return
	}
	todos, err := s.st.ListTodos(view, listID, todayLocal())
	if err != nil {
		todoError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"todos": todos})
}

type todoCreateRequest struct {
	Title      string `json:"title"`
	ListID     int64  `json:"listId"`
	ParentID   int64  `json:"parentId"`
	Note       string `json:"note"`
	Important  bool   `json:"important"`
	MyDay      bool   `json:"myDay"` // true = add to My Day (today, local)
	MyDayDate  string `json:"myDayDate"`
	DueAt      string `json:"dueAt"`
	RepeatRule string `json:"repeatRule"`
	Remind     bool   `json:"remind"`
}

func (s *Server) handleCreateTodo(w http.ResponseWriter, r *http.Request) {
	if !s.ensureTodos(w) {
		return
	}
	var req todoCreateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	myDayDate := req.MyDayDate
	if req.MyDay && myDayDate == "" {
		myDayDate = todayLocal()
	}
	todo, err := s.st.CreateTodo(store.TodoCreate{
		Title:      req.Title,
		ListID:     req.ListID,
		ParentID:   req.ParentID,
		Note:       req.Note,
		Important:  req.Important,
		MyDayDate:  myDayDate,
		DueAt:      req.DueAt,
		RepeatRule: req.RepeatRule,
		Remind:     req.Remind,
	})
	if err != nil {
		todoError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, todo)
}

// Partial update: absent fields stay unchanged. myDay is a
// convenience toggle (true = today, false = clear) and wins over
// myDayDate when both are sent.
type todoUpdateRequest struct {
	Title      *string `json:"title"`
	Note       *string `json:"note"`
	ListID     *int64  `json:"listId"`
	ParentID   *int64  `json:"parentId"`
	Important  *bool   `json:"important"`
	MyDay      *bool   `json:"myDay"`
	MyDayDate  *string `json:"myDayDate"`
	DueAt      *string `json:"dueAt"`
	RepeatRule *string `json:"repeatRule"`
	Remind     *bool   `json:"remind"`
}

func (s *Server) handleUpdateTodo(w http.ResponseWriter, r *http.Request) {
	if !s.ensureTodos(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req todoUpdateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	patch := store.TodoPatch{
		Title:      req.Title,
		Note:       req.Note,
		ListID:     req.ListID,
		ParentID:   req.ParentID,
		Important:  req.Important,
		MyDayDate:  req.MyDayDate,
		DueAt:      req.DueAt,
		RepeatRule: req.RepeatRule,
		Remind:     req.Remind,
	}
	if req.MyDay != nil {
		myDayDate := ""
		if *req.MyDay {
			myDayDate = todayLocal()
		}
		patch.MyDayDate = &myDayDate
	}
	todo, err := s.st.UpdateTodo(id, patch)
	if err != nil {
		todoError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, todo)
}

func (s *Server) handleToggleTodo(w http.ResponseWriter, r *http.Request) {
	if !s.ensureTodos(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	todo, next, err := s.st.ToggleTodo(id, time.Now())
	if err != nil {
		todoError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"todo": todo, "next": next})
}

func (s *Server) handleTrashTodo(w http.ResponseWriter, r *http.Request) {
	if !s.ensureTodos(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.TrashTodo(id); err != nil {
		todoError(w, err)
		return
	}
	writeOK(w)
}

func (s *Server) handleRestoreTodo(w http.ResponseWriter, r *http.Request) {
	if !s.ensureTodos(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	todo, err := s.st.RestoreTodo(id)
	if err != nil {
		todoError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, todo)
}

func (s *Server) handlePurgeTodo(w http.ResponseWriter, r *http.Request) {
	if !s.ensureTodos(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.PurgeTodo(id); err != nil {
		todoError(w, err)
		return
	}
	writeOK(w)
}

func (s *Server) handleReorderTodos(w http.ResponseWriter, r *http.Request) {
	if !s.ensureTodos(w) {
		return
	}
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.st.ReorderTodos(req.IDs); err != nil {
		todoError(w, err)
		return
	}
	writeOK(w)
}

func (s *Server) handleTodoSummary(w http.ResponseWriter, r *http.Request) {
	if !s.ensureTodos(w) {
		return
	}
	sum, err := s.st.TodoHomeSummaryData(todayLocal())
	if err != nil {
		todoError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sum)
}
