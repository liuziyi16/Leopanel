// 状态快照首绘判定回归：30 分钟年龄上限、未来/坏时间不可用、
// stale 重试有界。渲染本体（变淡/空心点）需真实浏览器，见设备清单。
const { snapshotUsable, staleRetryDelay, STATUS_SNAPSHOT_MAX_AGE_MS } =
  await import('../src/status-snapshot.ts')

let fail = 0
const eq = (name, got, want) => {
  if (got !== want) {
    fail++
    console.log('FAIL', name, got, '!=', want)
  } else console.log('ok', name)
}

const now = Date.parse('2026-12-30T12:00:00Z')
const iso = (ms) => new Date(ms).toISOString()
eq('just fetched usable', snapshotUsable(iso(now), now), true)
eq('29min usable', snapshotUsable(iso(now - 29 * 60_000), now), true)
eq('at limit usable', snapshotUsable(iso(now - STATUS_SNAPSHOT_MAX_AGE_MS), now), true)
eq('31min rejected', snapshotUsable(iso(now - 31 * 60_000), now), false)
eq('future rejected', snapshotUsable(iso(now + 60_000), now), false)
eq('empty rejected', snapshotUsable('', now), false)
eq('missing rejected', snapshotUsable(undefined, now), false)
eq('garbage rejected', snapshotUsable('not-a-date', now), false)

eq('retry 0', staleRetryDelay(0), 1500)
eq('retry 7', staleRetryDelay(7), 1500)
eq('retry bounded', staleRetryDelay(8), null)

if (fail) process.exit(1)
