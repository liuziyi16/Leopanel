package widgets

import (
	"context"
	"time"
)

// --- moviepilot-subscriptions (MoviePilot 订阅) ---
// Homepage list of MoviePilot subscriptions with episode progress.
// Data comes from the api layer via Deps.MoviePilotSubscriptions
// (config + credentials live there, like GithubTrending); the
// callback returns the REST subscriptions payload shape
// {configured, ok, error?, note?, total, items} filtered by type.
// No truncation: the card scrolls, so every subscription must be
// reachable (the old limit=10 default hid the rest). The limit
// param is kept only so stored instances stay valid; it is ignored.
// Unconfigured is a note, not an
// error, so the card can prompt for setup instead of going red.

func moviePilotSubscriptionsWidget() *Widget {
	return &Widget{
		ID:            "moviepilot-subscriptions",
		Name:          "MoviePilot 订阅",
		Description:   "MoviePilot 订阅列表与集数进度（需先在设置里配置 MoviePilot 地址与 API Token）。",
		RefreshSec:    300,
		FetchTimeout:  25 * time.Second, // active+history parallel, MP can be slow
		ErrorCacheSec: 60,
		DefaultSize:   "2x2",
		ParamsSchema: []ParamSchema{
			{Key: "limit", Label: "显示条数（已忽略，全部滚动显示）", Type: "number", Default: 0},
			{Key: "type", Label: "类型过滤（all=全部 / movie=电影 / tv=剧集含综艺）", Type: "text", Default: "all"},
		},
		Fetch: func(ctx context.Context, deps *Deps, params map[string]any) (any, error) {
			if deps.MoviePilotSubscriptions == nil {
				return map[string]any{
					"configured": false, "ok": false, "total": 0,
					"items": []any{}, "note": "MoviePilot 数据源未接线",
				}, nil
			}
			limit := 0 // 0 = all; stored limit values are ignored
			typeFilter := paramString(params, "type")
			switch typeFilter {
			case "movie", "tv":
			case "variety":
				typeFilter = "tv"
			default:
				typeFilter = "all"
			}
			return deps.MoviePilotSubscriptions(ctx, limit, typeFilter)
		},
	}
}
