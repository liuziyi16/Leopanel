import { onActivated, onDeactivated, onMounted, onUnmounted, watch, type Ref } from 'vue'

/**
 * 弹窗/浮层共享基础设施：
 *
 * 1. 引用计数滚动锁定：任一弹窗打开即锁住背景（html/body
 *    overflow:hidden + 滚动条宽度补偿防横向跳动），嵌套弹窗关掉
 *    内层不解锁、最后一个关才恢复。另加 wheel/touchmove 守卫：
 *    弹窗内部滚到顶/底、内容根本不可滚、或指针落在 backdrop
 *    空白处时，滚动事件不链式带动背景（iOS Safari 对 body
 *    overflow:hidden 的触摸滚动并不完全买账，守卫兜底）。
 *    不用 position:fixed 锁 body —— 那会丢滚动位置、破坏首页
 *    KeepAlive 的滚动恢复；overflow 方案滚动位置原地保留。
 * 2. Esc 栈：嵌套弹窗按 Esc 只关最上层（后打开的先关）。
 * 3. backdrop 按下+松开都在空白处才关：弹窗内拖拽选字拖出
 *    松手、或在空白处按下拖进弹窗松手，都不误关。
 * 4. 焦点：打开时焦点不在弹窗内则聚焦弹窗卡片；关闭时焦点
 *    返回打开前的元素（仍在文档中才返回）。
 * 5. KeepAlive：首页保活期间弹窗组件 deactivated 时释放锁与
 *    Esc 注册，activated 时重新取得，避免切走后背景仍被锁死。
 */

/* ---------------- 滚动锁定（引用计数） ---------------- */

let lockCount = 0
let savedHtmlOverflow = ''
let savedBodyOverflow = ''
let savedBodyPaddingRight = ''

/** 目标元素最近的可纵向滚动祖先（弹窗内列表/卡片本身/文本域） */
function scrollableAncestor(target: EventTarget | null): HTMLElement | null {
  let el = target instanceof HTMLElement ? target : null
  while (el && el !== document.body) {
    const style = getComputedStyle(el)
    if (
      (style.overflowY === 'auto' || style.overflowY === 'scroll') &&
      el.scrollHeight > el.clientHeight
    ) {
      return el
    }
    el = el.parentElement
  }
  return null
}

/** deltaY>0 表示内容向上滚（看下方）；到边界则不能再消费 */
function canConsume(el: HTMLElement, deltaY: number): boolean {
  if (deltaY > 0) return el.scrollTop + el.clientHeight < el.scrollHeight - 1
  if (deltaY < 0) return el.scrollTop > 0
  return false
}

function onWheelGuard(e: WheelEvent) {
  if (e.ctrlKey) return // 缩放手势不拦
  const scroller = scrollableAncestor(e.target)
  if (!scroller || !canConsume(scroller, e.deltaY)) e.preventDefault()
}

let touchStart: { x: number; y: number } | null = null
function onTouchStartGuard(e: TouchEvent) {
  const t = e.touches[0]
  touchStart = t ? { x: t.clientX, y: t.clientY } : null
}
function onTouchMoveGuard(e: TouchEvent) {
  const t = e.touches[0]
  if (!t || !touchStart) return
  const dx = t.clientX - touchStart.x
  const dy = t.clientY - touchStart.y
  if (Math.abs(dy) <= Math.abs(dx)) return // 横向滑动（横滚表/轮播）不拦
  // 手指上滑（dy<0）= 内容向下滚，与 wheel deltaY>0 同向
  const scroller = scrollableAncestor(e.target)
  if (!scroller || !canConsume(scroller, -dy)) e.preventDefault()
}

function applyLock() {
  const html = document.documentElement
  const body = document.body
  const scrollbarWidth = window.innerWidth - html.clientWidth
  savedHtmlOverflow = html.style.overflow
  savedBodyOverflow = body.style.overflow
  savedBodyPaddingRight = body.style.paddingRight
  html.style.overflow = 'hidden'
  body.style.overflow = 'hidden'
  if (scrollbarWidth > 0) {
    const current = parseFloat(getComputedStyle(body).paddingRight) || 0
    body.style.paddingRight = `${current + scrollbarWidth}px`
  }
  document.addEventListener('wheel', onWheelGuard, { passive: false })
  document.addEventListener('touchstart', onTouchStartGuard, { passive: true })
  document.addEventListener('touchmove', onTouchMoveGuard, { passive: false })
}

function releaseLock() {
  const html = document.documentElement
  const body = document.body
  html.style.overflow = savedHtmlOverflow
  body.style.overflow = savedBodyOverflow
  body.style.paddingRight = savedBodyPaddingRight
  document.removeEventListener('wheel', onWheelGuard)
  document.removeEventListener('touchstart', onTouchStartGuard)
  document.removeEventListener('touchmove', onTouchMoveGuard)
  touchStart = null
}

function acquireScrollLock() {
  lockCount++
  if (lockCount === 1) applyLock()
}
function releaseScrollLock() {
  lockCount = Math.max(0, lockCount - 1)
  if (lockCount === 0) releaseLock()
}

/* ---------------- Esc 栈（只关最上层） ---------------- */

const escapeStack: Array<() => void> = []
let escapeListening = false

function onEscapeKeydown(e: KeyboardEvent) {
  if (e.key !== 'Escape' || e.isComposing) return
  const top = escapeStack[escapeStack.length - 1]
  if (!top) return
  e.preventDefault()
  e.stopPropagation()
  top()
}

/** 注册一个 Esc 关闭回调，返回注销函数。后注册者在栈顶。 */
export function registerEscape(close: () => void): () => void {
  escapeStack.push(close)
  if (!escapeListening) {
    escapeListening = true
    window.addEventListener('keydown', onEscapeKeydown)
  }
  return () => {
    const i = escapeStack.lastIndexOf(close)
    if (i >= 0) escapeStack.splice(i, 1)
    if (!escapeStack.length && escapeListening) {
      escapeListening = false
      window.removeEventListener('keydown', onEscapeKeydown)
    }
  }
}

/**
 * 条件浮层（日历年月选择、右键菜单、置顶菜单等非弹窗浮层）用：
 * open 为真时注册 Esc，关/卸载/保活切走时注销。只进 Esc 栈、
 * 不锁背景滚动 —— 这类浮层靠点外/滚动关闭，锁背景反而碍事。
 */
export function useEscapeClose(close: () => void, open: Ref<boolean>) {
  let unregister: (() => void) | null = null
  let active = true
  function sync() {
    const want = active && open.value
    if (want && !unregister) unregister = registerEscape(close)
    if (!want && unregister) {
      unregister()
      unregister = null
    }
  }
  watch(open, sync)
  onMounted(sync)
  onActivated(() => {
    active = true
    sync()
  })
  onDeactivated(() => {
    active = false
    sync()
  })
  onUnmounted(() => {
    active = false
    sync()
  })
}

/* ---------------- 弹窗组合 ---------------- */

export interface ModalOverlay {
  /** 绑到 backdrop：@mousedown / @mouseup 两处 */
  onBackdropMouseDown: (e: MouseEvent) => void
  onBackdropMouseUp: (e: MouseEvent) => void
}

/**
 * 弹窗一站式：滚动锁定 + Esc 栈 + backdrop 防误关 + 焦点进出。
 * rootEl 为 backdrop 元素 ref（焦点判断用，可空）。
 */
export function useModalOverlay(
  close: () => void,
  rootEl?: Ref<HTMLElement | null>,
): ModalOverlay {
  let held = false
  let unregisterEscape: (() => void) | null = null
  let previouslyFocused: HTMLElement | null = null
  let backdropPressed = false

  function acquire() {
    if (held) return
    held = true
    acquireScrollLock()
    unregisterEscape = registerEscape(close)
  }
  function release(restoreFocus: boolean) {
    if (!held) return
    held = false
    releaseScrollLock()
    unregisterEscape?.()
    unregisterEscape = null
    if (
      restoreFocus &&
      previouslyFocused &&
      previouslyFocused.isConnected &&
      document.activeElement !== previouslyFocused
    ) {
      previouslyFocused.focus({ preventScroll: true })
    }
  }

  onMounted(() => {
    previouslyFocused =
      document.activeElement instanceof HTMLElement ? document.activeElement : null
    acquire()
    // 焦点已在弹窗内（输入框 autofocus 等）不抢；否则聚焦卡片，
    // 让键盘滚动/Esc 有明确落点。
    const root = rootEl?.value
    if (root && !root.contains(document.activeElement)) {
      const card = root.querySelector<HTMLElement>('[role="dialog"]') ?? root
      if (!card.hasAttribute('tabindex')) card.setAttribute('tabindex', '-1')
      card.focus({ preventScroll: true })
    }
  })
  // KeepAlive：切走释放、切回重取（onActivated 首次挂载也会触发，
  // held 守卫防重复计数）。
  onActivated(acquire)
  onDeactivated(() => release(false))
  onUnmounted(() => release(true))

  return {
    onBackdropMouseDown(e: MouseEvent) {
      backdropPressed = e.target === e.currentTarget
    },
    onBackdropMouseUp(e: MouseEvent) {
      const shouldClose = backdropPressed && e.target === e.currentTarget
      backdropPressed = false
      if (shouldClose) close()
    },
  }
}
