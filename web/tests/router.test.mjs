// Hash 路由解析/格式化回归：深链、子页、未知 hash、尾斜杠。
//   cd web && node --test tests/router.test.mjs
import {
  parseHash,
  formatHash,
  sameRoute,
  DEFAULT_CONSOLE_TAB,
} from '../src/router.ts'

let fail = 0
const eq = (name, got, want) => {
  const g = JSON.stringify(got)
  const w = JSON.stringify(want)
  if (g !== w) {
    fail++
    console.log('FAIL', name, g, '!=', w)
  } else console.log('ok', name)
}

eq('empty hash is home', parseHash(''), { view: 'home' })
eq('# is home', parseHash('#'), { view: 'home' })
eq('#/ is home', parseHash('#/'), { view: 'home' })
eq('todo', parseHash('#/todo'), { view: 'todo' })
eq('settings', parseHash('#/settings'), { view: 'settings' })
eq('console default tab', parseHash('#/console'), {
  view: 'console',
  tab: DEFAULT_CONSOLE_TAB,
})
for (const tab of ['notifications', 'usage', 'certs', 'github', 'ports', 'deadlinks']) {
  eq(`console/${tab}`, parseHash(`#/console/${tab}`), { view: 'console', tab })
}
eq('trailing slash tolerated', parseHash('#/todo/'), { view: 'todo' })
eq('query ignored', parseHash('#/settings?x=1'), { view: 'settings' })
eq('unknown view is null', parseHash('#/nope'), null)
eq('unknown console tab is null', parseHash('#/console/nope'), null)
eq('nested junk is null', parseHash('#/todo/extra'), null)
eq('no leading slash is null', parseHash('#todo'), null)

eq('format home', formatHash({ view: 'home' }), '#/')
eq('format todo', formatHash({ view: 'todo' }), '#/todo')
eq('format settings', formatHash({ view: 'settings' }), '#/settings')
eq('format console tab', formatHash({ view: 'console', tab: 'ports' }), '#/console/ports')

for (const h of ['#/', '#/todo', '#/settings', '#/console/github']) {
  eq(`roundtrip ${h}`, formatHash(parseHash(h)), h)
}

eq('sameRoute home', sameRoute({ view: 'home' }, { view: 'home' }), true)
eq(
  'sameRoute console diff tab',
  sameRoute({ view: 'console', tab: 'certs' }, { view: 'console', tab: 'ports' }),
  false,
)
eq('sameRoute diff view', sameRoute({ view: 'todo' }, { view: 'settings' }), false)

if (fail) process.exit(1)
console.log('all router tests passed')

// A5 节流判定（utils 纯函数）
const { shouldRefreshNetwork } = await import('../src/utils.ts')
eq('network refresh first time', shouldRefreshNetwork(100000, 0, false, 10000), true)
eq('network refresh throttled', shouldRefreshNetwork(105000, 100000, false, 10000), false)
eq('network refresh after interval', shouldRefreshNetwork(110000, 100000, false, 10000), true)
eq('network refresh in-flight dedupe', shouldRefreshNetwork(200000, 100000, true, 10000), false)
if (fail) process.exit(1)
console.log('network throttle tests passed')
