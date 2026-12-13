# Leopanel

轻量个人导航面板：跑在 NAS（或任意 Docker 主机）上的一页式家庭导航——服务入口、设备状态、自定义小组件，一眼看完，点卡片直达。

> 背景：SUN-PANEL 从 v2 起闭源，小部件加不了自己的；PicoPanel 功能齐全但偏繁重。Leopanel 是独立轻量项目，借鉴 SUN-PANEL 的导航卡片与内外网切换、Homepage 的服务状态小部件思路、Homarr 的拖拽网格，并移植 PicoPanel 中已被验证的模块（证书监控、待办、服务集成、天气胶囊等，按期落地）。

## 功能

- **导航卡片**：分组、拖拽排序（桌面端）、卡片双地址（内网/外网）、搜索过滤、可视化编辑；站点 favicon 自动抓取作卡片图标（后端代理缓存，失败回落 emoji/首字母），编辑卡片时可一键获取或开关自动获取
- **内外网智能切换**：按访问来源 IP 自动判定（局域网私有段 = 内网，Tailscale `100.64.0.0/10` = 外网），可手动覆盖
- **首页**：问候 + 时钟 + 天气胶囊（默认北京、Open-Meteo 免 Key；配置页可填高德/和风 Key 切换，3 日预报）
- **自动背景（壁纸）**：设置 → 背景可选必应每日一图（默认）/ Picsum 随机图片 / 自定义 URL / 关闭，刷新频率（每次打开/每小时/每天）、模糊度与遮罩强度可调；后端代理抓取并缓存到数据目录 `wallpaper/`，获取失败沿用上一张，卡片自动切玻璃拟态
- **控制台**
  - HTTPS 证书监控：域名到期天数、颁发者/SAN、临期标红、首页提示
  - 用量查询：magpie 今日/7 日用量 + 配额卡（配置地址与 Gateway Key）
  - GitHub 发布监控：内置热门仓库清单（可增删）、热门发现、releases 轮询与新版标记（只站内提示）
  - Docker 端口清单：容器端口映射一页查清、冲突标红、手动登记非容器端口；无 docker.sock 时优雅降级
- **配置界面**：天气城市/服务商/Key、主题（浅/深/跟随系统）、背景壁纸、自定义内网网段、管理员密码
- **服务集成四格卡**（主页「服务」区）：Home Assistant（实体状态，每 4 个分卡）/ qBittorrent（下载中/下载速率/做种/上传速率）/ Emby（媒体库计数 + 正在播放 + 播放记录统计）；服务端代理轮询 + 30s 缓存，凭据加密不回显，配置在「设置 → 服务集成」（增删改/测试连接/排序，上限 8 个）
- **小组件系统**（首页网格）：NAS 状态、Docker 容器卡片（站点图标 + 状态点 + CPU/RAM 占用条，刷新间隔可配）、健康检查（NocoDB/sidecar 等）、设备在线探测、倒数日、晨间简报入口、待办摘要、magpie 用量；可增删/拖拽排序/改参数/尺寸（1×1/2×1/2×2），编辑模式在首页开启
- **待办**（参考微软 To Do）：我的一天/重要/计划内/已完成/回收站 + 自定义清单、快速添加、详情侧栏、截止/重复（完成自动生成下一条）、子任务嵌套 5 级、首页待办小组件；提醒只站内
- **magpie 用量**：控制台「用量查询」tab 对接 yetone/magpie 官方用量 API（今日/7 日汇总 + 配额卡），Gateway Key 加密存库、后端 5 分钟缓存；首页有对应小组件
- **容器启停**：默认关闭，首页小组件编辑模式里开启（明示风险）；需挂 docker.sock
- **PWA + 手机端**：manifest + service worker 离线壳（需 HTTPS/localhost 安全上下文，局域网 HTTP 下不注册；走 Tailscale serve HTTPS 后生效）；响应式布局、触屏编辑上下移按钮
- **API Token + 内置 MCP 服务端**：给智能体/脚本长期凭据（只读/读写、可过期、可吊销），28 个 MCP 工具管理卡片/分组/待办/小组件/服务状态/用量（见下）
- **安全**：单账号登录（bcrypt + HttpOnly Cookie）、第三方凭据 AES-256-GCM 加密存库不回显、主密钥环境变量注入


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
- 数据：`./data` 目录（SQLite 单文件 `leopanel.db` + `wallpaper/` 壁纸缓存 + `icons/` 站点图标缓存），备份就备这个目录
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

容器卡片图标：优先读容器标签 `leopanel.url` / `leopanel.icon`（兼容 `homepage.href` / `homepage.icon`），否则按第一个已发布 TCP 端口抓站点 favicon，再回落镜像名通用图标/首字母。CPU/RAM 占用来自 Docker stats 接口（需挂 docker.sock）。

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
| `list_todos` | 读 | 待办列表（myday/important/planned/done/trash/list:{id}）+ 清单计数 |
| `create_todo` / `update_todo` / `complete_todo` | 写 | 待办增改、完成/取消（重复任务生成下一条） |
| `list_widgets` | 读 | 首页小组件实例 |
| `get_service_status` | 读 | HA/qB/Emby 服务状态卡 |
| `get_magpie_usage` | 读 | magpie 用量与配额 |

安全：Token 为 `leo_` 前缀 + 32 字节随机数；认证失败与登录共用 per-IP 限速；MCP 端点校验浏览器 `Origin` 防 DNS rebinding。读写 Token 等同面板管理权限，只给可信智能体，泄露后立即吊销；面板仍只应在局域网 + Tailscale 内访问。

## 安全说明

- 面板含内网拓扑信息，全部功能需登录（浏览器 session 或 API Token）；无访客模式、无多账号。
- 挂载 `/var/run/docker.sock` 等于给容器宿主机 root 级控制权（只读挂载防不住 API 调用）。仅在内网+Tailscale、且信任面板登录的前提下开启。
- 第三方凭据（天气 Key、HA 令牌、qB 密码/API Key、Emby Key、magpie Gateway Key 等）AES-256-GCM 加密存库，接口不回显；主密钥只经环境变量注入，不落盘、不进仓库。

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
