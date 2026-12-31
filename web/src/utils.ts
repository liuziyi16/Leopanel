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

/** 一组可达地址（导航卡片 / 服务打开地址 / 简报 widget 共用同一语义）。
 * 存储层沿用 lan/wan/custom 三字段兼容旧数据与备份；用户面只分两类：
 * 局域网地址 + 其他地址（域名或 Tailscale），类型按地址值自动判断打标签，
 * 不看填在哪个字段。旧数据 wan+custom 双填时两个「其他」都保留。 */
export interface AddressSet {
  lan?: string
  wan?: string
  custom?: string
  /** 其他地址完整列表（可增减，最多 8）；非空时以它为准，
   * wan/custom 只是前两个的旧字段镜像 */
  others?: string[]
  /** IP 标签生成的地址（服务端计算） */
  labels?: string[]
}

export const MAX_OTHER_URLS = 8

/** 清理其他地址列表：去空白/空行/重复，截断到上限 */
export function cleanOtherUrls(list: (string | undefined)[] | undefined): string[] {
  const out: string[] = []
  for (const u of list ?? []) {
    const v = (u ?? '').trim()
    if (v && !out.includes(v)) out.push(v)
    if (out.length >= MAX_OTHER_URLS) break
  }
  return out
}

/** 全部地址（局域网在前，其他按用户排列顺序），去重 */
export function allAddresses(addrs: AddressSet): string[] {
  const others = cleanOtherUrls(addrs.others)
  const rest = others.length ? others : cleanOtherUrls([addrs.wan, addrs.custom])
  return cleanOtherUrls([addrs.lan, ...rest, ...(addrs.labels ?? [])])
}

export type AddressKind = 'lan' | 'tailscale' | 'wan'

/** 按地址值分类：私网段/localhost/*.local=局域网，100.64.0.0/10 或
 * *.ts.net=Tailscale，其余域名/公网 IP=外网。空/无法解析返回 ''。 */
export function classifyAddress(raw: string): AddressKind | '' {
  const u = (raw ?? '').trim()
  if (!u) return ''
  if (isTailscaleAddress(u)) return 'tailscale'
  let host = u
  const normalized = normalizeUrl(u)
  if (normalized) {
    try { host = new URL(normalized).hostname } catch { return '' }
  } else {
    host = u.replace(/^\[|\]$/g, '').split(/[:/]/)[0]
  }
  host = host.toLowerCase()
  if (!host) return ''
  if (host === 'localhost' || host.endsWith('.local') || host === '::1') return 'lan'
  if (/^(fe[89ab]|f[cd])/.test(host) && host.includes(':')) return 'lan' // IPv6 链路本地/ULA
  const m = /^(\d+)\.(\d+)\.(\d+)\.(\d+)$/.exec(host)
  if (m) {
    const a = Number(m[1]), b = Number(m[2])
    if (a === 10 || a === 127 || (a === 192 && b === 168) ||
        (a === 172 && b >= 16 && b <= 31) || (a === 169 && b === 254)) return 'lan'
    return 'wan'
  }
  return 'wan'
}

export function addressKindLabel(raw: string): string {
  switch (classifyAddress(raw)) {
    case 'lan': return '局域网'
    case 'tailscale': return 'Tailscale'
    case 'wan': return '外网'
    default: return ''
  }
}

/** 拆成用户面的「局域网 + 其他列表」：按值分类归位，填错字段的
 * 地址自动纠正；其他地址任意个都不丢弃。 */
export function splitLanOther(addrs: AddressSet): { lan: string; others: string[] } {
  const all = allAddresses(addrs)
  const lan = all.find((u) => classifyAddress(u) === 'lan') ?? ''
  return { lan, others: all.filter((u) => u !== lan) }
}

/**
 * 地址选择单一来源：所有「点击打开」入口都走这里。按地址值分类选，
 * 不看存储字段：
 * - 自动模式且来源在 Tailscale 段：优先 Tailscale 地址。
 * - 内网模式/自动判定内网：优先局域网地址，无则回落其他。
 * - 外网模式/自动判定外网：优先其他地址（外网域名 > Tailscale），
 *   无则回落局域网（只有局域网地址时仍打开它，不假装不可达）。
 * - 手动内/外严格按手动语义，不做 Tailscale 优先。
 */
/**
 * 用面板的 Tailscale host 派生同机服务地址：保留原局域网地址的
 * 协议/端口/路径，只换 host。容器绑定卡的服务与面板同在 NAS 上，
 * wizard 建卡通常只填局域网地址，自动+Tailscale 访问时靠它打开
 * 100.x:端口，而不是回落局域网。面板 host 不是 Tailscale、或原
 * 地址不是局域网地址时返回 ''。
 */
export function deriveTailscaleUrl(lanUrl: string, panelHost: string): string {
  if (!isTailscaleAddress(panelHost) || classifyAddress(lanUrl) !== 'lan') return ''
  const normalized = normalizeUrl(lanUrl)
  if (!normalized) return ''
  try {
    const u = new URL(normalized)
    u.hostname = panelHost.trim().toLowerCase()
    return u.toString()
  } catch {
    return ''
  }
}

export function pickAddress(
  addrs: AddressSet,
  mode: 'lan' | 'wan',
  opts: {
    manual: boolean
    tailscaleClient: boolean
    /** 面板自身的 host（location.hostname），派生 Tailscale 地址用 */
    panelHost?: string
    /** 允许从局域网地址派生 Tailscale 地址（容器绑定卡，与面板同机） */
    deriveTailscaleFromLan?: boolean
  },
): string {
  const all = allAddresses(addrs)
  if (!all.length) return ''
  const byKind = (k: AddressKind) => all.find((u) => classifyAddress(u) === k)
  if (!opts.manual && opts.tailscaleClient) {
    const ts = byKind('tailscale')
    if (ts) return normalizeUrl(ts)
    if (opts.deriveTailscaleFromLan && opts.panelHost) {
      const lan = byKind('lan')
      const derived = lan ? deriveTailscaleUrl(lan, opts.panelHost) : ''
      if (derived) return derived
    }
  }
  const picked = mode === 'lan'
    ? byKind('lan') ?? byKind('wan') ?? byKind('tailscale')
    : byKind('wan') ?? byKind('tailscale') ?? byKind('lan')
  return normalizeUrl(picked ?? all[0])
}

/** 全选框三态：全选/部分（indeterminate）/未选，wizard 与列表共用 */
export function selectAllState(selected: number, total: number): 'all' | 'some' | 'none' {
  if (total <= 0 || selected <= 0) return 'none'
  return selected >= total ? 'all' : 'some'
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
  cards: { lanUrl: string; wanUrl: string; customUrl?: string; otherUrls?: string[]; labelUrls?: string[] }[],
): { others: string[] } {
  const key = hostPortKey(serviceLanUrl)
  if (!key) return { others: [] }
  for (const c of cards) {
    const all = allAddresses({ lan: c.lanUrl, wan: c.wanUrl, custom: c.customUrl, others: c.otherUrls, labels: c.labelUrls })
    if (all.some((u) => hostPortKey(u) === key)) {
      return { others: cleanOtherUrls([...(c.otherUrls?.length ? c.otherUrls : [c.wanUrl, c.customUrl]), ...(c.labelUrls ?? [])]) }
    }
  }
  return { others: [] }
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
  otherUrls?: string[]
}): { imageUrl: string; text: string } {
  const icon = card.icon.trim()
  const isUrl = icon.startsWith('/') || /^https?:\/\//i.test(icon)
  if (card.iconStyle !== 'text' && isUrl) return { imageUrl: icon, text: '' }
  if (icon && !isUrl) return { imageUrl: '', text: icon }
  if (!icon && card.iconStyle !== 'text' && card.iconStyle !== 'image') {
    const target = normalizeUrl(card.lanUrl || card.otherUrls?.[0] || card.wanUrl || card.customUrl || '')
    if (target) return { imageUrl: `/api/site-icon?url=${encodeURIComponent(target)}`, text: '' }
  }
  return { imageUrl: '', text: '' }
}

/** 回前台复检节流判定：距上次不足间隔或已有在途请求时跳过（防请求风暴） */
export function shouldRefreshNetwork(
  now: number,
  lastAt: number,
  inFlight: boolean,
  minIntervalMs: number,
): boolean {
  if (inFlight) return false
  return now - lastAt >= minIntervalMs
}
