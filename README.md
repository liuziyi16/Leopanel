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

## 安全说明

- 面板含内网拓扑信息，全部功能需登录；无访客模式、无多账号。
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
