// useOverlay 回归：Esc 栈只关最上层、backdrop 按下/松开防误关。
// 滚动锁定本体（overflow/守卫）需真实浏览器，见设备测试清单；
// 这里用最小 window 桩锁住栈语义，防嵌套弹窗 Esc 连带关闭回归。
let keydownHandler = null
globalThis.window = {
  addEventListener: (type, fn) => {
    if (type === 'keydown') keydownHandler = fn
  },
  removeEventListener: (type) => {
    if (type === 'keydown') keydownHandler = null
  },
}
const { registerEscape, useModalOverlay } = await import(
  '../src/composables/useOverlay.ts'
)

let fail = 0
const eq = (name, got, want) => {
  if (got !== want) {
    fail++
    console.log('FAIL', name, got, '!=', want)
  } else console.log('ok', name)
}
const esc = () =>
  keydownHandler?.({
    key: 'Escape',
    isComposing: false,
    preventDefault() {},
    stopPropagation() {},
  })

const closed = []
const unOuter = registerEscape(() => closed.push('outer'))
const unInner = registerEscape(() => closed.push('inner'))
esc()
eq('esc closes top only', closed.join(','), 'inner')
unInner()
esc()
eq('esc then closes outer', closed.join(','), 'inner,outer')
unOuter()
eq('listener removed when stack empty', keydownHandler, null)

// IME 组词中的 Esc 不关弹窗
const un = registerEscape(() => closed.push('ime'))
keydownHandler?.({
  key: 'Escape',
  isComposing: true,
  preventDefault() {},
  stopPropagation() {},
})
eq('ime esc ignored', closed.join(','), 'inner,outer')
un()

// backdrop：按下与松开都在空白处才关；拖出/拖入都不关
let closes = 0
const origWarn = console.warn
console.warn = () => {} // 无组件实例调用生命周期钩子的预期警告
const overlay = useModalOverlay(() => closes++)
console.warn = origWarn
const backdrop = {}
const card = {}
overlay.onBackdropMouseDown({ target: card, currentTarget: backdrop })
overlay.onBackdropMouseUp({ target: backdrop, currentTarget: backdrop })
eq('drag out of card does not close', closes, 0)
overlay.onBackdropMouseDown({ target: backdrop, currentTarget: backdrop })
overlay.onBackdropMouseUp({ target: card, currentTarget: backdrop })
eq('drag into card does not close', closes, 0)
overlay.onBackdropMouseDown({ target: backdrop, currentTarget: backdrop })
overlay.onBackdropMouseUp({ target: backdrop, currentTarget: backdrop })
eq('backdrop press+release closes', closes, 1)

process.exit(fail ? 1 : 0)
