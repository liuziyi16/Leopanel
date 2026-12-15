<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import type { Group } from '../types'
import { storageGet, storageRemove, storageSet } from '../utils'
import PanelIcon from './PanelIcon.vue'

/**
 * 分组目录 / 快速跳转：
 * - 桌面（>720px）：默认自动收缩为一条细条（约 16px 宽，只露分组圆点，
 *   当前分组圆点高亮），不挡内容；鼠标靠近（44px 内）或键盘聚焦细条时
 *   自动展开为完整目录，鼠标离开后延迟约 350ms 自动收回。
 *   展开面板头部是拖动手柄，可拖到任意位置（贴边吸附、钳制在视口内，
 *   位置记 localStorage，头部有重置位置按钮）；靠近右/下边缘时面板向
 *   左/上展开，不溢出屏幕。细条本身也可拖（移动超过阈值算拖动不算点击）。
 * - 手机（≤720px）：分组区上方一行横向滚动胶囊，同款高亮，
 *   可收起为「目录」小钮（与桌面逻辑互不影响）。
 * 点击分组由 HomeView 处理（展开折叠分组 + 平滑滚动）。
 */
const props = defineProps<{ groups: Group[]; activeId: number | null }>()
const emit = defineEmits<{ goto: [group: Group] }>()

/* ---------- 手机端收起状态（沿用旧 key） ---------- */
const COLLAPSE_KEY = 'leopanel-group-directory-collapsed'
const collapsed = ref(storageGet(COLLAPSE_KEY) === '1')
function toggleCollapsed() {
  collapsed.value = !collapsed.value
  storageSet(COLLAPSE_KEY, collapsed.value ? '1' : '0')
}
function initialOf(group: Group): string {
  return (group.name.trim()[0] ?? '?').toUpperCase()
}

/* ---------- 桌面端：位置 / 展开 / 拖动 ---------- */
const POS_KEY = 'leopanel-group-directory-pos'
const STRIP_W = 16
const PANEL_W = 198
const EDGE = 8
const PROXIMITY = 44 // 鼠标距细条多近自动展开
const LEAVE_DIST = 24 // 鼠标距展开面板多远开始计时收回
const COLLAPSE_DELAY = 350

const rootEl = ref<HTMLElement | null>(null)
const panelEl = ref<HTMLElement | null>(null)
const expanded = ref(false)
const dragging = ref(false)
const pos = ref<{ x: number; y: number } | null>(null)

const stripHeight = computed(() => 20 + props.groups.length * 14)
const rootStyle = computed(() =>
  pos.value ? { left: `${pos.value.x}px`, top: `${pos.value.y}px` } : undefined,
)
/** 靠近右边缘时面板向左展开；靠近下边缘时向上展开 */
const flipX = computed(
  () => !!pos.value && pos.value.x + PANEL_W > window.innerWidth - EDGE,
)
const flipY = computed(() => {
  if (!pos.value) return false
  const panelH = Math.min(window.innerHeight * 0.78, 52 + props.groups.length * 36)
  return pos.value.y + panelH > window.innerHeight - EDGE
})

function clampPos(x: number, y: number) {
  return {
    x: Math.min(Math.max(x, EDGE), Math.max(EDGE, window.innerWidth - STRIP_W - EDGE)),
    y: Math.min(
      Math.max(y, EDGE),
      Math.max(EDGE, window.innerHeight - stripHeight.value - EDGE),
    ),
  }
}
function defaultPos() {
  return clampPos(10, (window.innerHeight - stripHeight.value) / 2)
}
function loadPos() {
  try {
    const raw = storageGet(POS_KEY)
    if (raw) {
      const p = JSON.parse(raw) as { x?: unknown; y?: unknown }
      if (typeof p.x === 'number' && typeof p.y === 'number') {
        pos.value = clampPos(p.x, p.y)
        return
      }
    }
  } catch { /* 坏数据走默认 */ }
  pos.value = defaultPos()
}
function persistPos() {
  if (pos.value) storageSet(POS_KEY, JSON.stringify(pos.value))
}
function resetPos() {
  storageRemove(POS_KEY)
  pos.value = defaultPos()
}

let collapseTimer: number | undefined
function expand() {
  window.clearTimeout(collapseTimer)
  collapseTimer = undefined
  expanded.value = true
}
function scheduleCollapse() {
  if (collapseTimer !== undefined) return // 已在计时，不因鼠标持续移动反复推迟
  collapseTimer = window.setTimeout(() => {
    collapseTimer = undefined
    if (!dragging.value && !rootEl.value?.contains(document.activeElement)) {
      expanded.value = false
    }
  }, COLLAPSE_DELAY)
}
function collapseNow() {
  window.clearTimeout(collapseTimer)
  collapseTimer = undefined
  expanded.value = false
  if (rootEl.value?.contains(document.activeElement)) {
    ;(document.activeElement as HTMLElement).blur()
  }
}

/** 点到矩形的距离（矩形内为 0） */
function distToRect(x: number, y: number, r: DOMRect): number {
  const dx = Math.max(r.left - x, 0, x - r.right)
  const dy = Math.max(r.top - y, 0, y - r.bottom)
  return Math.hypot(dx, dy)
}

const isDesktop = () =>
  window.matchMedia('(min-width: 721px)').matches

let moveRaf = 0
function onPointerMove(e: PointerEvent) {
  if (!isDesktop() || dragging.value || e.pointerType === 'touch') return
  if (moveRaf) return
  moveRaf = requestAnimationFrame(() => {
    moveRaf = 0
    const root = rootEl.value
    if (!root) return
    if (!expanded.value) {
      if (distToRect(e.clientX, e.clientY, root.getBoundingClientRect()) <= PROXIMITY) {
        expand()
      }
    } else {
      const rect = (panelEl.value ?? root).getBoundingClientRect()
      if (distToRect(e.clientX, e.clientY, rect) > LEAVE_DIST) scheduleCollapse()
      else { window.clearTimeout(collapseTimer); collapseTimer = undefined }
    }
  })
}
function onResize() {
  if (pos.value) pos.value = clampPos(pos.value.x, pos.value.y)
}
function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && expanded.value) collapseNow()
}
function onDocPointerDown(e: PointerEvent) {
  // 触屏桌面（无悬停）：点面板外收起
  if (expanded.value && rootEl.value && !rootEl.value.contains(e.target as Node)) {
    collapseNow()
  }
}

/* 拖动：头部手柄或细条；移动 >4px 才算拖动，拖完抑制随后的 click */
let dragStart: { px: number; py: number; x: number; y: number } | null = null
let suppressClick = false
function onDragStart(e: PointerEvent) {
  if (!isDesktop() || e.button !== 0 || !pos.value) return
  if ((e.target as HTMLElement).closest('button.dir-head-btn')) return
  dragStart = { px: e.clientX, py: e.clientY, x: pos.value.x, y: pos.value.y }
  window.addEventListener('pointermove', onDragMove)
  window.addEventListener('pointerup', onDragEnd, { once: true })
}
function onDragMove(e: PointerEvent) {
  if (!dragStart) return
  const dx = e.clientX - dragStart.px
  const dy = e.clientY - dragStart.py
  if (!dragging.value && Math.hypot(dx, dy) <= 4) return
  dragging.value = true
  window.clearTimeout(collapseTimer)
  collapseTimer = undefined
  pos.value = clampPos(dragStart.x + dx, dragStart.y + dy)
}
function onDragEnd() {
  window.removeEventListener('pointermove', onDragMove)
  if (dragging.value && pos.value) {
    // 贴边吸附：靠近左右边缘吸到边上
    const vw = window.innerWidth
    let { x, y } = pos.value
    if (x <= EDGE + 20) x = EDGE
    else if (x >= vw - STRIP_W - EDGE - 20) x = vw - STRIP_W - EDGE
    pos.value = clampPos(x, y)
    persistPos()
    suppressClick = true
    window.setTimeout(() => { suppressClick = false }, 0)
  }
  dragging.value = false
  dragStart = null
}
function onStripClick() {
  if (suppressClick) return
  // 触屏/点击细条：展开（悬停设备靠近已展开，点击则收起）
  if (expanded.value && window.matchMedia('(hover: none)').matches) collapseNow()
  else expand()
}
function onGoto(group: Group) {
  emit('goto', group)
  if (window.matchMedia('(hover: none)').matches) collapseNow()
}

onMounted(() => {
  loadPos()
  window.addEventListener('pointermove', onPointerMove, { passive: true })
  window.addEventListener('resize', onResize)
  window.addEventListener('keydown', onKeydown)
  document.addEventListener('pointerdown', onDocPointerDown)
})
onBeforeUnmount(() => {
  window.clearTimeout(collapseTimer)
  if (moveRaf) cancelAnimationFrame(moveRaf)
  window.removeEventListener('pointermove', onPointerMove)
  window.removeEventListener('resize', onResize)
  window.removeEventListener('keydown', onKeydown)
  document.removeEventListener('pointerdown', onDocPointerDown)
  window.removeEventListener('pointermove', onDragMove)
})
</script>

<template>
  <nav
    ref="rootEl"
    class="group-directory"
    :class="{ collapsed, expanded, dragging, 'flip-x': flipX, 'flip-y': flipY }"
    :style="rootStyle"
    aria-label="分组目录"
  >
    <!-- 桌面细条：收缩态只露这一条 -->
    <button
      class="dir-strip glass"
      :aria-expanded="expanded"
      aria-label="展开分组目录"
      title="分组目录（靠近展开，可拖动）"
      @click="onStripClick"
      @focus="expand"
      @pointerdown="onDragStart"
    >
      <span
        v-for="group in groups"
        :key="group.id"
        class="dir-dot"
        :class="{ active: group.id === activeId }"
        aria-hidden="true"
      />
    </button>

    <!-- 展开面板（桌面）/ 胶囊行（手机） -->
    <div ref="panelEl" class="dir-panel glass">
      <div class="dir-head" title="拖动移动目录位置" @pointerdown="onDragStart">
        <span class="dir-grip" aria-hidden="true">⠿</span>
        <span class="dir-head-label">目录</span>
        <button
          class="dir-head-btn"
          title="重置目录位置"
          aria-label="重置目录位置"
          @click="resetPos"
        >⌂</button>
        <button
          class="dir-head-btn"
          title="收起目录"
          aria-label="收起目录"
          @click="collapseNow"
        >‹</button>
      </div>
      <!-- 手机端收起/展开钮（桌面隐藏） -->
      <button
        class="dir-toggle"
        :aria-expanded="!collapsed"
        :title="collapsed ? '展开分组目录' : '收起分组目录'"
        :aria-label="collapsed ? '展开分组目录' : '收起分组目录'"
        @click="toggleCollapsed"
      >
        <span aria-hidden="true">{{ collapsed ? '☰' : '‹' }}</span>
        <span class="dir-toggle-label">目录</span>
      </button>
      <template>
        <button
          v-for="group in groups"
          :key="group.id"
          class="dir-item"
          :class="{ active: group.id === activeId }"
          :aria-current="group.id === activeId ? 'true' : undefined"
          :title="group.name"
          @click="onGoto(group)"
        >
          <span class="dir-icon">
            <PanelIcon v-if="group.icon" :icon="group.icon" :icon-style="group.iconStyle" :size="17" />
            <span v-else aria-hidden="true">{{ initialOf(group) }}</span>
          </span>
          <span class="dir-name">{{ group.name }}</span>
        </button>
      </template>
    </div>
  </nav>
</template>

<style scoped>
/* ---------- 桌面：细条 + 悬浮展开面板 ---------- */
.group-directory {
  position: fixed;
  left: 10px;
  top: 50%;
  z-index: 55;
  width: 16px;
}
/* 收缩态细条：半透明玻璃，只露分组圆点，几乎不挡内容 */
.dir-strip {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  width: 16px;
  padding: 10px 0;
  border-radius: 999px;
  cursor: grab;
  touch-action: none;
  opacity: 0.55;
  transition: opacity 0.2s ease;
}
.dir-strip:hover,
.dir-strip:focus-visible {
  opacity: 1;
}
.dir-dot {
  flex: none;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--text-3);
  transition: background 0.15s ease, transform 0.15s ease;
}
.dir-dot.active {
  background: var(--accent);
  transform: scale(1.45);
}
/* 展开面板：锚定细条位置，默认向右下展开，flip 时向左/上 */
.dir-panel {
  position: absolute;
  left: 0;
  top: 0;
  width: 198px;
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 6px;
  border-radius: 18px;
  max-height: min(78vh, 640px);
  overflow-y: auto;
  overflow-x: hidden;
  scrollbar-width: none;
  opacity: 0;
  visibility: hidden;
  transform: scale(0.96);
  transform-origin: left center;
  pointer-events: none;
  transition: opacity 0.18s ease, transform 0.18s ease, visibility 0.18s;
}
.dir-panel::-webkit-scrollbar {
  display: none;
}
.group-directory.expanded .dir-panel,
.group-directory:focus-within .dir-panel {
  opacity: 1;
  visibility: visible;
  transform: none;
  pointer-events: auto;
}
.group-directory.expanded .dir-strip {
  opacity: 0;
  pointer-events: none;
}
.group-directory.flip-x .dir-panel {
  left: auto;
  right: 0;
  transform-origin: right center;
}
.group-directory.flip-y .dir-panel {
  top: auto;
  bottom: 0;
}
.group-directory.dragging {
  cursor: grabbing;
}
.group-directory.dragging .dir-panel,
.group-directory.dragging .dir-strip {
  transition: none;
  cursor: grabbing;
}
/* 面板头部 = 拖动手柄 */
.dir-head {
  display: flex;
  align-items: center;
  gap: 4px;
  height: 30px;
  padding: 0 4px 0 8px;
  border-radius: 12px;
  color: var(--text-3);
  font-size: 12px;
  font-weight: 600;
  cursor: grab;
  touch-action: none;
  user-select: none;
  -webkit-user-select: none;
}
.dir-head:active {
  cursor: grabbing;
}
.dir-grip {
  font-size: 13px;
  letter-spacing: 1px;
}
.dir-head-label {
  flex: 1;
}
.dir-head-btn {
  flex: none;
  width: 26px;
  height: 26px;
  border: none;
  border-radius: 8px;
  background: transparent;
  color: var(--text-3);
  font-size: 14px;
  cursor: pointer;
}
.dir-head-btn:hover {
  background: var(--chip-bg);
  color: var(--text);
}
/* 手机收起钮桌面不显示 */
.dir-toggle {
  display: none;
}
.dir-item {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 34px;
  padding: 0 8px;
  border: none;
  border-radius: 12px;
  background: transparent;
  color: var(--text-2);
  font-size: 13px;
  font-weight: 550;
  cursor: pointer;
  white-space: nowrap;
  text-align: left;
  transition: background 0.15s ease, color 0.15s ease;
}
.dir-item:hover {
  background: var(--chip-bg);
  color: var(--text);
}
.dir-item.active {
  background: var(--chip-bg);
  color: var(--accent);
  font-weight: 700;
}
.dir-icon {
  flex: none;
  width: 22px;
  height: 22px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 13px;
  font-weight: 700;
}
.dir-name {
  overflow: hidden;
  text-overflow: ellipsis;
}

/* ---------- 手机：分组区上方一行胶囊（不变） ---------- */
@media (max-width: 720px) {
  .group-directory {
    position: static;
    width: auto;
    margin-top: 14px;
  }
  .dir-strip,
  .dir-head {
    display: none;
  }
  .dir-panel {
    position: static;
    width: auto;
    flex-direction: row;
    align-items: center;
    max-height: none;
    padding: 4px;
    border-radius: 999px;
    overflow-x: auto;
    overflow-y: hidden;
    overscroll-behavior-x: contain;
    -webkit-overflow-scrolling: touch;
    opacity: 1;
    visibility: visible;
    transform: none;
    pointer-events: auto;
    transition: none;
  }
  .dir-toggle,
  .dir-item {
    display: flex;
    flex: none;
    align-items: center;
    gap: 8px;
    height: 32px;
    padding: 0 10px;
    border: none;
    border-radius: 999px;
    background: transparent;
    color: var(--text-2);
    font-size: 13px;
    font-weight: 550;
    cursor: pointer;
    white-space: nowrap;
  }
  .dir-toggle:hover,
  .dir-item:hover {
    background: var(--chip-bg);
    color: var(--text);
  }
  .dir-item.active {
    background: var(--chip-bg);
    color: var(--accent);
    font-weight: 700;
  }
  .dir-icon {
    width: auto;
    height: auto;
    font-size: 12.5px;
  }
  .group-directory.collapsed {
    width: fit-content;
  }
  .group-directory.collapsed .dir-item {
    display: none;
  }
}
@media (prefers-reduced-motion: reduce) {
  .dir-strip,
  .dir-dot,
  .dir-panel,
  .dir-item {
    transition: none;
  }
}
</style>
