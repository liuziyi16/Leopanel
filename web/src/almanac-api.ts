/**
 * 节气/节日标记拉取：GET /api/almanac?year=，按年缓存（问候语与日历
 * 小组件共用，同年只拉一次）。失败不缓存、下次重试，返回空数组降级
 * （问候语回落时段问候，日历无标记照常显示）。
 */
import { asArray, request } from './api'
import type { AlmanacMark } from './almanac'

const cache = new Map<number, Promise<AlmanacMark[]>>()

export function loadAlmanac(year: number): Promise<AlmanacMark[]> {
  let pending = cache.get(year)
  if (!pending) {
    pending = request<{ year: number; marks: AlmanacMark[] }>(`/api/almanac?year=${year}`)
      .then((data) => asArray(data?.marks).filter((m) => m && m.date && m.name))
      .catch(() => {
        cache.delete(year)
        return []
      })
    cache.set(year, pending)
  }
  return pending
}
