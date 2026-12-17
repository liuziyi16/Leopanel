package widgets

import (
	"context"
	"fmt"
	"time"
)

// --- countdown ---

type countdownData struct {
	Title    string `json:"title"`
	Date     string `json:"date"`
	DaysLeft int    `json:"daysLeft"` // calendar days; negative when past
	IsToday  bool   `json:"isToday"`
	IsPast   bool   `json:"isPast"`
	Label    string `json:"label"`
}

func countdownWidget() *Widget {
	return &Widget{
		ID:          "countdown",
		Name:        "倒数日",
		Description: "某个日期还剩多少天，可添加多个实例（如生日、假期）。",
		RefreshSec:  300, // cheap local calc; 3600 crossed midnight/edits stale
		DefaultSize: "1x1",
		ParamsSchema: []ParamSchema{
			{Key: "title", Label: "标题", Type: "text", Default: "倒数日"},
			{Key: "date", Label: "目标日期", Type: "date", Default: ""},
		},
		Fetch: func(_ context.Context, deps *Deps, params map[string]any) (any, error) {
			title := paramString(params, "title")
			if title == "" {
				title = "倒数日"
			}
			dateText := paramString(params, "date")
			if dateText == "" {
				return nil, fmt.Errorf("未配置目标日期，编辑小组件填写")
			}
			target, err := time.ParseInLocation("2006-01-02", dateText, deps.now().Location())
			if err != nil {
				return nil, fmt.Errorf("日期格式应为 YYYY-MM-DD")
			}
			return countdownOf(title, dateText, target, deps.now()), nil
		},
	}
}

// countdownOf counts whole calendar days between today (local) and target.
func countdownOf(title, dateText string, target, now time.Time) countdownData {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	targetDay := time.Date(target.Year(), target.Month(), target.Day(), 0, 0, 0, 0, now.Location())
	days := int(targetDay.Sub(today).Hours() / 24)
	data := countdownData{
		Title: title, Date: dateText, DaysLeft: days,
		IsToday: days == 0, IsPast: days < 0,
	}
	switch {
	case days > 0:
		data.Label = fmt.Sprintf("还有 %d 天", days)
	case days == 0:
		data.Label = "就是今天"
	default:
		data.Label = fmt.Sprintf("已过去 %d 天", -days)
	}
	return data
}

// --- todo-summary ---

func todoSummaryWidget() *Widget {
	return &Widget{
		ID:          "todo-summary",
		Name:        "待办概览",
		Description: "今日 / 逾期待办计数与前几条（我的一天口径）。待办模块未启用时显示为空。",
		RefreshSec:  60,
		DefaultSize: "2x1",
		Fetch: func(_ context.Context, deps *Deps, _ map[string]any) (any, error) {
			if deps.Store == nil {
				return map[string]any{"available": false, "todayCount": 0,
					"overdueCount": 0, "items": []any{}}, nil
			}
			return deps.Store.WidgetTodoSummary(deps.now())
		},
	}
}

// --- magpie-usage ---
//
// The widget resolves usage through deps.MagpieUsage — the exact same
// server cache/fetch path as the console usage tab — so the two surfaces
// always show identical numbers. (Previously it only read the persisted
// magpie_cache snapshot, which was refreshed solely when the console tab
// fetched; the widget could lag hours behind the console.) The snapshot
// remains as fallback when no resolver is wired (tests) or magpie is down.

func magpieUsageWidget() *Widget {
	return &Widget{
		ID:          "magpie-usage",
		Name:        "magpie 用量",
		Description: "AI 网关用量概览（与控制台用量同源）。未配置时显示占位，详情见控制台用量 tab。",
		// 60s, not 300: the shared magpie cache is already 5min; an
		// equal widget-engine TTL stacks and the widget can lag the
		// console tab by another 5min despite the single source.
		RefreshSec: 60,
		DefaultSize: "2x1",
		Fetch: func(ctx context.Context, deps *Deps, _ map[string]any) (any, error) {
			if deps.MagpieUsage != nil {
				return deps.MagpieUsage(ctx)
			}
			if deps.Store == nil {
				return map[string]any{"configured": false, "fetchedAt": "",
					"entries": map[string]any{},
					"note":    "用量详情见控制台用量 tab"}, nil
			}
			cache, err := deps.Store.WidgetMagpieCache()
			if err != nil {
				return nil, err
			}
			return struct {
				Configured bool   `json:"configured"`
				FetchedAt  string `json:"fetchedAt"`
				Stale      bool   `json:"stale"`
				Entries    any    `json:"entries"`
				Note       string `json:"note"`
			}{
				Configured: cache.Configured,
				FetchedAt:  cache.FetchedAt,
				Stale:      cache.Stale,
				Entries:    cache.Entries,
				Note:       "用量详情见控制台用量 tab",
			}, nil
		},
	}
}
