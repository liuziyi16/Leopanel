package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/liuziyi16/leopanel/internal/certs"
	"github.com/liuziyi16/leopanel/internal/dockerports"
	"github.com/liuziyi16/leopanel/internal/githubmon"
	"github.com/liuziyi16/leopanel/internal/store"
)

// Built-in MCP server (Model Context Protocol, Streamable HTTP
// transport, protocol 2025-03-26). Hand-rolled JSON-RPC 2.0 to keep
// the binary dependency-free. Stateless: no Mcp-Session-Id is issued,
// every POST is self-contained and authenticated with an API token
// (Authorization: Bearer leo_...). Read tools accept read tokens;
// write tools require the write scope.

const mcpProtocolVersion = "2025-03-26"

var mcpSupportedVersions = map[string]bool{
	"2025-06-18": true,
	"2025-03-26": true,
	"2024-11-05": true,
}

// JSON-RPC error codes.
const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func rpcErr(id json.RawMessage, code int, msg string) rpcResponse {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}}
}

func rpcOK(id json.RawMessage, result any) rpcResponse {
	return rpcResponse{JSONRPC: "2.0", ID: id, Result: result}
}

// handleMCP serves POST /mcp. GET/DELETE (server-initiated streams /
// session termination) are not offered: 405, as the spec allows.
func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeError(w, http.StatusMethodNotAllowed, "MCP 端点只接受 POST（Streamable HTTP）")
		return
	}
	// DNS-rebinding protection: a browser Origin must match Host.
	if origin := r.Header.Get("Origin"); origin != "" {
		if u, err := url.Parse(origin); err != nil || u.Host != r.Host {
			writeError(w, http.StatusForbidden, "origin 不匹配")
			return
		}
	}
	plain, present := bearerToken(r)
	if !present {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeError(w, http.StatusUnauthorized, "需要 API Token（Authorization: Bearer leo_...）")
		return
	}
	tok, rateLimited, ok := s.authenticateToken(r, plain)
	if rateLimited {
		writeError(w, http.StatusTooManyRequests, "认证尝试过于频繁，请 1 分钟后再试")
		return
	}
	if !ok {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeError(w, http.StatusUnauthorized, "invalid_token")
		return
	}
	if tok.Scope == "notify" {
		writeError(w, http.StatusForbidden, "通知 Token 不能使用 MCP")
		return
	}

	body := http.MaxBytesReader(w, r.Body, 1<<20)
	var raw json.RawMessage
	if err := json.NewDecoder(body).Decode(&raw); err != nil {
		writeJSON(w, http.StatusOK, rpcErr(nil, rpcParseError, "Parse error"))
		return
	}
	// Batch arrays were allowed in 2025-03-26; accept them for compat,
	// capped so one request cannot fan out into unbounded tool calls.
	const maxMCPBatch = 20
	var reqs []rpcRequest
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(raw, &reqs); err != nil || len(reqs) == 0 || len(reqs) > maxMCPBatch {
			writeJSON(w, http.StatusOK, rpcErr(nil, rpcInvalidRequest,
				"Invalid Request: batch must contain 1-20 requests"))
			return
		}
	} else {
		var one rpcRequest
		if err := json.Unmarshal(raw, &one); err != nil {
			writeJSON(w, http.StatusOK, rpcErr(nil, rpcInvalidRequest, "Invalid Request"))
			return
		}
		reqs = []rpcRequest{one}
	}

	responses := []rpcResponse{}
	for _, req := range reqs {
		if r.Context().Err() != nil {
			break // client went away: stop executing further calls
		}
		if resp, isNotification := s.dispatchRPC(r.Context(), tok, req); !isNotification {
			responses = append(responses, resp)
		}
	}
	if len(responses) == 0 {
		// Only notifications: 202 Accepted, no body (spec).
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if len(reqs) == 1 {
		writeJSON(w, http.StatusOK, responses[0])
		return
	}
	writeJSON(w, http.StatusOK, responses)
}

func (s *Server) dispatchRPC(ctx context.Context, tok store.APIToken, req rpcRequest) (rpcResponse, bool) {
	isNotification := len(req.ID) == 0
	// Notifications (no id) must never execute anything: only
	// notifications/* are accepted, and even those are no-ops here.
	// A tools/call without an id is dropped, not run.
	if isNotification {
		return rpcResponse{}, true
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		if isNotification {
			return rpcResponse{}, true
		}
		return rpcErr(req.ID, rpcInvalidRequest, "Invalid Request"), false
	}
	switch req.Method {
	case "initialize":
		return rpcOK(req.ID, s.mcpInitialize(req.Params)), isNotification
	case "ping":
		return rpcOK(req.ID, map[string]any{}), isNotification
	case "tools/list":
		return rpcOK(req.ID, map[string]any{"tools": s.mcpToolList()}), isNotification
	case "tools/call":
		result, rpcE := s.mcpCallTool(ctx, tok, req.Params)
		if rpcE != nil {
			return rpcErr(req.ID, rpcE.Code, rpcE.Message), isNotification
		}
		return rpcOK(req.ID, result), isNotification
	default:
		return rpcErr(req.ID, rpcMethodNotFound, "Method not found: "+req.Method), false
	}
}

func (s *Server) mcpInitialize(params json.RawMessage) map[string]any {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	json.Unmarshal(params, &p)
	version := mcpProtocolVersion
	if mcpSupportedVersions[p.ProtocolVersion] {
		version = p.ProtocolVersion
	}
	return map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo":      map[string]any{"name": "leopanel", "version": s.versionInfo()["version"]},
		"instructions": "Leopanel 家庭导航面板管理接口：卡片/分组（list_cards/create_card/update_card/move_card、" +
			"健康点 get_cards_health、常用统计 get_card_usage）、小组件（list_widget_catalog/create_widget/update_widget）、" +
			"服务集成（list_services/create_service/update_service）、设置与代理路由（get_settings/update_settings、" +
			"get_outbound/update_outbound/check_outbound）、待办/重要日期/GitHub 监控/证书/端口/容器。" +
			"写操作需要 write 权限的 API Token；凭据只写不回显。",
	}
}

// --- tool registry ---

type mcpTool struct {
	Name        string
	Description string
	Write       bool // requires write scope
	Destructive bool
	Schema      map[string]any
	Run         func(ctx context.Context, args json.RawMessage) (any, error)
}

func objSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

// setOtherSlot sets list[idx]=value (empty removes), padding as needed.
func setOtherSlot(list *[]string, idx int, value string) {
	for len(*list) <= idx {
		*list = append(*list, "")
	}
	(*list)[idx] = value
	out := (*list)[:0]
	for _, u := range *list {
		if strings.TrimSpace(u) != "" {
			out = append(out, u)
		}
	}
	*list = out
}

func strArrayProp(desc string) map[string]any {
	return map[string]any{"type": "array", "description": desc, "items": map[string]any{"type": "string"}}
}
func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}
func enumProp(desc string, values ...string) map[string]any {
	return map[string]any{"type": "string", "description": desc, "enum": values}
}

func (s *Server) mcpTools() []mcpTool {
	cardProps := map[string]any{
		"groupId":        intProp("所属分组 id（见 list_groups）"),
		"name":           strProp("卡片名"),
		"icon":           strProp("图标：emoji/文字或图标 URL，可空"),
		"lanUrl":         strProp("局域网地址，如 http://192.168.1.10:8090（地址只分局域网和其他，按值自动分类）"),
		"wanUrl":         strProp("其他地址：域名或 Tailscale（100.x/*.ts.net），可空；外网模式用它，自动经 Tailscale 访问时优先 Tailscale 地址"),
		"note":           strProp("备注，可空"),
		"containerName":  strProp("绑定的 Docker 容器名（显示运行状态），可空"),
		"size":           enumProp("卡片尺寸（默认 1x2）", "1x1", "1x2", "2x2"),
		"iconStyle":      enumProp("图标样式（空=自动）", "", "text", "image", "online"),
		"customUrl":      strProp("其他地址 2（旧字段兼容，=otherUrls[1]），可空"),
		"otherUrls":      strArrayProp("其他地址完整列表（最多 8 个，域名/Tailscale/备用域名任意增减，按顺序优先）；传了以它为准，wanUrl/customUrl 同步为前两个"),
		"openMode":       enumProp("打开方式（空=跟随全局默认）", "", "new", "current", "window"),
		"healthCheckOff": map[string]any{"type": "boolean", "description": "关闭这张卡的健康状态点探测（默认 false=开启；绑定容器的卡不探测、显示容器状态点）"},
		"ipLabelIds":     map[string]any{"type": "array", "description": "勾选的 IP 标签 id 列表（见 list_ip_labels，最多 8 个）；与 labelPort/labelScheme 生成地址 labelUrls，标签改 IP 自动跟随", "items": map[string]any{"type": "integer"}},
		"labelPort":      intProp("IP 标签地址端口（0=不带端口）"),
		"labelScheme":    enumProp("IP 标签地址协议（空=http）", "", "http", "https"),
	}
	tools := []mcpTool{
		{
			Name: "get_version", Description: "面板构建版本：version（CI 镜像为 sha-<短SHA>，与镜像标签一致；本地构建为 dev）+ commit（完整 git SHA，dev 构建为空）。与 GET /api/version、leopanel -v 同源",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.versionInfo(), nil
			},
		},
		{
			Name: "list_groups", Description: "列出全部导航分组（含 id、名称、排序 sort、是否折叠 collapsed、图标 icon/iconStyle、是否隐藏标题 hideTitle、显示模式 displayMode card/compact）",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.st.ListGroups()
			},
		},
		{
			Name: "list_cards", Description: "列出全部导航卡片（含所属分组、局域网地址 lanUrl、其他地址列表 otherUrls（wanUrl/customUrl 为前两个兼容镜像）、排序、containerName、size、iconStyle、openMode、healthCheckOff）",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.st.ListCards()
			},
		},
		{
			Name: "create_card", Description: "在指定分组末尾新建一张导航卡片", Write: true,
			Schema: objSchema(cardProps, "groupId", "name"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a cardRequest
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				card, err := validateCardInput(a)
				if err != nil {
					return nil, err
				}
				if err := s.checkCardIpLabels(card); err != nil {
					return nil, err
				}
				return s.st.CreateCard(card)
			},
		},
		{
			Name: "update_card", Description: "修改卡片（只传要改的字段，未传的保持原样；groupId 可改所属分组）", Write: true,
			Schema: objSchema(mergeProps(cardProps, map[string]any{"id": intProp("卡片 id")}), "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID             int64     `json:"id"`
					GroupID        *int64    `json:"groupId"`
					Name           *string   `json:"name"`
					Icon           *string   `json:"icon"`
					LanURL         *string   `json:"lanUrl"`
					WanURL         *string   `json:"wanUrl"`
					Note           *string   `json:"note"`
					ContainerName  *string   `json:"containerName"`
					Size           *string   `json:"size"`
					IconStyle      *string   `json:"iconStyle"`
					CustomURL      *string   `json:"customUrl"`
					OtherURLs      *[]string `json:"otherUrls"`
					OpenMode       *string   `json:"openMode"`
					HealthCheckOff *bool     `json:"healthCheckOff"`
					IpLabelIds     *[]int64  `json:"ipLabelIds"`
					LabelPort      *int      `json:"labelPort"`
					LabelScheme    *string   `json:"labelScheme"`
				}
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				card, err := s.st.GetCard(a.ID)
				if err != nil {
					return nil, err
				}
				if a.GroupID != nil {
					card.GroupID = *a.GroupID
				}
				if a.Name != nil {
					card.Name = strings.TrimSpace(*a.Name)
				}
				if a.Icon != nil {
					card.Icon = strings.TrimSpace(*a.Icon)
				}
				if a.LanURL != nil {
					card.LanURL = strings.TrimSpace(*a.LanURL)
				}
				if a.WanURL != nil {
					card.WanURL = strings.TrimSpace(*a.WanURL)
				}
				if a.Note != nil {
					card.Note = strings.TrimSpace(*a.Note)
				}
				if a.ContainerName != nil {
					card.ContainerName = strings.TrimSpace(*a.ContainerName)
				}
				if a.Size != nil {
					card.Size = strings.TrimSpace(*a.Size)
					if card.Size == "" {
						card.Size = "1x2"
					}
				}
				if a.IconStyle != nil {
					card.IconStyle = strings.TrimSpace(*a.IconStyle)
				}
				if a.OtherURLs != nil {
					card.OtherURLs = *a.OtherURLs
					card.WanURL, card.CustomURL = "", ""
				} else {
					// 旧字段部分更新：改 wan/custom 只动列表对应槽位，其余保留
					if a.WanURL != nil {
						setOtherSlot(&card.OtherURLs, 0, strings.TrimSpace(*a.WanURL))
					}
					if a.CustomURL != nil {
						setOtherSlot(&card.OtherURLs, 1, strings.TrimSpace(*a.CustomURL))
					}
				}
				if a.OpenMode != nil {
					card.OpenMode = strings.TrimSpace(*a.OpenMode)
				}
				if a.HealthCheckOff != nil {
					card.HealthCheckOff = *a.HealthCheckOff
				}
				if a.IpLabelIds != nil {
					card.IpLabelIds = store.CleanIpLabelIds(*a.IpLabelIds)
				}
				if a.LabelPort != nil {
					card.LabelPort = *a.LabelPort
				}
				if a.LabelScheme != nil {
					card.LabelScheme = strings.TrimSpace(*a.LabelScheme)
				}
				if card.Name == "" {
					return nil, errors.New("卡片名不能为空")
				}
				if err := validateCardExtras(card); err != nil {
					return nil, err
				}
				if err := s.checkCardIpLabels(card); err != nil {
					return nil, err
				}
				return s.st.UpdateCard(card)
			},
		},
		{
			Name: "delete_card", Description: "删除一张导航卡片", Write: true, Destructive: true,
			Schema: objSchema(map[string]any{"id": intProp("卡片 id")}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.DeleteCard(id); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "deletedCardId": id}, nil
			},
		},
		{
			Name: "move_card", Description: "把卡片移动到目标分组的指定位置（跨组或同组排序）", Write: true,
			Schema: objSchema(map[string]any{
				"id":       intProp("卡片 id"),
				"groupId":  intProp("目标分组 id"),
				"position": intProp("目标分组内的位置（0 起；省略或超出范围则放末尾）"),
			}, "id", "groupId"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID       int64 `json:"id"`
					GroupID  int64 `json:"groupId"`
					Position *int  `json:"position"`
				}
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				pos := -1
				if a.Position != nil {
					pos = *a.Position
				}
				return s.st.MoveCard(a.ID, a.GroupID, pos)
			},
		},
		{
			Name: "create_group", Description: "新建导航分组（排在最后；可带图标、隐藏标题与 displayMode 显示模式）", Write: true,
			Schema: objSchema(map[string]any{
				"name":        strProp("分组名"),
				"icon":        strProp("分组小图标：emoji/文字或图标 URL（上传图 /api/card-icon/…、Iconify /api/iconify/icon?…、http(s) 图片），可空"),
				"iconStyle":   strProp("图标样式：text（文字）/ image（图片）/ online（在线图标）/ 空（按内容推断）"),
				"hideTitle":   map[string]any{"type": "boolean", "description": "隐藏分组标题文字、只显示图标（需同时有 icon 才生效），可选"},
				"displayMode": strProp("显示模式：card（卡片网格，默认）/ compact（紧凑书签列表），可选"),
			}, "name"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					Name        string `json:"name"`
					Icon        string `json:"icon"`
					IconStyle   string `json:"iconStyle"`
					HideTitle   bool   `json:"hideTitle"`
					DisplayMode string `json:"displayMode"`
				}
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				name := strings.TrimSpace(a.Name)
				if name == "" {
					return nil, errors.New("分组名不能为空")
				}
				icon, iconStyle, err := validatePanelIcon(a.Icon, a.IconStyle)
				if err != nil {
					return nil, err
				}
				displayMode, err := validateDisplayMode(a.DisplayMode)
				if err != nil {
					return nil, err
				}
				return s.st.CreateGroup(name, icon, iconStyle, a.HideTitle, displayMode)
			},
		},
		{
			Name: "update_group", Description: "修改导航分组（name 重命名 / collapsed 折叠 / icon+iconStyle 图标 / hideTitle 隐藏标题只显图标 / displayMode 显示模式，至少传一个；icon 传空字符串清除图标）", Write: true,
			Schema: objSchema(map[string]any{
				"id":          intProp("分组 id"),
				"name":        strProp("新分组名，可选"),
				"collapsed":   map[string]any{"type": "boolean", "description": "是否折叠，可选"},
				"icon":        strProp("分组小图标：emoji/文字或图标 URL，空字符串清除，可选"),
				"iconStyle":   strProp("图标样式：text / image / online / 空（推断），可选"),
				"hideTitle":   map[string]any{"type": "boolean", "description": "隐藏标题文字只显图标，可选"},
				"displayMode": strProp("显示模式：card（卡片网格）/ compact（紧凑书签列表），可选"),
			}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID          int64   `json:"id"`
					Name        *string `json:"name"`
					Collapsed   *bool   `json:"collapsed"`
					Icon        *string `json:"icon"`
					IconStyle   *string `json:"iconStyle"`
					HideTitle   *bool   `json:"hideTitle"`
					DisplayMode *string `json:"displayMode"`
				}
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				if a.Name == nil && a.Collapsed == nil && a.Icon == nil &&
					a.IconStyle == nil && a.HideTitle == nil && a.DisplayMode == nil {
					return nil, errors.New("至少提供 name / collapsed / icon / iconStyle / hideTitle / displayMode 之一")
				}
				if a.DisplayMode != nil {
					displayMode, err := validateDisplayMode(*a.DisplayMode)
					if err != nil {
						return nil, err
					}
					a.DisplayMode = &displayMode
				}
				if a.Name != nil {
					name := strings.TrimSpace(*a.Name)
					if name == "" {
						return nil, errors.New("分组名不能为空")
					}
					a.Name = &name
				}
				if a.Icon != nil || a.IconStyle != nil {
					current, err := s.st.GetGroup(a.ID)
					if err != nil {
						return nil, err
					}
					icon, iconStyle := current.Icon, current.IconStyle
					if a.Icon != nil {
						icon = *a.Icon
					}
					if a.IconStyle != nil {
						iconStyle = *a.IconStyle
					}
					icon, iconStyle, err = validatePanelIcon(icon, iconStyle)
					if err != nil {
						return nil, err
					}
					a.Icon, a.IconStyle = &icon, &iconStyle
				}
				return s.st.UpdateGroup(a.ID, store.GroupPatch{
					Name: a.Name, Collapsed: a.Collapsed,
					Icon: a.Icon, IconStyle: a.IconStyle, HideTitle: a.HideTitle,
					DisplayMode: a.DisplayMode,
				})
			},
		},
		{
			Name: "move_group", Description: "把导航分组移动到指定位置（分组排序）", Write: true,
			Schema: objSchema(map[string]any{
				"id":       intProp("分组 id"),
				"position": intProp("目标位置（0 起；省略或超出范围则放末尾）"),
			}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID       int64 `json:"id"`
					Position *int  `json:"position"`
				}
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				pos := -1
				if a.Position != nil {
					pos = *a.Position
				}
				return s.st.MoveGroup(a.ID, pos)
			},
		},
		{
			Name: "delete_group", Description: "删除导航分组（组内卡片一并删除）", Write: true, Destructive: true,
			Schema: objSchema(map[string]any{"id": intProp("分组 id")}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.DeleteGroup(id); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "deletedGroupId": id}, nil
			},
		},
		{
			Name: "get_settings", Description: "读取面板设置（天气城市/服务商/和风 Host、主题、内网网段 lanCidrs、壁纸来源/刷新/地址/模糊/遮罩、默认打开方式 defaultOpenMode、搜索引擎、自定义 CSS、站点标题/Logo、强调色、卡片健康检查 cardHealthCheck、布局密度、历法周起始、TMDB 地址与 hasTmdbKey/hasTmdbProxy、hasGaodeKey/hasQweatherKey；改设置用 update_settings，Key 与代理凭据只显示是否已设置，永不回显）",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.settingsViewOf(), nil
			},
		},
		{
			Name: "get_weather", Description: "读取当前天气与 3 日预报（按面板设置城市）",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.weather.Get(ctx, s.weatherConfig())
			},
		},
		{
			Name: "list_certs", Description: "列出 HTTPS 证书监控清单（到期天数、颁发者、上次检查）",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.st.ListCerts()
			},
		},
		{
			Name: "add_cert", Description: "添加 HTTPS 证书监控域名并立即检查一次", Write: true,
			Schema: objSchema(map[string]any{
				"domain": strProp("域名，如 example.com"),
				"label":  strProp("标签，可空（最多 30 字）"),
				"port":   intProp("端口，默认 443"),
			}, "domain"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					Domain string `json:"domain"`
					Label  string `json:"label"`
					Port   int    `json:"port"`
				}
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				domain, embeddedPort := certs.NormalizeDomainPort(a.Domain)
				if domain == "" {
					return nil, errors.New("域名格式不正确")
				}
				port := a.Port
				if port == 0 {
					port = embeddedPort
				}
				if port == 0 {
					port = 443
				}
				if port < 1 || port > 65535 {
					return nil, errors.New("端口无效")
				}
				label := strings.TrimSpace(a.Label)
				if len([]rune(label)) > 30 {
					return nil, errors.New("标签最多 30 字")
				}
				created, err := s.st.CreateCert(domain, label, port)
				if err != nil {
					return nil, err
				}
				s.st.SaveCertSnapshot(certs.Check(ctx, created))
				return s.st.GetCert(created.ID)
			},
		},
		{
			Name: "delete_cert", Description: "删除一条证书监控", Write: true, Destructive: true,
			Schema: objSchema(map[string]any{"id": intProp("证书监控 id（见 list_certs）")}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.DeleteCert(id); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "deletedCertId": id}, nil
			},
		},
		{
			Name: "list_github_repos", Description: "列出 GitHub 发布监控仓库（最新版本、是否有新版、绑定容器与当前运行版本 currentVersion/currentSource、落后正式版数 lagCount，null=无法确定）",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				repos, err := s.st.ListGithubRepos()
				if err != nil {
					return nil, err
				}
				return s.enrichGithubRepos(ctx, repos), nil
			},
		},
		{
			Name: "add_github_repo", Description: "添加 GitHub 仓库到发布监控并立即拉取一次（可绑定容器/手动当前版本做落后对比）", Write: true,
			Schema: objSchema(map[string]any{
				"fullName":        strProp("仓库全名 owner/repo（也可传 GitHub URL）"),
				"containerName":   strProp("可选：绑定的 Docker 容器名，当前版本从其镜像 tag/OCI label 解析"),
				"versionOverride": strProp("可选：手动当前版本（如 2.0.2），优先于容器解析"),
			}, "fullName"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					FullName        string `json:"fullName"`
					ContainerName   string `json:"containerName"`
					VersionOverride string `json:"versionOverride"`
				}
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				fullName := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(a.FullName), "https://github.com/"), "/")
				if !githubmon.ValidFullName(fullName) {
					return nil, errors.New("仓库格式应为 owner/repo")
				}
				created, err := s.st.CreateGithubRepo(fullName)
				if err != nil {
					if strings.Contains(err.Error(), "UNIQUE") {
						return nil, errors.New("该仓库已在监控清单中")
					}
					return nil, err
				}
				if cn, vo := strings.TrimSpace(a.ContainerName), strings.TrimSpace(a.VersionOverride); cn != "" || vo != "" {
					if _, err := s.st.UpdateGithubRepoBinding(created.ID, &cn, &vo); err != nil {
						return nil, err
					}
				}
				s.github.RefreshRepo(ctx, created)
				updated, err := s.st.GetGithubRepo(created.ID)
				if err != nil {
					return nil, err
				}
				return s.enrichGithubRepos(ctx, []store.GithubRepo{updated})[0], nil
			},
		},
		{
			Name: "remove_github_repo", Description: "把仓库移出 GitHub 发布监控（传 id 或 fullName）", Write: true, Destructive: true,
			Schema: objSchema(map[string]any{
				"id":       intProp("监控记录 id（见 list_github_repos）"),
				"fullName": strProp("仓库全名 owner/repo（与 id 二选一）"),
			}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID       int64  `json:"id"`
					FullName string `json:"fullName"`
				}
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				id := a.ID
				if id <= 0 && a.FullName != "" {
					repos, err := s.st.ListGithubRepos()
					if err != nil {
						return nil, err
					}
					for _, repo := range repos {
						if strings.EqualFold(repo.FullName, strings.TrimSpace(a.FullName)) {
							id = repo.ID
							break
						}
					}
				}
				if id <= 0 {
					return nil, errors.New("请传 id 或 fullName，且仓库需在监控清单中")
				}
				if err := s.st.DeleteGithubRepo(id); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "deletedRepoId": id}, nil
			},
		},
		{
			Name: "list_ports", Description: "端口清单：Docker 容器端口映射 + 手动登记 + 冲突端口（默认不含已屏蔽容器，blocked 字段列出屏蔽名单）。host 网络容器 ports 为其实际占用端口，source 标注来源：listen=实际监听（容器内 /proc 探测）/declared=镜像声明/env=PORT 环境变量推测",
			Schema: objSchema(map[string]any{
				"includeBlocked": boolProp("true 时已屏蔽容器也出现在 containers 中（带 blocked 标记），但仍不计入冲突"),
			}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					IncludeBlocked bool `json:"includeBlocked"`
				}
				if len(args) > 0 {
					if err := json.Unmarshal(args, &a); err != nil {
						return nil, errors.New("参数无效: " + err.Error())
					}
				}
				manual, err := s.st.ListManualPorts()
				if err != nil {
					return nil, err
				}
				blocked, err := s.st.ListBlockedContainers()
				if err != nil {
					return nil, err
				}
				names := make([]string, 0, len(blocked))
				for _, b := range blocked {
					names = append(names, b.Name)
				}
				return dockerports.List(ctx, s.dockerSocket, manual, names, a.IncludeBlocked), nil
			},
		},
		{
			Name: "block_port_container", Description: "把容器加入端口清单屏蔽名单（按容器名持久化，不再出现在端口清单、不计入冲突）", Write: true,
			Schema: objSchema(map[string]any{
				"name": strProp("容器名，如 18db_online"),
			}, "name"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				name, err := argName(args)
				if err != nil {
					return nil, err
				}
				if !validContainerName(name) {
					return nil, errors.New("容器名无效")
				}
				if err := s.st.BlockContainer(name); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "blocked": name}, nil
			},
		},
		{
			Name: "unblock_port_container", Description: "把容器移出端口清单屏蔽名单（恢复显示）", Write: true,
			Schema: objSchema(map[string]any{
				"name": strProp("容器名"),
			}, "name"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				name, err := argName(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.UnblockContainer(name); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "unblocked": name}, nil
			},
		},
		{
			Name: "add_manual_port", Description: "手动登记一个非容器端口占用", Write: true,
			Schema: objSchema(map[string]any{
				"name":  strProp("名称，如 DSM"),
				"port":  intProp("端口号"),
				"proto": strProp("tcp 或 udp，默认 tcp"),
				"note":  strProp("备注，可空"),
			}, "name", "port"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a manualPortRequest
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				m, err := validateManualPort(a)
				if err != nil {
					return nil, err
				}
				return s.st.CreateManualPort(m)
			},
		},
		{
			Name: "delete_manual_port", Description: "删除一条手动登记端口", Write: true, Destructive: true,
			Schema: objSchema(map[string]any{"id": intProp("手动端口 id（见 list_ports 的 manual）")}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.DeleteManualPort(id); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "deletedManualPortId": id}, nil
			},
		},
		{
			Name: "get_alerts", Description: "首页提醒汇总：15 天内到期证书 + 有新版的 GitHub 仓库 + 已进入提醒窗口的重要日期（importantDates）",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.alertsOf()
			},
		},
	}
	tools = append(tools, s.mcpExtraTools()...)
	tools = append(tools, s.mcpMoviePilotTools()...)
	tools = append(tools, s.mcpNotificationTools()...)
	tools = append(tools, s.mcpIpLabelTools()...)
	return append(tools, s.mcpAlignTools()...)
}

func mergeProps(base, extra map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func argID(args json.RawMessage) (int64, error) {
	var a struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return 0, errors.New("参数无效: " + err.Error())
	}
	if a.ID <= 0 {
		return 0, errors.New("id 无效")
	}
	return a.ID, nil
}

func argName(args json.RawMessage) (string, error) {
	var a struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return "", errors.New("参数无效: " + err.Error())
	}
	if strings.TrimSpace(a.Name) == "" {
		return "", errors.New("名称不能为空")
	}
	return strings.TrimSpace(a.Name), nil
}

// mcpToolList renders the tools/list payload from the same registry
// the dispatcher uses, so the two can never drift apart.
func (s *Server) mcpToolList() []map[string]any {
	tools := s.mcpTools()
	out := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		out = append(out, map[string]any{
			"name":        t.Name,
			"description": t.Description,
			"inputSchema": t.Schema,
			"annotations": map[string]any{
				"readOnlyHint":    !t.Write,
				"destructiveHint": t.Destructive,
				"idempotentHint":  !t.Write,
				"openWorldHint":   false,
			},
		})
	}
	return out
}

func (s *Server) mcpCallTool(ctx context.Context, tok store.APIToken, params json.RawMessage) (any, *rpcError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.Name == "" {
		return nil, &rpcError{Code: rpcInvalidParams, Message: "tools/call 需要 name 参数"}
	}
	for _, tool := range s.mcpTools() {
		if tool.Name != p.Name {
			continue
		}
		if tool.Write && tok.Scope != "write" {
			return toolErrorResult(fmt.Sprintf("只读 Token 不能调用写工具 %s，请在面板设置里创建 write 权限 Token", tool.Name)), nil
		}
		args := p.Arguments
		if len(args) == 0 {
			args = json.RawMessage("{}")
		}
		value, err := tool.Run(ctx, args)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return toolErrorResult("not_found：目标不存在"), nil
			}
			return toolErrorResult(err.Error()), nil
		}
		return toolOKResult(value), nil
	}
	return nil, &rpcError{Code: rpcInvalidParams, Message: "未知工具: " + p.Name}
}

func toolOKResult(value any) map[string]any {
	text, _ := json.MarshalIndent(value, "", "  ")
	// MCP 规范要求 structuredContent 必须是对象；数组结果包装为 {"items": [...]}，
	// 否则严格校验的客户端（如 Hermes 的 pydantic 模型）会拒绝整个工具结果。
	structured := value
	if _, isMap := value.(map[string]any); !isMap {
		raw, _ := json.Marshal(value)
		var probe any
		if json.Unmarshal(raw, &probe) == nil {
			if _, isObj := probe.(map[string]any); !isObj {
				structured = map[string]any{"items": value}
			}
		}
	}
	return map[string]any{
		"content":           []map[string]any{{"type": "text", "text": string(text)}},
		"structuredContent": structured,
		"isError":           false,
	}
}

func toolErrorResult(msg string) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": msg}},
		"isError": true,
	}
}
