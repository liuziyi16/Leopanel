# Leopanel

轻量个人导航面板：跑在 NAS（或任意 Docker 主机）上的一页式家庭导航——服务入口、设备状态、自定义小组件，一眼看完，点卡片直达。

> 背景：SUN-PANEL 从 v2 起闭源，小部件加不了自己的；PicoPanel 功能齐全但偏繁重。Leopanel 是独立轻量项目，借鉴 SUN-PANEL 的导航卡片与内外网切换、Homepage 的服务状态小部件思路、Homarr 的拖拽网格，并移植 PicoPanel 中已被验证的模块（证书监控、待办、服务集成、天气胶囊等，按期落地）。

## 功能

- **导航卡片**：分组（可折叠/展开、拖拽或上下移排序、状态持久化；可设分组小图标——文字 emoji/图片上传与图库/Iconify——并可隐藏标题只显图标）、卡片拖拽排序、两类地址（局域网 + 其他地址可增减最多 8 个，域名/Tailscale/备用域名按值自动分类打标签）+ IP 标签（设置里维护名称+IP，如 LAN/Tailscale，卡片勾选标签+端口生成地址，改标签 IP 全部引用卡自动跟随；Docker 向导可整批勾选、端口自动取映射）、搜索过滤；右键/长按卡片出菜单（打开各地址/在小窗口打开/复制链接/复制卡片/编辑/删除）；卡片尺寸 1×1/1×2/2×2，编辑器带实时预览、图标风格（文字/图片上传与图库/在线抓取 favicon/Iconify 在线图标搜索，后端代理并缓存 SVG，离线也能显示已选图标）；卡片可绑定 Docker 容器，CPU/RAM 占用条与状态点直接显示在卡片上（需只读挂 docker.sock，10s 刷新；重开页签先用本地快照首绘并标「更新中」，后端 stale-while-revalidate 立即供旧列表、后台刷新，几秒内变新鲜，不再等状态逐个回来）；非容器卡片有健康状态点（后端约每分钟探测地址、优先内网，绿=在线/红=无法访问，悬停看响应时间；每卡可关、设置里有全局开关；同样快照首绘标更新中）；添加卡片可从地址自动填充标题/备注（抓页面 title 与 meta description，只填空字段）；分组可切「紧凑书签」展示（小图标+标题的密集 chips，右键/拖拽/搜索/Ctrl+K 与卡片一致）；编辑模式有 **Docker 一键建卡向导**（列出未绑定容器、多选、自动建议名称/图标/内网地址、选分组与尺寸批量建卡，已绑定的标明跳过）与**浏览器书签 HTML 导入**（Chrome/Edge/Firefox 导出文件，文件夹→分组、预览后按紧凑/普通模式合并导入、可按 URL 去重，仅 session）
- **MoviePilot 订阅**：设置里配置 MoviePilot 地址与 API Token（加密存库、绑定 origin 不回显）后，影视详情可一键订阅（tmdbId/bangumiId 精确或标题+年份搜索匹配、已订阅识别），首页有「MoviePilot 订阅」小组件（订阅中/已完成切换、全部/电影/电视剧分类计数、集数进度与完成日期，5 分钟刷新）；外部地址与代理清单含 MoviePilot 类别（默认直连、真实连接检测）
- **打开方式**：全局默认（新标签页/当前页/页内小窗口）+ 每卡单独设置；小窗口为可拖动/缩放的内嵌 iframe（标题栏刷新/转新标签页/关闭，站点禁止嵌入时有提示与兜底）
- **搜索框多引擎**：站内卡片（默认，过滤 + 回车打开首个匹配）/ 百度 / Bing / Google / DuckDuckGo / 自定义模板（`%s` 占位），选择持久化；键盘快捷键 `/` 聚焦搜索、`Ctrl/⌘+K` 快速打开（模糊搜索卡片/分组/小组件/动作，↑↓+Enter）、`Esc` 清空/关闭
- **数据备份**：设置 → 数据备份导出/导入 JSON（版本 2：分组+卡片全字段+小组件+IP 标签+重要日期+待办清单与待办+服务集成配置+证书监控+GitHub 监控仓库+手动/屏蔽端口+通知收件箱与归档（含本条/本类置顶、已读状态）与免打扰规则+非敏感设置，含版本号与导出时间），导入先预览各分类计数，可合并追加（按身份去重、重复导入不堆副本）或覆盖现有（仅浏览器 session 可用，API Token 不行）。**密钥绝不进备份**：天气/magpie/MoviePilot/TMDB Key、代理凭据、服务集成凭据、API Token、密码与 session 都不导出，只记录「导出时有过哪些密钥」；导入后响应逐项列出需重填的密钥（`needsRefill`），导入改了地址的密钥按 origin 绑定清除旧值、不会被新地址继承。运行时数据不进备份：卡片使用统计、Emby 播放历史、magpie 用量缓存、证书/GitHub 检查快照（导入后下轮轮询或手动检查刷新）、通知图片缓存文件（图片 URL 保留、自动重新拉取）；容器启停开关不恢复、需手动重新开启。旧版 v1 备份仍可导入（缺的分类不动现有数据）；v2 备份导入旧版面板会被版本校验拒绝，先升级面板或在旧面板重新导出
- **站点标题/Logo**：设置 → 外观自定义站点标题（浏览器标签、页眉、登录页、PWA manifest）与 Logo（文字 emoji/图片上传与图库/URL/Iconify），保存即生效；已安装的 PWA 名称/图标可能需重新安装才更新
- **自定义 CSS**：设置 → 首页与搜索填写，保存后立即生效（仅 CSS、不支持自定义 JS，危险片段自动移除，限 20000 字节）
- **内外网智能切换**：按访问来源 IP 自动判定（局域网私有段 = 内网，Tailscale `100.64.0.0/10` = 外网），可手动覆盖；自动经 Tailscale 访问时优先 Tailscale 地址，外网模式其他地址中域名优先于 Tailscale，同类按排列顺序
- **首页**：问候 + 时钟 + 天气胶囊（默认北京、Open-Meteo 免 Key；配置页可填高德/和风 Key 切换，3 日预报 + 点开看未来 24 小时逐小时温度曲线/降水，Open-Meteo 与和风支持、高德无逐小时接口时优雅降级）
- **自动背景（壁纸）**：设置 → 背景可选必应每日一图（默认）/ Picsum 随机图片 / 自定义 URL / 关闭，刷新频率（每次打开/每小时/每天）、模糊度与遮罩强度可调；后端代理抓取并缓存到数据目录 `wallpaper/`，获取失败沿用上一张，卡片自动切玻璃拟态
- **控制台**
  - HTTPS 证书监控：域名到期天数、颁发者/SAN、临期标红、首页提示
  - 用量查询：magpie 今日/7 日/30 日/全部用量（每窗总计 token 中文计量：万/百万/千万/亿，附输入/输出明细）+ 配额卡
  - GitHub 发布监控：内置热门仓库清单（可增删）、releases 轮询与新版标记；趋势榜弹窗（近一周/近一月、语言筛选、排行详情，一键加入监控）
  - 死链检测：批量检测全部卡片的局域网+全部其他地址（分批进度、仅死链筛选、单条/全部复检、直接编辑/删除卡片；全局健康点关闭时手动检测照常）
  - Docker 端口清单：容器端口映射一页查清、冲突标红、手动登记非容器端口；没用的容器可屏蔽（按名持久化、不计入冲突，「已屏蔽」区可恢复）；无 docker.sock 时优雅降级
- **配置界面**：天气城市/服务商/Key、主题（浅/深/跟随系统）、强调色（预设色板+自定义取色，即时生效）、布局密度（宽松/标准/紧凑，即时生效）、日历周起始、背景壁纸、自定义内网网段、管理员密码
- **服务集成卡**（主页「服务」区）：Home Assistant（实体状态，每 4 个分卡）/ Emby（媒体库计数 + 正在播放 + 播放记录统计）/ 下载器监控 qBittorrent + Transmission（卡片显示下载/上传速度、活动种子、可用空间与速度曲线，点击展开详情：运行概览、传输趋势、种子分布、DHT/连接状态、任务搜索与筛选）；服务端代理轮询 + 缓存，凭据加密不回显，配置在「设置 → 服务集成」（增删改/测试连接/排序，上限 8 个）
- **小组件系统**（首页网格）：日历（本地月历、农历、节气/节日标记、待办截止圆点、点日期看/加待办）、NAS 状态、Docker 容器卡片（站点图标 + 状态点 + CPU/RAM 占用条，刷新间隔可配）、健康检查（NocoDB/sidecar 等）、设备在线探测、倒数日、晨间简报入口、待办摘要、magpie 用量；可增删/拖拽排序/改参数/尺寸（1×1/2×1/2×2），编辑模式在首页开启
- **待办**（参考微软 To Do）：我的一天/重要/计划内/已完成/回收站 + 自定义清单、快速添加、详情侧栏、截止/重复（完成自动生成下一条）、子任务嵌套 5 级、首页待办小组件；提醒只站内
- **magpie 用量**：控制台「用量查询」tab 对接 yetone/magpie 官方用量 API（今日/7 日/30 日/全部汇总 + 配额卡），每窗总计 token 用中文计量（万/百万/千万/亿）显示并附输入/输出明细；Gateway Key 加密存库、后端 5 分钟缓存；首页小组件同样显示各窗总计
- **容器启停**：默认关闭，首页小组件编辑模式里开启（明示风险）；需挂 docker.sock
- **PWA + 手机端**：manifest + service worker 离线壳（需 HTTPS/localhost 安全上下文，局域网 HTTP 下不注册；走 Tailscale serve HTTPS 后生效）；响应式布局、触屏编辑上下移按钮
- **通知中心**（控制台 tab）：到期日/GitHub 新版/证书到期自动生成通知（同一事件只一条），局域网服务可经接口推送文字或文字+图片消息；按分类/来源筛选、搜索、单条与批量已读/恢复未读/删除（恢复未读继续提醒，归档消息恢复时移回收件箱），可按分类/来源免打扰（静音不计未读角标与首页入口），控制台可手动发测试通知；图片落盘缓存（内容去重、200MB LRU），原站失效图还在。**两种置顶**：本条置顶粘在单条上（danger 自动本条置顶，可批量），本类置顶每类至多一条当前条、同类新到非静音消息自动顶替旧条（到期日/证书以最近到期的一条为当前条：新进入提醒窗口、到期日变成今天、证书升级 danger 或当前条事件过期时自动跟随，例行倒计时刷新不抢位；静音新消息不顶替），两者可叠加、独立取消；置顶条无论已读未读都常驻首页通知入口（最多列 5 条 +「还有 N 条置顶」，其后是最新未读不重复列，已读置顶不虚增未读数），且免自动/手动归档与容量裁剪，直到手动取消置顶才回归正常规则。已读超 30 天或超收件箱 1000 条自动按月归档（归档上限 5000 条，可按月查看/搜索/删除），未读与置顶不自动归档或删除。弹窗打开时背景滚动锁定（嵌套只关最上层 Esc、内部滚到底不带动背景）
- **API Token + 内置 MCP 服务端**：给智能体/脚本长期凭据（只读/读写/仅通知、可过期、可吊销），107 个 MCP 工具管理卡片/分组/待办/小组件/服务集成/设置与代理路由/用量/通知（见下）
- **安全**：单账号登录（bcrypt + HttpOnly Cookie）、第三方凭据 AES-256-GCM 加密存库不回显、主密钥环境变量注入


## 部署（Docker，推荐）

镜像由 GitHub Actions 在每次 push 到 `main` 时自动构建并推送到 GHCR
（`linux/amd64` + `linux/arm64`，标签 `latest` / `sha-<短SHA>` / `date-<YYYYMMDD>`），
部署机直接拉镜像即可，不用本地构建：

```bash
docker pull ghcr.io/liuziyi16/leopanel:latest
docker run -d --name leopanel --restart unless-stopped \
  -p 3003:3003 \
  -e TZ=Asia/Shanghai \
  -e LEOPANEL_MASTER_KEY=<主密钥，见下> \
  -v /path/to/leopanel/data:/data \
  ghcr.io/liuziyi16/leopanel:latest
```

回滚：把 `latest` 换成某个 `sha-<短SHA>` 标签重新 `docker run` 即可，数据卷不变。

**版本识别**：CI 镜像在构建时把版本注入二进制——`version` 与 `sha-<短SHA>` 镜像标签一致、`commit` 为完整 git SHA。`docker exec leopanel leopanel -v`（或 `--version`）打印一行版本后退出；`GET /api/version` 未登录可读、只返回 `{version, commit}`，供登录页/健康检查/更新脚本确认实际部署的是哪一版。本地构建（`make build`、未传 build-arg 的 `docker build`）显示 `dev`、commit 为空。启动日志也带版本。

> **一次性设置（仓库维护者）**：GHCR 镜像包首次发布默认可能是私有的，
> NAS 无登录拉取会 401。首次流水线跑完后，到 GitHub 仓库右侧 **Packages →
> leopanel → Package settings → Change visibility → Public** 改为公开，
> 之后任何机器都能直接 `docker pull`。若想保持私有，部署机先
> `docker login ghcr.io -u liuziyi16`（密码用带 `read:packages` 权限的
> classic PAT）再拉取。

也可以从源码本地构建：

```bash
git clone https://github.com/liuziyi16/Leopanel.git
cd Leopanel
# 生成主密钥（加密第三方凭据用；不设置则凭据保存功能禁用）
export LEOPANEL_MASTER_KEY=$(openssl rand -base64 32)
docker compose up -d --build
```

打开 `http://<主机IP>:3003`，首次访问设置管理员密码。

- 端口：`3003`（compose 里可改）
- 数据：`./data` 目录（SQLite 单文件 `leopanel.db` + `wallpaper/` 壁纸缓存 + `icons/` 站点图标/Iconify/上传图标 + `notification-images/` 通知图片缓存），整目录备份最完整（设置里的数据备份 JSON 不含密钥与缓存文件，见上）。各缓存都有上限、不会无界增长：壁纸与品牌图标各单文件替换；站点图标缓存 ≤64MB、Iconify ≤32MB（最旧先淘汰、自动重新拉取）；上传图标图库 ≤256MB/1000 个且只淘汰未被卡片/分组/Logo/小组件引用的；通知图片 ≤200MB LRU。登录 session 以 SHA-256 哈希存库、重启不重登，过期行在启动与每次登录时清理
- 端口清单需要读 Docker API：取消 `docker-compose.yml` 里 docker.sock 挂载的注释（风险见下）
- 访问建议：只在局域网 + Tailscale 内使用，**不要做公网端口映射**；出门走 Tailscale

## 配置

| 环境变量 | 默认 | 说明 |
|---|---|---|
| `LEOPANEL_PORT` | `3003` | 监听端口 |
| `LEOPANEL_DATA_DIR` | `./data`（容器内 `/data`） | 数据目录 |
| `LEOPANEL_MASTER_KEY` | 空 | 主密钥：推荐 base64 32 字节随机值（如上 `openssl rand -base64 32`）；也可填口令（建议 ≥16 位，经 scrypt 派生，旧版 SHA-256 派生的已存凭据仍可解密、下次保存凭据时自动升级）。未设置时凭据保存禁用，配置页会提示。换/丢密钥 = 已存凭据需重新填写 |
| `DOCKER_SOCKET` | `/var/run/docker.sock` | Docker API socket 路径 |
| `TZ` | `Asia/Shanghai` | 时区 |

天气城市、服务商、主题、内网网段等在面板「设置」里改，存 SQLite。

容器卡片图标：优先读容器标签 `leopanel.url` / `leopanel.icon`（兼容 `homepage.href` / `homepage.icon`），否则按第一个已发布 TCP 端口抓站点 favicon，再回落镜像名通用图标/首字母。CPU/RAM 占用来自 Docker stats 接口（需挂 docker.sock）。

## API Token 与 MCP

让智能体（Hermes、Claude Code 等）或脚本管理面板，不用浏览器登录态。

**创建 Token**：面板「设置 → API Token 与 MCP」里创建（名称、只读/读写/仅通知、可选过期时间）。明文只显示一次，库里只存 SHA-256 哈希；列表只显示前缀、创建/过期与最后使用时间，可随时吊销。「仅通知」是最小权限：只能向通知中心发消息，不能读任何数据、不能用 MCP，适合给局域网其他服务。

**REST API**：现有 `/api/*` 全部支持 `Authorization: Bearer leo_...`（与 session 并行）。只读 Token 的写操作返回 403。例外：改密码与 Token 管理只认浏览器 session，Token 不能给自己扩权。

**通知推送接口**：局域网服务用「仅通知」或读写 Token 向通知中心发消息（文字或文字+图片，图片由服务端代理拉取、同源展示；同 source 每小时上限 60 条，`dedupeKey` 相同的重复发送只保留一条）：

```bash
curl -X POST http://<主机IP>:3003/api/notifications \
  -H "Authorization: Bearer <redacted>" \
  -H "Content-Type: application/json" \
  -d '{"source":"MoviePilot","title":"订阅完成","body":"某剧已入库","imageUrl":"http://192.168.1.10:3003/poster.jpg","level":"info","dedupeKey":"sub-123"}'
```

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
| `get_version` | 读 | 面板构建版本（version 与 `sha-<短SHA>` 镜像标签一致、本地构建为 `dev`，commit 为完整 git SHA；与 `GET /api/version`、`leopanel -v` 同源） |
| `list_groups` / `list_cards` | 读 | 列出分组（含 displayMode）/ 卡片（含尺寸、健康点开关、容器绑定、打开方式） |
| `create_card` / `update_card` / `delete_card` / `move_card` / `duplicate_card` / `reorder_cards` | 写 | 卡片增删改、复制、跨组移动与排序 |
| `create_group` / `update_group` / `delete_group` / `move_group` / `reorder_groups` | 写 | 分组增删改与排序（删组连带删卡） |
| `get_card_usage` / `get_cards_health` | 读 | 最近常用统计 / 卡片健康状态点 |
| `list_ip_labels` | 读 | IP 标签列表（卡片 ipLabelIds 勾选 + labelPort/labelScheme 生成 labelUrls） |
| `create_ip_label` / `update_ip_label` / `delete_ip_label` / `reorder_ip_labels` | 写 | IP 标签增删改排序（改 IP 引用卡自动跟随，删除清引用） |
| `remove_card_usage` / `reset_card_usage` / `check_dead_links` | 写 | 常用统计清理 / 死链检测 |
| `list_containers` / `container_action` | 读 / 写 | 容器列表与占用（权威读数：等刷新完成，不给旧数据，带 fetchedAt/stale）/ 启停重启（受面板启停开关门控，开关只能浏览器打开） |
| `get_settings` / `update_settings` | 读 / 写 | 面板设置（Key 只写、只报是否已设置，永不回显） |
| `get_outbound` / `update_outbound` / `check_outbound` | 读 / 写 / 写 | 外部地址清单、全局代理与逐类路由、连接状态检测（代理只回脱敏地址） |
| `get_tmdb_config` / `update_tmdb_config` / `test_tmdb` | 读 / 写 / 写 | TMDB 地址/Key/代理配置与测试 |
| `get_magpie_config` / `update_magpie_config` / `get_magpie_usage` | 读 / 写 / 读 | magpie 配置与用量配额 |
| `get_weather` | 读 | 当前天气 + 3 日预报 |
| `list_certs` / `add_cert` / `delete_cert` / `check_cert` | 读 / 写 / 写 / 写 | HTTPS 证书监控与立即检查 |
| `list_github_repos` / `add_github_repo` / `remove_github_repo` / `reorder_github_repos` / `set_github_repo_enabled` / `update_github_repo` / `refresh_github_repos` / `mark_github_seen` | 读 / 写×7 | GitHub 发布监控、排序、启停、容器绑定与当前版本/落后版数、刷新、已看 |
| `get_github_trending` | 读 | GitHub 趋势榜（周/月、语言过滤） |
| `get_github_repo_detail` | 读 | GitHub 仓库详情（简介/Star/Topics/最新正式版，含是否已监控） |
| `list_ports` / `block_port_container` / `unblock_port_container` / `add_manual_port` / `update_manual_port` / `delete_manual_port` | 读 / 写×5 | 端口清单、屏蔽名单与手动登记 |
| `get_alerts` | 读 | 临期证书 + GitHub 新版 + 重要日期提醒汇总 |
| `list_notifications` / `get_notification_summary` / `get_notification_mutes` | 读 | 通知中心列表（分类/来源/未读/归档月份/搜索筛选，带 pinned/categoryPinned）/ 汇总（unreadTotal + pinned 置顶常驻条与 pinnedTotal/pinnedMore + latest 最新未读，与首页同源，静音不计）/ 免打扰规则 |
| `send_notification` / `mark_notifications_read` / `mark_notifications_unread` / `delete_notifications` / `set_notification_mute` / `pin_notifications` | 写 | 发送通知（文字/图片 URL/dedupeKey 防重复）/ 批量已读 / 批量恢复未读（归档移回收件箱）/ 批量删除 / 按分类或来源免打扰 / 置顶（scope=item 本条可批量，scope=category 本类单条顶替，返回 replaced） |
| `list_todos` | 读 | 待办列表（myday/important/planned/done/trash/list:{id}）+ 清单计数 |
| `create_todo` / `update_todo` / `complete_todo` / `delete_todo` / `restore_todo` / `purge_todo` / `reorder_todos` | 写 | 待办增改、完成/取消、回收站生命周期、排序 |
| `create_todo_list` / `update_todo_list` / `delete_todo_list` | 写 | 待办清单增删改 |
| `list_important_dates` / `get_upcoming_important_dates` | 读 | 重要日期规则与近期到期 |
| `create_important_date` / `update_important_date` / `delete_important_date` / `import_important_dates` | 写 | 重要日期增删改与批量导入（农历/节气/除夕/第几个周几） |
| `list_widget_catalog` / `list_widgets` / `get_widget_data` | 读 | 小组件类型目录 / 首页实例 / 实例数据 |
| `get_media_detail` | 读 | 影视详情（平台详情 + TMDB 精确匹配补全评分/剧情/演职员，含 tmdbId/bangumiId） |
| `get_moviepilot_config` / `list_moviepilot_subscriptions` / `get_moviepilot_subscribe_status` | 读 | MoviePilot 配置（Token 永不回显）/ 订阅列表与进度 / 是否已订阅 |
| `update_moviepilot_config` / `test_moviepilot_config` / `subscribe_moviepilot` | 写 | MoviePilot 地址与 API Token 配置（只写、绑定 origin）、连接测试、添加订阅（tmdbId/bangumiId 精确或标题+年份搜索精确匹配） |
| `create_widget` / `update_widget` / `delete_widget` / `reorder_widgets` | 写 | 小组件实例增删改（尺寸 1x1/2x1/2x2/4x2）与排序 |
| `list_services` / `get_service_status` | 读 | 服务集成配置（凭据永不回显）/ HA/qB/TR/Emby 状态卡 |
| `create_service` / `update_service` / `delete_service` / `reorder_services` / `test_service` | 写 | 服务集成增删改、排序与连通测试（凭据只写、绑定 origin） |

不进 MCP 的（与 REST 分级一致）：改密码、Token 管理、配置备份导出/导入、书签导入、打开容器启停开关——这些只认浏览器 session；小组件/服务区/分组的折叠状态存浏览器 localStorage，无服务端接口。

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
