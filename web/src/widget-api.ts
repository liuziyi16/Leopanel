import { request } from './api'
import type { ImportantDate } from './important-dates-api'

export type { ImportantDate }

/** 小组件系统 API 契约（与后端 internal/widgets + internal/api/widgets.go 对应） */

export type WidgetSize = '1x1' | '2x1' | '2x2' | '4x2'
export type ParamType = 'text' | 'number' | 'url' | 'date'

export interface ParamSchema {
  key: string
  label: string
  type: ParamType
  default: string | number
}

export interface CatalogWidget {
  id: string
  name: string
  description: string
  refreshSec: number
  paramsSchema: ParamSchema[]
  defaultSize: WidgetSize
}

export interface WidgetInstance {
  id: number
  widgetId: string
  params: Record<string, unknown>
  sort: number
  enabled: boolean
  size: WidgetSize
}

export interface WidgetInstanceInput {
  widgetId?: string
  params?: Record<string, unknown>
  enabled?: boolean
  size?: WidgetSize
}

/** 数据信封：取数失败也是 200，ok=false + error，卡片降级显示 */
export interface WidgetData<T = Record<string, unknown>> {
  ok: boolean
  error?: string
  fetchedAt: string
  data: T | null
}

/* ---------- 各小组件 data 形状 ---------- */

export interface NasStatusData {
  cpuPercent: number | null
  loadAvg: number[]
  memTotalBytes: number
  memUsedBytes: number
  memPercent: number | null
  diskPath: string
  diskTotalBytes: number
  diskUsedBytes: number
  diskPercent: number | null
  uptimeSec: number
  tempC: number | null
  note: string
}

export interface ContainerPort {
  hostIp: string
  hostPort: number
  containerPort: number
  proto: string
}

export interface ContainerInfo {
  id: string
  name: string
  image: string
  state: string
  status: string
  ports: ContainerPort[]
  webUrl?: string
  icon?: string
  cpuPercent: number | null
  memoryUsageBytes: number
  memoryLimitBytes: number
  memoryPercent: number | null
}

export interface DockerContainersData {
  available: boolean
  error?: string
  running: number
  total: number
  abnormal: number
  containers: ContainerInfo[]
}

export interface HealthCheckData {
  name: string
  url: string
  ok: boolean
  statusCode: number
  latencyMs: number
  error?: string
  note: string
}

export interface DeviceOnlineData {
  name: string
  host: string
  port: number
  online: boolean
  statusText: string
  latencyMs: number
  error?: string
}

export interface CountdownData {
  title: string
  date: string
  daysLeft: number
  isToday: boolean
  isPast: boolean
  label: string
}

export interface BriefingLinkData {
  title: string
  url: string
  ok: boolean
  statusCode: number
  latencyMs: number
  error?: string
}

export interface TodoSummaryItem {
  title: string
  important: boolean
  dueAt: string
  myDayDate: string
  overdue: boolean
}

export interface TodoSummaryData {
  available: boolean
  todayCount: number
  overdueCount: number
  items: TodoSummaryItem[]
}

export interface CalendarWidgetData {
  /** 服务端本地日期 YYYY-MM-DD */
  today: string
  weekStart: 'monday' | 'sunday'
  showLunar: boolean
}

export interface ImportantDatesData {
  items: ImportantDate[]
}

export interface MagpieUsageData {
  configured: boolean
  fetchedAt: string
  stale?: boolean
  entries: Record<string, { value: unknown; fetchedAt: string }>
  note: string
}

export interface ContainersResponse {
  available: boolean
  error?: string
  controlEnabled: boolean
  containers: ContainerInfo[]
}

export type ContainerAction = 'start' | 'stop' | 'restart'

export type MediaKind = 'movies' | 'tv' | 'variety'

/** 影视推荐条目（后端 mediaItem）：sourceId/nativeId/kind 供详情弹窗定位 */
export interface MediaItem {
  id: number
  title: string
  year: string
  rating: number
  voteCount: number
  posterUrl: string
  url: string
  source?: string
  sourceId?: string
  nativeId?: string
  kind?: MediaKind
  overview?: string
  genres?: string[]
  episodeInfo?: string
}

/** 影视详情（后端 MediaDetail）：平台详情 + TMDB 精确匹配补全 */
export interface MediaDetail {
  title: string
  originalTitle?: string
  sourceId: string
  source: string
  nativeId?: string
  kind?: MediaKind
  year?: string
  releaseDate?: string
  rating?: number
  voteCount?: number
  posterUrl?: string
  url?: string
  overview?: string
  genres?: string[]
  directors?: string[]
  cast?: string[]
  runtime?: string
  episodeInfo?: string
  status?: string
  enrichedBy?: string
  note?: string
  /** 精确匹配到的 TMDB / Bangumi ID（详情弹窗订阅 MoviePilot 用，原样回传） */
  tmdbId?: number | string
  bangumiId?: number | string
}

/* ---------- 请求层复用 api.ts request（401 统一处理） ---------- */

function post<T>(path: string, body?: unknown): Promise<T> {
  return request<T>(path, {
    method: 'POST',
    body: body === undefined ? undefined : JSON.stringify(body),
  })
}

function put<T>(path: string, body: unknown): Promise<T> {
  return request<T>(path, { method: 'PUT', body: JSON.stringify(body) })
}

export const widgetApi = {
  catalog: () =>
    request<{ widgets: CatalogWidget[] }>('/api/widgets/catalog').then((r) => r.widgets),
  instances: () =>
    request<{ instances: WidgetInstance[] }>('/api/widgets/instances').then(
      (r) => r.instances,
    ),
  createInstance: (input: WidgetInstanceInput) =>
    post<WidgetInstance>('/api/widgets/instances', input),
  updateInstance: (id: number, input: WidgetInstanceInput) =>
    put<WidgetInstance>(`/api/widgets/instances/${id}`, input),
  deleteInstance: (id: number) =>
    request<{ ok: boolean }>(`/api/widgets/instances/${id}`, { method: 'DELETE' }),
  reorderInstances: (ids: number[]) =>
    post<{ ok: boolean }>('/api/widgets/instances/reorder', { ids }),
  data: <T = Record<string, unknown>>(instanceId: number, refresh = false) =>
    request<WidgetData<T>>(
      `/api/widgets/data/${instanceId}${refresh ? '?refresh=1' : ''}`,
    ),

  /** 影视详情弹窗：列表元数据作兜底参数，服务端聚合平台详情 + TMDB 补全 */
  mediaDetail: (item: MediaItem, fallbackKind: MediaKind) => {
    const q = new URLSearchParams({
      sourceId: item.sourceId ?? '',
      source: item.source ?? '',
      nativeId: item.nativeId ?? '',
      kind: item.kind ?? fallbackKind,
      title: item.title,
      year: item.year ?? '',
      rating: String(item.rating ?? 0),
      voteCount: String(item.voteCount ?? 0),
      posterUrl: item.posterUrl ?? '',
      url: item.url ?? '',
      overview: item.overview ?? '',
      genres: (item.genres ?? []).join(','),
      episodeInfo: item.episodeInfo ?? '',
    })
    return request<MediaDetail>(`/api/media/detail?${q.toString()}`)
  },

  containers: () => request<ContainersResponse>('/api/containers'),
  containerAction: (id: string, action: ContainerAction) =>
    post<{ ok: boolean; id: string; action: ContainerAction }>(
      `/api/containers/${encodeURIComponent(id)}/${action}`,
    ),
  getContainerControl: () =>
    request<{ enabled: boolean }>('/api/containers/control').then((r) => r.enabled),
  /** 仅 session 登录可改（后端 requireSession） */
  setContainerControl: (enabled: boolean) =>
    put<{ enabled: boolean }>('/api/containers/control', { enabled }).then(
      (r) => r.enabled,
    ),
}
