/* 容器/健康状态本地快照的首绘判定（纯逻辑，可单测）。
 *
 * 重开页签时用上次成功响应同步首绘，网络响应随后覆盖；快照带
 * stale 标识展示，绝不冒充实时。年龄上限 30 分钟：容器状态与
 * CPU/内存是分钟级变化，30 分钟内的旧值带标识仍有参考价值
 * （且几秒内会被新鲜数据替换），更旧的宁可空白等接口，也不
 * 拿半小时前的「运行中」误导。 */
export const STATUS_SNAPSHOT_MAX_AGE_MS = 30 * 60 * 1000

/** 快照是否可首绘：fetchedAt 可解析且年龄在 [0, maxAge] 内。
 *  未来时间（时钟漂移）按不可信处理。 */
export function snapshotUsable(
  fetchedAt: string | undefined | null,
  nowMs: number,
  maxAgeMs: number = STATUS_SNAPSHOT_MAX_AGE_MS,
): boolean {
  if (!fetchedAt) return false
  const t = Date.parse(fetchedAt)
  if (Number.isNaN(t)) return false
  const age = nowMs - t
  return age >= 0 && age <= maxAgeMs
}

/** 后端回 stale 时的短间隔重试：1.5s 一次、最多 8 次（约 12s，
 *  覆盖 docker stats 扇出的正常耗时）；之后回到常规轮询，
 *  不无限打接口。attempt 从 0 起，返回 null 表示停止重试。 */
export const STALE_RETRY_MS = 1500
export const STALE_RETRY_MAX = 8
export function staleRetryDelay(attempt: number): number | null {
  return attempt < STALE_RETRY_MAX ? STALE_RETRY_MS : null
}
