import { computed, ref, type ComputedRef } from 'vue'
import { storageGet, storageSet } from '../utils'

/**
 * 小组件折叠状态（按实例 id，localStorage 持久化，默认展开）。
 * 与服务区折叠同款语义：折叠只剩标题行、暂停轮询，展开立即刷新；
 * 编辑模式忽略折叠（始终展开，方便编辑）。
 */
const COLLAPSE_KEY = 'leopanel-widget-collapsed'

function loadCollapsed(): Record<number, boolean> {
  try {
    const raw = storageGet(COLLAPSE_KEY)
    if (raw) {
      const v = JSON.parse(raw) as Record<string, unknown>
      const out: Record<number, boolean> = {}
      for (const [k, val] of Object.entries(v)) {
        if (val === true && Number.isFinite(Number(k))) out[Number(k)] = true
      }
      return out
    }
  } catch { /* 坏数据走默认展开 */ }
  return {}
}

export const widgetCollapsed = ref<Record<number, boolean>>(loadCollapsed())

export function isWidgetCollapsed(id: number): boolean {
  return !!widgetCollapsed.value[id]
}

export function setWidgetCollapsed(id: number, collapsed: boolean) {
  const next = { ...widgetCollapsed.value }
  if (collapsed) next[id] = true
  else delete next[id]
  widgetCollapsed.value = next
  storageSet(COLLAPSE_KEY, JSON.stringify(next))
}

/** WidgetShell 注入的折叠上下文（由 WidgetGrid 的包裹层提供） */
export interface WidgetCollapseContext {
  collapsed: ComputedRef<boolean>
  toggle: () => void
}
export const WIDGET_COLLAPSE_KEY = Symbol('widget-collapse')

export function widgetCollapseContext(
  id: number,
  editMode: () => boolean,
  onExpand: () => void,
): WidgetCollapseContext {
  return {
    collapsed: computed(() => !editMode() && isWidgetCollapsed(id)),
    toggle: () => {
      const next = !isWidgetCollapsed(id)
      setWidgetCollapsed(id, next)
      if (!next) onExpand()
    },
  }
}
