import { asArray, request } from './api'

/** MoviePilot 集成 API 契约（与后端 /api/moviepilot/* 对应）：
 * 设置页配置/测试、影视详情弹窗一键订阅、订阅小组件共用。
 * API Key（MoviePilot 的 API_TOKEN）加密存储、不回显，只有 hasKey 标记。 */

export interface MoviePilotConfig {
  url: string
  hasKey: boolean
}

export interface MoviePilotTestResult {
  ok: boolean
  message: string
  latencyMs?: number
  subscriptionCount?: number
}

/** MoviePilot 订阅条目（小组件 data.items 与 /subscriptions 共用形状） */
export interface MoviePilotSubscription {
  id: number | string
  name: string
  year?: string | number
  /** 电影 / 电视剧（后端也可能透传 movie / tv，前端归一化显示） */
  type?: string
  season?: number
  tmdbId?: number | string
  bangumiId?: number | string
  posterUrl?: string
  /** 订阅状态（中文文案或 MP 原始状态码，前端归一化显示） */
  state?: string
  /** 后端归一化状态文案（订阅中/已暂停/已完成…），优先于 state 码 */
  stateLabel?: string
  totalEpisode?: number
  lackEpisode?: number
  /** 进度百分比 0-100（缺集/总集齐全时前端优先按集数算） */
  progress?: number
  vote?: number
  overview?: string
  date?: string
}

export interface MoviePilotSubscriptionsData {
  configured?: boolean
  note?: string
  error?: string
  total?: number
  counts?: { all: number; movie: number; tv: number }
  items: MoviePilotSubscription[]
  /** 历史订阅（已完成）：counts 为 X-Total-Count 总数，
   * items 的 date 为完成时间、无集数进度；拉取失败时带 error */
  history?: {
    counts?: { all: number; movie: number; tv: number }
    items: MoviePilotSubscription[]
    error?: string
  }
}

export type MoviePilotKind = 'movie' | 'tv'

export interface MoviePilotSubscribeInput {
  title: string
  year: string
  kind: MoviePilotKind
  tmdbId?: number | string
  bangumiId?: number | string
  season?: number
}

export interface MoviePilotSubscribeResult {
  ok: boolean
  state: 'subscribed' | 'already' | 'completed' | 'pending' | 'error'
  message?: string
}

export interface MoviePilotSubscribeStatus {
  configured: boolean
  /** none 未订阅 / pending 已提交确认中 / active 订阅中 / completed 已完成 */
  status?: 'none' | 'pending' | 'active' | 'completed'
  pending?: boolean
  /** error = 后台订阅任务真实失败（MP 无此订阅），可安全重试 */
  jobState?: string
  subscribed: boolean
  completed?: boolean
  message?: string
}

function post<T>(path: string, body?: unknown): Promise<T> {
  return request<T>(path, {
    method: 'POST',
    body: body === undefined ? undefined : JSON.stringify(body),
  })
}

export const moviepilotApi = {
  getConfig: () => request<MoviePilotConfig>('/api/moviepilot/config'),
  /** key 留空/不传沿用已存 Key；clearKey 清除 */
  putConfig: (input: { url: string; key?: string; clearKey?: boolean }) =>
    request<MoviePilotConfig>('/api/moviepilot/config', {
      method: 'PUT',
      body: JSON.stringify(input),
    }),
  /** url/key 不传则用已保存配置测试（设置页可测未保存的输入） */
  test: (input: { url?: string; key?: string }) =>
    post<MoviePilotTestResult>('/api/moviepilot/test', input),
  subscriptions: () =>
    request<{
      ok: boolean
      error?: string
      configured: boolean
      items: MoviePilotSubscription[]
    }>('/api/moviepilot/subscriptions').then((r) => ({
      ...r,
      items: asArray(r?.items),
    })),
  subscribe: (input: MoviePilotSubscribeInput) =>
    post<MoviePilotSubscribeResult>('/api/moviepilot/subscribe', input),
  subscribeStatus: (input: {
    title: string
    year: string
    kind: MoviePilotKind
    tmdbId?: number | string
    bangumiId?: number | string
  }) => {
    const q = new URLSearchParams({
      title: input.title,
      year: input.year,
      kind: input.kind,
    })
    if (input.tmdbId != null && input.tmdbId !== '') q.set('tmdbId', String(input.tmdbId))
    if (input.bangumiId != null && input.bangumiId !== '')
      q.set('bangumiId', String(input.bangumiId))
    return request<MoviePilotSubscribeStatus>(
      `/api/moviepilot/subscribe/status?${q.toString()}`,
    )
  },
}
