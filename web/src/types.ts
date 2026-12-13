// 类型与 /tmp/leopanel-contract.md 的 API 契约一一对应
export type NetworkMode = 'lan' | 'wan'
export type ThemeMode = 'light' | 'dark' | 'system'
export type WeatherProvider = 'openmeteo' | 'gaode' | 'qweather'
export type WallpaperSource = 'off' | 'bing' | 'random' | 'custom'
export type WallpaperRefresh = 'open' | 'hourly' | 'daily'

export interface AuthStatus {
  initialized: boolean
  loggedIn: boolean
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
  masterKeySet: boolean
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

export interface WeatherData {
  city: string
  tempC: number
  text: string
  feelsLikeC: number
  humidity: number
  windText: string
  code: number
  daily: WeatherDaily[]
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
  isNew: boolean
  latestTag: string
  latestName: string
  latestUrl: string
  latestAt: string
  lastError: string
  releases: GithubRelease[]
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
}

export type TokenScope = 'read' | 'write'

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
