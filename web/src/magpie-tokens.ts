// magpie 用量 token 总计提取 + 中文计量单位格式化。
//
// 字段口径已按 yetone/magpie 官方源码核对（internal/usage 的
// Summary/Totals，GET /v1/magpie/usage?period=today|7d|30d|all）：
// 响应顶层就是汇总本身（Totals 内嵌展开），没有 total 类字段：
//   { period, since, calls, errors, input, output,
//     cache_read, cache_write, cache_write_1h?, reasoning, cost,
//     unpriced, bucket, series[], agents[], models[], sessions[], … }
// 四个 token 字段互斥：input 是未命中缓存的输入，cache_read /
// cache_write 是提示词里走缓存的部分（prompt = input + cache_read
// + cache_write），reasoning 已含在 output 内、不另加。
// magpie 自己的两个总计口径：
//   Tokens()    = input + output            （不含缓存流量）
//   AllTokens() = input + output + cache_read + cache_write（Σ）
// Usage 页 Requests/Σ 展示用后者；旧版这里只算 input+output 且
// cache_read 字段名没匹配上（缓存恒为空），与 magpie 页面对不上，
// 这正是「数字不对」的来源。现在 total = AllTokens()，明细拆
// 输入/输出/缓存读/缓存写，inOut 保留 Tokens() 口径供对照。
// 窗口语义：today/7d/30d 均从本地午夜起算（不是滚动 24h/168h），
// all 为全部历史；且只统计经 magpie 网关的调用，不含 agent 会话
// 文件里的直连调用（那是 /v1/magpie/usage/requests 的口径）。

export interface TokenTotals {
  /** Σ 总计 = input + output + cacheRead + cacheWrite（AllTokens） */
  total: number
  /** input + output（magpie Tokens() 口径，不含缓存） */
  inOut: number
  input: number
  output: number
  cacheRead: number
  cacheWrite: number
  /** cacheRead + cacheWrite，兼容旧明细展示 */
  cached: number
  calls: number | null
  cost: number | null
}

/**
 * 中文计量：不足一万显示原数；以上按量级选 万/百万/千万/亿/十亿/百亿/千亿/万亿
 * （1 billion = 十亿），保留一位小数（.0 省略，如 3200万、1.2十亿）。
 */
export function formatTokensCn(n: number): string {
  if (!Number.isFinite(n)) return '—'
  const abs = Math.abs(n)
  const scaled = (v: number, unit: string) => {
    const text = v.toFixed(1).replace(/\.0$/, '')
    return `${text}${unit}`
  }
  if (abs >= 1e12) return scaled(n / 1e12, '万亿')
  if (abs >= 1e11) return scaled(n / 1e11, '千亿')
  if (abs >= 1e10) return scaled(n / 1e10, '百亿')
  if (abs >= 1e9) return scaled(n / 1e9, '十亿')
  if (abs >= 1e8) return scaled(n / 1e8, '亿')
  if (abs >= 1e7) return scaled(n / 1e7, '千万')
  if (abs >= 1e6) return scaled(n / 1e6, '百万')
  if (abs >= 1e4) return scaled(n / 1e4, '万')
  return Math.round(n).toLocaleString('zh-CN')
}

function num(v: unknown): number | null {
  return typeof v === 'number' && Number.isFinite(v) ? v : null
}

/**
 * 从一个时间窗汇总对象提取 token 总计。只认 magpie 官方字段名，
 * 不做防御性猜测：input/output 缺失即判定形状不符返回 null
 * （调用方回落到通用渲染），绝不拿嵌套的 per-model/per-agent
 * 拆分冒充总计。cache_read/cache_write 在官方响应里恒存在，
 * 缺失按 0 计（旧版本兼容）。
 */
export function extractTokenTotals(summary: unknown): TokenTotals | null {
  if (!summary || typeof summary !== 'object' || Array.isArray(summary)) return null
  const obj = summary as Record<string, unknown>
  const input = num(obj.input)
  const output = num(obj.output)
  if (input === null || output === null) return null
  const cacheRead = num(obj.cache_read) ?? 0
  const cacheWrite = num(obj.cache_write) ?? 0
  return {
    total: input + output + cacheRead + cacheWrite,
    inOut: input + output,
    input,
    output,
    cacheRead,
    cacheWrite,
    cached: cacheRead + cacheWrite,
    calls: num(obj.calls),
    cost: num(obj.cost),
  }
}

export const MAGPIE_WINDOWS = [
  { key: 'today', label: '今日' },
  { key: '7d', label: '近 7 天' },
  { key: '30d', label: '近 30 天' },
  { key: 'all', label: '全部' },
] as const
