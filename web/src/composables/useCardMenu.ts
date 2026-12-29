import { computed, onUnmounted, ref, watch } from 'vue'
import type { Card } from '../types'
import { addressKindLabel, allAddresses, normalizeUrl } from '../utils'
import { registerEscape } from './useOverlay'

/**
 * 卡片右键 / 长按菜单的共享逻辑（NavCard 与紧凑书签 chip 共用）：
 * 菜单项组装、定位钳制、点外/Esc/滚动关闭、触屏长按 500ms。
 */
export interface CardMenuItem {
  key: string
  label: string
  /** 悬停展示的完整地址（不截断） */
  title?: string
  danger?: boolean
  dividerBefore?: boolean
  action: () => void
}

export interface CardMenuHandlers {
  /** target: 'default' 按模式选址，其余为指定地址原文 */
  openUrl: (card: Card, target: string) => void
  openWindow: (card: Card) => void
  duplicate: (card: Card) => void
  copyLink: (card: Card, url: string) => void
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
    // 地址项按实际配置动态生成：配了哪个地址才出现哪项；
    // 标签按值分类（局域网/Tailscale/外网）；
    // 悬停 title 展示完整地址。
    // 标签按地址值自动判断（局域网/Tailscale/外网），不看存储字段；同地址去重
    const seen = new Set<string>()
    const addrFields = allAddresses({
      lan: c.lanUrl, wan: c.wanUrl, custom: c.customUrl, others: c.otherUrls, labels: c.labelUrls,
    })
      .map((url, i) => ({ target: `addr-${i}`, url }))
      .filter((f) => {
        const key = normalizeUrl(f.url)
        if (!key || seen.has(key)) return false
        seen.add(key)
        return true
      })
    const addrName = (f: (typeof addrFields)[number]) =>
      `${addressKindLabel(f.url) || '其他'}地址`
    for (const f of addrFields)
      items.push({
        key: f.target,
        label: `打开${addrName(f)}`,
        title: normalizeUrl(f.url),
        action: () => handlers.openUrl(c, f.url),
      })
    const hasUrl = addrFields.length > 0
    addrFields.forEach((f, i) =>
      items.push({
        key: `copy-${f.target}`,
        label: `复制${addrName(f)}`,
        title: normalizeUrl(f.url),
        dividerBefore: i === 0,
        action: () => handlers.copyLink(c, f.url),
      }),
    )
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
    const itemH = window.innerWidth <= 720 ? 46 : 38
    const estHeight = menuItems.value.length * itemH + 18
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
  function onDocScroll() {
    closeMenu()
  }
  let attached = false
  let unregisterEscape: (() => void) | null = null
  function attach() {
    if (attached) return
    attached = true
    document.addEventListener('pointerdown', onDocPointerDown, true)
    // Esc 进共享栈：菜单在弹窗之上时先关菜单，不连带关弹窗
    unregisterEscape = registerEscape(closeMenu)
    window.addEventListener('scroll', onDocScroll, true)
    window.addEventListener('resize', closeMenu)
  }
  /** 摘除全部 document/window 监听（菜单关闭与组件卸载都走这里，防泄漏） */
  function detach() {
    if (!attached) return
    attached = false
    document.removeEventListener('pointerdown', onDocPointerDown, true)
    unregisterEscape?.()
    unregisterEscape = null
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
