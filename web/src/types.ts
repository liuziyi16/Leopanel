// 类型与 /tmp/leopanel-contract.md 的 API 契约一一对应
import type { ImportantDate } from './important-dates-api'
export type NetworkMode = 'lan' | 'wan'
export type ThemeMode = 'light' | 'dark' | 'system'
export type WeatherProvider = 'openmeteo' | 'gaode' | 'qweather'
export type WallpaperSource = 'off' | 'bing' | 'random' | 'custom'
export type WallpaperRefresh = 'open' | 'hourly' | 'daily'
/** 卡片打开方式：'' = 跟随全局默认 */
export type CardOpenMode = '' | 'new' | 'current' | 'window'
export type DefaultOpenMode = Exclude<CardOpenMode, ''>
export type SearchEngine = 'site' | 'baidu' | 'bing' | 'google' | 'duckduckgo' | 'custom'
/** 分组展示方式：普通卡片 / 紧凑书签 chips */
export type GroupDisplayMode = 'card' | 'compact'
/** 布局密度 */
export type LayoutDensity = 'loose' | 'standard' | 'compact'
/** 日历一周起始 */
export type CalendarWeekStart = 'monday' | 'sunday'

export interface AuthStatus {
  initialized: boolean
  loggedIn: boolean
  /** 站点品牌（登录前也下发，用于登录页/标签标题） */
  siteTitle?: string
  siteLogo?: string
  siteLogoStyle?: CardIconStyle
}

export interface NetworkInfo {
  detected: NetworkMode
  clientIp: string
}

export interface Group {
  id: number
  name: string
  sort: number
  collapsed: boolean
  /** 分组小图标（与卡片同一套图标系统），'' = 无图标 */
  icon: string
  iconStyle: CardIconStyle
  /** 隐藏标题文字、只显示图标（有图标时生效） */
  hideTitle: boolean
  /** 展示方式：card 普通卡片 / compact 紧凑书签（老数据缺失按 card） */
  displayMode: GroupDisplayMode
}

export type CardSize = '1x1' | '1x2' | '2x2'
/** '' = 历史卡片未设置，按 icon 内容推断（地址→图片、文字→文字、空→自动抓取） */
export type CardIconStyle = '' | 'text' | 'image' | 'online'

export interface Card {
  id: number
  groupId: number
  name: string
  icon: string
  lanUrl: string
  wanUrl: string
  note: string
  sort: number
  /** 绑定的 Docker 容器名，'' = 未绑定 */
  containerName: string
  size: CardSize
  iconStyle: CardIconStyle
  customUrl: string
  otherUrls: string[]
  openMode: CardOpenMode
  /** 关闭健康状态点探测（默认 false = 开启；绑定容器的卡不探测） */
  healthCheckOff: boolean
  /** 勾选的 IP 标签 id（设置里维护名称+IP） */
  ipLabelIds: number[]
  labelPort: number
  labelScheme: string
  /** 标签生成的地址（服务端按标签当前 IP 计算，改标签自动跟随） */
  labelUrls: string[]
}

export interface IpLabel {
  id: number
  name: string
  host: string
  sort: number
}

/** 卡片点击统计（GET /api/cards/usage，已按常用度排序） */
export interface CardUsage {
  cardId: number
  clickCount: number
  lastUsedAt: string
}

export interface CardInput {
  groupId: number
  name: string
  icon: string
  lanUrl: string
  wanUrl: string
  note: string
  containerName: string
  size: CardSize
  iconStyle: CardIconStyle
  customUrl: string
  otherUrls: string[]
  openMode: CardOpenMode
  healthCheckOff: boolean
  ipLabelIds: number[]
  labelPort: number
  labelScheme: string
}

/** 卡片健康探测结果（GET /api/cards/health 的 items 元素） */
export interface CardHealth {
  cardId: number
  status: 'ok' | 'down' | 'unknown'
  statusCode?: number
  responseMs?: number
  checkedAt?: string
  error?: string
}

/** 图库中的一张卡片图标（GET /api/card-icons） */
export interface CardIcon {
  url: string
  name: string
}

export interface Settings {
  weatherCity: string
  weatherProvider: WeatherProvider
  hasGaodeKey: boolean
  hasQweatherKey: boolean
  qweatherHost: string
  theme: ThemeMode
  lanCidrs: string
  wallpaperSource: WallpaperSource
  wallpaperRefresh: WallpaperRefresh
  wallpaperUrl: string
  wallpaperBlur: number
  wallpaperDim: number
  defaultOpenMode: DefaultOpenMode
  searchEngine: SearchEngine
  customSearchUrl: string
  customCss: string
  /** 站点标题（浏览器标签 + 面板页眉），默认 Leopanel */
  siteTitle: string
  /** 站点 Logo 图标值，'' = 内置 Logo */
  siteLogo: string
  siteLogoStyle: CardIconStyle
  /** 强调色 #rrggbb，'' = 默认橙 */
  accentColor: string
  /** 卡片健康状态点全局开关（默认开） */
  cardHealthCheck: boolean
  /** 布局密度（老数据缺失按 standard） */
  layoutDensity: LayoutDensity
  /** 日历一周起始（老数据缺失按 monday） */
  calendarWeekStart: CalendarWeekStart
  masterKeySet: boolean
  /** TMDB 是否已设 Key / 代理（凭据永不回显）；apiBaseUrl '' = 默认 */
  hasTmdbKey: boolean
  tmdbApiBaseUrl: string
  tmdbImageBaseUrl: string
  hasTmdbProxy: boolean
}

export interface SettingsInput {
  weatherCity: string
  weatherProvider: WeatherProvider
  gaodeKey?: string
  qweatherKey?: string
  qweatherHost: string
  theme: ThemeMode
  lanCidrs: string
  wallpaperSource: WallpaperSource
  wallpaperRefresh: WallpaperRefresh
  wallpaperUrl: string
  wallpaperBlur: number
  wallpaperDim: number
  defaultOpenMode: DefaultOpenMode
  searchEngine: SearchEngine
  customSearchUrl: string
  customCss: string
  siteTitle: string
  siteLogo: string
  siteLogoStyle: CardIconStyle
  accentColor: string
  cardHealthCheck: boolean
  layoutDensity: LayoutDensity
  calendarWeekStart: CalendarWeekStart
}

/** 配置备份文件（GET /api/backup/export），不含任何密钥/Token/密码 */
export interface BackupFile {
  app: string
  version: number
  exportedAt: string
  groups: Group[]
  cards: Card[]
  widgets: unknown[]
  settings: Record<string, unknown>
  /* 备份扩围（v2 起陆续加入，v1 文件缺这些字段）：均为可选，
   * 预览按文件实际字段动态计数，缺字段不显示该行。
   * 不含任何密钥/Token/密码，导入后需重新填写（见 needsRefill）。 */
  todos?: unknown[]
  integrations?: unknown[]
  certs?: unknown[]
  githubRepos?: unknown[]
  notifications?: unknown[]
  ipLabels?: unknown[]
  importantDates?: unknown[]
  manualPorts?: unknown[]
  [key: string]: unknown
}

/** 导入结果：各分类计数动态返回（兼容 v1 只有 groups/cards/widgets） */
export interface BackupImportResult {
  ok: boolean
  groups: number
  cards: number
  widgets: number
  skippedWidgets?: number
  todos?: number
  integrations?: number
  certs?: number
  githubRepos?: number
  notifications?: number
  ipLabels?: number
  importantDates?: number
  manualPorts?: number
  /** 备份不含密钥：导入后需重新填写的凭据清单（名称字符串或带 name/label 的对象） */
  needsRefill?: (string | { name?: string; label?: string; type?: string; key?: string })[]
  [key: string]: unknown
}

export interface IconifyIcon {
  name: string
  url: string
}

export interface WeatherDaily {
  date: string
  label: string
  text: string
  code: number
  tempMin: number
  tempMax: number
  precipProb: number | null
}

export interface WeatherHourly {
  time: string
  label: string
  tempC: number
  code: number
  text: string
  precipProb: number | null
  precipMm: number | null
}

export interface WeatherData {
  city: string
  tempC: number
  text: string
  feelsLikeC: number
  humidity: number
  windText: string
  code: number
  daily: WeatherDaily[]
  /** 未来逐小时（部分服务商为空数组） */
  hourly?: WeatherHourly[]
  provider: string
  updatedAt: string
}

/** /api/weather 失败时 200 返回 {error}，前端隐藏胶囊 */
export type WeatherResponse = WeatherData | { error: string }

export interface Cert {
  id: number
  domain: string
  label: string
  port: number
  notAfter: string
  issuer: string
  subject: string
  san: string[]
  daysLeft: number | null
  lastError: string
  checkedAt: string
}

export interface GithubRelease {
  tag: string
  name: string
  url: string
  publishedAt: string
  prerelease: boolean
  body: string
}

export interface GithubRepo {
  id: number
  fullName: string
  enabled: boolean
  sort: number
  isNew: boolean
  latestTag: string
  latestName: string
  latestUrl: string
  latestAt: string
  lastError: string
  releases: GithubRelease[]
  /** 绑定的 Docker 容器名（空=未绑定） */
  containerName: string
  /** 手动填写的当前版本（空=自动解析） */
  versionOverride: string
  /** 解析出的当前运行版本（空=无法确定） */
  currentVersion: string
  /** manual | image-tag | image-label | revision | '' */
  currentSource: string
  /** 落后的正式版数，null=无法确定 */
  lagCount: number | null
  /** 落后数已达保留窗口上限，实际可能更多 */
  lagCapped: boolean
}

export interface TrendingRepo {
  fullName: string
  description: string
  stars: number
  language: string
  url: string
}

export interface PortMapping {
  hostIp: string
  hostPort: number
  containerPort: number
  proto: string
  /** 仅 host 网络容器：listen=实际监听（/proc 探测） declared=镜像声明 env=环境变量推测 */
  source?: 'listen' | 'declared' | 'env' | ''
}

export interface ContainerPorts {
  name: string
  image: string
  state: string
  networkMode: string
  ports: PortMapping[]
  blocked?: boolean
}

export interface ManualPort {
  id: number
  name: string
  port: number
  proto: string
  note: string
}

export interface ManualPortInput {
  name: string
  port: number
  proto: string
  note: string
}

export interface BlockedContainerEntry {
  name: string
  exists: boolean
  image?: string
  state?: string
  portCount: number
}

export interface PortsData {
  dockerAvailable: boolean
  dockerError: string
  containers: ContainerPorts[]
  blocked: BlockedContainerEntry[]
  manual: ManualPort[]
  conflicts: number[]
}

export interface Alerts {
  certExpiring: { domain: string; label: string; daysLeft: number }[]
  githubNew: { fullName: string; latestTag: string }[]
  /** 提醒窗口内的重要日期（老后端缺失时为 undefined，前端按空处理） */
  importantDates?: ImportantDate[]
}

export type TokenScope = 'read' | 'write' | 'notify'

export interface ApiToken {
  id: number
  name: string
  prefix: string
  scope: TokenScope
  createdAt: string
  expiresAt: string
  lastUsedAt: string
}

/** 创建响应含明文 token，仅此一次 */
export interface CreatedToken extends Omit<ApiToken, 'lastUsedAt'> {
  token: string
}

/* ---------- Docker 一键建卡向导 ---------- */

export interface DockerWizardItem {
  name: string
  image: string
  state: string
  status: string
  ports: PortMapping[]
  webUrl: string
  icon: string
  /** 0 = 未绑定 */
  boundCardId: number
  boundCardName: string
  /** 已有未绑定卡片与容器同名（可一键绑定而非新建）0 = 无 */
  nameMatchCardId: number
  nameMatchCardName: string
  suggestedName: string
  suggestedIcon: string
  suggestedIconStyle: CardIconStyle
  lanUrl: string
  wanUrl: string
  customUrl: string
}

export interface DockerWizardData {
  available: boolean
  error: string
  host: string
  items: DockerWizardItem[]
}

export interface DockerWizardCreateItem {
  containerName: string
  name: string
  icon: string
  iconStyle: CardIconStyle
  lanUrl: string
  wanUrl: string
  customUrl: string
  otherUrls: string[]
  healthCheckOff: boolean
  note: string
  ipLabelIds: number[]
  labelPort: number
  labelScheme: string
}

export interface DockerWizardCreateInput {
  groupId: number
  newGroupName: string
  size: CardSize
  items: DockerWizardCreateItem[]
}

export interface DockerWizardCreateResult {
  created: Card[]
  skipped: { containerName: string; reason: string }[]
  group: Group | null
}

/* ---------- 死链检测 ---------- */

export type DeadLinkKind = 'lan' | 'other'

export interface DeadLinkResult {
  cardId: number
  cardName: string
  groupId: number
  kind: DeadLinkKind | string
  url: string
  status: 'ok' | 'down' | 'invalid'
  statusCode: number
  responseMs: number
  checkedAt: string
  error: string
}

export interface DeadLinkCheckResponse {
  checkedAt: string
  healthCheckEnabled: boolean
  results: DeadLinkResult[]
}

/* ---------- 浏览器书签导入 ---------- */

export interface BookmarkFolderNode {
  name: string
  path: string
  count: number
  children: BookmarkFolderNode[]
}

export interface BookmarkPreview {
  totalLinks: number
  totalFolders: number
  invalidLinks: number
  folders: { path: string; name: string; count: number }[]
  tree: BookmarkFolderNode[]
}

export interface BookmarkImportResult {
  groupsCreated: number
  cardsCreated: number
  skippedDuplicates: number
  skippedInvalid: number
  totalLinks: number
}

export interface AutobindMatch {
  cardId: number
  cardName: string
  groupId: number
  containerName: string
  state: string
}
export interface AutobindPreview {
  available: boolean
  error: string
  matches: AutobindMatch[]
  skipped: { cardId: number; cardName: string; containerName: string; reason: string }[]
}
