package widgets

import (
	"context"
	"strings"
)

// --- calendar ---
//
// The frontend renders the month grid, lunar dates and todo dots;
// the backend only supplies today's date plus the effective week
// start / lunar toggle. Week start resolution: instance param
// (monday|sunday) > global calendarWeekStart setting > monday.

type calendarData struct {
	Today     string `json:"today"`     // YYYY-MM-DD, server local date
	WeekStart string `json:"weekStart"` // monday | sunday
	ShowLunar bool   `json:"showLunar"`
}

func calendarWidget() *Widget {
	return &Widget{
		ID:          "calendar",
		Name:        "日历",
		Description: "月历视图：农历、节假日与待办标记；周起始可跟随全局设置或单独指定。",
		RefreshSec:  300, // cheap local calc; 3600 crossed midnight/edits stale
		DefaultSize: "2x2",
		ParamsSchema: []ParamSchema{
			{Key: "weekStart", Label: "周起始（monday/sunday，空=跟随设置）", Type: "text", Default: ""},
			{Key: "showLunar", Label: "显示农历（true/false）", Type: "text", Default: "true"},
		},
		Fetch: func(_ context.Context, deps *Deps, params map[string]any) (any, error) {
			setting := ""
			if deps.Store != nil {
				setting, _ = deps.Store.Setting("calendarWeekStart")
			}
			return calendarOf(deps.now().Format("2006-01-02"),
				paramString(params, "weekStart"), setting,
				paramString(params, "showLunar")), nil
		},
	}
}

// calendarOf resolves the effective calendar config leniently:
// unknown weekStart values fall through to the next source, and
// only explicit false-ish showLunar values hide the lunar dates.
func calendarOf(today, paramWeekStart, settingWeekStart, showLunar string) calendarData {
	weekStart := "monday"
	for _, v := range []string{paramWeekStart, settingWeekStart} {
		if v = strings.ToLower(strings.TrimSpace(v)); v == "monday" || v == "sunday" {
			weekStart = v
			break
		}
	}
	lunar := true
	switch strings.ToLower(strings.TrimSpace(showLunar)) {
	case "false", "0", "no", "off":
		lunar = false
	}
	return calendarData{Today: today, WeekStart: weekStart, ShowLunar: lunar}
}
