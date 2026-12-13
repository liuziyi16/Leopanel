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

/** 用户填的地址可能没写协议，补 http:// */
export function normalizeUrl(url: string): string {
  const u = url.trim()
  if (!u) return ''
  if (/^[a-z][a-z0-9+.-]*:\/\//i.test(u)) return u
  return `http://${u}`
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
