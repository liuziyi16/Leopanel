// 待办模块类型 + API 封装（与 internal/api/todos.go 契约对应）。
// api.ts 未导出底层 request，这里自带一份同口径 fetch；
// 注意：401 不会触发 App 的登录过期跳转（整合时可把 request 导出后复用）。
import { ApiError } from './api'

export interface TodoList {
  id: number
  name: string
  color: string
  sort: number
  count: number
}

export interface SmartCounts {
  myDay: number
  important: number
  planned: number
  done: number
  trash: number
}

export interface Todo {
  id: number
  listId: number
  parentId: number
  title: string
  note: string
  important: boolean
  myDayDate: string // YYYY-MM-DD 本地日期，'' = 不在「我的一天」
  dueAt: string // RFC3339 UTC，'' = 无截止
  repeatRule: string // '' | daily|weekly|monthly|yearly | every:N:day|week|month|year
  remind: boolean
  doneAt: string
  deletedAt: string
  sort: number
  createdAt: string
  children: Todo[]
}

export type TodoView = 'myday' | 'important' | 'planned' | 'done' | 'trash' | `list:${number}`

export interface TodoCreateInput {
  title: string
  listId?: number
  parentId?: number
  note?: string
  important?: boolean
  myDay?: boolean
  myDayDate?: string
  dueAt?: string
  repeatRule?: string
  remind?: boolean
}

export interface TodoUpdateInput {
  title?: string
  note?: string
  listId?: number
  parentId?: number
  important?: boolean
  myDay?: boolean
  myDayDate?: string
  dueAt?: string
  repeatRule?: string
  remind?: boolean
}

export interface TodoSummaryItem {
  id: number
  title: string
  dueAt: string
  important: boolean
}

export interface TodoSummary {
  myDayCount: number
  overdueCount: number
  items: TodoSummaryItem[]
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

export const todoApi = {
  lists: () => request<{ lists: TodoList[]; smart: SmartCounts }>('/api/todos/lists'),
  createList: (name: string, color: string) =>
    post<TodoList>('/api/todos/lists', { name, color }),
  updateList: (id: number, name: string, color: string) =>
    put<TodoList>(`/api/todos/lists/${id}`, { name, color }),
  deleteList: (id: number) => del<{ ok: boolean }>(`/api/todos/lists/${id}`),

  list: (view: TodoView) =>
    request<{ todos: Todo[] }>(`/api/todos?view=${encodeURIComponent(view)}`),
  create: (input: TodoCreateInput) => post<Todo>('/api/todos', input),
  update: (id: number, input: TodoUpdateInput) => put<Todo>(`/api/todos/${id}`, input),
  toggle: (id: number) =>
    post<{ todo: Todo; next: Todo | null }>(`/api/todos/${id}/toggle`),
  remove: (id: number) => del<{ ok: boolean }>(`/api/todos/${id}`),
  restore: (id: number) => post<Todo>(`/api/todos/${id}/restore`),
  purge: (id: number) => del<{ ok: boolean }>(`/api/todos/${id}/purge`),
  reorder: (ids: number[]) => post<{ ok: boolean }>('/api/todos/reorder', { ids }),
  summary: () => request<TodoSummary>('/api/todos/summary'),
}

/* ---------- 日期小工具（本地时区口径） ---------- */

export function todayStr(d = new Date()): string {
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`
}

/** dueAt(RFC3339) 的本地日期 YYYY-MM-DD */
export function dueDateStr(dueAt: string): string {
  if (!dueAt) return ''
  return todayStr(new Date(dueAt))
}

export function isOverdue(todo: Pick<Todo, 'dueAt' | 'doneAt'>): boolean {
  return !!todo.dueAt && !todo.doneAt && dueDateStr(todo.dueAt) < todayStr()
}

const WEEKDAYS = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']

/** 截止时间展示：今天 09:00 / 明天 / 12月20日 周六 09:00 / 逾期加前缀由调用方标红 */
export function fmtDue(dueAt: string): string {
  if (!dueAt) return ''
  const d = new Date(dueAt)
  const date = todayStr(d)
  const today = todayStr()
  const tomorrow = todayStr(new Date(Date.now() + 86400000))
  const yesterday = todayStr(new Date(Date.now() - 86400000))
  const p = (n: number) => String(n).padStart(2, '0')
  const time = `${p(d.getHours())}:${p(d.getMinutes())}`
  const showTime = time !== '00:00'
  if (date === today) return showTime ? `今天 ${time}` : '今天'
  if (date === tomorrow) return showTime ? `明天 ${time}` : '明天'
  if (date === yesterday) return showTime ? `昨天 ${time}` : '昨天'
  const base = `${d.getMonth() + 1}月${d.getDate()}日 ${WEEKDAYS[d.getDay()]}`
  return showTime ? `${base} ${time}` : base
}

export function repeatLabel(rule: string): string {
  switch (rule) {
    case '':
      return ''
    case 'daily':
      return '每天'
    case 'weekly':
      return '每周'
    case 'monthly':
      return '每月'
    case 'yearly':
      return '每年'
  }
  const m = /^every:(\d+):(day|week|month|year)$/.exec(rule)
  if (m) {
    const unit = { day: '天', week: '周', month: '月', year: '年' }[m[2]]
    return `每 ${m[1]} ${unit}`
  }
  return rule
}

export const TODO_LIST_COLORS = [
  '#2563eb',
  '#ea580c',
  '#16a34a',
  '#9333ea',
  '#db2777',
  '#0891b2',
  '#ca8a04',
  '#64748b',
]
