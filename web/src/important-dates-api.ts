// 重要日期提醒类型 + API 封装（与后端 /api/important-dates 规则型契约对应）。
// 日期由 kind + 规则字段描述（阳历月日 / 农历月日 / 每月第 N 个星期 X /
// 除夕 / 节气），下一次发生的公历日 nextDate 由后端计算。
// 复用 api.ts 的 request，401 统一跳登录页；响应包裹形状做防御性解包，
// 后端未上线/字段缺失时前端降级为空列表或默认值，不白屏。
import { request } from './api'
import { toLunar } from './lunar'

export type ImportantDateKind =
  | 'solar'
  | 'lunar'
  | 'nth_weekday'
  | 'chuxi'
  | 'jieqi'
export type ImportantDateType =
  | 'birthday'
  | 'anniversary'
  | 'memorial'
  | 'festival'
  | 'custom'
export type ImportantDateRecurrence = 'yearly' | 'none'

export interface ImportantDate {
  id: number
  title: string
  /** 相关人物，如「妈妈」「全家」；可空 */
  who: string
  kind: ImportantDateKind
  type: ImportantDateType
  /** 仅 solar 可为 'none'（一次性，需 year）；其余 kind 恒为 yearly */
  recurrence: ImportantDateRecurrence
  /** solar / nth_weekday：阳历月 1-12 */
  month: number
  /** solar：阳历日 1-31 */
  day: number
  /** solar 且 recurrence='none' 时的一次性年份；0 = 无 */
  year: number
  /** lunar：农历月 1-12 */
  lunarMonth: number
  /** lunar：农历日 1-30 */
  lunarDay: number
  /** lunar：是否为闰月 */
  lunarLeap: boolean
  /** nth_weekday：0=周一 … 6=周日 */
  weekday: number
  /** nth_weekday：第几个，1-5 */
  nth: number
  /** jieqi：节气名，如「清明」 */
  jieqiName: string
  note: string
  /** 提醒语，如「记得提前订蛋糕」；可空 */
  tip: string
  /** 提前提醒天数，0 = 仅当天 */
  remindDaysBefore: number
  /** 下一次发生日期 YYYY-MM-DD（公历），后端计算 */
  nextDate: string
  /** 距 nextDate 天数：0 = 今天，负数 = 已过去（一次性日期） */
  daysRemaining: number
  isToday: boolean
  createdAt: string
  updatedAt: string
}

/**
 * 创建/更新入参：规则字段全量发送（无关字段为 0/false/''），
 * 保证 PUT 时切换 kind/recurrence 能清掉旧规则残留。
 */
export type ImportantDateInput = Omit<
  ImportantDate,
  'id' | 'nextDate' | 'daysRemaining' | 'isToday' | 'createdAt' | 'updatedAt'
>

export interface ImportantDateImportResult {
  created: number
  skipped: number
}

export const IMPORTANT_DATE_KINDS: { value: ImportantDateKind; label: string }[] =
  [
    { value: 'solar', label: '阳历日期' },
    { value: 'lunar', label: '农历日期' },
    { value: 'nth_weekday', label: '每月第N个星期X' },
    { value: 'chuxi', label: '除夕' },
    { value: 'jieqi', label: '节气' },
  ]

export const IMPORTANT_DATE_TYPES: {
  value: ImportantDateType
  label: string
  icon: string
}[] = [
  { value: 'birthday', label: '生日', icon: '🎂' },
  { value: 'anniversary', label: '纪念日', icon: '💞' },
  { value: 'memorial', label: '忌日', icon: '🕯️' },
  { value: 'festival', label: '节日', icon: '🏮' },
  { value: 'custom', label: '自定义', icon: '📅' },
]

/** 农历月名 1-12（与 lunar.ts 一致，十一月称冬月） */
export const LUNAR_MONTH_NAMES = [
  '正月', '二月', '三月', '四月', '五月', '六月',
  '七月', '八月', '九月', '十月', '冬月', '腊月',
]
/** 农历日名 1-30 */
export const LUNAR_DAY_NAMES = [
  '初一', '初二', '初三', '初四', '初五', '初六', '初七', '初八', '初九', '初十',
  '十一', '十二', '十三', '十四', '十五', '十六', '十七', '十八', '十九', '二十',
  '廿一', '廿二', '廿三', '廿四', '廿五', '廿六', '廿七', '廿八', '廿九', '三十',
]
/** weekday 0-6（0=周一 … 6=周日） */
export const WEEKDAY_NAMES = ['周一', '周二', '周三', '周四', '周五', '周六', '周日']
/** 24 节气 */
export const JIEQI_NAMES = [
  '立春', '雨水', '惊蛰', '春分', '清明', '谷雨',
  '立夏', '小满', '芒种', '夏至', '小暑', '大暑',
  '立秋', '处暑', '白露', '秋分', '寒露', '霜降',
  '立冬', '小雪', '大雪', '冬至', '小寒', '大寒',
]

export function importantDateTypeLabel(type: string): string {
  return IMPORTANT_DATE_TYPES.find((t) => t.value === type)?.label ?? '自定义'
}

export function importantDateTypeIcon(type: string): string {
  return IMPORTANT_DATE_TYPES.find((t) => t.value === type)?.icon ?? '📅'
}

export function importantDateKindLabel(kind: string): string {
  return IMPORTANT_DATE_KINDS.find((k) => k.value === kind)?.label ?? '阳历日期'
}

/* ---------- 展示小工具 ---------- */

/** 倒计时文案：今天 / 还有 N 天 / N 天前（已过去的一次性日期） */
export function countdownLabel(
  item: Pick<ImportantDate, 'daysRemaining' | 'isToday'>,
): string {
  if (item.isToday || item.daysRemaining === 0) return '今天'
  if (item.daysRemaining > 0) return `还有 ${item.daysRemaining} 天`
  return `${-item.daysRemaining} 天前`
}

const WEEKDAYS_SUN_FIRST = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']

/** 'YYYY-MM-DD' → 本地 Date；非法返回 null */
export function parseDateStr(s: string): Date | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(s ?? '')
  if (!m) return null
  const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]))
  return Number.isNaN(d.getTime()) ? null : d
}

/** 日期展示：同年「12月22日 周二」，跨年带年份 */
export function fmtImportantDate(s: string): string {
  const d = parseDateStr(s)
  if (!d) return s || ''
  const yearPrefix =
    d.getFullYear() === new Date().getFullYear() ? '' : `${d.getFullYear()}年`
  return `${yearPrefix}${d.getMonth() + 1}月${d.getDate()}日 ${WEEKDAYS_SUN_FIRST[d.getDay()]}`
}

/**
 * 规则摘要，如「12月22日」「农历八月十五」「农历闰六月初一」
 * 「5月第2个周日」「除夕」「清明」；规则字段非法时返回 ''。
 */
export function ruleSummary(item: ImportantDate): string {
  switch (item.kind) {
    case 'solar': {
      if (!inRange(item.month, 1, 12) || !inRange(item.day, 1, 31)) return ''
      const base = `${item.month}月${item.day}日`
      return item.recurrence === 'none' && item.year > 0
        ? `${item.year}年${base}`
        : base
    }
    case 'lunar': {
      if (!inRange(item.lunarMonth, 1, 12) || !inRange(item.lunarDay, 1, 30))
        return ''
      return `农历${item.lunarLeap ? '闰' : ''}${LUNAR_MONTH_NAMES[item.lunarMonth - 1]}${LUNAR_DAY_NAMES[item.lunarDay - 1]}`
    }
    case 'nth_weekday': {
      if (
        !inRange(item.month, 1, 12) ||
        !(item.nth === -1 || inRange(item.nth, 1, 5)) ||
        !inRange(item.weekday, 0, 6)
      )
        return ''
      return item.nth === -1
        ? `${item.month}月最后一个${WEEKDAY_NAMES[item.weekday]}`
        : `${item.month}月第${item.nth}个${WEEKDAY_NAMES[item.weekday]}`
    }
    case 'chuxi':
      return '除夕'
    case 'jieqi':
      return item.jieqiName || '节气'
  }
}

/** 标题 + who（who 已包含在标题中时不重复），如「生日（妈妈）」 */
export function importantDateDisplayTitle(
  item: Pick<ImportantDate, 'title' | 'who'>,
): string {
  const who = item.who.trim()
  if (!who || item.title.includes(who)) return item.title
  return `${item.title}（${who}）`
}

/** 是否处于提醒窗口：今天，或距发生天数 ≤ 提前提醒天数（未过去） */
export function isWithinRemindWindow(
  item: Pick<ImportantDate, 'daysRemaining' | 'isToday' | 'remindDaysBefore'>,
): boolean {
  return (
    item.isToday ||
    (item.daysRemaining >= 0 && item.daysRemaining <= item.remindDaysBefore)
  )
}

/** 排序：未到/今天的按天数升序在前，已过去的一次性日期按最近在前垫后 */
export function sortImportantDates(items: ImportantDate[]): ImportantDate[] {
  return [...items].sort((a, b) => {
    const aPast = a.daysRemaining < 0 && !a.isToday
    const bPast = b.daysRemaining < 0 && !b.isToday
    if (aPast !== bPast) return aPast ? 1 : -1
    if (aPast && bPast) return b.daysRemaining - a.daysRemaining
    return a.daysRemaining - b.daysRemaining
  })
}

/* ---------- 表单校验（与后端规则对齐，前端先拦明显错误） ---------- */

function inRange(v: number, lo: number, hi: number): boolean {
  return Number.isInteger(v) && v >= lo && v <= hi
}

/** 某月最大天数；year=0 表示每年重复（2 月按 29 天，闰年才发生） */
export function solarMonthDays(month: number, year = 0): number {
  if (month === 2) {
    if (!year) return 29
    return year % 4 === 0 && (year % 100 !== 0 || year % 400 === 0) ? 29 : 28
  }
  return [31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31][month - 1] ?? 31
}

/** 校验入参，返回错误文案；'' = 通过 */
export function validateImportantDateInput(input: ImportantDateInput): string {
  if (!input.title.trim()) return '请填写标题'
  if (input.title.trim().length > 100) return '标题不能超过 100 个字符'
  if (input.who.length > 100) return '相关人物不能超过 100 个字符'
  if (input.tip.length > 500) return '提醒语不能超过 500 个字符'
  if (input.note.length > 500) return '备注不能超过 500 个字符'
  if (!inRange(input.remindDaysBefore, 0, 365))
    return '提前提醒天数需为 0–365 的整数'
  if (input.kind !== 'solar' && input.recurrence !== 'yearly')
    return '该日期类型仅支持每年重复'

  switch (input.kind) {
    case 'solar': {
      if (!inRange(input.month, 1, 12)) return '请选择月份'
      if (input.recurrence === 'none') {
        if (!inRange(input.year, 1900, 2100)) return '请填写年份（1900–2100）'
        if (!inRange(input.day, 1, solarMonthDays(input.month, input.year)))
          return `${input.year}年${input.month}月没有这一天`
      } else if (!inRange(input.day, 1, solarMonthDays(input.month))) {
        return `${input.month}月没有这一天`
      }
      return ''
    }
    case 'lunar':
      if (!inRange(input.lunarMonth, 1, 12)) return '请选择农历月份'
      if (!inRange(input.lunarDay, 1, 30)) return '请选择农历日期'
      return ''
    case 'nth_weekday':
      if (!inRange(input.month, 1, 12)) return '请选择月份'
      if (!inRange(input.nth, 1, 5)) return '请选择第几个（1–5）'
      if (!inRange(input.weekday, 0, 6)) return '请选择星期'
      return ''
    case 'chuxi':
      return ''
    case 'jieqi':
      if (!JIEQI_NAMES.includes(input.jieqiName)) return '请选择节气'
      return ''
  }
}

/* ---------- 响应归一化（防御后端字段缺失/包裹形状差异） ---------- */

function normalize(raw: unknown): ImportantDate | null {
  if (!raw || typeof raw !== 'object') return null
  const r = raw as Record<string, unknown>
  const num = (v: unknown, fallback = 0) => {
    if (typeof v === 'number' && Number.isFinite(v)) return v
    if (typeof v === 'string' && v.trim() !== '' && Number.isFinite(Number(v)))
      return Number(v)
    return fallback
  }
  const str = (v: unknown) => (typeof v === 'string' ? v : '')
  const intIn = (v: unknown, lo: number, hi: number, fallback: number) => {
    const n = Math.trunc(num(v, fallback))
    return n >= lo && n <= hi ? n : fallback
  }

  const type = str(r.type)
  const daysRemaining = num(r.daysRemaining)
  const nextDate = str(r.nextDate) || str(r.date)

  // kind：新契约必有；缺失时按旧契约 date/lunar 推断，过渡期不白屏
  let kind = str(r.kind) as ImportantDateKind
  let month = intIn(r.month, 1, 12, 1)
  let day = intIn(r.day, 1, 31, 1)
  let lunarMonth = intIn(r.lunarMonth, 1, 12, 1)
  let lunarDay = intIn(r.lunarDay, 1, 30, 1)
  let lunarLeap = r.lunarLeap === true
  if (!IMPORTANT_DATE_KINDS.some((k) => k.value === kind)) {
    const legacy = parseDateStr(str(r.date)) ?? parseDateStr(nextDate)
    if (r.lunar === true) {
      kind = 'lunar'
      const lunar = legacy ? toLunar(legacy) : null
      if (lunar) {
        lunarMonth = lunar.month
        lunarDay = lunar.day
        lunarLeap = lunar.isLeapMonth
      }
    } else {
      kind = 'solar'
      if (legacy) {
        month = legacy.getMonth() + 1
        day = legacy.getDate()
      }
    }
  }

  return {
    id: num(r.id),
    title: str(r.title) || str(r.name),
    who: str(r.who),
    kind,
    type: (IMPORTANT_DATE_TYPES.some((t) => t.value === type)
      ? type
      : 'custom') as ImportantDateType,
    recurrence: r.recurrence === 'none' ? 'none' : 'yearly',
    month,
    day,
    year: intIn(r.year, 1900, 2100, 0),
    lunarMonth,
    lunarDay,
    lunarLeap,
    weekday: intIn(r.weekday, 0, 6, 6),
    nth: num(r.nth) === -1 ? -1 : intIn(r.nth, 1, 5, 1),
    jieqiName: str(r.jieqiName),
    note: str(r.note),
    tip: str(r.tip),
    remindDaysBefore: num(r.remindDaysBefore),
    nextDate,
    daysRemaining,
    isToday: r.isToday === true || daysRemaining === 0,
    createdAt: str(r.createdAt),
    updatedAt: str(r.updatedAt),
  }
}

/** 把任意来源（小组件 data / alerts）的原始条目归一化为 ImportantDate[] */
export function normalizeImportantDates(raw: unknown): ImportantDate[] {
  return unwrapList(raw)
}

function unwrapList(raw: unknown): ImportantDate[] {
  const list = Array.isArray(raw)
    ? raw
    : raw && typeof raw === 'object'
      ? ((raw as Record<string, unknown>).items ??
        (raw as Record<string, unknown>).importantDates ??
        (raw as Record<string, unknown>).dates)
      : null
  if (!Array.isArray(list)) return []
  return list
    .map(normalize)
    .filter((x): x is ImportantDate => x !== null)
}

function unwrapItem(raw: unknown): ImportantDate {
  const inner =
    raw && typeof raw === 'object' && 'item' in raw
      ? (raw as Record<string, unknown>).item
      : raw
  const item = normalize(inner)
  if (!item) throw new Error('服务端返回了无法识别的重要日期数据')
  return item
}

function unwrapImportResult(raw: unknown): ImportantDateImportResult {
  const inner =
    raw && typeof raw === 'object' && 'result' in raw
      ? (raw as Record<string, unknown>).result
      : raw
  const r =
    inner && typeof inner === 'object'
      ? (inner as Record<string, unknown>)
      : {}
  const num = (v: unknown) =>
    typeof v === 'number' && Number.isFinite(v) ? v : 0
  return { created: num(r.created), skipped: num(r.skipped) }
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

export const importantDatesApi = {
  list: () =>
    request<unknown>('/api/important-dates').then(unwrapList),
  create: (input: ImportantDateInput) =>
    post<unknown>('/api/important-dates', input).then(unwrapItem),
  update: (id: number, input: ImportantDateInput) =>
    put<unknown>(`/api/important-dates/${id}`, input).then(unwrapItem),
  remove: (id: number) =>
    request<{ ok: boolean }>(`/api/important-dates/${id}`, { method: 'DELETE' }),
  upcoming: (days = 30) =>
    request<unknown>(`/api/important-dates/upcoming?days=${days}`).then(unwrapList),
  /** 批量导入（JSON 数组条目，字段同创建入参）；重复/无效条目由后端跳过计数 */
  importItems: (items: unknown[]) =>
    post<unknown>('/api/important-dates/import', { items }).then(
      unwrapImportResult,
    ),
}
