// 服务集成（HA / qBittorrent / Transmission / Emby）+ magpie 用量 + Emby 播放记录
// + GitHub 趋势榜的类型与 API。与后端契约对应；请求复用 api.ts（401 统一）。
import { asArray, request } from './api'

export type ServiceType = 'ha' | 'qb' | 'transmission' | 'emby'

/** 下载器类型（qBittorrent / Transmission 共用详情弹窗与卡片形态） */
export function isDownloaderType(type: ServiceType): boolean {
  return type === 'qb' || type === 'transmission'
}

export interface HaEntity {
  entityId: string
  label: string
  unit: string
}

/** 各类型 config 的并集：ha 用 entities，qb/transmission 用 skipTlsVerify，emby 用 showNowPlaying */
export interface ServiceConfig {
  entities?: HaEntity[]
  skipTlsVerify?: boolean
  showNowPlaying?: boolean
}

/** 凭据只写不读：接口不回显，编辑时留空（或整个省略）= 沿用已存值 */
export interface ServiceAuth {
  token?: string
  username?: string
  password?: string
  apiKey?: string
}

export interface ServiceIntegration {
  id: number
  type: ServiceType
  name: string
  url: string
  openUrl: string
  openUrlWan: string
  openUrlCustom: string
  openOtherUrls: string[]
  enabled: boolean
  sort: number
  hasAuth: boolean
  lastOkAt: string
  lastError: string
  config: ServiceConfig | null
}

export interface ServiceInput {
  type: ServiceType
  name: string
  url: string
  openUrl: string
  openUrlWan: string
  openUrlCustom: string
  openOtherUrls: string[]
  enabled: boolean
  auth?: ServiceAuth
  config: ServiceConfig
}

/** 测试连接：编辑已有集成时带 id，后端可据此沿用已存凭据（auth 留空时） */
export interface ServiceTestInput extends ServiceInput {
  id?: number
}

export interface ServiceTestResult {
  ok: boolean
  error?: string
  preview?: unknown
}

export interface ServiceStat {
  label: string
  value: string | number
}

export interface NowPlaying {
  user: string
  title: string
  /** 0–1 或 0–100，前端防御性归一化 */
  progress: number
}

/** 状态卡里的下载器摘要（qb / transmission）：速度 B/s，freeSpaceBytes -1 = 未知 */
export interface DownloaderExtra {
  kind: string
  version: string
  dlSpeed: number
  upSpeed: number
  activeTorrents: number
  totalTorrents: number
  freeSpaceBytes: number
}

export interface ServiceStatusCard {
  id: number
  type: ServiceType
  name: string
  openUrl: string
  openUrlWan: string
  openUrlCustom: string
  openOtherUrls: string[]
  online: boolean
  error: string
  stats: ServiceStat[]
  extra?: {
    nowPlaying?: NowPlaying[]
    downloader?: DownloaderExtra
    /** HA 实体分片序号（每 4 个实体一张续卡），后端 cardsFor 下发 */
    chunk?: number
  } | null
}

// --- 下载器详情（GET /api/services/{id}/downloader）---

export type TorrentState =
  | 'downloading'
  | 'seeding'
  | 'paused'
  | 'queued'
  | 'checking'
  | 'stalled'
  | 'error'
  | 'completed'

export interface Torrent {
  name: string
  state: TorrentState
  /** 0..1 */
  progress: number
  dlSpeed: number
  upSpeed: number
  sizeBytes: number
  leftBytes: number
  /** -1 = 未知 */
  etaSeconds: number
  ratio: number
  category: string
  addedAt: string
}

export interface DownloaderCounts {
  total: number
  unfinished: number
  completed: number
  paused: number
  error: number
}

export interface DownloaderDetail {
  id: number
  type: ServiceType
  name: string
  online: boolean
  error: string
  version: string
  updatedAt: string
  dlSpeed: number
  upSpeed: number
  totalDownloaded: number
  totalUploaded: number
  /** -1 = 未知 */
  freeSpaceBytes: number
  connectionStatus: string
  dht: number
  counts: DownloaderCounts
  torrents: Torrent[]
}

// --- GitHub 趋势榜（GET /api/github/trending?period=week|month&language=&refresh=1）---

export type TrendingPeriod = 'week' | 'month'

export interface TrendingItem {
  fullName: string
  description: string
  stars: number
  forks: number
  language: string
  url: string
  avatarUrl: string
  createdAt: string
  topics: string[]
}

/** 趋势榜详情弹窗（GET /api/github/repo?fullName=owner/repo） */
export interface GithubRepoDetail {
  fullName: string
  description: string
  stars: number
  forks: number
  language: string
  topics: string[]
  url: string
  homepage?: string
  avatarUrl: string
  createdAt: string
  updatedAt: string
  pushedAt: string
  openIssues: number
  license?: string
  archived?: boolean
  /** 是否已在发布监控清单 */
  monitored: boolean
  release?: {
    tag: string
    name: string
    url: string
    publishedAt: string
    prerelease: boolean
    notes?: string
  }
  /** 有值 = 上游拉取失败，字段为缓存旧数据（或仅 fullName） */
  error?: string
}

export interface TrendingResponse {
  items: TrendingItem[]
  updatedAt: string
  period: TrendingPeriod
  language: string
  /** 有值 = 本次拉取失败、items 为缓存的旧数据 */
  error?: string
}

export interface EmbyHistoryItem {
  user: string
  title: string
  playedSeconds: number
  plays: number
  lastAt: string
}

export interface EmbyHistory {
  items: EmbyHistoryItem[]
  totalSeconds: number
}

export interface MagpieConfig {
  url: string
  hasKey: boolean
}

/** usage 汇总字段以 magpie 返回为准，前端防御性渲染 */
export type MagpieUsageSummary = Record<string, unknown>

export interface MagpieUsage {
  ok: boolean
  error?: string
  fetchedAt: string
  usage?: {
    today?: MagpieUsageSummary | null
    '7d'?: MagpieUsageSummary | null
    '30d'?: MagpieUsageSummary | null
    all?: MagpieUsageSummary | null
  } | null
  /** 配额卡字段不固定，防御性解析（见 UsageTab） */
  quotas?: unknown[]
}

export const SERVICE_TYPE_LABELS: Record<ServiceType, string> = {
  ha: 'Home Assistant',
  qb: 'qBittorrent',
  transmission: 'Transmission',
  emby: 'Emby',
}

// --- 下载器 / 趋势榜共用格式化 ---

/** 字节数 → 人类可读（B/KiB/MiB/GiB/TiB）；负数（未知）→ — */
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '—'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']
  let v = bytes
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  const num = i === 0 ? String(Math.round(v)) : v >= 100 ? v.toFixed(0) : v.toFixed(1)
  return `${num} ${units[i]}`
}

/** 速度 B/s → 如 0 B/s、1.1 MiB/s */
export function formatSpeed(bytesPerSec: number): string {
  if (!Number.isFinite(bytesPerSec) || bytesPerSec < 0) return '—'
  return `${formatBytes(bytesPerSec)}/s`
}

/** ETA 秒 → 如 45秒 / 12分钟 / 3小时20分 / 2天；-1 或非有限 → — */
export function formatEta(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return '—'
  if (seconds < 60) return `${Math.round(seconds)}秒`
  const min = Math.floor(seconds / 60)
  if (min < 60) return `${min}分钟`
  const hour = Math.floor(min / 60)
  if (hour < 24) return min % 60 ? `${hour}小时${min % 60}分` : `${hour}小时`
  const day = Math.floor(hour / 24)
  return hour % 24 ? `${day}天${hour % 24}小时` : `${day}天`
}

/** Star / Fork 数 → k 格式（如 10.8k、616） */
export function formatCountK(n: number): string {
  if (!Number.isFinite(n)) return '0'
  if (n >= 1000) {
    const v = n / 1000
    return `${v >= 100 ? Math.round(v) : v.toFixed(1).replace(/\.0$/, '')}k`
  }
  return String(n)
}

function post<T>(path: string, body?: unknown): Promise<T> {
  return request<T>(path, {
    method: 'POST',
    body: body === undefined ? undefined : JSON.stringify(body),
  })
}

function put<T>(path: string, body: unknown): Promise<T> {
  return request<T>(path, { method: 'PUT', body: JSON.stringify(body) })
}

function del<T>(path: string): Promise<T> {
  return request<T>(path, { method: 'DELETE' })
}

/* null 数组归一化（见 api.ts asArray 说明） */
function normIntegration(i: ServiceIntegration): ServiceIntegration {
  const base = { ...i, openOtherUrls: asArray(i?.openOtherUrls) }
  return i?.config
    ? { ...base, config: { ...i.config, entities: asArray(i.config.entities) } }
    : base
}

export const serviceApi = {
  listServices: async (): Promise<ServiceIntegration[]> => {
    const res = await request<{ integrations: ServiceIntegration[] | null }>('/api/services')
    return asArray(res?.integrations).map(normIntegration)
  },
  createService: (input: ServiceInput) =>
    post<ServiceIntegration>('/api/services', input).then(normIntegration),
  updateService: (id: number, input: ServiceInput) =>
    put<ServiceIntegration>(`/api/services/${id}`, input).then(normIntegration),
  deleteService: (id: number) => del<{ ok: boolean }>(`/api/services/${id}`),
  reorderServices: (ids: number[]) => post<{ ok: boolean }>('/api/services/reorder', { ids }),
  testService: (input: ServiceTestInput) => post<ServiceTestResult>('/api/services/test', input),

  serviceStatus: async (): Promise<ServiceStatusCard[]> => {
    const res = await request<{ cards: ServiceStatusCard[] | null }>('/api/services/status')
    return asArray(res?.cards).map((c) => {
      const extra = c?.extra as
        | (NonNullable<ServiceStatusCard['extra']> & {
            energy?: { series24h?: unknown; series7d?: unknown; daily?: unknown } | null
            latest?: unknown
          })
        | null
        | undefined
      return {
        ...c,
        openOtherUrls: asArray(c?.openOtherUrls),
        stats: asArray(c?.stats),
        extra: extra
          ? {
              ...extra,
              nowPlaying: asArray(extra.nowPlaying),
              latest: asArray(extra.latest as unknown[]),
              energy: extra.energy
                ? {
                    ...extra.energy,
                    series24h: asArray(extra.energy.series24h as unknown[]),
                    series7d: asArray(extra.energy.series7d as unknown[]),
                    daily: asArray(extra.energy.daily as unknown[]),
                  }
                : extra.energy,
            }
          : c?.extra,
      } as ServiceStatusCard
    })
  },

  /** 下载器详情（qb / transmission）；离线时 online=false + error，仍 200 返回 */
  downloaderDetail: (id: number) =>
    request<DownloaderDetail>(`/api/services/${id}/downloader`).then((r) => ({
      ...r,
      torrents: asArray(r?.torrents),
    })),

  /** GitHub 趋势榜：period week|month，language 空 = 全部语言，refresh 强制回源 */
  githubTrending: (period: TrendingPeriod, language = '', refresh = false) => {
    const qs = new URLSearchParams({ period })
    if (language) qs.set('language', language)
    if (refresh) qs.set('refresh', '1')
    return request<TrendingResponse>(`/api/github/trending?${qs.toString()}`).then(
      (r) => ({
        ...r,
        items: asArray(r?.items).map((i) => ({ ...i, topics: asArray(i?.topics) })),
      }),
    )
  },

  /** 仓库详情（简介/Star/Topics/最新正式版/是否已监控） */
  githubRepoDetail: (fullName: string) =>
    request<GithubRepoDetail>(
      `/api/github/repo?fullName=${encodeURIComponent(fullName)}`,
    ).then((r) => ({ ...r, topics: asArray(r?.topics) })),

  embyHistory: (days = 30) =>
    request<EmbyHistory>(`/api/services/emby/history?days=${days}`).then((r) => ({
      ...r,
      items: asArray(r?.items),
    })),

  getMagpieConfig: () => request<MagpieConfig>('/api/magpie/config'),
  /** key 留空 = 沿用已存值 */
  putMagpieConfig: (url: string, key: string) =>
    put<MagpieConfig>('/api/magpie/config', { url, key }),
  magpieUsage: () =>
    request<MagpieUsage>('/api/magpie/usage').then((r) => ({
      ...r,
      quotas: asArray(r?.quotas),
    })),
}
