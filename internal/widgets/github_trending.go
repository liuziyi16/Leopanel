package widgets

import "context"

// --- github-trending (GitHub 趋势榜) ---
// Homepage version of the console trending discovery: recently created
// repos sorted by stars (week/month, optional language). Data comes
// from the githubmon client via Deps.GithubTrending (30min cache,
// stale-on-error), so the widget adds no extra GitHub traffic.

func githubTrendingWidget() *Widget {
	return &Widget{
		ID:          "github-trending",
		Name:        "GitHub 趋势榜",
		Description: "近一周/一月新晋热门仓库（按 Star 排序），点击打开仓库。可在控制台 GitHub 页加入发布监控。",
		// 60s, not 1800: githubmon already caches 30min upstream; an
		// equal widget-engine TTL stacks and the widget can lag the
		// console trending list (incl. its manual refresh) by 30min.
		RefreshSec: 60,
		DefaultSize: "2x2",
		ParamsSchema: []ParamSchema{
			{Key: "period", Label: "周期（week=近一周 / month=近一月）", Type: "text", Default: "week"},
			{Key: "language", Label: "语言过滤（留空=全部，如 Go）", Type: "text", Default: ""},
			{Key: "limit", Label: "显示条数（3–20）", Type: "number", Default: 10},
		},
		Fetch: func(ctx context.Context, deps *Deps, params map[string]any) (any, error) {
			if deps.GithubTrending == nil {
				return map[string]any{"items": []any{}, "note": "趋势榜数据源未接线"}, nil
			}
			period := paramString(params, "period")
			if period != "week" {
				period = "month"
			}
			return deps.GithubTrending(ctx, period, paramString(params, "language"))
		},
	}
}
