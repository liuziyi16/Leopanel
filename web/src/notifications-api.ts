// 通知中心类型 + API 封装（后端 /api/notifications）。
// 分类按来源归类：到期日/GitHub/证书为面板自动生成，外部服务为
// 局域网服务经接口推送（source 为服务名），系统为面板自身消息。
import { asArray, request } from './api'

export type NotificationCategory =
  | 'important-date'
  | 'github'
  | 'cert'
  | 'external'
  | 'system'
export type NotificationLevel = 'info' | 'warn' | 'danger'

export interface PanelNotification {
  id: number
  category: NotificationCategory
  source: string
  title: string
  body: string
  /** 同源图片代理路径，可空 */
  imageUrl: string
  link: string
  level: NotificationLevel
  read: boolean
  /** 本条置顶：粘在这一条上，已读也常驻首页、免自动归档 */
  pinned: boolean
  /** 本类置顶：该分类当前条（类内至多一条），同类新到非静音消息自动顶替 */
  categoryPinned: boolean
  /** 免打扰命中：入库可查，但不计未读角标/首页入口 */
  muted: boolean
  archived: boolean
  createdAt: string
  readAt: string
}

export interface NotificationCategoryCount {
  category: NotificationCategory
  total: number
  unread: number
  mutedUnread: number
}

export interface NotificationSourceCount {
  source: string
  category: NotificationCategory
  total: number
  unread: number
  mutedUnread: number
}

export interface NotificationMute {
  kind: 'category' | 'source'
  value: string
}

export interface NotificationArchiveMonth {
  month: string // YYYY-MM，按已读时间
  total: number
}

export interface NotificationList {
  items: PanelNotification[]
  total: number
  unreadTotal: number
  /** 首页可见置顶数（静音不计），与 summary 同定义 */
  pinnedTotal: number
  categories: NotificationCategoryCount[]
  sources: NotificationSourceCount[]
  mutes: NotificationMute[]
  archiveMonths: NotificationArchiveMonth[]
}

export interface NotificationSummary {
  unreadTotal: number
  pinnedTotal: number
  /** 超出首页展示上限（5 条）的置顶条数 */
  pinnedMore: number
  categories: NotificationCategoryCount[]
  /** 置顶条（本条/本类，已读也常驻），最多 5 条 */
  pinned: PanelNotification[]
  /** 最新未读非置顶，最多 3 条，不与 pinned 重复 */
  latest: PanelNotification[]
}

export type NotificationPinScope = 'item' | 'category'

export interface NotificationPinResult {
  ok: boolean
  count: number
  scope: NotificationPinScope
  /** 本类置顶顶替掉的原当前条，无则 null */
  replaced: PanelNotification | null
}

export const NOTIFICATION_CATEGORY_LABELS: Record<NotificationCategory, string> = {
  'important-date': '到期日',
  github: 'GitHub',
  cert: '证书',
  external: '外部服务',
  system: '系统',
}

export const NOTIFICATION_CATEGORY_ORDER: NotificationCategory[] = [
  'important-date',
  'github',
  'cert',
  'external',
  'system',
]

export function normalizeNotification(raw: Partial<PanelNotification> | null | undefined): PanelNotification {
  const n = raw ?? {}
  return {
    id: n.id ?? 0,
    category: (n.category ?? 'external') as NotificationCategory,
    source: n.source ?? '',
    title: n.title ?? '',
    body: n.body ?? '',
    imageUrl: n.imageUrl ?? '',
    link: n.link ?? '',
    level: (n.level ?? 'info') as NotificationLevel,
    read: !!n.read,
    pinned: !!n.pinned,
    categoryPinned: !!n.categoryPinned,
    muted: !!n.muted,
    archived: !!n.archived,
    createdAt: n.createdAt ?? '',
    readAt: n.readAt ?? '',
  }
}

function normalizeList(r: Partial<NotificationList> | null | undefined): NotificationList {
  return {
    items: asArray(r?.items).map(normalizeNotification),
    total: r?.total ?? 0,
    unreadTotal: r?.unreadTotal ?? 0,
    pinnedTotal: r?.pinnedTotal ?? 0,
    categories: asArray(r?.categories),
    sources: asArray(r?.sources),
    mutes: asArray(r?.mutes),
    archiveMonths: asArray(r?.archiveMonths),
  }
}

export interface NotificationQuery {
  category?: string
  source?: string
  unreadOnly?: boolean
  archived?: boolean
  month?: string
  pinnedOnly?: boolean
  q?: string
  limit?: number
  offset?: number
}

export const notificationsApi = {
  list: (query: NotificationQuery = {}) => {
    const params = new URLSearchParams()
    if (query.category) params.set('category', query.category)
    if (query.source) params.set('source', query.source)
    if (query.unreadOnly) params.set('unread', '1')
    if (query.archived) params.set('archived', '1')
    if (query.month) params.set('month', query.month)
    if (query.pinnedOnly) params.set('pinned', '1')
    if (query.q) params.set('q', query.q)
    if (query.limit) params.set('limit', String(query.limit))
    if (query.offset) params.set('offset', String(query.offset))
    const qs = params.toString()
    return request<NotificationList>(`/api/notifications${qs ? `?${qs}` : ''}`).then(normalizeList)
  },
  summary: () =>
    request<NotificationSummary>('/api/notifications/summary').then((r) => ({
      unreadTotal: r?.unreadTotal ?? 0,
      pinnedTotal: r?.pinnedTotal ?? 0,
      pinnedMore: r?.pinnedMore ?? 0,
      categories: asArray(r?.categories),
      pinned: asArray(r?.pinned).map(normalizeNotification),
      latest: asArray(r?.latest).map(normalizeNotification),
    })),
  markRead: (ids: number[]) =>
    request<{ ok: boolean; count: number }>('/api/notifications/read', {
      method: 'POST',
      body: JSON.stringify({ ids }),
    }),
  /** 恢复未读（继续提醒）；归档消息一并移回收件箱未读 */
  markUnread: (ids: number[]) =>
    request<{ ok: boolean; count: number }>('/api/notifications/unread', {
      method: 'POST',
      body: JSON.stringify({ ids }),
    }),
  markAllRead: (category = '') =>
    request<{ ok: boolean; count: number }>('/api/notifications/read', {
      method: 'POST',
      body: JSON.stringify({ all: true, category }),
    }),
  deleteBatch: (ids: number[]) =>
    request<{ ok: boolean; count: number }>('/api/notifications/delete', {
      method: 'POST',
      body: JSON.stringify({ ids }),
    }),
  deleteOne: (id: number) =>
    request<{ ok: boolean }>(`/api/notifications/${id}`, { method: 'DELETE' }),
  setMute: (kind: 'category' | 'source', value: string, muted: boolean) =>
    request<{ ok: boolean; mutes: NotificationMute[] }>('/api/notifications/mutes', {
      method: 'POST',
      body: JSON.stringify({ kind, value, muted }),
    }).then((r) => ({ ok: r.ok, mutes: asArray(r.mutes) })),
  /** scope=item 本条置顶（可批量）；scope=category 本类置顶（恰好一条，顶替原当前条） */
  pin: (ids: number[], pinned: boolean, scope: NotificationPinScope = 'item') =>
    request<NotificationPinResult>('/api/notifications/pin', {
      method: 'POST',
      body: JSON.stringify({ ids, pinned, scope }),
    }).then((r) => ({
      ok: !!r?.ok,
      count: r?.count ?? 0,
      scope: (r?.scope ?? scope) as NotificationPinScope,
      replaced: r?.replaced ? normalizeNotification(r.replaced) : null,
    })),
  manualSend: (payload: {
    category: NotificationCategory
    source: string
    title: string
    body: string
    imageUrl: string
    link: string
    level: NotificationLevel
  }) =>
    request<{ ok: boolean; notification: PanelNotification }>('/api/notifications/manual', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  archiveRead: () =>
    request<{ ok: boolean; count: number }>('/api/notifications/archive', {
      method: 'POST',
      body: '{}',
    }),
  deleteArchiveMonth: (month: string) =>
    request<{ ok: boolean; count: number }>('/api/notifications/archive/delete-month', {
      method: 'POST',
      body: JSON.stringify({ month }),
    }),
}

/** 相对时间：刚刚 / N 分钟前 / N 小时前 / N 天前 / 日期 */
export function notificationTimeText(iso: string): string {
  if (!iso) return ''
  const t = new Date(iso).getTime()
  if (Number.isNaN(t)) return ''
  const diff = Date.now() - t
  if (diff < 60_000) return '刚刚'
  if (diff < 3600_000) return `${Math.floor(diff / 60_000)} 分钟前`
  if (diff < 86400_000) return `${Math.floor(diff / 3600_000)} 小时前`
  if (diff < 30 * 86400_000) return `${Math.floor(diff / 86400_000)} 天前`
  const d = new Date(t)
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}
