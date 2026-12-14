// magpie 用量字段口径测试。前端无测试框架，用 Node 内置 test runner
// 直接 import TS 源文件（Node ≥22 类型剥离）：
//   cd web && node --test tests/magpie-tokens.test.mjs
// fixture 按 yetone/magpie 官方 internal/usage Summary/Totals 的
// 真实响应形状构造（顶层展开，无 total 字段，含 per-model 拆分数组）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { extractTokenTotals, formatTokensCn } from '../src/magpie-tokens.ts'

// GET /v1/magpie/usage?period=today 的真实形状（数值虚构）
const todaySummary = {
  period: 'today',
  since: '2026-12-14T00:00:00+08:00',
  calls: 128,
  errors: 2,
  input: 120_000,
  output: 45_000,
  cache_read: 2_400_000,
  cache_write: 180_000,
  cache_write_1h: 60_000,
  reasoning: 30_000,
  cost: 12.34,
  unpriced: 0,
  bucket: 'hour',
  series: [{ t: '2026-12-14T09:00:00+08:00', input: 120_000, output: 45_000 }],
  agents: [{ name: 'claude-code', calls: 128, input: 120_000, output: 45_000, cache_read: 2_400_000, cache_write: 180_000 }],
  models: [{ name: 'some-model', calls: 128, input: 120_000, output: 45_000, cache_read: 2_400_000, cache_write: 180_000 }],
  sessions: [],
  sessionCount: 9,
}

test('Σ 总计 = input+output+cache_read+cache_write（AllTokens）', () => {
  const t = extractTokenTotals(todaySummary)
  assert.equal(t.total, 120_000 + 45_000 + 2_400_000 + 180_000)
  assert.equal(t.inOut, 165_000) // Tokens() 口径，不含缓存
  assert.equal(t.input, 120_000)
  assert.equal(t.output, 45_000)
  assert.equal(t.cacheRead, 2_400_000)
  assert.equal(t.cacheWrite, 180_000)
  assert.equal(t.cached, 2_580_000)
  assert.equal(t.calls, 128)
  assert.equal(t.cost, 12.34)
})

test('reasoning 与 cache_write_1h 不重复计入', () => {
  // reasoning 已含在 output，cache_write_1h 是 cache_write 的子集
  const t = extractTokenTotals(todaySummary)
  assert.equal(t.total, 2_745_000)
})

test('不拿 per-model 拆分或旧 total 类字段猜测', () => {
  assert.equal(extractTokenTotals({ totalTokens: 100, sessionCount: 2 }), null)
  assert.equal(
    extractTokenTotals({ models: [{ input: 1, output: 2, cache_read: 3 }] }),
    null,
  )
  assert.equal(extractTokenTotals(null), null)
  assert.equal(extractTokenTotals([todaySummary]), null)
  assert.equal(extractTokenTotals({ input: '120000', output: 45_000 }), null)
})

test('cache 字段缺失按 0（旧版本兼容），零用量不返回 null', () => {
  const t = extractTokenTotals({ input: 0, output: 0, calls: 0, cost: 0 })
  assert.equal(t.total, 0)
  assert.equal(t.cached, 0)
})

test('Hermes 实测数据回归：缓存行有数、总量含缓存到十亿级', () => {
  // Jackie 经 Hermes 复刻的真实量级（input/output/cache_read，
  // cache_write 未给出按 0）。旧逻辑：缓存识别不到 cache_read
  // 显示 —，总量只算 input+output（全部仅 1.7亿）。
  const windows = [
    // [input, output, cache_read, 期望总量, 期望显示]
    [1_070_000, 90_000, 8_090_000, 9_250_000, '9.3百万'],
    [18_740_000, 2_750_000, 182_000_000, 203_490_000, '2亿'],
    [107_000_000, 19_000_000, 1_320_000_000, 1_446_000_000, '1.4十亿'],
    [140_000_000, 26_000_000, 1_810_000_000, 1_976_000_000, '2十亿'],
  ]
  for (const [input, output, cache_read, total, display] of windows) {
    const t = extractTokenTotals({ input, output, cache_read, cache_write: 0 })
    assert.equal(t.cacheRead, cache_read)
    assert.equal(t.cached, cache_read) // 缓存行不再是 —
    assert.equal(t.total, total)
    assert.equal(formatTokensCn(t.total), display)
    assert.equal(formatTokensCn(t.cached) === '—', false)
  }
})

test('formatTokensCn 中文计量', () => {
  assert.equal(formatTokensCn(9999), '9,999')
  assert.equal(formatTokensCn(320_000), '32万')
  assert.equal(formatTokensCn(32_000_000), '3.2千万')
  assert.equal(formatTokensCn(1_200_000_000), '1.2十亿')
  assert.equal(formatTokensCn(2_745_000), '2.7百万')
})
