/**
 * Hash 路由（单一数据源）：视图状态只由 location.hash 决定，
 * 顶栏/快捷动作只写 hash，App 监听 hashchange 驱动视图。
 * 纯函数部分（parse/format）可被 node 测试直接 import，
 * 因此本文件不 import 任何 .vue / 浏览器 API 副作用模块。
 *
 * 路由表：
 *   #/                              首页
 *   #/todo                          待办
 *   #/console                       控制台（默认子页 certs，沿用旧初始页签）
 *   #/console/notifications|usage|certs|github|ports|deadlinks
 *   #/settings                      设置
 * 未知 hash 返回 null，App 回首页并 replaceState 修正，不白屏。
 */

export type ViewName = 'home' | 'todo' | 'console' | 'settings'

export type ConsoleTab =
  | 'notifications'
  | 'usage'
  | 'certs'
  | 'github'
  | 'ports'
  | 'deadlinks'

export const CONSOLE_TABS: readonly ConsoleTab[] = [
  'notifications',
  'usage',
  'certs',
  'github',
  'ports',
  'deadlinks',
]

/** #/console 无子页时的默认子页（与路由化前 consoleTab 初始值一致） */
export const DEFAULT_CONSOLE_TAB: ConsoleTab = 'certs'

export type Route =
  | { view: 'home' }
  | { view: 'todo' }
  | { view: 'settings' }
  | { view: 'console'; tab: ConsoleTab }

export const HOME_ROUTE: Route = { view: 'home' }

/** 解析 hash；未知路径返回 null（调用方回首页）。容忍尾斜杠与 ?query。 */
export function parseHash(hash: string): Route | null {
  let path = hash.startsWith('#') ? hash.slice(1) : hash
  const q = path.indexOf('?')
  if (q >= 0) path = path.slice(0, q)
  if (path.length > 1 && path.endsWith('/')) path = path.slice(0, -1)
  switch (path) {
    case '':
    case '/':
      return { view: 'home' }
    case '/todo':
      return { view: 'todo' }
    case '/settings':
      return { view: 'settings' }
    case '/console':
      return { view: 'console', tab: DEFAULT_CONSOLE_TAB }
    default: {
      const m = /^\/console\/([a-z]+)$/.exec(path)
      if (m && (CONSOLE_TABS as readonly string[]).includes(m[1])) {
        return { view: 'console', tab: m[1] as ConsoleTab }
      }
      return null
    }
  }
}

export function formatHash(route: Route): string {
  switch (route.view) {
    case 'home':
      return '#/'
    case 'todo':
      return '#/todo'
    case 'settings':
      return '#/settings'
    case 'console':
      return `#/console/${route.tab}`
  }
}

export function sameRoute(a: Route, b: Route): boolean {
  if (a.view !== b.view) return false
  if (a.view === 'console' && b.view === 'console') return a.tab === b.tab
  return true
}

/**
 * 离开守卫（设置页未保存确认）：当前页注册，App 在任何离开
 * 设置页的导航（顶栏点击写 hash 前、浏览器返回/前进触发的
 * hashchange）先问守卫。confirmLeave 负责弹窗，resolve true
 * 表示用户已放弃修改、可以离开；false 表示继续编辑。
 * 明确不自动保存：守卫只提供「继续编辑 / 放弃修改离开」。
 */
export interface LeaveGuard {
  isDirty: () => boolean
  confirmLeave: () => Promise<boolean>
}

let activeGuard: LeaveGuard | null = null

export function registerLeaveGuard(guard: LeaveGuard): () => void {
  activeGuard = guard
  return () => {
    if (activeGuard === guard) activeGuard = null
  }
}

export function currentLeaveGuard(): LeaveGuard | null {
  return activeGuard
}
