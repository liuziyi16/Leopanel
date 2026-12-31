package api

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/liuziyi16/leopanel/internal/store"
)

// MCP parity for the notification center: read tools for read
// tokens, send/read/delete for write tokens. notify-scope tokens
// cannot use MCP at all (enforced in handleMCP).
func (s *Server) mcpNotificationTools() []mcpTool {
	return []mcpTool{
		{
			Name:        "list_notifications",
			Description: "通知中心列表（置顶优先、未读其次、最新在前）：category 分类（important-date 到期日/github/cert 证书/external 外部服务/system 系统）、source 来源服务、unreadOnly 只看未读、archived=true 看已读归档（month 按已读月份 YYYY-MM 筛选）、query 搜索标题/正文/来源；每条带 pinned（本条置顶）与 categoryPinned（本类置顶，类内至多一条当前条）；返回 items/total/unreadTotal（静音不计）/pinnedTotal（首页可见置顶数，静音不计）/categories/sources/mutes/archiveMonths",
			Schema: objSchema(map[string]any{
				"category":   enumProp("分类筛选", "important-date", "github", "cert", "external", "system"),
				"source":     strProp("来源服务名筛选，如 重要日期/GitHub/某外部服务"),
				"unreadOnly": map[string]any{"type": "boolean", "description": "只看未读"},
				"archived":   map[string]any{"type": "boolean", "description": "看已读归档而非收件箱"},
				"month":      strProp("归档月份 YYYY-MM（按已读时间）"),
				"pinnedOnly": map[string]any{"type": "boolean", "description": "只看置顶（本条或本类）"},
				"query":      strProp("搜索关键词"),
				"limit":      intProp("条数，默认 50，上限 200"),
				"offset":     intProp("偏移"),
			}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					Category   string `json:"category"`
					Source     string `json:"source"`
					UnreadOnly bool   `json:"unreadOnly"`
					Archived   bool   `json:"archived"`
					Month      string `json:"month"`
					PinnedOnly bool   `json:"pinnedOnly"`
					Query      string `json:"query"`
					Limit      int    `json:"limit"`
					Offset     int    `json:"offset"`
				}
				if len(args) > 0 {
					if err := json.Unmarshal(args, &a); err != nil {
						return nil, errors.New("参数无效: " + err.Error())
					}
				}
				return s.listNotifications(store.NotificationFilter{
					Category: a.Category, Source: a.Source,
					UnreadOnly: a.UnreadOnly, Archived: a.Archived,
					Month: a.Month, PinnedOnly: a.PinnedOnly, Query: a.Query,
					Limit: a.Limit, Offset: a.Offset,
				})
			},
		},
		{
			Name:        "get_notification_summary",
			Description: "通知汇总（与首页通知入口同源）：unreadTotal 未读数（静音不计、已读置顶不虚增）、pinned 置顶条（本条/本类，已读也常驻，最多 5 条）与 pinnedTotal/pinnedMore（超出条数）、各分类未读数、latest 最新 3 条未读非置顶摘要（不与 pinned 重复）",
			Schema:      objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.notificationSummary()
			},
		},
		{
			Name:        "send_notification",
			Description: "发送一条通知到通知中心（分类固定 external）：source 来源服务名、title 标题（必填）、body 正文、imageUrl 图片 http(s) 地址、link 跳转地址、level info/warn/danger、dedupeKey 防重复（同 key 不重复发）",
			Write:       true,
			Schema: objSchema(map[string]any{
				"source":    strProp("来源服务名，如 MoviePilot"),
				"title":     strProp("标题（必填）"),
				"body":      strProp("正文，可空"),
				"imageUrl":  strProp("图片 http(s) 地址，可空"),
				"link":      strProp("跳转 http(s) 地址，可空"),
				"level":     enumProp("级别", "info", "warn", "danger"),
				"dedupeKey": strProp("防重复键，可空；同 source+key 只保留一条"),
			}, "title"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var req sendNotificationRequest
				if err := json.Unmarshal(args, &req); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				view, created, err := s.sendNotification(req)
				if err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "created": created, "notification": view}, nil
			},
		},
		{
			Name:        "mark_notifications_read",
			Description: "标记通知已读：ids 列表，或 all=true 全部（可带 category 只标该分类）",
			Write:       true,
			Schema: objSchema(map[string]any{
				"ids":      map[string]any{"type": "array", "description": "通知 id 列表", "items": map[string]any{"type": "integer"}},
				"all":      map[string]any{"type": "boolean", "description": "全部已读"},
				"category": enumProp("all 时限定分类", "important-date", "github", "cert", "external", "system"),
			}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var req notificationIDsRequest
				if err := json.Unmarshal(args, &req); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				if !validIDs(req.IDs) {
					return nil, errors.New("ids 无效（最多 1000 个）")
				}
				n, err := s.st.MarkNotificationsRead(req.IDs, req.All, req.Category)
				if err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "count": n}, nil
			},
		},
		{
			Name:        "mark_notifications_unread",
			Description: "恢复通知未读（ids 列表，继续提醒）：已读清 read_at，归档消息一并移回收件箱未读；已是未读的不重复计",
			Write:       true,
			Schema: objSchema(map[string]any{
				"ids": map[string]any{"type": "array", "description": "通知 id 列表", "items": map[string]any{"type": "integer"}},
			}, "ids"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var req notificationIDsRequest
				if err := json.Unmarshal(args, &req); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				if !validIDs(req.IDs) || len(req.IDs) == 0 {
					return nil, errors.New("ids 无效（1–1000 个）")
				}
				n, err := s.st.MarkNotificationsUnread(req.IDs)
				if err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "count": n}, nil
			},
		},
		{
			Name:        "delete_notifications",
			Description: "批量删除通知（ids 列表）",
			Write:       true, Destructive: true,
			Schema: objSchema(map[string]any{
				"ids": map[string]any{"type": "array", "description": "通知 id 列表", "items": map[string]any{"type": "integer"}},
			}, "ids"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var req notificationIDsRequest
				if err := json.Unmarshal(args, &req); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				if !validIDs(req.IDs) || len(req.IDs) == 0 {
					return nil, errors.New("ids 无效（1–1000 个）")
				}
				n, urls, err := s.st.DeleteNotificationsReturningImages(req.IDs)
				if err == nil {
					s.cleanupNotificationImages(urls)
				}
				if err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "count": n}, nil
			},
		},
		{
			Name:        "get_notification_mutes",
			Description: "通知免打扰规则列表：kind=category 按分类静音、kind=source 按来源服务静音；静音消息仍入库可查，但不计未读角标与首页入口",
			Schema:      objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				mutes, err := s.st.ListNotificationMutes()
				if err != nil {
					return nil, err
				}
				return map[string]any{"mutes": mutes}, nil
			},
		},
		{
			Name:        "set_notification_mute",
			Description: "设置/取消通知免打扰：kind category（value 为分类）或 source（value 为来源服务名），muted=true 静音、false 恢复",
			Write:       true,
			Schema: objSchema(map[string]any{
				"kind":  enumProp("静音维度", "category", "source"),
				"value": strProp("分类名或来源服务名"),
				"muted": map[string]any{"type": "boolean", "description": "true 静音，false 恢复"},
			}, "kind", "value"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var req setNotificationMuteRequest
				if err := json.Unmarshal(args, &req); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				mutes, err := s.setNotificationMute(req)
				if err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "mutes": mutes}, nil
			},
		},
		{
			Name:        "pin_notifications",
			Description: "置顶/取消置顶通知：scope=item 本条置顶（默认，ids 可批量，danger 到达时自动本条置顶）；scope=category 本类置顶（ids 恰好一条，顶替该分类原当前条，同类新到非静音消息会自动顶替它（到期日/证书跟随最近到期的一条，变成今天/升级 danger 也顶替，例行刷新不抢位），返回 replaced 为被顶替的旧条）；两种置顶互相独立、已读也常驻首页且免自动归档，直到手动取消",
			Write:       true,
			Schema: objSchema(map[string]any{
				"ids":    map[string]any{"type": "array", "description": "通知 id 列表（scope=category 时恰好一条）", "items": map[string]any{"type": "integer"}},
				"pinned": map[string]any{"type": "boolean", "description": "true 置顶，false 取消"},
				"scope":  enumProp("置顶范围：item 本条 / category 本类", "item", "category"),
			}, "ids"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var req pinNotificationsRequest
				if err := json.Unmarshal(args, &req); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				return s.pinNotifications(req)
			},
		},
	}
}
