package api

// MCP capability alignment (Jackie, 2026-12-16): tools added so the
// MCP surface matches what the REST API / UI can do — card usage and
// health, widget catalog/instance CRUD (incl. the 4x2 wide size),
// service-integration config CRUD, settings + outbound proxy routing,
// TMDB/magpie config, GitHub monitor ordering, containers, todo lists
// and trash/restore/purge.
//
// Grading matches REST exactly: read tools accept read tokens; every
// tool that mutates state (including probes that write snapshots or
// health, which are POSTs in REST) requires the write scope.
// Session-only REST operations stay out of MCP on purpose: password,
// API-token management, backup export/import, bookmark import and
// arming container control (container start/stop itself is exposed,
// still gated by that session-only switch). Browser-local UI state
// (widget/service/group collapse in localStorage) has no server API
// and cannot be driven over MCP.
//
// Complex write paths (settings, outbound, TMDB, magpie, services)
// run through the very same REST handlers in-process, so validation,
// credential origin-binding and secret handling can never drift
// between REST and MCP. Secrets are write-only here too: schemas
// accept them, responses only ever report hasKey/hasAuth/proxyDisplay.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"time"

	"github.com/liuziyi16/leopanel/internal/certs"
	"github.com/liuziyi16/leopanel/internal/githubmon"
	"github.com/liuziyi16/leopanel/internal/store"
	"github.com/liuziyi16/leopanel/internal/widgets"
)

// callREST invokes a REST handler in-process and returns its decoded
// JSON body. pathValues fill r.PathValue for {id}-style routes.
func (s *Server) callREST(ctx context.Context, handler http.HandlerFunc,
	method, path string, body json.RawMessage, pathValues map[string]string) (any, error) {
	if len(body) == 0 {
		body = json.RawMessage("{}")
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(body)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range pathValues {
		req.SetPathValue(k, v)
	}
	rec := httptest.NewRecorder()
	handler(rec, req)
	var out any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		return nil, errors.New("internal_error")
	}
	if rec.Code >= 400 {
		if m, ok := out.(map[string]any); ok {
			if msg, ok := m["error"].(string); ok && msg != "" {
				return nil, errors.New(msg)
			}
		}
		return nil, errors.New("internal_error")
	}
	return out, nil
}

func idsProp(desc string) map[string]any {
	return map[string]any{
		"type": "array", "description": desc,
		"items": map[string]any{"type": "integer"},
	}
}

func objProp(desc string) map[string]any {
	return map[string]any{"type": "object", "description": desc}
}

func argIDs(args json.RawMessage) ([]int64, error) {
	var a struct {
		IDs []int64 `json:"ids"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, errors.New("参数无效: " + err.Error())
	}
	if len(a.IDs) == 0 {
		return nil, errors.New("ids 不能为空")
	}
	return a.IDs, nil
}

func (s *Server) mcpAlignTools() []mcpTool {
	serviceProps := map[string]any{
		"type":          strProp("集成类型：ha（Home Assistant）/ qb（qBittorrent）/ transmission / emby"),
		"name":          strProp("显示名称"),
		"url":           strProp("服务地址，如 http://192.168.1.10:8123（凭据绑定此地址的 origin，换 host 需重新填凭据）"),
		"openUrl":       strProp("点击打开地址（局域网），可空（空=用 url）；地址只分局域网和其他、按值自动分类，与导航卡片同语义"),
		"openUrlWan":    strProp("点击打开地址（其他：域名或 Tailscale），可空；外网模式用它，自动经 Tailscale 访问时优先 Tailscale 地址"),
		"openUrlCustom": strProp("点击打开地址（其他 2，旧字段兼容 =openOtherUrls[1]），可空"),
		"openOtherUrls": strArrayProp("点击打开的其他地址完整列表（最多 8 个任意增减）；传了以它为准，openUrlWan/openUrlCustom 同步前两个"),
		"enabled":       boolProp("是否启用（默认 true）"),
		"auth": objProp("凭据（只写，永不回显）：{token?, apiKey?, username?, password?, clearToken?, clearApiKey?, clearUsername?, clearPassword?}。" +
			"HA 用 token，Emby 用 apiKey，qB/TR 用 username+password 或 apiKey。更新时空字段=保留已存凭据（同 origin 时），clearX=true 显式清除"),
		"config": objProp("非秘密配置：HA {entities:[{entityId,label,unit?}], powerEntityId?, energyEntityId?}；" +
			"qB {skipTlsVerify?}；Emby {showNowPlaying?, showLatest?}。未知字段会被丢弃"),
	}
	widgetProps := map[string]any{
		"widgetId": strProp("小组件类型 id（见 list_widget_catalog，如 github-trending / media-recommendations / calendar）"),
		"params":   objProp("参数对象，字段见 list_widget_catalog 对应类型的 paramsSchema；省略=默认值，未知键丢弃"),
		"enabled":  boolProp("是否启用（默认 true）"),
		"size":     strProp("尺寸：1x1 / 2x1 / 2x2 / 4x2（宽版，如影视推荐横向拉长）；省略=该类型默认尺寸"),
	}
	return []mcpTool{
		// --- cards: usage, health, duplicate, reorder ---
		{
			Name: "get_card_usage", Description: "最近常用统计：卡片点击次数与最近使用时间（次数降序），与首页常用条同源",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.st.ListCardUsage(48)
			},
		},
		{
			Name: "remove_card_usage", Description: "把一张卡移出最近常用（只清统计，不删卡片）", Write: true,
			Schema: objSchema(map[string]any{"id": intProp("卡片 id")}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.RemoveCardUsage(id); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "removedCardId": id}, nil
			},
		},
		{
			Name: "reset_card_usage", Description: "清空全部最近常用点击统计", Write: true, Destructive: true,
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				if err := s.st.ResetCardUsage(); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true}, nil
			},
		},
		{
			Name: "get_cards_health", Description: "卡片健康状态点批量结果：每张可探测卡（未绑容器、未关 healthCheckOff、有 http(s) 地址）的 ok/down/unknown、响应毫秒与状态码；全局开关关闭时 enabled=false",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.callREST(ctx, s.handleCardsHealth, http.MethodGet, "/api/cards/health", nil, nil)
			},
		},
		{
			Name: "check_dead_links", Description: "死链检测：逐个探测卡片的局域网+全部其他地址（含绑容器卡），返回每条地址 ok/down/invalid。cardIds 省略=全部卡，kinds 省略=lan/other 全查", Write: true,
			Schema: objSchema(map[string]any{
				"cardIds": idsProp("要检测的卡片 id 数组，可省略"),
				"kinds": map[string]any{"type": "array", "description": "地址种类子集：lan / other（旧 wan/custom 兼容为 other），可省略",
					"items": map[string]any{"type": "string"}},
			}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.callREST(ctx, s.handleDeadLinksCheck, http.MethodPost,
					"/api/cards/deadlinks/check", args, nil)
			},
		},
		{
			Name: "duplicate_card", Description: "复制一张卡片到同组原卡之后（名称加「 副本」）", Write: true,
			Schema: objSchema(map[string]any{"id": intProp("卡片 id")}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				return s.st.DuplicateCard(id)
			},
		},
		{
			Name: "reorder_cards", Description: "按 ids 顺序重排某分组内的卡片（ids 为该组全部卡片 id 的新顺序）", Write: true,
			Schema: objSchema(map[string]any{
				"groupId": intProp("分组 id"),
				"ids":     idsProp("卡片 id 新顺序"),
			}, "groupId", "ids"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					GroupID int64   `json:"groupId"`
					IDs     []int64 `json:"ids"`
				}
				if err := json.Unmarshal(args, &a); err != nil || a.GroupID <= 0 {
					return nil, errors.New("参数无效: groupId 必填")
				}
				if err := s.st.ReorderCards(a.GroupID, a.IDs); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true}, nil
			},
		},
		{
			Name: "reorder_groups", Description: "按 ids 顺序重排全部分组", Write: true,
			Schema: objSchema(map[string]any{"ids": idsProp("分组 id 新顺序")}, "ids"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				ids, err := argIDs(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.ReorderGroups(ids); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true}, nil
			},
		},

		// --- containers ---
		{
			Name: "list_containers", Description: "Docker 容器列表与 CPU/RAM 占用、运行状态（docker.sock 未挂载时 available=false）；权威读数：缓存过期时等刷新完成才返回，不给旧数据；fetchedAt 为取数时间、stale 恒为 false；controlEnabled 表示启停开关是否已开启",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				res := s.listContainersFresh(ctx)
				containers, err := res.containers, res.err
				resp := map[string]any{
					"available":      err == nil,
					"controlEnabled": s.containerControlEnabled(),
					"containers":     containers,
					"stale":          res.stale,
					"fetchedAt":      formatFetchedAt(res.fetchedAt),
				}
				if err != nil {
					resp["error"] = err.Error()
					resp["containers"] = []widgets.Container{}
				}
				return resp, nil
			},
		},
		{
			Name: "container_action", Description: "启动/停止/重启容器（id 见 list_containers）。仅当面板「容器启停」开关已开启时可用；开关本身只能在浏览器里打开，MCP 不能开启", Write: true, Destructive: true,
			Schema: objSchema(map[string]any{
				"id":     strProp("容器 id（list_containers 的 id）"),
				"action": strProp("start / stop / restart"),
			}, "id", "action"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID     string `json:"id"`
					Action string `json:"action"`
				}
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				if a.Action != "start" && a.Action != "stop" && a.Action != "restart" {
					return nil, errors.New("action 必须是 start / stop / restart")
				}
				if !s.containerControlEnabled() {
					return nil, errors.New("容器启停未开启：先在小组件编辑模式打开「容器启停」开关")
				}
				if !widgets.ValidContainerID(a.ID) {
					return nil, errors.New("容器 id 无效")
				}
				if err := widgets.ContainerAction(ctx, s.dockerSocket, a.ID, a.Action); err != nil {
					return nil, err
				}
				s.invalidateContainersCache()
				return map[string]any{"ok": true, "id": a.ID, "action": a.Action}, nil
			},
		},

		// --- widgets: catalog + instance CRUD ---
		{
			Name: "list_widget_catalog", Description: "可添加的小组件类型目录（id、名称、说明、paramsSchema 参数定义、默认尺寸 defaultSize）",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return map[string]any{"widgets": s.newWidgetHandlers().engine.Catalog()}, nil
			},
		},
		{
			Name: "create_widget", Description: "在首页添加一个小组件实例（排在最后；类型与参数见 list_widget_catalog，尺寸 1x1/2x1/2x2/4x2）", Write: true,
			Schema: objSchema(widgetProps, "widgetId"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var req widgetInstanceRequest
				if err := json.Unmarshal(args, &req); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				h := s.newWidgetHandlers()
				def, ok := h.engine.Lookup(req.WidgetID)
				if !ok {
					return nil, errors.New("未知小组件：" + req.WidgetID)
				}
				params, err := widgets.ValidateParams(def, req.Params)
				if err != nil {
					return nil, err
				}
				size := def.DefaultSize
				if req.Size != nil {
					size = *req.Size
				}
				if !widgets.ValidSize(size) {
					return nil, errors.New("尺寸只能是 1x1 / 2x1 / 2x2 / 4x2")
				}
				enabled := true
				if req.Enabled != nil {
					enabled = *req.Enabled
				}
				if err := s.st.EnsureWidgetTables(); err != nil {
					return nil, err
				}
				return s.st.CreateWidgetInstance(store.WidgetInstance{
					WidgetID: req.WidgetID, Params: params, Enabled: enabled, Size: size,
				})
			},
		},
		{
			Name: "update_widget", Description: "修改小组件实例（只传要改的：params 全量替换并按 schema 校验、enabled 启停、size 尺寸 1x1/2x1/2x2/4x2；widgetId 类型不可改，换类型请删了重加）", Write: true,
			Schema: objSchema(mergeProps(widgetProps, map[string]any{
				"id": intProp("小组件实例 id（见 list_widgets）"),
			}), "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID int64 `json:"id"`
					widgetInstanceRequest
				}
				if err := json.Unmarshal(args, &a); err != nil || a.ID <= 0 {
					return nil, errors.New("参数无效: id 必填")
				}
				if err := s.st.EnsureWidgetTables(); err != nil {
					return nil, err
				}
				current, err := s.st.GetWidgetInstance(a.ID)
				if err != nil {
					return nil, err
				}
				if a.Params != nil {
					def, known := s.newWidgetHandlers().engine.Lookup(current.WidgetID)
					if !known {
						return nil, errors.New("未知小组件：" + current.WidgetID)
					}
					params, err := widgets.ValidateParams(def, a.Params)
					if err != nil {
						return nil, err
					}
					current.Params = params
				}
				if a.Enabled != nil {
					current.Enabled = *a.Enabled
				}
				if a.Size != nil {
					if !widgets.ValidSize(*a.Size) {
						return nil, errors.New("尺寸只能是 1x1 / 2x1 / 2x2 / 4x2")
					}
					current.Size = *a.Size
				}
				return s.st.UpdateWidgetInstance(current)
			},
		},
		{
			Name: "delete_widget", Description: "删除一个首页小组件实例", Write: true, Destructive: true,
			Schema: objSchema(map[string]any{"id": intProp("小组件实例 id")}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.EnsureWidgetTables(); err != nil {
					return nil, err
				}
				if err := s.st.DeleteWidgetInstance(id); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "deletedWidgetId": id}, nil
			},
		},
		{
			Name: "reorder_widgets", Description: "按 ids 顺序重排首页小组件实例", Write: true,
			Schema: objSchema(map[string]any{"ids": idsProp("小组件实例 id 新顺序")}, "ids"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				ids, err := argIDs(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.EnsureWidgetTables(); err != nil {
					return nil, err
				}
				if err := s.st.ReorderWidgetInstances(ids); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true}, nil
			},
		},
		{
			Name: "get_widget_data", Description: "读取一个小组件实例的当前数据（{ok,error?,fetchedAt,data} 信封；refresh=true 绕过缓存强刷）",
			Schema: objSchema(map[string]any{
				"id":      intProp("小组件实例 id"),
				"refresh": boolProp("是否强制刷新（默认 false 用缓存）"),
			}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID      int64 `json:"id"`
					Refresh bool  `json:"refresh"`
				}
				if err := json.Unmarshal(args, &a); err != nil || a.ID <= 0 {
					return nil, errors.New("参数无效: id 必填")
				}
				if err := s.st.EnsureWidgetTables(); err != nil {
					return nil, err
				}
				inst, err := s.st.GetWidgetInstance(a.ID)
				if err != nil {
					return nil, err
				}
				return s.newWidgetHandlers().engine.Data(ctx, inst, a.Refresh), nil
			},
		},

		{
			Name: "get_media_detail", Description: "影视详情（评分/剧情/类型/导演/演员/集数）：按 sourceId+nativeId 取平台详情并用 TMDB 精确匹配补全；sourceId/nativeId/kind/title 来自 media-recommendations 小组件数据条目",
			Schema: objSchema(map[string]any{
				"sourceId":    enumProp("来源", "tmdb", "tencent", "bilibili", "iqiyi", "mango", "migu", "cctv", "bangumi"),
				"nativeId":    strProp("平台原生 id（条目的 nativeId）"),
				"kind":        enumProp("分类", "movies", "tv", "variety"),
				"title":       strProp("标题"),
				"year":        strProp("年份（可选，帮助 TMDB 匹配）"),
				"rating":      map[string]any{"type": "number", "description": "列表评分（可选兜底）"},
				"voteCount":   intProp("评分人数（可选兜底）"),
				"posterUrl":   strProp("海报代理路径（可选兜底）"),
				"url":         strProp("原站链接（可选）"),
				"overview":    strProp("列表简介（可选兜底）"),
				"episodeInfo": strProp("集数信息（可选兜底）"),
			}, "sourceId", "kind", "title"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var req widgets.MediaDetailRequest
				if err := json.Unmarshal(args, &req); err != nil {
					return nil, errors.New("参数无效")
				}
				return s.mediaDetail(ctx, req)
			},
		},

		// --- service integrations config ---
		{
			Name: "list_services", Description: "列出服务集成配置（HA/qB/TR/Emby 的地址、启停、排序、config 与 hasAuth；凭据永不回显）",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				if err := s.st.EnsureServiceTables(); err != nil {
					return nil, err
				}
				list, err := s.st.ListIntegrations()
				if err != nil {
					return nil, err
				}
				views := make([]integrationView, 0, len(list))
				for _, in := range list {
					views = append(views, viewOf(in))
				}
				return map[string]any{"integrations": views}, nil
			},
		},
		{
			Name: "create_service", Description: "新建服务集成（HA/qB/TR/Emby；凭据加密存储、只写不回显，需已设主密钥）", Write: true,
			Schema: objSchema(serviceProps, "type", "name", "url"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.callREST(ctx, s.handleCreateService, http.MethodPost, "/api/services", args, nil)
			},
		},
		{
			Name: "update_service", Description: "修改服务集成（字段同 create_service；auth 空字段=保留已存凭据，但 url 换 origin 且不给新凭据时会清除旧凭据防泄露到新 host）", Write: true,
			Schema: objSchema(mergeProps(serviceProps, map[string]any{
				"id": intProp("服务集成 id（见 list_services）"),
			}), "id", "name", "url"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				return s.callREST(ctx, s.handleUpdateService, http.MethodPut,
					"/api/services/"+strconv.FormatInt(id, 10), args,
					map[string]string{"id": strconv.FormatInt(id, 10)})
			},
		},
		{
			Name: "delete_service", Description: "删除一个服务集成配置", Write: true, Destructive: true,
			Schema: objSchema(map[string]any{"id": intProp("服务集成 id")}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.EnsureServiceTables(); err != nil {
					return nil, err
				}
				if err := s.st.DeleteIntegration(id); err != nil {
					return nil, err
				}
				clearStatusCaches()
				return map[string]any{"ok": true, "deletedServiceId": id}, nil
			},
		},
		{
			Name: "reorder_services", Description: "按 ids 顺序重排服务集成（首页服务卡顺序）", Write: true,
			Schema: objSchema(map[string]any{"ids": idsProp("服务集成 id 新顺序")}, "ids"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				ids, err := argIDs(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.EnsureServiceTables(); err != nil {
					return nil, err
				}
				if err := s.st.ReorderIntegrations(ids); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true}, nil
			},
		},
		{
			Name: "test_service", Description: "立即探测服务集成配置是否连通：传 id 测已存配置（可带字段覆盖，空凭据回落已存、同 origin 才合并），或传 type/url/auth/config 测未保存配置。返回 {ok, preview?/error?}", Write: true,
			Schema: objSchema(mergeProps(serviceProps, map[string]any{
				"id": intProp("已存服务集成 id，可选（与 type/url 二选一）"),
			})),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.callREST(ctx, s.handleTestService, http.MethodPost, "/api/services/test", args, nil)
			},
		},

		// --- settings / outbound / TMDB / magpie ---
		{
			Name: "update_settings", Description: "修改面板设置（只传要改的字段，未传保持原样；字段与校验同设置页。gaodeKey/qweatherKey 只写不回显，空=保留；改 qweatherHost 且不给新 Key 会清除已存和风 Key）", Write: true,
			Schema: objSchema(map[string]any{
				"weatherCity":       strProp("天气城市，如 北京"),
				"weatherProvider":   strProp("天气服务商：openmeteo / gaode / qweather"),
				"gaodeKey":          strProp("高德 Key（只写，空=保留）"),
				"qweatherKey":       strProp("和风 Key（只写，空=保留）"),
				"qweatherHost":      strProp("和风 API Host，如 devapi.qweather.com"),
				"theme":             strProp("主题：light / dark / system"),
				"lanCidrs":          strProp("自定义内网网段，逗号分隔 CIDR，如 100.64.0.0/10（把 Tailscale 判为内网）"),
				"wallpaperSource":   strProp("壁纸来源：off / bing / random / custom"),
				"wallpaperRefresh":  strProp("壁纸刷新：open / hourly / daily"),
				"wallpaperUrl":      strProp("自定义壁纸图片 URL"),
				"wallpaperBlur":     intProp("壁纸模糊 px 0..30"),
				"wallpaperDim":      intProp("壁纸遮罩 % 0..80"),
				"defaultOpenMode":   strProp("卡片默认打开方式：new / current / window"),
				"searchEngine":      strProp("默认搜索引擎：site（站内卡片）/ bing / google / baidu / duckduckgo / custom"),
				"customSearchUrl":   strProp("自定义搜索引擎 URL 模板（含 %s 或 {query}）"),
				"customCss":         strProp("自定义 CSS（服务端清洗，≤20000 字节）"),
				"siteTitle":         strProp("站点标题"),
				"siteLogo":          strProp("站点 Logo：emoji/文字或图片 URL"),
				"siteLogoStyle":     strProp("Logo 样式：text / image / online / 空（推断）"),
				"accentColor":       strProp("强调色 #rrggbb，空=默认"),
				"cardHealthCheck":   boolProp("卡片健康状态点总开关"),
				"layoutDensity":     strProp("布局密度：loose / standard / compact"),
				"calendarWeekStart": strProp("日历周起始：monday / sunday"),
			}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.callREST(ctx, s.handlePutSettings, http.MethodPut, "/api/settings", args, nil)
			},
		},
		{
			Name: "get_outbound", Description: "外部地址与代理清单：每类服务端外部地址（TMDB/天气/GitHub/壁纸/卡片/服务/magpie/证书/探活等）的用途、当前地址、是否走代理；代理只回 hasProxy 与脱敏 proxyDisplay",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.outboundView(), nil
			},
		},
		{
			Name: "update_outbound", Description: "修改全局代理与逐类路由：proxyUrl 只写（http/https/socks5，可带账号密码，加密存、永不回显；空=保留，clearProxy=true 清除）；routes 为类别→是否走代理（类别 key 见 get_outbound）；addresses 可改 tmdbApiBaseUrl/tmdbImageBaseUrl/qweatherHost", Write: true,
			Schema: objSchema(map[string]any{
				"proxyUrl":   strProp("代理服务器地址，如 http://127.0.0.1:7890 / socks5://127.0.0.1:1080（只写）"),
				"clearProxy": boolProp("清除已存代理"),
				"routes":     objProp("类别路由开关，如 {\"github\":true,\"cards\":false}（key 见 get_outbound items）"),
				"addresses":  objProp("可编辑地址，如 {\"tmdbApiBaseUrl\":\"https://api.tmdb.org\"}"),
			}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.callREST(ctx, s.handlePutOutbound, http.MethodPut, "/api/outbound", args, nil)
			},
		},
		{
			Name: "check_outbound", Description: "检测全部外部地址当前连接状态（正常/异常/未配置+耗时+原因），按当前代理勾选走；可带未保存的 proxyUrl/routes/addresses 先测后存，对比直连与代理", Write: true,
			Schema: objSchema(map[string]any{
				"proxyUrl":  strProp("待测代理（只写，空=用已存）"),
				"routes":    objProp("待测路由开关（类别→bool），省略=已存"),
				"addresses": objProp("待测地址覆盖（tmdbApiBaseUrl/tmdbImageBaseUrl/qweatherHost）"),
			}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.callREST(ctx, s.handleCheckOutbound, http.MethodPost, "/api/outbound/check", args, nil)
			},
		},
		{
			Name: "get_tmdb_config", Description: "TMDB 配置：API/图片地址与默认值、hasKey、hasProxy 与脱敏 proxyDisplay（Key 与代理凭据永不回显）",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.tmdbConfigView(), nil
			},
		},
		{
			Name: "update_tmdb_config", Description: "修改 TMDB 配置：key 只写（空=保留，clear=true 清除）、apiBaseUrl/imageBaseUrl（空=默认）、proxyUrl 只写（全局代理，clearProxy=true 清除）", Write: true,
			Schema: objSchema(map[string]any{
				"key":          strProp("TMDB API Key（只写）"),
				"clear":        boolProp("清除已存 Key"),
				"apiBaseUrl":   strProp("API 地址，如 https://api.tmdb.org（空=默认 api.themoviedb.org/3）"),
				"imageBaseUrl": strProp("图片地址（空=默认 image.tmdb.org/t/p）"),
				"proxyUrl":     strProp("代理地址（只写，全局共用）"),
				"clearProxy":   boolProp("清除代理"),
			}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.callREST(ctx, s.handlePutTMDBConfig, http.MethodPut, "/api/media/tmdb/config", args, nil)
			},
		},
		{
			Name: "test_tmdb", Description: "测试 TMDB 连接（可带未保存的 key/apiBaseUrl/proxyUrl 先测后存；返回 ok/状态码/耗时，永不回显 Key）", Write: true,
			Schema: objSchema(map[string]any{
				"key":        strProp("待测 Key（只写，空=已存）"),
				"apiBaseUrl": strProp("待测 API 地址，空=已存/默认"),
				"proxyUrl":   strProp("待测代理（只写，空=已存）"),
				"clearProxy": boolProp("按直连测试"),
			}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.callREST(ctx, s.handleTestTMDB, http.MethodPost, "/api/media/tmdb/test", args, nil)
			},
		},
		{
			Name: "get_magpie_config", Description: "magpie 配置：地址与 hasKey（Gateway Key 永不回显）",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				keyEnc, _ := s.st.Setting(setMagpieKeyEnc)
				return map[string]any{
					"url": s.settingOr(setMagpieURL, ""), "hasKey": keyEnc != "",
				}, nil
			},
		},
		{
			Name: "update_magpie_config", Description: "修改 magpie 地址与 Gateway Key（key 只写、空=保留；url 传空=清除配置并连带清除 Key；换 origin 且不给新 Key 会清除旧 Key）", Write: true,
			Schema: objSchema(map[string]any{
				"url": strProp("magpie 地址，如 http://192.168.1.10:3425（空=清除）"),
				"key": strProp("Gateway Key（只写，空=保留）"),
			}, "url"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.callREST(ctx, s.handlePutMagpieConfig, http.MethodPut, "/api/magpie/config", args, nil)
			},
		},

		// --- GitHub monitor ordering / trending ---
		{
			Name: "reorder_github_repos", Description: "按 ids 顺序重排 GitHub 发布监控清单", Write: true,
			Schema: objSchema(map[string]any{"ids": idsProp("监控记录 id 新顺序（见 list_github_repos）")}, "ids"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				ids, err := argIDs(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.ReorderGithubRepos(ids); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true}, nil
			},
		},
		{
			Name: "set_github_repo_enabled", Description: "启用/停用某个仓库的发布监控（停用保留记录不再拉取）", Write: true,
			Schema: objSchema(map[string]any{
				"id":      intProp("监控记录 id"),
				"enabled": boolProp("true=启用，false=停用"),
			}, "id", "enabled"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID      int64 `json:"id"`
					Enabled *bool `json:"enabled"`
				}
				if err := json.Unmarshal(args, &a); err != nil || a.ID <= 0 || a.Enabled == nil {
					return nil, errors.New("参数无效: id 与 enabled 必填")
				}
				return s.st.SetGithubRepoEnabled(a.ID, *a.Enabled)
			},
		},
		{
			Name: "update_github_repo", Description: "更新 GitHub 监控仓库的容器绑定/手动当前版本（传空字符串清除；未传不改）", Write: true,
			Schema: objSchema(map[string]any{
				"id":              intProp("监控记录 id（见 list_github_repos）"),
				"containerName":   strProp("绑定的 Docker 容器名，空字符串=解绑"),
				"versionOverride": strProp("手动当前版本（如 2.0.2），空字符串=清除、改走容器解析"),
			}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID              int64   `json:"id"`
					ContainerName   *string `json:"containerName"`
					VersionOverride *string `json:"versionOverride"`
				}
				if err := json.Unmarshal(args, &a); err != nil || a.ID <= 0 {
					return nil, errors.New("参数无效: id 必填")
				}
				if a.ContainerName != nil {
					*a.ContainerName = strings.TrimSpace(*a.ContainerName)
				}
				if a.VersionOverride != nil {
					*a.VersionOverride = strings.TrimSpace(*a.VersionOverride)
				}
				updated, err := s.st.UpdateGithubRepoBinding(a.ID, a.ContainerName, a.VersionOverride)
				if err != nil {
					return nil, err
				}
				return s.enrichGithubRepos(ctx, []store.GithubRepo{updated})[0], nil
			},
		},
		{
			Name: "refresh_github_repos", Description: "立即刷新全部 GitHub 发布监控（拉取最新 release）", Write: true,
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				refreshed := s.github.RefreshAll(ctx)
				return map[string]any{"ok": true, "refreshed": refreshed}, nil
			},
		},
		{
			Name: "mark_github_seen", Description: "把 GitHub 新版提醒标记为已看（清首页提醒条的 GitHub 项）", Write: true,
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				if err := s.st.SetMeta("github_seen_at", time.Now().UTC().Format(time.RFC3339)); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true}, nil
			},
		},
		{
			Name: "get_github_trending", Description: "GitHub 趋势榜（近一周/一月热门仓库，可按语言过滤；30 分钟缓存，refresh=true 强刷）",
			Schema: objSchema(map[string]any{
				"period":   strProp("week（近一周，默认）/ month（近一月）"),
				"language": strProp("语言过滤，如 Go / TypeScript，可空=全部"),
				"refresh":  boolProp("强制刷新（默认 false 用缓存）"),
			}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					Period   string `json:"period"`
					Language string `json:"language"`
					Refresh  bool   `json:"refresh"`
				}
				_ = json.Unmarshal(args, &a)
				return s.github.TrendingQuery(ctx, a.Period, a.Language, a.Refresh), nil
			},
		},
		{
			Name: "get_github_repo_detail", Description: "GitHub 仓库详情（简介/Star/Fork/语言/Topics/最近更新/最新正式版与发布说明摘要，含是否已在发布监控 monitored；30 分钟缓存）",
			Schema: objSchema(map[string]any{
				"fullName": strProp("仓库全名 owner/repo"),
			}, "fullName"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					FullName string `json:"fullName"`
				}
				_ = json.Unmarshal(args, &a)
				fullName := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(a.FullName), "https://github.com/"), "/")
				if !githubmon.ValidFullName(fullName) {
					return nil, errors.New("仓库格式应为 owner/repo")
				}
				detail := s.github.RepoDetail(ctx, fullName)
				if repos, err := s.st.ListGithubRepos(); err == nil {
					for _, repo := range repos {
						if strings.EqualFold(repo.FullName, fullName) {
							detail.Monitored = true
							break
						}
					}
				}
				return detail, nil
			},
		},

		// --- certs / ports ---
		{
			Name: "check_cert", Description: "立即重新检查一条证书监控并更新到期信息", Write: true,
			Schema: objSchema(map[string]any{"id": intProp("证书监控 id（见 list_certs）")}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				cert, err := s.st.GetCert(id)
				if err != nil {
					return nil, err
				}
				s.st.SaveCertSnapshot(certs.Check(ctx, cert))
				return s.st.GetCert(id)
			},
		},
		{
			Name: "update_manual_port", Description: "修改手动登记端口（只传要改的字段）", Write: true,
			Schema: objSchema(map[string]any{
				"id":    intProp("手动端口 id（见 list_ports 的 manual）"),
				"name":  strProp("名称"),
				"port":  intProp("端口号"),
				"proto": strProp("tcp 或 udp"),
				"note":  strProp("备注"),
			}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID    int64   `json:"id"`
					Name  *string `json:"name"`
					Port  *int    `json:"port"`
					Proto *string `json:"proto"`
					Note  *string `json:"note"`
				}
				if err := json.Unmarshal(args, &a); err != nil || a.ID <= 0 {
					return nil, errors.New("参数无效: id 必填")
				}
				manual, err := s.st.ListManualPorts()
				if err != nil {
					return nil, err
				}
				var current *store.ManualPort
				for i := range manual {
					if manual[i].ID == a.ID {
						current = &manual[i]
						break
					}
				}
				if current == nil {
					return nil, store.ErrNotFound
				}
				req := manualPortRequest{
					Name: current.Name, Port: current.Port,
					Proto: current.Proto, Note: current.Note,
				}
				if a.Name != nil {
					req.Name = *a.Name
				}
				if a.Port != nil {
					req.Port = *a.Port
				}
				if a.Proto != nil {
					req.Proto = *a.Proto
				}
				if a.Note != nil {
					req.Note = *a.Note
				}
				m, err := validateManualPort(req)
				if err != nil {
					return nil, err
				}
				m.ID = a.ID
				return s.st.UpdateManualPort(m)
			},
		},

		// --- todo lists / trash lifecycle ---
		{
			Name: "create_todo_list", Description: "新建待办清单", Write: true,
			Schema: objSchema(map[string]any{
				"name":  strProp("清单名"),
				"color": strProp("颜色标识，可空"),
			}, "name"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a todoListRequest
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				if err := s.st.EnsureTodoTables(); err != nil {
					return nil, err
				}
				return s.st.CreateTodoList(a.Name, a.Color)
			},
		},
		{
			Name: "update_todo_list", Description: "修改待办清单名称/颜色（只传要改的）", Write: true,
			Schema: objSchema(map[string]any{
				"id":    intProp("清单 id（见 list_todos 的 lists）"),
				"name":  strProp("新清单名"),
				"color": strProp("颜色标识"),
			}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID    int64   `json:"id"`
					Name  *string `json:"name"`
					Color *string `json:"color"`
				}
				if err := json.Unmarshal(args, &a); err != nil || a.ID <= 0 {
					return nil, errors.New("参数无效: id 必填")
				}
				if err := s.st.EnsureTodoTables(); err != nil {
					return nil, err
				}
				lists, _, err := s.st.TodoListsWithCounts(todayLocal())
				if err != nil {
					return nil, err
				}
				name, color, found := "", "", false
				for _, l := range lists {
					if l.ID == a.ID {
						name, color, found = l.Name, l.Color, true
						break
					}
				}
				if !found {
					return nil, store.ErrNotFound
				}
				if a.Name != nil {
					name = *a.Name
				}
				if a.Color != nil {
					color = *a.Color
				}
				return s.st.UpdateTodoList(a.ID, name, color)
			},
		},
		{
			Name: "delete_todo_list", Description: "删除待办清单（任务移入最早的剩余清单；最后一个清单不能删）", Write: true, Destructive: true,
			Schema: objSchema(map[string]any{"id": intProp("清单 id")}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.EnsureTodoTables(); err != nil {
					return nil, err
				}
				if err := s.st.DeleteTodoList(id); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "deletedTodoListId": id}, nil
			},
		},
		{
			Name: "delete_todo", Description: "把待办移入回收站（可 restore_todo 恢复；彻底删除用 purge_todo）", Write: true,
			Schema: objSchema(map[string]any{"id": intProp("任务 id")}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.EnsureTodoTables(); err != nil {
					return nil, err
				}
				if err := s.st.TrashTodo(id); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "trashedTodoId": id}, nil
			},
		},
		{
			Name: "restore_todo", Description: "从回收站恢复待办", Write: true,
			Schema: objSchema(map[string]any{"id": intProp("任务 id")}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.EnsureTodoTables(); err != nil {
					return nil, err
				}
				return s.st.RestoreTodo(id)
			},
		},
		{
			Name: "purge_todo", Description: "彻底删除回收站中的待办（不可恢复）", Write: true, Destructive: true,
			Schema: objSchema(map[string]any{"id": intProp("任务 id")}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.EnsureTodoTables(); err != nil {
					return nil, err
				}
				if err := s.st.PurgeTodo(id); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "purgedTodoId": id}, nil
			},
		},
		{
			Name: "reorder_todos", Description: "按 ids 顺序重排待办（同级任务顺序）", Write: true,
			Schema: objSchema(map[string]any{"ids": idsProp("任务 id 新顺序")}, "ids"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				ids, err := argIDs(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.EnsureTodoTables(); err != nil {
					return nil, err
				}
				if err := s.st.ReorderTodos(ids); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true}, nil
			},
		},
	}
}
