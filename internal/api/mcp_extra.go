package api

// MCP tools added with MVP+ / phase 2: todos, widgets, service status,
// magpie usage. Read/write grading matches the REST API.

import (
	"context"
	"strconv"
	"strings"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/liuziyi16/leopanel/internal/services"
	"github.com/liuziyi16/leopanel/internal/store"
)

func boolProp(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

func (s *Server) mcpExtraTools() []mcpTool {
	todoProps := map[string]any{
		"title":      strProp("任务标题"),
		"listId":     intProp("所属清单 id（见 list_todos 的 lists；0/省略=默认清单）"),
		"parentId":   intProp("父任务 id（子任务，最多嵌套 5 级；省略=根任务）"),
		"note":       strProp("备注，可空"),
		"important":  boolProp("是否标星重要"),
		"myDay":      boolProp("是否加入「我的一天」（今天）"),
		"dueAt":      strProp("截止时间 RFC3339，如 2026-12-22T09:00:00+08:00，可空"),
		"repeatRule": strProp("重复规则：daily|weekly|monthly|yearly|every:Nd|every:Nw|every:Nm，可空"),
		"remind":     boolProp("是否站内提醒"),
	}
	return []mcpTool{
		{
			Name: "list_todos", Description: "列出待办：view=myday|important|planned|done|trash 或 list:{id}，含清单与智能计数",
			Schema: objSchema(map[string]any{
				"view": strProp("视图，默认 myday"),
			}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					View string `json:"view"`
				}
				_ = json.Unmarshal(args, &a)
				if a.View == "" {
					a.View = "myday"
				}
				if err := s.st.EnsureTodoTables(); err != nil {
					return nil, err
				}
				view, listID := a.View, int64(0)
				switch {
				case view == "myday" || view == "important" || view == "planned" ||
					view == "done" || view == "trash":
				case strings.HasPrefix(view, "list:"):
					id, err := strconv.ParseInt(strings.TrimPrefix(view, "list:"), 10, 64)
					if err != nil || id <= 0 {
						return nil, errors.New("view 参数无效")
					}
					view, listID = "list", id
				default:
					return nil, errors.New("view 参数无效")
				}
				lists, smart, err := s.st.TodoListsWithCounts(todayLocal())
				if err != nil {
					return nil, err
				}
				todos, err := s.st.ListTodos(view, listID, todayLocal())
				if err != nil {
					return nil, err
				}
				return map[string]any{"lists": lists, "smart": smart, "todos": todos}, nil
			},
		},
		{
			Name: "create_todo", Description: "新建待办任务（可带子任务 parentId、截止、重复、我的一天）", Write: true,
			Schema: objSchema(todoProps, "title"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					Title      string `json:"title"`
					ListID     int64  `json:"listId"`
					ParentID   int64  `json:"parentId"`
					Note       string `json:"note"`
					Important  bool   `json:"important"`
					MyDay      bool   `json:"myDay"`
					DueAt      string `json:"dueAt"`
					RepeatRule string `json:"repeatRule"`
					Remind     bool   `json:"remind"`
				}
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				if err := s.st.EnsureTodoTables(); err != nil {
					return nil, err
				}
				myDayDate := ""
				if a.MyDay {
					myDayDate = todayLocal()
				}
				return s.st.CreateTodo(store.TodoCreate{
					Title: a.Title, ListID: a.ListID, ParentID: a.ParentID,
					Note: a.Note, Important: a.Important, MyDayDate: myDayDate,
					DueAt: a.DueAt, RepeatRule: a.RepeatRule, Remind: a.Remind,
				})
			},
		},
		{
			Name: "update_todo", Description: "修改待办（只传要改的字段；myDay=true 加入我的一天、false 移出）", Write: true,
			Schema: objSchema(mergeProps(todoProps, map[string]any{
				"id": intProp("任务 id"),
			}), "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID         int64   `json:"id"`
					Title      *string `json:"title"`
					ListID     *int64  `json:"listId"`
					ParentID   *int64  `json:"parentId"`
					Note       *string `json:"note"`
					Important  *bool   `json:"important"`
					MyDay      *bool   `json:"myDay"`
					DueAt      *string `json:"dueAt"`
					RepeatRule *string `json:"repeatRule"`
					Remind     *bool   `json:"remind"`
				}
				if err := json.Unmarshal(args, &a); err != nil || a.ID <= 0 {
					return nil, errors.New("参数无效: id 必填")
				}
				if err := s.st.EnsureTodoTables(); err != nil {
					return nil, err
				}
				p := store.TodoPatch{
					Title: a.Title, ListID: a.ListID, ParentID: a.ParentID,
					Note: a.Note, Important: a.Important, DueAt: a.DueAt,
					RepeatRule: a.RepeatRule, Remind: a.Remind,
				}
				if a.MyDay != nil {
					d := ""
					if *a.MyDay {
						d = todayLocal()
					}
					p.MyDayDate = &d
				}
				return s.st.UpdateTodo(a.ID, p)
			},
		},
		{
			Name: "complete_todo", Description: "完成/取消完成待办（重复任务完成时自动生成下一条并返回 next）", Write: true,
			Schema: objSchema(map[string]any{"id": intProp("任务 id")}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.EnsureTodoTables(); err != nil {
					return nil, err
				}
				todo, next, err := s.st.ToggleTodo(id, time.Now())
				if err != nil {
					return nil, err
				}
				return map[string]any{"todo": todo, "next": next}, nil
			},
		},
		{
			Name: "list_widgets", Description: "列出首页小组件实例（类型、参数、排序、尺寸、启停）",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				if err := s.st.EnsureWidgetTables(); err != nil {
					return nil, err
				}
				return s.st.ListWidgetInstances()
			},
		},
		{
			Name: "get_service_status", Description: "服务集成状态卡：HA/qBittorrent/Emby 四格统计与正在播放（服务端代理+缓存）",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				if err := s.st.EnsureServiceTables(); err != nil {
					return nil, err
				}
				list, err := s.st.ListIntegrations()
				if err != nil {
					return nil, err
				}
				enabled := make([]store.Integration, 0, len(list))
				for _, in := range list {
					if in.Enabled {
						enabled = append(enabled, in)
					}
				}
				results := make([]services.Result, len(enabled))
				var wg sync.WaitGroup
				for i, in := range enabled {
					wg.Add(1)
					go func(i int, in store.Integration) {
						defer wg.Done()
						results[i] = s.fetchIntegration(ctx, in)
					}(i, in)
				}
				wg.Wait()
				cards := []serviceCard{}
				for i, in := range enabled {
					cards = append(cards, cardsFor(in, results[i])...)
				}
				return map[string]any{"cards": cards}, nil
			},
		},
		{
			Name: "get_magpie_usage", Description: "magpie 用量与配额（今日/7 日汇总 + 各订阅计划配额卡；未配置时 ok=false）",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				url := s.settingOr(setMagpieURL, "")
				if url == "" {
					return map[string]any{"ok": false, "error": "未配置 magpie 地址"}, nil
				}
				key := ""
				if enc, _ := s.st.Setting(setMagpieKeyEnc); enc != "" {
					if s.box == nil {
						return map[string]any{"ok": false, "error": "未设置主密钥，无法解密 magpie Gateway Key"}, nil
					}
					plain, err := s.box.Decrypt(enc)
					if err != nil {
						return map[string]any{"ok": false, "error": "magpie Gateway Key 解密失败"}, nil
					}
					key = plain
				}
				return services.FetchMagpie(ctx, url, key), nil
			},
		},
	}
}
