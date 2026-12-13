/** 小组件共用格式化 */

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '—'
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  let v = bytes
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v >= 100 ? v.toFixed(0) : v.toFixed(1)} ${units[i]}`
}

export function formatPercent(p: number | null | undefined): string {
  if (p === null || p === undefined || Number.isNaN(p)) return '—'
  return `${Math.round(p)}%`
}

/** 进度条状态色：<70 绿、<90 琥珀、否则红 */
export function percentColor(p: number | null | undefined): string {
  if (p === null || p === undefined) return 'var(--text-3)'
  if (p >= 90) return 'var(--red)'
  if (p >= 70) return 'var(--amber)'
  return 'var(--green)'
}

export function formatUptime(sec: number): string {
  if (!sec || sec <= 0) return '—'
  const days = Math.floor(sec / 86400)
  const hours = Math.floor((sec % 86400) / 3600)
  const mins = Math.floor((sec % 3600) / 60)
  if (days > 0) return `${days} 天 ${hours} 小时`
  if (hours > 0) return `${hours} 小时 ${mins} 分`
  return `${mins} 分钟`
}

export function paramText(
  params: Record<string, unknown>,
  key: string,
  fallback: string,
): string {
  const v = params[key]
  return typeof v === 'string' && v.trim() ? v : fallback
}
