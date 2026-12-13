// 服务集成（HA / qBittorrent / Emby）+ magpie 用量 + Emby 播放记录的类型与 API。
// 与后端契约对应；不改 types.ts / api.ts（api.ts 的 request 未导出，这里自带一层同口径请求）。
import { ApiError } from './api'

export type ServiceType = 'ha' | 'qb' | 'emby'

export interface HaEntity {
  entityId: string
  label: string
  unit: string
}

/** 各类型 config 的并集：ha 用 entities，qb 用 skipTlsVerify，emby 用 showNowPlaying */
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

export interface ServiceStatusCard {
  id: number
  type: ServiceType
  name: string
  openUrl: string
  online: boolean
  error: string
  stats: ServiceStat[]
  extra?: {
    nowPlaying?: NowPlaying[]
  } | null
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
  } | null
  /** 配额卡字段不固定，防御性解析（见 UsageTab） */
  quotas?: unknown[]
}

export const SERVICE_TYPE_LABELS: Record<ServiceType, string> = {
  ha: 'Home Assistant',
  qb: 'qBittorrent',
  emby: 'Emby',
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  let res: Response
  try {
    res = await fetch(path, {
      credentials: 'same-origin',
      headers: init?.body ? { 'Content-Type': 'application/json' } : undefined,
      ...init,
    })
  } catch {
    throw new ApiError(0, '网络请求失败，请检查连接')
  }
  const text = await res.text()
  let data: unknown = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = null
    }
  }
  if (!res.ok) {
    const msg =
      data && typeof data === 'object' && 'error' in data
        ? String((data as { error: unknown }).error)
        : `请求失败（${res.status}）`
    throw new ApiError(res.status, msg)
  }
  return data as T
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

export const serviceApi = {
  listServices: async (): Promise<ServiceIntegration[]> => {
    const res = await request<{ integrations: ServiceIntegration[] | null }>('/api/services')
    return res.integrations ?? []
  },
  createService: (input: ServiceInput) => post<ServiceIntegration>('/api/services', input),
  updateService: (id: number, input: ServiceInput) =>
    put<ServiceIntegration>(`/api/services/${id}`, input),
  deleteService: (id: number) => del<{ ok: boolean }>(`/api/services/${id}`),
  reorderServices: (ids: number[]) => post<{ ok: boolean }>('/api/services/reorder', { ids }),
  testService: (input: ServiceTestInput) => post<ServiceTestResult>('/api/services/test', input),

  serviceStatus: async (): Promise<ServiceStatusCard[]> => {
    const res = await request<{ cards: ServiceStatusCard[] | null }>('/api/services/status')
    return res.cards ?? []
  },

  embyHistory: (days = 30) =>
    request<EmbyHistory>(`/api/services/emby/history?days=${days}`),

  getMagpieConfig: () => request<MagpieConfig>('/api/magpie/config'),
  /** key 留空 = 沿用已存值 */
  putMagpieConfig: (url: string, key: string) =>
    put<MagpieConfig>('/api/magpie/config', { url, key }),
  magpieUsage: () => request<MagpieUsage>('/api/magpie/usage'),
}
