// magpie 用量 token 总计提取 + 中文计量单位格式化。
// magpie 各时间窗汇总字段不完全固定，这里防御性识别常见字段名：
// 优先 total 类字段，没有则输入+输出相加（缓存单独附明细，不重复计入）。

export interface TokenTotals {
  total: number
  input: number | null
  output: number | null
  cached: number | null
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

function asNumber(v: unknown): number | null {
  if (typeof v === 'number' && Number.isFinite(v)) return v
  if (typeof v === 'string' && v.trim() && Number.isFinite(Number(v))) return Number(v)
  return null
}

const norm = (key: string) => key.toLowerCase().replace(/[_\-\s]/g, '')

const TOTAL_KEYS = [
  'totaltokens',
  'total_tokens',
  'tokens',
  'tokencount',
  'totaltokencount',
  'alltokens',
  'usagetokens',
]
const INPUT_KEYS = [
  'inputtokens',
  'prompttokens',
  'inputtokencount',
  'prompttokencount',
  'input',
  'prompt',
]
const OUTPUT_KEYS = [
  'outputtokens',
  'completiontokens',
  'outputtokencount',
  'completiontokencount',
  'output',
  'completion',
]
const CACHED_KEYS = [
  'cachedtokens',
  'cachetokens',
  'cachedinputtokens',
  'cachereadtokens',
  'cachecreationtokens',
]

/** 在一层对象里按归一化 key 找第一个数值字段 */
function pickNum(obj: Record<string, unknown>, keys: string[]): number | null {
  const wanted = new Set(keys.map(norm))
  for (const [key, value] of Object.entries(obj)) {
    if (wanted.has(norm(key))) {
      const n = asNumber(value)
      if (n !== null) return n
    }
  }
  return null
}

function extractFrom(obj: Record<string, unknown>): TokenTotals | null {
  const total = pickNum(obj, TOTAL_KEYS)
  const input = pickNum(obj, INPUT_KEYS)
  const output = pickNum(obj, OUTPUT_KEYS)
  const cached = pickNum(obj, CACHED_KEYS)
  if (total !== null) return { total, input, output, cached }
  if (input !== null || output !== null) {
    return { total: (input ?? 0) + (output ?? 0), input, output, cached }
  }
  return null
}

/**
 * 从一个时间窗汇总对象提取 token 总计：先看顶层，
 * 再看一层嵌套对象（如 usage/tokens/summary 子对象），
 * 不深入数组（避免把按模型拆分重复相加）。
 */
export function extractTokenTotals(summary: unknown): TokenTotals | null {
  if (!summary || typeof summary !== 'object' || Array.isArray(summary)) return null
  const obj = summary as Record<string, unknown>
  const direct = extractFrom(obj)
  if (direct) return direct
  for (const value of Object.values(obj)) {
    if (value && typeof value === 'object' && !Array.isArray(value)) {
      const nested = extractFrom(value as Record<string, unknown>)
      if (nested) return nested
    }
  }
  return null
}

export const MAGPIE_WINDOWS = [
  { key: 'today', label: '今日' },
  { key: '7d', label: '近 7 天' },
  { key: '30d', label: '近 30 天' },
  { key: 'all', label: '全部' },
] as const
