package api

import (
	"net/http"
	"strconv"

	"github.com/liuziyi16/leopanel/internal/store"
)

// Almanac （节气/节日标记） route:
//
//	GET /api/almanac?year=2026  marks whose solar date falls in year
//	                            (default: server's current year)
//
// Marks are computed by store.AlmanacMarks from the same jieqi/lunar
// tables as important dates — the single source the greeting and the
// calendar widget render from. Read-only; read tokens may call it.

func (s *Server) registerAlmanacRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/almanac", s.requireAuth(s.handleAlmanac))
}

func (s *Server) handleAlmanac(w http.ResponseWriter, r *http.Request) {
	year := s.now().Year()
	if raw := r.URL.Query().Get("year"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1900 || parsed > 2100 {
			writeError(w, http.StatusBadRequest, "year 须为 1900..2100 的整数")
			return
		}
		year = parsed
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"year":  year,
		"marks": store.AlmanacMarks(year),
	})
}
