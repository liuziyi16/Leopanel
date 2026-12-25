package api

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/liuziyi16/leopanel/internal/store"
)

// IP-label MCP tools: named hosts cards reference by id; generated
// card addresses (labelUrls) follow label edits automatically.

func (s *Server) mcpIpLabelTools() []mcpTool {
	labelProps := map[string]any{
		"name": strProp("标签名，如 LAN / Tailscale"),
		"host": strProp("IP 或主机名（不含协议/端口/路径），如 192.168.110.33、100.68.2.33、nas.example.com"),
	}
	return []mcpTool{
		{
			Name: "list_ip_labels", Description: "列出全部 IP 标签（id、名称、IP/主机、排序）；卡片用 ipLabelIds 勾选标签 + labelPort/labelScheme 生成地址 labelUrls",
			Schema: objSchema(map[string]any{}),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				return s.st.ListIpLabels()
			},
		},
		{
			Name: "create_ip_label", Description: "新建 IP 标签（如 LAN=192.168.110.33）", Write: true,
			Schema: objSchema(labelProps, "name", "host"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a ipLabelRequest
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				return s.st.CreateIpLabel(store.IpLabel{Name: a.Name, Host: a.Host})
			},
		},
		{
			Name: "update_ip_label", Description: "修改 IP 标签名称/IP（引用它的卡片地址自动跟随）", Write: true,
			Schema: objSchema(mergeProps(labelProps, map[string]any{"id": intProp("标签 id")}), "id", "name", "host"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID   int64  `json:"id"`
					Name string `json:"name"`
					Host string `json:"host"`
				}
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				return s.st.UpdateIpLabel(store.IpLabel{ID: a.ID, Name: a.Name, Host: a.Host})
			},
		},
		{
			Name: "delete_ip_label", Description: "删除 IP 标签（卡片对它的引用一并移除）", Write: true, Destructive: true,
			Schema: objSchema(map[string]any{"id": intProp("标签 id")}, "id"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				id, err := argID(args)
				if err != nil {
					return nil, err
				}
				if err := s.st.DeleteIpLabel(id); err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "deletedIpLabelId": id}, nil
			},
		},
		{
			Name: "reorder_ip_labels", Description: "按 id 数组顺序重排 IP 标签", Write: true,
			Schema: objSchema(map[string]any{
				"ids": map[string]any{"type": "array", "description": "标签 id 数组（新顺序）", "items": map[string]any{"type": "integer"}},
			}, "ids"),
			Run: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					Ids []int64 `json:"ids"`
				}
				if err := json.Unmarshal(args, &a); err != nil {
					return nil, errors.New("参数无效: " + err.Error())
				}
				if err := s.st.ReorderIpLabels(a.Ids); err != nil {
					return nil, err
				}
				return s.st.ListIpLabels()
			},
		},
	}
}
