package api

// MoviePilot MCP tools, graded like REST: config/subscriptions/
// status reads accept read tokens; update/test/subscribe require
// the write scope. The API Token is write-only (hasKey only), and
// every tool runs the same code path as its REST counterpart so
// origin binding and defensive parsing cannot drift.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

func (s *Server) mcpMoviePilotTools() []mcpTool {
	subscribeProps := map[string]any{
		"title":     strProp("标题（必填）"),
		"year":      strProp("年份，如 2024（可选，帮助精确匹配）"),
		"kind":      enumProp("分类", "movie", "tv", "variety"),
		"tmdbId":    intProp("TMDB id（可选，有则精确订阅；来自 get_media_detail 的 tmdbId）"),
		"bangumiId": intProp("Bangumi id（可选；来自 get_media_detail 的 bangumiId）"),
		"season":    intProp("季号（可选，剧集多季时指定）"),
	}
	return []mcpTool{
		{
			Name: "get_moviepilot_config", Description: "MoviePilot 配置：地址与 hasKey（API Token 永不回显）",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.moviePilotConfigView(), nil
			},
		},
		{
			Name: "update_moviepilot_config", Description: "修改 MoviePilot 地址与 API Token（key 只写、省略/空=保留，clear=true 清除 Token；url 传空=清除配置并连带清除 Token；换 origin 且不给新 Token 会清除旧 Token 防泄露到新 host）", Write: true,
			Schema: objSchema(map[string]any{
				"url":   strProp("MoviePilot 地址，如 http://192.168.1.10:3000（空=清除配置）"),
				"key":   strProp("API Token（只写，MoviePilot 设置里的 API_TOKEN）"),
				"clear": boolProp("清除已存 Token（保留地址）"),
			}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.callREST(ctx, s.handlePutMoviePilotConfig,
					http.MethodPut, "/api/moviepilot/config", args, nil)
			},
		},
		{
			Name: "test_moviepilot_config", Description: "测试 MoviePilot 连接（可带未保存的 url/key 先测后存；已存 Token 只会发往已存地址的 origin。返回 ok/message/latencyMs/subscriptionCount，永不回显 Token）", Write: true,
			Schema: objSchema(map[string]any{
				"url": strProp("待测地址，空=已存"),
				"key": strProp("待测 API Token（只写，空=已存）"),
			}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var req moviePilotTestRequest
				if err := json.Unmarshal(args, &req); err != nil {
					return nil, errors.New("参数无效")
				}
				return s.moviePilotTest(ctx, req), nil
			},
		},
		{
			Name: "list_moviepilot_subscriptions", Description: "MoviePilot 订阅列表（名称/年份/类型/季/tmdbId/bangumiId/海报代理路径/状态/总集数/缺集/进度/评分；未配置时 configured=false）。type 可选过滤 movie/tv（tv 含综艺），limit 可选截断",
			Schema: objSchema(map[string]any{
				"type":  enumProp("类型过滤（可选）", "all", "movie", "tv"),
				"limit": intProp("最多返回条数（可选，0/省略=全部）"),
			}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					Type  string `json:"type"`
					Limit int    `json:"limit"`
				}
				_ = json.Unmarshal(args, &a)
				result := s.moviePilotSubscriptions(ctx)
				typeFilter := strings.ToLower(strings.TrimSpace(a.Type))
				if typeFilter == "movie" || typeFilter == "tv" {
					filtered := []moviePilotItem{}
					for _, item := range result.Items {
						if item.Type == typeFilter ||
							(typeFilter == "tv" && item.Type == "variety") {
							filtered = append(filtered, item)
						}
					}
					result.Items = filtered
				}
				if a.Limit > 0 && len(result.Items) > a.Limit {
					result.Items = result.Items[:a.Limit]
				}
				return result, nil
			},
		},
		{
			Name: "subscribe_moviepilot", Description: "在 MoviePilot 添加订阅：有 tmdbId/bangumiId 精确订阅，没有则按标题+年份+分类在 MoviePilot 搜索精确匹配（多义/无匹配返回 state=error 不猜）。已在订阅中返回 state=already，已完成订阅返回 state=completed（不重复订阅），成功 state=subscribed 附 subscription；MP 创建慢时短等待后返回 state=pending（已提交确认中，不是失败），用 get_moviepilot_subscribe_status 轮询到 active/completed", Write: true,
			Schema: objSchema(subscribeProps, "title", "kind"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var req moviePilotSubscribeRequest
				if err := json.Unmarshal(args, &req); err != nil {
					return nil, errors.New("参数无效")
				}
				return s.moviePilotSubscribe(ctx, req)
			},
		},
		{
			Name: "get_moviepilot_subscribe_status", Description: "查询某标题的 MoviePilot 订阅状态（status=none/pending 已提交确认中/active 订阅中/completed 已完成订阅，jobState=error 表示后台任务真实失败可重试，另有 configured/subscribed/completed/ok/state/subscription；tmdbId 优先，否则按 bangumiId 或标题+年份+分类匹配订阅中与历史订阅）",
			Schema: objSchema(subscribeProps),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var req moviePilotSubscribeRequest
				if err := json.Unmarshal(args, &req); err != nil {
					return nil, errors.New("参数无效")
				}
				title := strings.TrimSpace(req.Title)
				if title == "" {
					title = strings.TrimSpace(req.Name)
				}
				tmdbID, bangumiID := req.TmdbID, req.BangumiID
				if tmdbID == 0 {
					tmdbID = req.TmdbIDAlt
				}
				if bangumiID == 0 {
					bangumiID = req.BangumiAlt
				}
				if title == "" && tmdbID == 0 && bangumiID == 0 {
					return nil, errors.New("title 或 tmdbId/bangumiId 必填其一")
				}
				kind := mpNormalizeType(req.Kind)
				if kind != "" && kind != "movie" && kind != "tv" && kind != "variety" {
					return nil, errors.New("kind 必须是 movie / tv / variety")
				}
				return s.moviePilotSubscribeStatus(ctx, title,
					mpYear(string(req.Year)), kind, tmdbID, bangumiID, req.Season), nil
			},
		},
	}
}
