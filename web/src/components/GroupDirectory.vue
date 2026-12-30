<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import type { Group } from '../types'
import { storageGet, storageRemove, storageSet } from '../utils'
import PanelIcon from './PanelIcon.vue'
import { useEscapeClose } from '../composables/useOverlay'

/**
 * 分组目录 / 快速跳转：
 * - 桌面（>720px）：默认自动收缩为一条细条（约 16px 宽，只露分组圆点，
 *   当前分组圆点高亮），不挡内容；鼠标靠近（44px 内）或键盘聚焦细条时
 *   自动展开为完整目录，鼠标离开后延迟约 350ms 自动收回。
 *   展开面板头部是拖动手柄，可拖到任意位置（贴边吸附、钳制在视口内，
 *   位置记 localStorage，头部有重置位置按钮）；靠近右/下边缘时面板向
 *   左/上展开，不溢出屏幕。细条本身也可拖（移动超过阈值算拖动不算点击）。
 * - 手机（≤720px）：悬浮 ☰ 钮可拖动（贴左右边吸附、位置记 localStorage，
 *   面板按按钮位置自动上下/左右翻转）；拖到屏幕顶部或在面板里点
 *   「固定到顶栏」可停靠进顶栏第一行（Teleport 进 .topbar-inner，
 *   顶栏按钮略压缩让位），停靠态拖下/面板里点「悬浮显示」恢复悬浮。
 *   点开目录面板，点分组跳转并收起，点面板外收起。
 * 点击分组由 HomeView 处理（展开折叠分组 + 平滑滚动）。
 */
interface DirectorySection { id: 'services' | 'widgets'; name: string; icon: string }
const props = defineProps<{
  groups: Group[]
  activeId: number | string | null
  sections?: DirectorySection[]
}>()
const emit = defineEmits<{ goto: [group: Group]; gotoSection: [id: DirectorySection['id']] }>()

/* ---------- 手机端悬浮目录开合 ---------- */
const mobileOpen = ref(false)
function toggleMobile() {
  if (mSuppressClick) return
  mobileOpen.value = !mobileOpen.value
}
function initialOf(group: Group): string {
  return (group.name.trim()[0] ?? '?').toUpperCase()
}

/* ---------- 手机端：悬浮拖动 / 顶栏停靠 ---------- */
const MOBILE_MODE_KEY = 'leopanel-group-directory-mobile-mode'
const MOBILE_POS_KEY = 'leopanel-group-directory-mobile-pos'
const BTN = 46
const isMobile = ref(false)
const mobileMode = ref<'float' | 'dock'>(
  storageGet(MOBILE_MODE_KEY) === 'dock' ? 'dock' : 'float',
)
const mobilePos = ref<{ x: number; y: number } | null>(null)
const mobileDragging = ref(false)
const docked = computed(() => isMobile.value && mobileMode.value === 'dock')

function clampMobile(x: number, y: number) {
  return {
    x: Math.min(Math.max(x, 8), Math.max(8, window.innerWidth - BTN - 8)),
    y: Math.min(Math.max(y, 8), Math.max(8, window.innerHeight - BTN - 12)),
  }
}
function loadMobilePos() {
  try {
    const raw = storageGet(MOBILE_POS_KEY)
    if (raw) {
      const p = JSON.parse(raw) as { x?: unknown; y?: unknown }
      if (typeof p.x === 'number' && typeof p.y === 'number') {
        mobilePos.value = clampMobile(p.x, p.y)
        return
      }
    }
  } catch { /* 坏数据走默认 */ }
  mobilePos.value = clampMobile(12, window.innerHeight - BTN - 72)
}
function persistMobile() {
  storageSet(MOBILE_MODE_KEY, mobileMode.value)
  if (mobilePos.value) storageSet(MOBILE_POS_KEY, JSON.stringify(mobilePos.value))
}
function setMobileMode(mode: 'float' | 'dock') {
  mobileMode.value = mode
  mobileOpen.value = false
  persistMobile()
}
function resetMobilePos() {
  storageRemove(MOBILE_POS_KEY)
  mobilePos.value = clampMobile(12, window.innerHeight - BTN - 72)
  persistMobile()
}
/** 面板翻转：按钮在下半屏面板向上开，右半屏面板右对齐 */
const mobilePanelAbove = computed(
  () => docked.value || (mobilePos.value?.y ?? 0) > window.innerHeight / 2,
)
const mobilePanelStyle = computed(() => {
  if (!isMobile.value || docked.value || !mobilePos.value) return undefined
  const avail = mobilePanelAbove.value
    ? mobilePos.value.y - 18
    : window.innerHeight - mobilePos.value.y - BTN - 18
  return { maxHeight: `${Math.max(180, Math.min(520, avail))}px` }
})
const mobilePanelRight = computed(
  () => !docked.value && (mobilePos.value?.x ?? 0) > window.innerWidth / 2,
)

let mDrag: { px: number; py: number; x: number; y: number; fromDock: boolean } | null = null
let mSuppressClick = false
function onMobileDragStart(e: PointerEvent) {
  if (!isMobile.value || e.button !== 0) return
  if (docked.value) {
    // 停靠态：按下记录，拖下超过阈值转为悬浮跟随
    mDrag = { px: e.clientX, py: e.clientY, x: e.clientX - BTN / 2, y: e.clientY - BTN / 2, fromDock: true }
  } else {
    if (!mobilePos.value) loadMobilePos()
    mDrag = { px: e.clientX, py: e.clientY, x: mobilePos.value!.x, y: mobilePos.value!.y, fromDock: false }
  }
  window.addEventListener('pointermove', onMobileDragMove, { passive: false })
  window.addEventListener('pointerup', onMobileDragEnd, { once: true })
  window.addEventListener('pointercancel', onMobileDragEnd, { once: true })
}
function onMobileDragMove(e: PointerEvent) {
  if (!mDrag) return
  const dx = e.clientX - mDrag.px
  const dy = e.clientY - mDrag.py
  if (!mobileDragging.value && Math.hypot(dx, dy) <= 8) return
  e.preventDefault()
  if (mDrag.fromDock) {
    if (dy < 20) return // 停靠态只认向下拖出
    mobileMode.value = 'float'
    mDrag.fromDock = false
    mDrag.x = e.clientX - BTN / 2
    mDrag.y = e.clientY - BTN / 2
    mDrag.px = e.clientX
    mDrag.py = e.clientY
  }
  mobileDragging.value = true
  mobileOpen.value = false
  mobilePos.value = clampMobile(mDrag.x + (e.clientX - mDrag.px), mDrag.y + (e.clientY - mDrag.py))
}
function onMobileDragEnd() {
  window.removeEventListener('pointermove', onMobileDragMove)
  if (mobileDragging.value && mobilePos.value) {
    if (mobilePos.value.y <= 56) {
      // 拖到顶部区域：停靠进顶栏
      mobileMode.value = 'dock'
    } else {
      // 贴左右边吸附
      const vw = window.innerWidth
      const x = mobilePos.value.x + BTN / 2 < vw / 2 ? 12 : vw - BTN - 12
      mobilePos.value = clampMobile(x, mobilePos.value.y)
    }
    persistMobile()
    mSuppressClick = true
    window.setTimeout(() => { mSuppressClick = false }, 50)
  }
  mobileDragging.value = false
  mDrag = null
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
const hoverSuppressed = ref(false) // 点收起后抑制 CSS 悬停展开，鼠标离开后恢复
const dragging = ref(false)
const pos = ref<{ x: number; y: number } | null>(null)

const stripHeight = computed(() => 20 + ((props.sections?.length ?? 0) + props.groups.length) * 14)
const rootStyle = computed(() => {
  if (isMobile.value) {
    if (docked.value || !mobilePos.value) return undefined
    return { left: `${mobilePos.value.x}px`, top: `${mobilePos.value.y}px` }
  }
  return pos.value ? { left: `${pos.value.x}px`, top: `${pos.value.y}px` } : undefined
})
/** 靠近右边缘时面板向左展开；靠近下边缘时向上展开 */
const flipX = computed(
  () => !!pos.value && pos.value.x + PANEL_W > window.innerWidth - EDGE,
)
const flipY = computed(() => {
  if (!pos.value) return false
  const panelH = Math.min(window.innerHeight * 0.78, 52 + ((props.sections?.length ?? 0) + props.groups.length) * 36)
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
  // 手机端开合只认 mobileOpen：触屏合成的 mouseenter/focus 不能把桌面
  // expanded 置真，否则点 ✕ 关掉 mobileOpen 后面板仍被 expanded 规则顶着显示
  if (isMobile.value) return
  window.clearTimeout(collapseTimer)
  collapseTimer = undefined
  if (expanded.value || hoverSuppressed.value) return
  expanded.value = true
  // 展开后实测面板高度，把根位置钳回视口内：避免面板向上/向下展开时
  // 锚点列表被屏幕边缘裁掉（只剩头部「目录」可见）
  void nextTick(() => {
    const panel = panelEl.value
    if (!panel || !pos.value || !expanded.value) return
    const r = panel.getBoundingClientRect()
    let { x, y } = pos.value
    if (r.bottom > window.innerHeight - EDGE) y -= r.bottom - (window.innerHeight - EDGE)
    if (r.top < EDGE) y += EDGE - r.top
    if (r.right > window.innerWidth - EDGE) x -= r.right - (window.innerWidth - EDGE)
    if (r.left < EDGE) x += EDGE - r.left
    if (x !== pos.value.x || y !== pos.value.y) pos.value = clampPos(x, y)
  })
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
  hoverSuppressed.value = true
  window.setTimeout(() => { hoverSuppressed.value = false }, 800)
  window.clearTimeout(collapseTimer)
  collapseTimer = undefined
  expanded.value = false
  mobileOpen.value = false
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
  if (mobilePos.value) mobilePos.value = clampMobile(mobilePos.value.x, mobilePos.value.y)
}
let mobileMql: MediaQueryList | null = null
function onMobileMql(e: MediaQueryListEvent) {
  isMobile.value = e.matches
  mobileOpen.value = false
}
// Esc 进共享栈：有弹窗在上层时先关弹窗，不连带收起目录
useEscapeClose(
  () => {
    collapseNow()
    mobileOpen.value = false
  },
  computed(() => expanded.value || mobileOpen.value),
)
function onDocPointerDown(e: PointerEvent) {
  // 触屏桌面（无悬停）/ 手机悬浮面板：点面板外收起
  if (rootEl.value && !rootEl.value.contains(e.target as Node)) {
    if (expanded.value) collapseNow()
    mobileOpen.value = false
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
function onGotoSection(id: DirectorySection['id']) {
  emit('gotoSection', id)
  mobileOpen.value = false
  if (window.matchMedia('(hover: none)').matches) collapseNow()
}
function onGoto(group: Group) {
  emit('goto', group)
  mobileOpen.value = false
  if (window.matchMedia('(hover: none)').matches) collapseNow()
}

onMounted(() => {
  loadPos()
  loadMobilePos()
  mobileMql = window.matchMedia('(max-width: 720px)')
  isMobile.value = mobileMql.matches
  mobileMql.addEventListener('change', onMobileMql)
  window.addEventListener('pointermove', onPointerMove, { passive: true })
  window.addEventListener('resize', onResize)
  document.addEventListener('pointerdown', onDocPointerDown)
})
onBeforeUnmount(() => {
  window.clearTimeout(collapseTimer)
  if (moveRaf) cancelAnimationFrame(moveRaf)
  window.removeEventListener('pointermove', onPointerMove)
  window.removeEventListener('resize', onResize)
  document.removeEventListener('pointerdown', onDocPointerDown)
  window.removeEventListener('pointermove', onDragMove)
  window.removeEventListener('pointermove', onMobileDragMove)
  mobileMql?.removeEventListener('change', onMobileMql)
})
</script>

<template>
  <Teleport to=".topbar-inner" :disabled="!docked">
  <nav
    ref="rootEl"
    class="group-directory"
    :class="{ 'mobile-open': mobileOpen, expanded, dragging, docked, 'mobile-dragging': mobileDragging, 'panel-above': mobilePanelAbove, 'panel-right': mobilePanelRight, 'flip-x': flipX, 'flip-y': flipY, 'hover-suppressed': hoverSuppressed }"
    @mouseleave="hoverSuppressed = false"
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
      @mouseenter="expand"
    >
      <span
        v-for="section in sections ?? []"
        :key="`s-${section.id}`"
        class="dir-dot"
        :class="{ active: section.id === activeId }"
        aria-hidden="true"
      />
      <span
        v-for="group in groups"
        :key="group.id"
        class="dir-dot"
        :class="{ active: group.id === activeId }"
        aria-hidden="true"
      />
    </button>

    <!-- 手机端悬浮钮（桌面隐藏） -->
    <button
      class="dir-toggle glass"
      :aria-expanded="mobileOpen"
      :title="docked ? '分组目录（拖下恢复悬浮）' : '分组目录（可拖动，拖到顶部固定到顶栏）'"
      aria-label="分组目录"
      @click="toggleMobile"
      @pointerdown="onMobileDragStart"
    >
      <span aria-hidden="true">{{ mobileOpen ? '✕' : '☰' }}</span>
    </button>

    <!-- 展开面板（桌面细条展开 / 手机悬浮面板） -->
    <div ref="panelEl" class="dir-panel glass" :style="mobilePanelStyle" @mouseenter="expand">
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
      <button
          v-for="section in sections ?? []"
          :key="`s-${section.id}`"
          class="dir-item"
          :class="{ active: section.id === activeId }"
          :aria-current="section.id === activeId ? 'true' : undefined"
          :title="section.name"
          @click="onGotoSection(section.id)"
        >
          <span class="dir-icon"><span aria-hidden="true">{{ section.icon }}</span></span>
          <span class="dir-name">{{ section.name }}</span>
      </button>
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
      <div class="dir-mobile-actions">
        <button v-if="!docked" @click="setMobileMode('dock')">固定到顶栏</button>
        <button v-else @click="setMobileMode('float')">悬浮显示</button>
        <button v-if="!docked" @click="resetMobilePos">重置位置</button>
      </div>
    </div>
  </nav>
  </Teleport>
</template>

<style scoped>
/* ---------- 桌面：细条 + 悬浮展开面板 ---------- */
.group-directory {
  position: fixed;
  left: 10px;
  top: 50%;
  z-index: 65;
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
  height: max-content;
  min-height: max-content;
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 6px;
  border-radius: 18px;
  border-color: var(--border-strong);
  box-shadow: var(--shadow-lg);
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
/* CSS 悬停兜底：不只依赖 JS 靠近检测，鼠标在细条/面板上必展开 */
@media (hover: hover) and (min-width: 721px) {
  .group-directory:hover:not(.hover-suppressed) .dir-panel {
    opacity: 1;
    visibility: visible;
    transform: none;
    pointer-events: auto;
  }
  .group-directory:hover:not(.hover-suppressed) .dir-strip {
    opacity: 0;
    pointer-events: none;
  }
}
@media (min-width: 721px) {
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
  flex: none;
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
.dir-mobile-actions {
  display: none;
}

/* ---------- 手机：悬浮钮可拖 / 顶栏停靠 + 目录面板 ---------- */
@media (max-width: 720px) {
  .group-directory {
    position: fixed;
    left: 12px;
    top: auto;
    width: 46px;
    height: 46px;
    z-index: 56;
  }
  .group-directory.mobile-dragging {
    z-index: 80;
  }
  .group-directory.mobile-dragging .dir-toggle {
    transform: scale(1.08);
    box-shadow: 0 10px 28px rgba(0, 0, 0, 0.28);
  }
  /* 停靠顶栏：Teleport 进 .topbar-inner 第一行（grid-area 由 TopBar 布局） */
  .group-directory.docked {
    position: relative;
    left: auto;
    top: auto;
    width: 40px;
    height: 44px;
    grid-area: dir;
    align-self: center;
    z-index: 61;
  }
  .dir-strip,
  .dir-head {
    display: none;
  }
  .dir-toggle {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 46px;
    height: 46px;
    border-radius: 50%;
    font-size: 18px;
    color: var(--text-2);
    cursor: pointer;
    box-shadow: 0 6px 20px rgba(0, 0, 0, 0.18);
    touch-action: none;
    user-select: none;
    -webkit-user-select: none;
    -webkit-tap-highlight-color: transparent;
    transition: transform 0.15s ease, box-shadow 0.15s ease;
  }
  .group-directory.docked .dir-toggle {
    width: 40px;
    height: 44px;
    border-radius: 12px;
    box-shadow: none;
  }
  .dir-toggle:active {
    color: var(--accent);
  }
  .dir-panel {
    position: absolute;
    left: 0;
    top: calc(100% + 10px);
    bottom: auto;
    width: min(230px, calc(100vw - 24px));
    max-height: min(62vh, 520px);
    padding: 6px;
    border-radius: 18px;
    transform-origin: left top;
    box-shadow: 0 12px 36px rgba(0, 0, 0, 0.22);
  }
  .group-directory.panel-above .dir-panel {
    top: auto;
    bottom: calc(100% + 10px);
    transform-origin: left bottom;
  }
  .group-directory.panel-right .dir-panel {
    left: auto;
    right: 0;
    transform-origin: right top;
  }
  .group-directory.panel-above.panel-right .dir-panel {
    transform-origin: right bottom;
  }
  .group-directory.docked .dir-panel {
    top: calc(100% + 8px);
    bottom: auto;
    left: 0;
    right: auto;
    max-height: min(70dvh, 560px);
  }
  /* 手机面板可见性只认 mobile-open：点 ✕ 后按钮仍有焦点，
     focus-within/expanded 等桌面规则不得把面板顶回来 */
  .group-directory:not(.mobile-open) .dir-panel {
    opacity: 0;
    visibility: hidden;
    pointer-events: none;
  }
  .group-directory.mobile-open .dir-panel {
    opacity: 1;
    visibility: visible;
    transform: none;
    pointer-events: auto;
  }
  .dir-item {
    height: 44px;
    padding: 0 12px;
    font-size: 14px;
  }
  .dir-mobile-actions {
    display: flex;
    gap: 6px;
    padding: 6px 4px 2px;
    border-top: 1px solid var(--border);
    margin-top: 4px;
  }
  .dir-mobile-actions button {
    flex: 1;
    height: 38px;
    border: none;
    border-radius: 10px;
    background: var(--chip-bg);
    color: var(--text-2);
    font-size: 13px;
    font-weight: 600;
    cursor: pointer;
  }
  .dir-mobile-actions button:active {
    color: var(--accent);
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
