package widgets

import "context"

// --- weather ---
// 数据双通道：Deps.Weather 注入时信封返回完整 weather.Result；
// 未注入时返回占位标记，前端面板自取 /api/weather（共享单例）。
func weatherWidget() *Widget {
	return &Widget{
		ID:          "weather",
		Name:        "天气",
		Description: "当前天气、未来逐小时、下一次降雨/降雪与带伞提醒（Open-Meteo/和风逐小时，高德降级逐日）。",
		// 60s, not 600: the weather service already caches 10min
		// upstream; an equal widget-engine TTL stacks on top and the
		// widget can lag the top-bar capsule (same service, no engine
		// cache) by another 10min, incl. after a city/provider edit.
		RefreshSec: 60,
		DefaultSize: "2x1",
		ParamsSchema: []ParamSchema{
			{Key: "title", Label: "标题（空=天气 · 城市）", Type: "text", Default: ""},
		},
		Fetch: func(ctx context.Context, deps *Deps, _ map[string]any) (any, error) {
			if deps.Weather == nil {
				return map[string]any{"standalone": true}, nil
			}
			return deps.Weather(ctx)
		},
	}
}
