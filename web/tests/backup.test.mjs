// 备份扩围动态计数回归：v1 兼容、v2 新分类、未知字段、needsRefill 归一化。
//   cd web && node --test tests/backup.test.mjs
import {
  backupPreviewCounts,
  backupResultCounts,
  normalizeNeedsRefill,
} from '../src/backup.ts'

let fail = 0
const eq = (name, got, want) => {
  const g = JSON.stringify(got)
  const w = JSON.stringify(want)
  if (g !== w) {
    fail++
    console.log('FAIL', name, g, '!=', w)
  } else console.log('ok', name)
}

// v1：只有 groups/cards/widgets，缺字段不显示
eq(
  'v1 preview',
  backupPreviewCounts({
    app: 'leopanel',
    version: 1,
    exportedAt: '2026-01-01',
    groups: [{}, {}],
    cards: [{}],
    widgets: [],
    settings: {},
  }),
  [
    { key: 'groups', label: '分组', count: 2 },
    { key: 'cards', label: '卡片', count: 1 },
    { key: 'widgets', label: '小组件', count: 0 },
  ],
)

// v2 扩围分类 + 未知数组字段原样计数
eq(
  'v2 preview',
  backupPreviewCounts({
    app: 'leopanel',
    version: 2,
    groups: [],
    cards: [],
    todos: [{}, {}, {}],
    integrations: [{}],
    certs: [{}],
    githubRepos: [{}, {}],
    notifications: [{}],
    futureThing: [{}, {}],
    settings: { theme: 'dark' },
  }),
  [
    { key: 'groups', label: '分组', count: 0 },
    { key: 'cards', label: '卡片', count: 0 },
    { key: 'todos', label: '待办', count: 3 },
    { key: 'integrations', label: '服务集成', count: 1 },
    { key: 'certs', label: '证书监控', count: 1 },
    { key: 'githubRepos', label: 'GitHub 监控', count: 2 },
    { key: 'notifications', label: '通知', count: 1 },
    { key: 'futureThing', label: 'futureThing', count: 2 },
  ],
)

// 非数组的同名字段不计数（防御坏文件）
eq('non-array ignored', backupPreviewCounts({ groups: 'x', cards: null }), [])

// 导入结果计数：只取数字分类字段
eq(
  'result counts',
  backupResultCounts({
    ok: true,
    groups: 2,
    cards: 5,
    widgets: 1,
    skippedWidgets: 1,
    todos: 3,
    needsRefill: ['HA'],
  }),
  [
    { key: 'groups', label: '分组', count: 2 },
    { key: 'cards', label: '卡片', count: 5 },
    { key: 'widgets', label: '小组件', count: 1 },
    { key: 'todos', label: '待办', count: 3 },
  ],
)

eq('needsRefill strings', normalizeNeedsRefill(['HA 令牌', ' TMDB Key ']), [
  'HA 令牌',
  'TMDB Key',
])
eq(
  'needsRefill objects',
  normalizeNeedsRefill([{ name: 'Emby' }, { label: 'MoviePilot' }, { type: 'qb' }, {}]),
  ['Emby', 'MoviePilot', 'qb'],
)
eq('needsRefill missing', normalizeNeedsRefill(undefined), [])
eq('needsRefill non-array', normalizeNeedsRefill('HA'), [])

if (fail) process.exit(1)
console.log('all backup tests passed')
