package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/liuziyi16/leopanel/internal/store"
)

// Important dates （重要日期提醒） routes. Auth follows the house
// pattern via requireAuth: session or read token for GET, session or
// write token for POST/PUT/DELETE (incl. bulk import).
//
//	GET    /api/important-dates              list, soonest first, past one-offs last
//	GET    /api/important-dates/upcoming?days=30
//	POST   /api/important-dates              201 + item
//	POST   /api/important-dates/import       {items:[...]} bulk create, deduped
//	PUT    /api/important-dates/{id}         partial update (absent fields keep current)
//	DELETE /api/important-dates/{id}         {ok:true}
//
// Entries are rules, not fixed dates. Item JSON exposes every rule
// field plus the computed occurrence:
//
//	{id,title,who,type,kind,recurrence,year,month,day,lunarMonth,
//	 lunarDay,lunarLeap,weekday,nth,jieqiName,note,tip,
//	 remindDaysBefore,nextDate,daysRemaining,isToday,createdAt,updatedAt}
//
// kind=solar uses month+day; lunar uses lunarMonth+lunarDay
// (+lunarLeap); nth_weekday uses month+weekday+nth with weekday
// 0=周一..6=周日 (母亲节 = month 5, weekday 6, nth 2); chuxi is 除夕；
// jieqi uses jieqiName （如清明）. recurrence=none requires year.
// See store/important_dates.go for edge rules （小月 clamp, Feb 29,
// leap-month fallback, jieqi computation).

func (s *Server) registerImportantDateRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/important-dates", s.requireAuth(s.handleListImportantDates))
	mux.Handle("GET /api/important-dates/upcoming", s.requireAuth(s.handleUpcomingImportantDates))
	mux.Handle("POST /api/important-dates", s.requireAuth(s.handleCreateImportantDate))
	mux.Handle("POST /api/important-dates/import", s.requireAuth(s.handleImportImportantDates))
	mux.Handle("PUT /api/important-dates/{id}", s.requireAuth(s.handleUpdateImportantDate))
	mux.Handle("DELETE /api/important-dates/{id}", s.requireAuth(s.handleDeleteImportantDate))
}

// importantDateRequest uses pointers so absent fields are
// distinguishable from explicit zero values (weekday: 0 is 周一，
// remindDaysBefore: 0, lunarLeap: false, note: "" must be settable).
type importantDateRequest struct {
	Title            *string `json:"title"`
	Who              *string `json:"who"`
	Type             *string `json:"type"`
	Kind             *string `json:"kind"`
	Recurrence       *string `json:"recurrence"`
	Year             *int    `json:"year"`
	Month            *int    `json:"month"`
	Day              *int    `json:"day"`
	LunarMonth       *int    `json:"lunarMonth"`
	LunarDay         *int    `json:"lunarDay"`
	LunarLeap        *bool   `json:"lunarLeap"`
	Weekday          *int    `json:"weekday"`
	Nth              *int    `json:"nth"`
	JieqiName        *string `json:"jieqiName"`
	Note             *string `json:"note"`
	Tip              *string `json:"tip"`
	RemindDaysBefore *int    `json:"remindDaysBefore"`
}

// defaultRemindDaysBefore applies when a create/import omits the field.
const defaultRemindDaysBefore = 7

// toInput merges the request onto base (defaults for create, the
// existing entry for update).
func (r importantDateRequest) toInput(base store.ImportantDateInput) store.ImportantDateInput {
	if r.Title != nil {
		base.Title = *r.Title
	}
	if r.Who != nil {
		base.Who = *r.Who
	}
	if r.Type != nil {
		base.Type = *r.Type
	}
	if r.Kind != nil {
		base.Kind = *r.Kind
	}
	if r.Recurrence != nil {
		base.Recurrence = *r.Recurrence
	}
	if r.Year != nil {
		base.Year = r.Year
	}
	if r.Month != nil {
		base.Month = r.Month
	}
	if r.Day != nil {
		base.Day = r.Day
	}
	if r.LunarMonth != nil {
		base.LunarMonth = r.LunarMonth
	}
	if r.LunarDay != nil {
		base.LunarDay = r.LunarDay
	}
	if r.LunarLeap != nil {
		base.LunarLeap = *r.LunarLeap
	}
	if r.Weekday != nil {
		base.Weekday = r.Weekday
	}
	if r.Nth != nil {
		base.Nth = r.Nth
	}
	if r.JieqiName != nil {
		base.JieqiName = *r.JieqiName
	}
	if r.Note != nil {
		base.Note = *r.Note
	}
	if r.Tip != nil {
		base.Tip = *r.Tip
	}
	if r.RemindDaysBefore != nil {
		base.RemindDaysBefore = *r.RemindDaysBefore
	}
	return base
}

// existingInput is the merge base for a partial update.
func existingInput(d store.ImportantDate) store.ImportantDateInput {
	return store.ImportantDateInput{
		Title: d.Title, Who: d.Who, Type: d.Type, Kind: d.Kind,
		Recurrence: d.Recurrence, Year: d.Year, Month: d.Month, Day: d.Day,
		LunarMonth: d.LunarMonth, LunarDay: d.LunarDay, LunarLeap: d.LunarLeap,
		Weekday: d.Weekday, Nth: d.Nth, JieqiName: d.JieqiName,
		Note: d.Note, Tip: d.Tip, RemindDaysBefore: d.RemindDaysBefore,
	}
}

func importantDateError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrImportantDateInvalid) {
		msg := strings.TrimPrefix(err.Error(), store.ErrImportantDateInvalid.Error()+": ")
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	storeError(w, err)
}

func (s *Server) handleListImportantDates(w http.ResponseWriter, r *http.Request) {
	items, err := s.st.ListImportantDates(s.now())
	if err != nil {
		importantDateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleUpcomingImportantDates(w http.ResponseWriter, r *http.Request) {
	days := 30
	if raw := r.URL.Query().Get("days"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 3650 {
			writeError(w, http.StatusBadRequest, "days 须为 0..3650 的整数")
			return
		}
		days = n
	}
	items, err := s.st.UpcomingImportantDates(s.now(), days)
	if err != nil {
		importantDateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateImportantDate(w http.ResponseWriter, r *http.Request) {
	var req importantDateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	in := req.toInput(store.ImportantDateInput{RemindDaysBefore: defaultRemindDaysBefore})
	item, err := s.st.CreateImportantDate(in, s.now())
	if err != nil {
		importantDateError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

// handleImportImportantDates bulk-creates rules (e.g. a one-time
// knowledge-base sync). Duplicates by title+kind+rule — against
// existing rows or within the batch — are skipped, invalid items are
// reported per-item; neither is fatal. Response:
// {ok, created, skipped, errors:[{index,title,error}], items:[created...]}
func (s *Server) handleImportImportantDates(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Items []importantDateRequest `json:"items"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Items) > 500 {
		writeError(w, http.StatusBadRequest, "一次最多导入 500 条")
		return
	}
	inputs := make([]store.ImportantDateInput, len(req.Items))
	for i, item := range req.Items {
		inputs[i] = item.toInput(store.ImportantDateInput{RemindDaysBefore: defaultRemindDaysBefore})
	}
	created, skipped, errs, err := s.st.ImportImportantDates(inputs, s.now())
	if err != nil {
		importantDateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "created": len(created), "skipped": skipped,
		"errors": errs, "items": created,
	})
}

func (s *Server) handleUpdateImportantDate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req importantDateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	existing, err := s.st.GetImportantDate(id, s.now())
	if err != nil {
		importantDateError(w, err)
		return
	}
	item, err := s.st.UpdateImportantDate(id, req.toInput(existingInput(existing)), s.now())
	if err != nil {
		importantDateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteImportantDate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteImportantDate(id); err != nil {
		importantDateError(w, err)
		return
	}
	writeOK(w)
}
