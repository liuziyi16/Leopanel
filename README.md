# Leopanel

轻量个人导航面板：跑在 NAS（或任意 Docker 主机）上的一页式家庭导航——服务入口、设备状态、自定义小组件，一眼看完，点卡片直达。

> 背景：SUN-PANEL 从 v2 起闭源，小部件加不了自己的；PicoPanel 功能齐全但偏繁重。Leopanel 是独立轻量项目，借鉴 SUN-PANEL 的导航卡片与内外网切换、Homepage 的服务状态小部件思路、Homarr 的拖拽网格，并移植 PicoPanel 中已被验证的模块（证书监控、待办、服务集成、天气胶囊等，按期落地）。

## 功能（MVP）

- **导航卡片**：分组、拖拽排序（桌面端）、卡片双地址（内网/外网）、搜索过滤、可视化编辑
- **内外网智能切换**：按访问来源 IP 自动判定（局域网私有段 = 内网，Tailscale `100.64.0.0/10` = 外网），可手动覆盖
- **首页**：问候 + 时钟 + 天气胶囊（默认北京、Open-Meteo 免 Key；配置页可填高德/和风 Key 切换，3 日预报）
- **控制台**
  - HTTPS 证书监控：域名到期天数、颁发者/SAN、临期标红、首页提示
  - GitHub 发布监控：内置热门仓库清单（可增删）、热门发现、releases 轮询与新版标记（只站内提示）
  - Docker 端口清单：容器端口映射一页查清、冲突标红、手动登记非容器端口；无 docker.sock 时优雅降级
- **配置界面**：天气城市/服务商/Key、主题（浅/深/跟随系统）、自定义内网网段、管理员密码
- **API Token + 内置 MCP 服务端**：给智能体/脚本长期凭据（只读/读写、可过期、可吊销），MCP 工具管理卡片/分组/证书/GitHub 监控/端口（见下）
- **安全**：单账号登录（bcrypt + HttpOnly Cookie）、第三方凭据 AES-256-GCM 加密存库不回显、主密钥环境变量注入

后续期：服务集成四格卡（Home Assistant / qBittorrent / Emby 含播放记录）、小组件系统（NAS/容器/健康检查/倒数日等）、待办（参考微软 To Do，5 级子任务）、magpie 用量查询、手机端适配。

## 部署（Docker，推荐）

```bash
git clone https://github.com/liuziyi16/Leopanel.git
cd Leopanel
# 生成主密钥（加密第三方凭据用；不设置则凭据保存功能禁用）
export LEOPANEL_MASTER_KEY=$(openssl rand -base64 32)
docker compose up -d --build
```

打开 `http://<主机IP>:3003`，首次访问设置管理员密码。

- 端口：`3003`（compose 里可改）
- 数据：`./data` 目录（SQLite 单文件 `leopanel.db`），备份就备这个目录
- 端口清单需要读 Docker API：取消 `docker-compose.yml` 里 docker.sock 挂载的注释（风险见下）
- 访问建议：只在局域网 + Tailscale 内使用，**不要做公网端口映射**；出门走 Tailscale

## 配置

| 环境变量 | 默认 | 说明 |
|---|---|---|
| `LEOPANEL_PORT` | `3003` | 监听端口 |
| `LEOPANEL_DATA_DIR` | `./data`（容器内 `/data`） | 数据目录 |
| `LEOPANEL_MASTER_KEY` | 空 | 主密钥（base64 32 字节或任意口令）；未设置时凭据保存禁用，配置页会提示。换/丢密钥 = 已存凭据需重新填写 |
| `DOCKER_SOCKET` | `/var/run/docker.sock` | Docker API socket 路径 |
| `TZ` | `Asia/Shanghai` | 时区 |

天气城市、服务商、主题、内网网段等在面板「设置」里改，存 SQLite。

## API Token 与 MCP

让智能体（Hermes、Claude Code 等）或脚本管理面板，不用浏览器登录态。

**创建 Token**：面板「设置 → API Token 与 MCP」里创建（名称、只读/读写、可选过期时间）。明文只显示一次，库里只存 SHA-256 哈希；列表只显示前缀、创建/过期与最后使用时间，可随时吊销。

**REST API**：现有 `/api/*` 全部支持 `Authorization: Bearer leo_...`（与 session 并行）。只读 Token 的写操作返回 403。例外：改密码与 Token 管理只认浏览器 session，Token 不能给自己扩权。

**MCP 服务端**：内置于同一进程，端点 `POST /mcp`（Streamable HTTP，JSON-RPC 2.0，协议 2025-03-26，无状态），同样用 Bearer Token 认证；只读 Token 调用写工具会被拒绝。MCP 客户端配置示例：

```json
{
  "mcpServers": {
    "leopanel": {
      "type": "http",
      "url": "http://<主机IP>:3003/mcp",
      "headers": { "Authorization": "Bearer leo_..." }
    }
  }
}
```

curl 验证：

```bash
curl -X POST http://<主机IP>:3003/mcp \
  -H "Authorization: Bearer leo_..." \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

工具清单（读：只读 Token 可用；写：需读写 Token）：

| 工具 | 权限 | 说明 |
|---|---|---|
| `list_groups` / `list_cards` | 读 | 列出分组 / 卡片 |
| `create_card` / `update_card` / `delete_card` / `move_card` | 写 | 卡片增删改、跨组移动与排序 |
| `create_group` / `update_group` / `delete_group` | 写 | 分组增删改（删组连带删卡） |
| `get_settings` | 读 | 面板设置（Key 只报是否已设置，永不回显） |
| `get_weather` | 读 | 当前天气 + 3 日预报 |
| `list_certs` / `add_cert` / `delete_cert` | 读 / 写 / 写 | HTTPS 证书监控 |
| `list_github_repos` / `add_github_repo` / `remove_github_repo` | 读 / 写 / 写 | GitHub 发布监控 |
| `list_ports` / `add_manual_port` / `delete_manual_port` | 读 / 写 / 写 | 端口清单与手动登记 |
| `get_alerts` | 读 | 临期证书 + GitHub 新版提醒汇总 |

安全：Token 为 `leo_` 前缀 + 32 字节随机数；认证失败与登录共用 per-IP 限速；MCP 端点校验浏览器 `Origin` 防 DNS rebinding。读写 Token 等同面板管理权限，只给可信智能体，泄露后立即吊销；面板仍只应在局域网 + Tailscale 内访问。

## 安全说明

- 面板含内网拓扑信息，全部功能需登录（浏览器 session 或 API Token）；无访客模式、无多账号。
- 挂载 `/var/run/docker.sock` 等于给容器宿主机 root 级控制权（只读挂载防不住 API 调用）。仅在内网+Tailscale、且信任面板登录的前提下开启。
- 第三方凭据（天气 Key 等）AES-256-GCM 加密存库，接口不回显；主密钥只经环境变量注入，不落盘、不进仓库。

## 开发

技术栈：Go 单二进制 + SQLite（纯 Go 驱动，无 cgo）+ 内嵌 Vue 3 前端（Vite 构建产物 `go:embed`）。

```bash
# 前端开发（dev server 代理 /api 到 localhost:3003，需先起后端）
cd web && npm install && npm run dev

# 构建单二进制（先构建前端到 internal/webui/dist，再 go build）
make build
./leopanel
```

仓库里 `internal/webui/dist/index.html` 是占位文件，保证未构建前端时 `go build` 也能通过；正式构建由 Makefile/Dockerfile 多阶段完成。

## 许可

MIT
