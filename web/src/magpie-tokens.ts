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
 * 中文计量：只用常用汉字单位 万 / 亿 / 千亿 三档（Jackie 2026-12-14，
 * 不用百万/千万/十亿/百亿/万亿）。不足一万显示原数；一万至一亿用万
 * （如 3200万、9999.9万），一亿至千亿用亿（如 19.8亿、999.9亿），
 * 千亿以上用千亿（如 1.98千亿量级显示 2千亿、1万亿显示 10千亿）。
 * 保留一位小数（.0 省略）；进位边界自动升档（如 9999.96万 → 1亿）。
 */
export function formatTokensCn(n: number): string {
  if (!Number.isFinite(n)) return '—'
  const abs = Math.abs(n)
  if (abs < 1e4) return Math.round(n).toLocaleString('zh-CN')
  const tiers: [number, string][] = [
    [1e4, '万'],
    [1e8, '亿'],
    [1e11, '千亿'],
  ]
  let i = abs >= 1e11 ? 2 : abs >= 1e8 ? 1 : 0
  // 一位小数进位后跨档（如 9999.96万→10000万、999.96亿→1000亿）则升档
  while (i < 2 && Math.abs(Number((n / tiers[i][0]).toFixed(1))) >= tiers[i + 1][0] / tiers[i][0]) {
    i++
  }
  const [base, unit] = tiers[i]
  return `${(n / base).toFixed(1).replace(/\.0$/, '')}${unit}`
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
