package api

// MCP tools added with MVP+ / phase 2: todos, widgets, service status,
// magpie usage, important dates. Read/write grading matches the REST API.

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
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
	tools := []mcpTool{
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
			Name: "list_widgets", Description: "列出首页小组件实例（类型、参数、排序、尺寸 1x1/2x1/2x2/4x2、启停）",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				if err := s.st.EnsureWidgetTables(); err != nil {
					return nil, err
				}
				return s.st.ListWidgetInstances()
			},
		},
		{
			Name: "get_service_status", Description: "服务集成状态卡：HA/qBittorrent/Transmission/Emby 统计与正在播放（服务端代理+缓存；配置增删改见 list_services/create_service/update_service）",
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
	tools = append(tools, s.mcpImportantDateTools()...)
	return append(tools, mcpTool{
		Name: "get_almanac",
		Description: "列出某公历年的节气与节日标记（24 节气 + 元旦/春节/除夕/元宵/端午/中秋/国庆等内置节日），" +
			"与首页问候语、日历小组件同一数据源（GET /api/almanac）。每条 {date,name,kind:jieqi|festival,priority}，" +
			"priority 高者为同一天的主标记。year 缺省为今年，范围 1900..2100。",
		Schema: objSchema(map[string]any{
			"year": intProp("公历年份 1900..2100，缺省今年"),
		}),
		Run: func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				Year *int `json:"year"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, errors.New("参数无效: " + err.Error())
			}
			year := s.now().Year()
			if a.Year != nil {
				year = *a.Year
			}
			if year < 1900 || year > 2100 {
				return nil, errors.New("year 须在 1900..2100 之间")
			}
			return map[string]any{"year": year, "marks": store.AlmanacMarks(year)}, nil
		},
	})
}

// --- important dates （重要日期提醒） ---
//
// Entries are rules, not precomputed solar dates: the caller passes
// the rule (kind + its fields) and the panel computes nextDate /
// daysRemaining. Descriptions double as instructions for
// conversational maintenance (e.g. Hermes knowledge-base sync), so
// they spell out every kind's required fields with examples. Read
// tools work with a read-only token; create/update/delete/import set
// Write and are rejected for read-only tokens by mcpCallTool.

func (s *Server) mcpImportantDateTools() []mcpTool {
	props := map[string]any{
		"title": strProp("名称，如「妈妈生日」「中秋节」「母亲节」"),
		"who":   strProp("对象/关系，可空，如「妈妈」「我和媳妇儿」"),
		"type":  strProp("分类：birthday（生日）|anniversary（纪念日）|memorial（忌日/缅怀）|festival（节日）|custom（自定义，默认）"),
		"kind": strProp("规则类型（必填其一）：" +
			"solar=公历固定日期（month+day）；" +
			"lunar=农历（lunarMonth+lunarDay，可选 lunarLeap）；" +
			"nth_weekday=某月第几个周几（month+weekday+nth，如母亲节）；" +
			"chuxi=除夕（无其它字段）；" +
			"jieqi=节气（jieqiName，如清明）"),
		"recurrence":       strProp("重复：yearly（每年，默认）|none（一次性，必须带 year）"),
		"year":             intProp("一次性日期的年份（recurrence=none 时必填；lunar/chuxi 为农历年，其余为公历年）"),
		"month":            intProp("公历月 1..12（kind=solar / nth_weekday）"),
		"day":              intProp("公历日 1..31（kind=solar；2 月 29 日在非闰年按 2 月 28 日）"),
		"lunarMonth":       intProp("农历月 1..12（kind=lunar；正月=1，八月=8，冬月=11，腊月=12）"),
		"lunarDay":         intProp("农历日 1..30（kind=lunar；三十遇小月自动按廿九）"),
		"lunarLeap":        boolProp("是否农历闰月（kind=lunar 时可选，默认 false；没有该闰月的年份自动按同名正月）"),
		"weekday":          intProp("星期（kind=nth_weekday）：0=周一、1=周二、2=周三、3=周四、4=周五、5=周六、6=周日"),
		"nth":              intProp("第几个（kind=nth_weekday）：1..5，-1=最后一个；如母亲节 nth=2"),
		"jieqiName":        strProp("节气名（kind=jieqi）：小寒/大寒/立春/雨水/惊蛰/春分/清明/谷雨/立夏/小满/芒种/夏至/小暑/大暑/立秋/处暑/白露/秋分/寒露/霜降/立冬/小雪/大雪/冬至"),
		"note":             strProp("备注，可空"),
		"tip":              strProp("提醒语，可空，如「记得拍照留念」「提前订蛋糕」"),
		"remindDaysBefore": intProp("提前几天开始提醒（0..365，默认 7；0=只在当天提醒）"),
	}
	return []mcpTool{
		{
			Name: "list_important_dates",
			Description: "列出全部重要日期规则（生日/纪念日/节日，含农历、节气、除夕、第几个周几），" +
				"按剩余天数升序、已过去的一次性日期排最后。每条含全部规则字段（kind 及对应字段、who、tip 等）" +
				"和算好的下一次公历日期 nextDate、剩余天数 daysRemaining（负数=已过去的一次性日期）、isToday。",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.st.ListImportantDates(s.now())
			},
		},
		{
			Name: "get_upcoming_important_dates",
			Description: "列出未来 days 天内（含今天）到来的重要日期，按剩余天数升序，字段同 list_important_dates。" +
				"回答「最近有什么生日/纪念日/节日」时用这个。",
			Schema: objSchema(map[string]any{
				"days": intProp("未来天数窗口，默认 30，范围 0..3650"),
			}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					Days *int `json:"days"`
				}
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				days := 30
				if a.Days != nil {
					days = *a.Days
				}
				if days < 0 || days > 3650 {
					return nil, errors.New("days 须在 0..3650 之间")
				}
				return s.st.UpcomingImportantDates(s.now(), days)
			},
		},
		{
			Name: "create_important_date", Write: true,
			Description: "新建一条重要日期规则（传规则，不要自己换算阳历日期，面板会算 nextDate）。示例：" +
				"「妈妈生日农历八月十五，提前一周提醒」→ {title:\"妈妈生日\", who:\"妈妈\", type:\"birthday\", kind:\"lunar\", lunarMonth:8, lunarDay:15, remindDaysBefore:7}；" +
				"「中秋节」→ {title:\"中秋节\", type:\"festival\", kind:\"lunar\", lunarMonth:8, lunarDay:15}；" +
				"「母亲节」→ {title:\"母亲节\", type:\"festival\", kind:\"nth_weekday\", month:5, weekday:6, nth:2}（5 月第 2 个周日，周日=6）；" +
				"「父亲节」→ {title:\"父亲节\", type:\"festival\", kind:\"nth_weekday\", month:6, weekday:6, nth:3}；" +
				"「清明」→ {title:\"清明\", type:\"festival\", kind:\"jieqi\", jieqiName:\"清明\"}；" +
				"「除夕」→ {title:\"除夕\", type:\"festival\", kind:\"chuxi\"}；" +
				"「结婚纪念日 5 月 20 号」→ {title:\"结婚纪念日\", type:\"anniversary\", kind:\"solar\", month:5, day:20}。" +
				"返回新建条目（含算好的 nextDate/daysRemaining）。",
			Schema: objSchema(props, "title", "kind"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var req importantDateRequest
				if err := json.Unmarshal(args, &req); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				in := req.toInput(store.ImportantDateInput{RemindDaysBefore: defaultRemindDaysBefore})
				return s.st.CreateImportantDate(in, s.now())
			},
		},
		{
			Name: "update_important_date", Write: true,
			Description: "修改重要日期（只传要改的字段，未传的保持原样；id 见 list_important_dates；" +
				"改 kind 时要同时传新 kind 需要的字段）。字段含义同 create_important_date，" +
				"如把提醒改成提前 3 天：{id:1, remindDaysBefore:3}。",
			Schema: objSchema(mergeProps(props, map[string]any{
				"id": intProp("重要日期 id"),
			}), "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID int64 `json:"id"`
					importantDateRequest
				}
				if err := json.Unmarshal(args, &a); err != nil || a.ID <= 0 {
					return nil, errors.New("参数无效: id 必填")
				}
				existing, err := s.st.GetImportantDate(a.ID, s.now())
				if err != nil {
					return nil, err
				}
				return s.st.UpdateImportantDate(a.ID,
					a.importantDateRequest.toInput(existingInput(existing)), s.now())
			},
		},
		{
			Name: "delete_important_date", Write: true, Destructive: true,
			Description: "删除一条重要日期（id 见 list_important_dates）。删除前先向用户确认是哪一条。",
			Schema:      objSchema(map[string]any{"id": intProp("重要日期 id")}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.DeleteImportantDate(id); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "deletedImportantDateId": id}, nil
			},
		},
		{
			Name: "import_important_dates", Write: true,
			Description: "批量导入重要日期规则（知识库一次性同步用）：items 数组，每条字段同 create_important_date。" +
				"按 title+kind+规则去重（与已有条目及批内重复都跳过），无效条目逐条报错但不中断整批。" +
				"返回 {created:新建数, skipped:跳过数（重复+无效）, errors:[{index,title,error}], items:[新建条目]}。" +
				"例：{items:[{title:\"中秋节\",type:\"festival\",kind:\"lunar\",lunarMonth:8,lunarDay:15}," +
				"{title:\"母亲节\",type:\"festival\",kind:\"nth_weekday\",month:5,weekday:6,nth:2}," +
				"{title:\"除夕\",type:\"festival\",kind:\"chuxi\"}]}。重复调用安全（已导入的会 skipped）。",
			Schema: objSchema(map[string]any{
				"items": map[string]any{
					"type":        "array",
					"description": "重要日期规则数组，每条字段同 create_important_date（title、kind 及 kind 对应字段必填）",
					"items":       objSchema(props, "title", "kind"),
				},
			}, "items"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					Items []importantDateRequest `json:"items"`
				}
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				if len(a.Items) > 500 {
					return nil, errors.New("一次最多导入 500 条")
				}
				inputs := make([]store.ImportantDateInput, len(a.Items))
				for i, item := range a.Items {
					inputs[i] = item.toInput(store.ImportantDateInput{RemindDaysBefore: defaultRemindDaysBefore})
				}
				created, skipped, errs, err := s.st.ImportImportantDates(inputs, s.now())
				if err != nil {
					return nil, err
				}
				return map[string]any{
					"created": len(created), "skipped": skipped,
					"errors": errs, "items": created,
				}, nil
			},
		},
	}
}
