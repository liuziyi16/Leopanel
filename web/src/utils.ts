/** 通用格式化小工具 */

export function formatDate(iso: string): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

export function formatDateTime(iso: string): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${formatDate(iso)} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export function relativeTime(iso: string): string {
  if (!iso) return ''
  const t = new Date(iso).getTime()
  if (Number.isNaN(t)) return ''
  const diff = Date.now() - t
  const min = Math.floor(diff / 60000)
  if (min < 1) return '刚刚'
  if (min < 60) return `${min} 分钟前`
  const hour = Math.floor(min / 60)
  if (hour < 24) return `${hour} 小时前`
  const day = Math.floor(hour / 24)
  if (day < 30) return `${day} 天前`
  const month = Math.floor(day / 30)
  if (month < 12) return `${month} 个月前`
  return `${Math.floor(month / 12)} 年前`
}

export function formatStars(n: number): string {
  if (n >= 10000) return `${(n / 10000).toFixed(1)}w`
  if (n >= 1000) return `${(n / 1000).toFixed(1)}k`
  return String(n)
}

/** 用户填的地址可能没写协议，补 http://。协议白名单：仅 http/https，
 * javascript:/data:/file: 等一律返回 ''，所有打开/跳转/iframe 入口共用。 */
export function normalizeUrl(url: string): string {
  // 去掉浏览器会忽略的 tab/换行，防止 "java\tscript:" 之类绕过
  const u = (url ?? '').replace(/[\t\r\n]/g, '').trim()
  if (!u) return ''
  let candidate: string
  const scheme = /^([a-z][a-z0-9+.-]*):/i.exec(u)
  if (scheme) {
    const proto = scheme[1].toLowerCase()
    // host:port 形态（如 localhost:3000、192.168.1.1:8080）不是协议
    const looksLikeHostPort = /^[^/:\s]+:\d+(?:[/?#]|$)/.test(u)
    if (proto !== 'http' && proto !== 'https') {
      if (!looksLikeHostPort) return ''
      candidate = `http://${u}`
    } else {
      if (!/^https?:\/\//i.test(u)) return ''
      candidate = u
    }
  } else if (u.startsWith('//')) {
    candidate = `http:${u}`
  } else {
    candidate = `http://${u}`
  }
  try {
    const parsed = new URL(candidate)
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return ''
    if (!parsed.hostname) return ''
  } catch {
    return ''
  }
  return candidate
}

/** 是否 Tailscale 地址：100.64.0.0/10 段 IP，或 MagicDNS *.ts.net 域名。
 * 入参可以是完整 URL、host:port 或裸 IP。 */
export function isTailscaleAddress(raw: string): boolean {
  const u = (raw ?? '').trim()
  if (!u) return false
  let host = u
  const normalized = normalizeUrl(u)
  if (normalized) {
    try { host = new URL(normalized).hostname } catch { /* keep raw */ }
  } else {
    host = u.replace(/^\[|\]$/g, '').split(/[:/]/)[0]
  }
  host = host.toLowerCase()
  if (host.endsWith('.ts.net')) return true
  const m = /^(\d+)\.(\d+)\.(\d+)\.(\d+)$/.exec(host)
  if (!m) return false
  const a = Number(m[1]), b = Number(m[2])
  return a === 100 && b >= 64 && b <= 127
}

/** 一组可达地址（导航卡片 / 服务打开地址共用同一语义） */
export interface AddressSet {
  lan?: string
  wan?: string
  custom?: string
}

/**
 * 地址选择单一来源：所有「点击打开」入口（导航卡片、服务卡片、Emby
 * 最近入库、下载器详情等）都走这里，不要各写一份。
 * - 自动模式（manual=false）且来源在 Tailscale 段：优先任一字段里的
 *   Tailscale 地址（100.64.0.0/10 或 *.ts.net，自定义 > 外网 > 内网）。
 * - 手动内/外严格按手动语义，不做 Tailscale 优先。
 * - 选定侧为空时回落另一侧，再回落自定义（只有内网地址的服务在
 *   外网模式下仍打开内网地址——没有更好的选择，不假装不可达）。
 */
export function pickAddress(
  addrs: AddressSet,
  mode: 'lan' | 'wan',
  opts: { manual: boolean; tailscaleClient: boolean },
): string {
  if (!opts.manual && opts.tailscaleClient) {
    const ts = [addrs.custom, addrs.wan, addrs.lan].find(
      (u) => u?.trim() && isTailscaleAddress(u),
    )
    if (ts) return normalizeUrl(ts)
  }
  const primary = mode === 'lan' ? addrs.lan : addrs.wan
  const fallback = mode === 'lan' ? addrs.wan : addrs.lan
  return normalizeUrl(primary || fallback || addrs.custom || '')
}

/** host:port 归一键（默认端口按协议补齐），地址匹配用；解析不了返回 '' */
export function hostPortKey(raw: string): string {
  const normalized = normalizeUrl(raw ?? '')
  if (!normalized) return ''
  try {
    const u = new URL(normalized)
    const port = u.port || (u.protocol === 'https:' ? '443' : '80')
    return `${u.hostname.toLowerCase()}:${port}`
  } catch {
    return ''
  }
}

/**
 * 服务卡片借地址：服务没填外网/自定义打开地址时，若有导航卡片的任一
 * 地址与服务内网地址同 host:port（同一服务，如 DockerAPP 里的 qB 卡），
 * 借用该卡片的外网/自定义地址——用户已在卡片上维护过，不必在服务
 * 配置里再填一遍。显式填写的服务地址永远优先（调用方先取显式值）。
 */
export function borrowCardAddresses(
  serviceLanUrl: string,
  cards: { lanUrl: string; wanUrl: string; customUrl?: string }[],
): { wan: string; custom: string } {
  const key = hostPortKey(serviceLanUrl)
  if (!key) return { wan: '', custom: '' }
  for (const c of cards) {
    const hit = [c.lanUrl, c.wanUrl, c.customUrl ?? ''].some(
      (u) => u?.trim() && hostPortKey(u) === key,
    )
    if (hit) return { wan: c.wanUrl ?? '', custom: c.customUrl ?? '' }
  }
  return { wan: '', custom: '' }
}

/** localStorage 安全访问：隐私模式/配额/被禁用时不抛错 */
export function storageGet(key: string): string | null {
  try { return localStorage.getItem(key) } catch { return null }
}
export function storageSet(key: string, value: string): void {
  try { localStorage.setItem(key, value) } catch { /* ignore */ }
}
export function storageRemove(key: string): void {
  try { localStorage.removeItem(key) } catch { /* ignore */ }
}
export function sessionGet(key: string): string | null {
  try { return sessionStorage.getItem(key) } catch { return null }
}
export function sessionSet(key: string, value: string): void {
  try { sessionStorage.setItem(key, value) } catch { /* ignore */ }
}

/** IME 组字中的回车（选词确认）不应触发提交；229 是部分浏览器组字 keyCode */
export function isImeComposing(e: KeyboardEvent): boolean {
  return e.isComposing || e.keyCode === 229
}

/** WMO 天气码 -> 图标 emoji（前端兜底映射） */
export function weatherIcon(code: number): string {
  if (code === 0) return '☀️'
  if (code === 1) return '🌤️'
  if (code === 2) return '⛅'
  if (code === 3) return '☁️'
  if (code === 45 || code === 48) return '🌫️'
  if (code >= 51 && code <= 57) return '🌦️'
  if (code >= 61 && code <= 67) return '🌧️'
  if (code >= 71 && code <= 77) return '❄️'
  if (code >= 80 && code <= 82) return '🌦️'
  if (code === 85 || code === 86) return '🌨️'
  if (code >= 95) return '⛈️'
  return '🌡️'
}

/** WMO 天气码 -> 中文文案兜底（后端 text 为空时用） */
export function weatherText(code: number): string {
  const map: Record<number, string> = {
    0: '晴',
    1: '晴间多云',
    2: '多云',
    3: '阴',
    45: '雾',
    48: '雾凇',
    51: '毛毛雨',
    53: '毛毛雨',
    55: '毛毛雨',
    56: '冻毛毛雨',
    57: '冻毛毛雨',
    61: '小雨',
    63: '中雨',
    65: '大雨',
    66: '冻雨',
    67: '冻雨',
    71: '小雪',
    73: '中雪',
    75: '大雪',
    77: '雪粒',
    80: '阵雨',
    81: '阵雨',
    82: '暴雨',
    85: '阵雪',
    86: '阵雪',
    95: '雷阵雨',
    96: '雷阵雨伴冰雹',
    99: '雷阵雨伴冰雹',
  }
  return map[code] ?? ''
}

/** 复制文本到剪贴板：优先 Clipboard API（需安全上下文），
 * 局域网 HTTP 下回落到隐藏 textarea + execCommand。 */
export async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // 落到回落路径
  }
  try {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.select()
    const ok = document.execCommand('copy')
    ta.remove()
    return ok
  } catch {
    return false
  }
}

/** 首字母色块的稳定色相 */
export function nameHue(name: string): number {
  let h = 0
  for (let i = 0; i < name.length; i++) h = (h * 31 + name.charCodeAt(i)) % 360
  return h
}

/**
 * 卡片图标解析（与 NavCard 同口径，供紧凑 chip 等复用）：
 * text 风格或非地址内容 → 文字；image/online/历史 → 图片地址，
 * icon 为空时回落自动抓取 favicon。
 */
export function resolveCardIcon(card: {
  icon: string
  iconStyle: string
  lanUrl: string
  wanUrl: string
  customUrl?: string
}): { imageUrl: string; text: string } {
  const icon = card.icon.trim()
  const isUrl = icon.startsWith('/') || /^https?:\/\//i.test(icon)
  if (card.iconStyle !== 'text' && isUrl) return { imageUrl: icon, text: '' }
  if (icon && !isUrl) return { imageUrl: '', text: icon }
  if (!icon && card.iconStyle !== 'text' && card.iconStyle !== 'image') {
    const target = normalizeUrl(card.lanUrl || card.wanUrl || card.customUrl || '')
    if (target) return { imageUrl: `/api/site-icon?url=${encodeURIComponent(target)}`, text: '' }
  }
  return { imageUrl: '', text: '' }
}
