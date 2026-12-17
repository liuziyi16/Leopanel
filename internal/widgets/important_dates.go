package widgets

import (
	"context"

	"github.com/liuziyi16/leopanel/internal/store"
)

// --- important-dates ---
//
// Data: {items: [important-date items]} — the same JSON shape as
// GET /api/important-dates, restricted to occurrences within
// windowDays (today included), soonest first, capped at limit.
// Catalog only: no instance is auto-seeded; the user adds it from
// the widget picker like any other widget.

func importantDatesWidget() *Widget {
	return &Widget{
		ID:          "important-dates",
		Name:        "重要日期",
		Description: "生日 / 纪念日 / 节日等重要日期的下一次到来与剩余天数（支持农历、节气、除夕、第几个周几；条目含 who/tip）。在「重要日期」里维护。",
		RefreshSec:  300, // cheap local calc; 3600 crossed midnight/edits stale
		DefaultSize: "2x2",
		ParamsSchema: []ParamSchema{
			{Key: "limit", Label: "最多显示条数", Type: "number", Default: 5},
			{Key: "windowDays", Label: "显示未来天数内", Type: "number", Default: 365},
		},
		Fetch: func(_ context.Context, deps *Deps, params map[string]any) (any, error) {
			if deps.Store == nil {
				return map[string]any{"items": []store.ImportantDate{}}, nil
			}
			limit := paramInt(params, "limit", 5)
			if limit <= 0 {
				limit = 5
			}
			if limit > 50 {
				limit = 50
			}
			windowDays := paramInt(params, "windowDays", 365)
			if windowDays < 0 {
				windowDays = 365
			}
			if windowDays > 3650 {
				windowDays = 3650
			}
			items, err := deps.Store.UpcomingImportantDates(deps.now(), windowDays)
			if err != nil {
				return nil, err
			}
			if len(items) > limit {
				items = items[:limit]
			}
			return map[string]any{"items": items}, nil
		},
	}
}
