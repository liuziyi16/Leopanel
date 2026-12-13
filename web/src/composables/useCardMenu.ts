import { computed, onUnmounted, ref, watch } from 'vue'
import type { Card } from '../types'

/**
 * 卡片右键 / 长按菜单的共享逻辑（NavCard 与紧凑书签 chip 共用）：
 * 菜单项组装、定位钳制、点外/Esc/滚动关闭、触屏长按 500ms。
 */
export interface CardMenuItem {
  key: string
  label: string
  danger?: boolean
  dividerBefore?: boolean
  action: () => void
}

export interface CardMenuHandlers {
  openUrl: (card: Card, target: 'default' | 'lan' | 'wan' | 'custom') => void
  openWindow: (card: Card) => void
  duplicate: (card: Card) => void
  copyLink: (card: Card) => void
  edit: (card: Card) => void
  remove: (card: Card) => void
}

export const CARD_MENU_WIDTH = 188

export function useCardMenu(
  getCard: () => Card,
  handlers: CardMenuHandlers,
  isDisabled: () => boolean = () => false,
) {
  const menu = ref<{ x: number; y: number } | null>(null)

  const menuItems = computed<CardMenuItem[]>(() => {
    const c = getCard()
    const items: CardMenuItem[] = [
      { key: 'open', label: '打开', action: () => handlers.openUrl(c, 'default') },
      { key: 'window', label: '在小窗口打开', action: () => handlers.openWindow(c) },
    ]
    if (c.lanUrl.trim())
      items.push({ key: 'lan', label: '打开内网地址', action: () => handlers.openUrl(c, 'lan') })
    if (c.wanUrl.trim())
      items.push({ key: 'wan', label: '打开外网地址', action: () => handlers.openUrl(c, 'wan') })
    if (c.customUrl?.trim())
      items.push({
        key: 'custom',
        label: '打开自定义地址',
        action: () => handlers.openUrl(c, 'custom'),
      })
    const hasUrl = !!(c.lanUrl.trim() || c.wanUrl.trim() || c.customUrl?.trim())
    if (hasUrl)
      items.push({
        key: 'copy-link',
        label: '复制链接',
        dividerBefore: true,
        action: () => handlers.copyLink(c),
      })
    items.push({
      key: 'duplicate',
      label: '复制卡片',
      dividerBefore: !hasUrl,
      action: () => handlers.duplicate(c),
    })
    items.push({ key: 'edit', label: '编辑', action: () => handlers.edit(c) })
    items.push({ key: 'remove', label: '删除', danger: true, action: () => handlers.remove(c) })
    return items
  })

  function openMenu(clientX: number, clientY: number) {
    const estHeight = menuItems.value.length * 38 + 18
    menu.value = {
      x: Math.max(8, Math.min(clientX, window.innerWidth - CARD_MENU_WIDTH - 8)),
      y: Math.max(8, Math.min(clientY, window.innerHeight - estHeight - 8)),
    }
  }
  function closeMenu() {
    menu.value = null
  }
  function onMenuItem(item: CardMenuItem) {
    closeMenu()
    item.action()
  }
  function onDocPointerDown(e: PointerEvent) {
    if (!(e.target as HTMLElement).closest('.card-context-menu')) closeMenu()
  }
  function onDocKey(e: KeyboardEvent) {
    if (e.key === 'Escape') closeMenu()
  }
  function onDocScroll() {
    closeMenu()
  }
  let attached = false
  function attach() {
    if (attached) return
    attached = true
    document.addEventListener('pointerdown', onDocPointerDown, true)
    document.addEventListener('keydown', onDocKey, true)
    window.addEventListener('scroll', onDocScroll, true)
    window.addEventListener('resize', closeMenu)
  }
  /** 摘除全部 document/window 监听（菜单关闭与组件卸载都走这里，防泄漏） */
  function detach() {
    if (!attached) return
    attached = false
    document.removeEventListener('pointerdown', onDocPointerDown, true)
    document.removeEventListener('keydown', onDocKey, true)
    window.removeEventListener('scroll', onDocScroll, true)
    window.removeEventListener('resize', closeMenu)
  }
  watch(menu, (m) => {
    if (m) attach()
    else detach()
  })

  let longPressTimer: ReturnType<typeof setTimeout> | null = null
  let longPressStart: { x: number; y: number } | null = null
  let suppressClick = false
  let lastLongPressAt = 0

  function cancelLongPress() {
    if (longPressTimer) clearTimeout(longPressTimer)
    longPressTimer = null
    longPressStart = null
  }
  function onPointerDown(e: PointerEvent) {
    if (isDisabled() || e.pointerType !== 'touch') return
    if ((e.target as HTMLElement).closest('button')) return
    cancelLongPress()
    longPressStart = { x: e.clientX, y: e.clientY }
    longPressTimer = setTimeout(() => {
      lastLongPressAt = Date.now()
      suppressClick = true
      if (longPressStart) openMenu(longPressStart.x, longPressStart.y)
      longPressTimer = null
    }, 500)
  }
  function onPointerMove(e: PointerEvent) {
    if (!longPressStart) return
    if (Math.hypot(e.clientX - longPressStart.x, e.clientY - longPressStart.y) > 10)
      cancelLongPress()
  }
  function onPointerUp() {
    cancelLongPress()
    // 长按松手后紧跟的 click 要吞掉；若 click 没来（手指滑出），别误吞下一次点击
    if (suppressClick) setTimeout(() => (suppressClick = false), 400)
  }
  function onContextMenu(e: MouseEvent) {
    if (isDisabled()) return
    e.preventDefault()
    // 触屏长按已开菜单时，浏览器还会补一个 contextmenu，别重复定位
    if (Date.now() - lastLongPressAt < 700) return
    openMenu(e.clientX, e.clientY)
  }
  /** click 处理前调用：长按刚触发过则吞掉这次 click 并返回 true */
  function consumeSuppressClick(): boolean {
    if (!suppressClick) return false
    suppressClick = false
    return true
  }

  onUnmounted(() => {
    detach()
    menu.value = null
    cancelLongPress()
  })

  return {
    menu,
    menuItems,
    onMenuItem,
    onContextMenu,
    onPointerDown,
    onPointerMove,
    onPointerUp,
    consumeSuppressClick,
    detach,
  }
}
