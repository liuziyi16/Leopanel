<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import type { Card, CardHealth } from '../types'
import type { ContainerInfo } from '../widget-api'
import { nameHue, normalizeUrl } from '../utils'

const props = withDefaults(
  defineProps<{
    card: Card
    editMode: boolean
    draggable: boolean
    dragging: boolean
    dropBefore: boolean
    dropAfter: boolean
    /** 绑定容器时 HomeView 按 containerName 匹配到的容器；未绑定/未找到为 null */
    container?: ContainerInfo | null
    /** 已绑定但容器列表里找不到（或 docker 不可用） */
    containerMissing?: boolean
    /** 编辑器里的效果预览：禁用菜单/长按 */
    preview?: boolean
    /** 非容器卡片的健康探测结果；null/未传 = 不显示健康点 */
    health?: CardHealth | null
  }>(),
  { container: null, containerMissing: false, preview: false, health: null },
)

const emit = defineEmits<{
  click: [card: Card]
  /** 右键菜单指定地址打开：lan / wan / custom */
  'open-url': [card: Card, target: 'default' | 'lan' | 'wan' | 'custom']
  /** 右键菜单「在小窗口打开」（默认地址） */
  'open-window': [card: Card]
  duplicate: [card: Card]
  /** 右键菜单「复制链接」（当前网络模式的地址） */
  'copy-link': [card: Card]
  move: [card: Card, dir: -1 | 1]
  edit: [card: Card]
  remove: [card: Card]
  dragstart: [card: Card, e: DragEvent]
  dragover: [card: Card, e: DragEvent]
  drop: [card: Card, e: DragEvent]
  dragend: []
}>()

const size = computed(() => props.card.size || '1x2')
const bound = computed(() => !!props.card.containerName?.trim())
const initial = computed(() => (props.card.name.trim()[0] ?? '?').toUpperCase())

/**
 * 图标优先级（结合 iconStyle）：
 * - text：icon 是 emoji/文字，直接显示
 * - image：icon 是图像地址，失败回落首字母
 * - online / ''（历史卡片）：icon 里的站点图标地址 > 自动抓取 favicon > emoji > 首字母
 */
const iconFailed = ref(false)
watch(
  () => [props.card.icon, props.card.iconStyle, props.card.lanUrl, props.card.wanUrl, props.card.customUrl],
  () => (iconFailed.value = false),
)
const iconIsUrl = computed(() => {
  const icon = props.card.icon.trim()
  return icon.startsWith('/') || /^https?:\/\//i.test(icon)
})
const storedIconUrl = computed(() =>
  props.card.iconStyle !== 'text' && iconIsUrl.value ? props.card.icon.trim() : '',
)
const autoIconUrl = computed(() => {
  if (props.card.iconStyle === 'text' || props.card.iconStyle === 'image') return ''
  if (props.card.icon.trim()) return ''
  const target = normalizeUrl(props.card.lanUrl || props.card.wanUrl || props.card.customUrl)
  return target ? `/api/site-icon?url=${encodeURIComponent(target)}` : ''
})
const iconUrl = computed(() => storedIconUrl.value || autoIconUrl.value)
const showIconImage = computed(() => !!iconUrl.value && !iconFailed.value)
const showIconText = computed(
  () => !showIconImage.value && !!props.card.icon.trim() && !iconIsUrl.value,
)
const tileStyle = computed(() => ({
  background: `linear-gradient(135deg, hsl(${nameHue(props.card.name)} 62% 52%), hsl(${(nameHue(props.card.name) + 36) % 360} 62% 42%))`,
}))

/* ---------- 容器指标 ---------- */
const containerState = computed(() => props.container?.state ?? '')
const isRunning = computed(() => containerState.value === 'running')
const isTransitional = computed(() =>
  ['restarting', 'paused'].includes(containerState.value),
)
const dotClass = computed(() => {
  if (!bound.value) return ''
  if (isRunning.value) return 'running'
  if (isTransitional.value) return 'transitional'
  return 'stopped'
})
const statusText = computed(() => {
  if (!bound.value) return ''
  if (props.containerMissing) return '未找到容器'
  if (!props.container) return '加载中'
  switch (containerState.value) {
    case 'running':
      return '运行中'
    case 'restarting':
      return '重启中'
    case 'paused':
      return '已暂停'
    case 'created':
      return '未启动'
    default:
      return '已停止'
  }
})
/* ---------- 健康状态点（非容器卡；绑定容器时用上面的容器点，不叠加） ---------- */
const showHealthDot = computed(
  () =>
    !bound.value &&
    !props.card.healthCheckOff &&
    !!props.health &&
    !!(props.card.lanUrl.trim() || props.card.wanUrl.trim() || props.card.customUrl?.trim()),
)
const healthDotClass = computed(() => {
  switch (props.health?.status) {
    case 'ok':
      return 'health-ok'
    case 'down':
      return 'health-down'
    default:
      return 'health-unknown'
  }
})
const healthTitle = computed(() => {
  const h = props.health
  if (!h || h.status === 'unknown' || !h.checkedAt) return '健康状态检测中…'
  const at = new Date(h.checkedAt)
  const time = Number.isNaN(at.getTime())
    ? ''
    : at.toLocaleTimeString('zh-CN', { hour12: false })
  if (h.status === 'ok') {
    const code = h.statusCode ? ` · HTTP ${h.statusCode}` : ''
    return `在线 · ${h.responseMs ?? '—'}ms${code}${time ? ` · ${time} 检查` : ''}`
  }
  return `无法访问${h.statusCode ? ` · HTTP ${h.statusCode}` : ''}${time ? ` · ${time} 检查` : ''}`
})

/** 有指标可看（运行中，或暂停/重启但后端给了数据） */
const showMetrics = computed(
  () =>
    bound.value &&
    !!props.container &&
    (isRunning.value || props.container.cpuPercent !== null),
)
const showStopped = computed(
  () => bound.value && !!props.container && !showMetrics.value,
)

function fmtPercent(v: number | null | undefined): string {
  if (v === null || v === undefined || Number.isNaN(v)) return '—'
  return `${Math.round(v * 10) / 10}%`.replace(/\.0%$/, '%')
}
function fmtBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = bytes
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  const text = v >= 100 ? String(Math.round(v)) : (Math.round(v * 10) / 10).toString()
  return `${text} ${units[i]}`
}
const cpuText = computed(() => fmtPercent(props.container?.cpuPercent))
const cpuBarWidth = computed(() =>
  Math.min(100, Math.max(0, props.container?.cpuPercent ?? 0)),
)
const ramText = computed(() =>
  props.container ? fmtBytes(props.container.memoryUsageBytes) : '—',
)
const ramBarWidth = computed(() =>
  Math.min(100, Math.max(0, props.container?.memoryPercent ?? 0)),
)

/* ---------- 右键 / 长按菜单 ---------- */
interface MenuItem {
  key: string
  label: string
  danger?: boolean
  dividerBefore?: boolean
  action: () => void
}
const menu = ref<{ x: number; y: number } | null>(null)
const menuItems = computed<MenuItem[]>(() => {
  const c = props.card
  const items: MenuItem[] = [
    { key: 'open', label: '打开', action: () => emit('open-url', c, 'default') },
    { key: 'window', label: '在小窗口打开', action: () => emit('open-window', c) },
  ]
  if (c.lanUrl.trim())
    items.push({ key: 'lan', label: '打开内网地址', action: () => emit('open-url', c, 'lan') })
  if (c.wanUrl.trim())
    items.push({ key: 'wan', label: '打开外网地址', action: () => emit('open-url', c, 'wan') })
  if (c.customUrl?.trim())
    items.push({
      key: 'custom',
      label: '打开自定义地址',
      action: () => emit('open-url', c, 'custom'),
    })
  if (c.lanUrl.trim() || c.wanUrl.trim() || c.customUrl?.trim())
    items.push({
      key: 'copy-link',
      label: '复制链接',
      dividerBefore: true,
      action: () => emit('copy-link', c),
    })
  items.push({
    key: 'duplicate',
    label: '复制卡片',
    dividerBefore: !(c.lanUrl.trim() || c.wanUrl.trim() || c.customUrl?.trim()),
    action: () => emit('duplicate', c),
  })
  items.push({ key: 'edit', label: '编辑', action: () => emit('edit', c) })
  items.push({ key: 'remove', label: '删除', danger: true, action: () => emit('remove', c) })
  return items
})

const MENU_WIDTH = 188
function openMenu(clientX: number, clientY: number) {
  const estHeight = menuItems.value.length * 38 + 18
  menu.value = {
    x: Math.max(8, Math.min(clientX, window.innerWidth - MENU_WIDTH - 8)),
    y: Math.max(8, Math.min(clientY, window.innerHeight - estHeight - 8)),
  }
}
function closeMenu() {
  menu.value = null
}
function onMenuItem(item: MenuItem) {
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
watch(menu, (m) => {
  if (m) {
    document.addEventListener('pointerdown', onDocPointerDown, true)
    document.addEventListener('keydown', onDocKey, true)
    window.addEventListener('scroll', onDocScroll, true)
    window.addEventListener('resize', closeMenu)
  } else {
    document.removeEventListener('pointerdown', onDocPointerDown, true)
    document.removeEventListener('keydown', onDocKey, true)
    window.removeEventListener('scroll', onDocScroll, true)
    window.removeEventListener('resize', closeMenu)
  }
})
onUnmounted(() => {
  menu.value = null
  cancelLongPress()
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
  if (props.preview || e.pointerType !== 'touch') return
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
  if (props.preview) return
  e.preventDefault()
  // 触屏长按已开菜单时，浏览器还会补一个 contextmenu，别重复定位
  if (Date.now() - lastLongPressAt < 700) return
  openMenu(e.clientX, e.clientY)
}
function onClick() {
  if (suppressClick) {
    suppressClick = false
    return
  }
  if (props.preview) return
  emit('click', props.card)
}
</script>

<template>
  <div
    class="nav-card glass"
    :class="[
      `size-${size.replace('x', '-')}`,
      {
        editing: editMode,
        dragging,
        bound,
        'drop-before': dropBefore,
        'drop-after': dropAfter,
      },
    ]"
    :draggable="draggable"
    :title="editMode ? '拖拽排序，点击编辑' : card.note || card.name"
    @click="onClick"
    @contextmenu="onContextMenu"
    @pointerdown="onPointerDown"
    @pointermove="onPointerMove"
    @pointerup="onPointerUp"
    @pointercancel="onPointerUp"
    @dragstart="emit('dragstart', card, $event)"
    @dragover="emit('dragover', card, $event)"
    @drop="emit('drop', card, $event)"
    @dragend="emit('dragend')"
  >
    <span
      v-if="bound"
      class="status-dot"
      :class="dotClass"
      :title="statusText"
      aria-hidden="true"
    />
    <span
      v-else-if="showHealthDot"
      class="status-dot"
      :class="healthDotClass"
      :title="healthTitle"
      role="img"
      :aria-label="healthTitle"
    />

    <!-- 1x1：图标 + 名称（绑定时带迷你 CPU） -->
    <template v-if="size === '1x1'">
      <div v-if="showIconImage" class="icon-tile image">
        <img :src="iconUrl" alt="" loading="lazy" @error="iconFailed = true" />
      </div>
      <div v-else-if="showIconText" class="icon-tile emoji" :class="{ long: card.icon.trim().length > 2 }">
        {{ card.icon }}
      </div>
      <div v-else class="icon-tile letter" :style="tileStyle">{{ initial }}</div>
      <div class="card-name center">{{ card.name }}</div>
      <div v-if="bound" class="mini-cpu">
        <template v-if="showMetrics">CPU {{ cpuText }}</template>
        <template v-else>{{ statusText }}</template>
      </div>
    </template>

    <!-- 1x2 / 2x2 -->
    <template v-else>
      <div class="card-main">
        <div class="icon-col">
          <div v-if="showIconImage" class="icon-tile image">
            <img :src="iconUrl" alt="" loading="lazy" @error="iconFailed = true" />
          </div>
          <div v-else-if="showIconText" class="icon-tile emoji" :class="{ long: card.icon.trim().length > 2 }">
            {{ card.icon }}
          </div>
          <div v-else class="icon-tile letter" :style="tileStyle">{{ initial }}</div>
          <!-- 绑定容器时名称放图标下方（图 DockerAPP 式），右侧整块给指标 -->
          <div v-if="bound && size === '1x2'" class="card-name under-icon">{{ card.name }}</div>
        </div>

        <div v-if="!bound" class="card-text">
          <div class="card-name">{{ card.name }}</div>
          <div v-if="card.note" class="card-note" :class="{ wrap: size === '2x2' }">
            {{ card.note }}
          </div>
        </div>

        <div v-else class="card-body">
          <template v-if="size === '2x2'">
            <div class="card-name">{{ card.name }}</div>
            <div v-if="card.note" class="card-note wrap">{{ card.note }}</div>
          </template>
          <div v-if="showMetrics" class="metrics">
            <div class="metric">
              <span class="metric-label">CPU: {{ cpuText }}</span>
              <span class="metric-bar"><i :style="{ width: `${cpuBarWidth}%` }" /></span>
            </div>
            <div class="metric">
              <span class="metric-label">RAM: {{ ramText }}</span>
              <span class="metric-bar"><i :style="{ width: `${ramBarWidth}%` }" /></span>
            </div>
          </div>
          <div v-else-if="showStopped" class="container-state">已停止</div>
          <div v-else-if="containerMissing" class="container-state faint-state">未找到容器 · 离线</div>
          <div v-else class="container-state faint-state">容器状态加载中…</div>
          <div v-if="size === '2x2'" class="status-line">
            <span class="status-dot inline" :class="dotClass" aria-hidden="true" />
            {{ statusText }}<span v-if="card.containerName" class="status-container"> · {{ card.containerName }}</span>
          </div>
        </div>
      </div>
    </template>

    <div v-if="editMode" class="card-actions" @click.stop>
      <button class="icon-btn" title="上移" aria-label="上移" @click="emit('move', card, -1)">↑</button>
      <button class="icon-btn" title="下移" aria-label="下移" @click="emit('move', card, 1)">↓</button>
      <button class="icon-btn" title="编辑" @click="emit('edit', card)">✎</button>
      <button class="icon-btn danger" title="删除" @click="emit('remove', card)">✕</button>
    </div>

    <Teleport to="body">
      <div
        v-if="menu"
        class="card-context-menu"
        role="menu"
        :style="{ left: `${menu.x}px`, top: `${menu.y}px`, width: `${MENU_WIDTH}px` }"
        @contextmenu.prevent
      >
        <template v-for="item in menuItems" :key="item.key">
          <div v-if="item.dividerBefore" class="menu-divider" />
          <button
            class="menu-item"
            :class="{ danger: item.danger }"
            role="menuitem"
            @click="onMenuItem(item)"
          >
            {{ item.label }}
          </button>
        </template>
      </div>
    </Teleport>
  </div>
</template>

<style scoped>
.nav-card {
  position: relative;
  height: 100%;
  min-width: 0;
  padding: 13px 15px;
  cursor: pointer;
  transition: transform 0.15s ease, background 0.15s ease, opacity 0.15s ease;
  user-select: none;
  -webkit-touch-callout: none;
  overflow: hidden;
}
.nav-card:hover {
  background: var(--surface-hover);
  transform: translateY(-2px);
}
.nav-card.editing {
  cursor: grab;
}
.nav-card.editing:hover {
  transform: none;
}
.nav-card.dragging {
  opacity: 0.35;
}
.nav-card.drop-before::before,
.nav-card.drop-after::after {
  content: '';
  position: absolute;
  top: 8px;
  bottom: 8px;
  width: 3px;
  border-radius: 3px;
  background: var(--accent);
  z-index: 2;
}
.nav-card.drop-before::before {
  left: 2px;
}
.nav-card.drop-after::after {
  right: 2px;
}

/* 网格跨度（HomeView .card-grid 提供单元列/行） */
.nav-card.size-1-1 {
  grid-column: span 1;
  grid-row: span 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 4px;
  padding: 8px 6px;
  text-align: center;
}
.nav-card.size-1-1.bound {
  gap: 2px;
}
.nav-card.size-1-1.bound .icon-tile {
  width: 30px;
  height: 30px;
  border-radius: 9px;
}
.nav-card.bound.size-1-2 {
  padding-top: 8px;
  padding-bottom: 8px;
}
.nav-card.bound.size-1-2 .icon-tile {
  width: 40px;
  height: 40px;
}
.nav-card.size-1-2 {
  grid-column: span 2;
  grid-row: span 1;
}
.nav-card.size-2-2 {
  grid-column: span 2;
  grid-row: span 2;
}

.card-main {
  display: flex;
  align-items: center;
  gap: 13px;
  height: 100%;
  min-width: 0;
}
.size-2-2 .card-main {
  align-items: flex-start;
  padding-top: 2px;
}
.icon-col {
  flex: none;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
  min-width: 0;
}
.icon-tile {
  flex: none;
  width: 44px;
  height: 44px;
  border-radius: 12px;
  display: flex;
  align-items: center;
  justify-content: center;
}
.icon-tile.image {
  background: var(--chip-bg);
  overflow: hidden;
}
.icon-tile.image img {
  width: 100%;
  height: 100%;
  object-fit: contain;
  padding: 5px;
}
.icon-tile.emoji {
  font-size: 26px;
  background: var(--chip-bg);
  overflow: hidden;
  white-space: nowrap;
}
.icon-tile.emoji.long {
  font-size: 15px;
  font-weight: 650;
}
.icon-tile.letter {
  color: #fff;
  font-size: 19px;
  font-weight: 700;
}
.size-1-1 .icon-tile {
  width: 38px;
  height: 38px;
  border-radius: 11px;
}
.size-1-1 .icon-tile.emoji {
  font-size: 22px;
}
.size-2-2 .icon-tile {
  width: 52px;
  height: 52px;
  border-radius: 14px;
}

.card-text,
.card-body {
  min-width: 0;
  flex: 1;
}
.card-body {
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 5px;
}
.size-2-2 .card-body {
  justify-content: flex-start;
  gap: 7px;
  padding-top: 2px;
}
.card-name {
  font-weight: 600;
  font-size: 15px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.card-name.center {
  max-width: 100%;
  font-size: 13px;
  line-height: 1.25;
}
.card-name.under-icon {
  max-width: 68px;
  font-size: 11.5px;
  font-weight: 600;
  line-height: 1.2;
  text-align: center;
}
.card-note {
  color: var(--text-3);
  font-size: 12.5px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  margin-top: 1px;
}
.card-note.wrap {
  white-space: normal;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
}

/* 容器指标 */
.status-dot {
  position: absolute;
  top: 9px;
  right: 9px;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--text-3);
  z-index: 1;
}
.status-dot.running {
  background: var(--green);
  box-shadow: 0 0 0 3px rgba(22, 163, 74, 0.18);
}
.status-dot.transitional {
  background: var(--amber);
  box-shadow: 0 0 0 3px rgba(217, 119, 6, 0.18);
}
.status-dot.stopped {
  background: var(--text-3);
  opacity: 0.65;
}
.status-dot.health-ok {
  background: var(--green);
  box-shadow: 0 0 0 3px rgba(22, 163, 74, 0.18);
}
.status-dot.health-down {
  background: var(--red);
  box-shadow: 0 0 0 3px rgba(220, 38, 38, 0.18);
}
.status-dot.health-unknown {
  background: var(--text-3);
  opacity: 0.55;
}
.status-dot.inline {
  position: static;
  display: inline-block;
  vertical-align: 1px;
}
.metrics {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}
.metric {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}
.metric-label {
  font-size: 11.5px;
  line-height: 1.25;
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.metric-bar {
  display: block;
  height: 4px;
  border-radius: 999px;
  background: var(--chip-bg);
  overflow: hidden;
}
.metric-bar i {
  display: block;
  height: 100%;
  border-radius: 999px;
  background: var(--accent);
  transition: width 0.5s ease;
}
.container-state {
  font-size: 13px;
  color: var(--text-2);
}
.container-state.faint-state {
  color: var(--text-3);
  font-size: 12.5px;
}
.mini-cpu {
  font-size: 10.5px;
  line-height: 1.2;
  color: var(--text-3);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
}
.status-line {
  font-size: 12.5px;
  color: var(--text-2);
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}
.status-container {
  color: var(--text-3);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.card-actions {
  position: absolute;
  top: 6px;
  right: 6px;
  display: flex;
  gap: 2px;
  z-index: 3;
}
.size-1-1 .card-actions {
  flex-wrap: wrap;
  justify-content: flex-end;
  width: 54px;
}
.card-actions .icon-btn {
  width: 24px;
  height: 24px;
  font-size: 12.5px;
  background: var(--surface-solid);
  border: 1px solid var(--border);
}

/* 右键 / 长按菜单（Teleport 到 body，玻璃质感） */
.card-context-menu {
  position: fixed;
  z-index: 300;
  padding: 5px;
  border-radius: 12px;
  background: var(--surface);
  border: 1px solid var(--border-strong);
  box-shadow: var(--shadow-lg);
  backdrop-filter: blur(18px) saturate(1.5);
  -webkit-backdrop-filter: blur(18px) saturate(1.5);
  animation: menu-in 0.12s ease;
}
@keyframes menu-in {
  from {
    opacity: 0;
    transform: translateY(3px) scale(0.98);
  }
  to {
    opacity: 1;
    transform: none;
  }
}
.menu-item {
  display: block;
  width: 100%;
  text-align: left;
  border: none;
  background: transparent;
  color: var(--text);
  font-size: 13.5px;
  padding: 8px 11px;
  border-radius: 8px;
  white-space: nowrap;
}
.menu-item:hover {
  background: var(--chip-bg);
}
.menu-item.danger {
  color: var(--red);
}
.menu-divider {
  height: 1px;
  background: var(--border);
  margin: 5px 6px;
}

@media (hover: none) {
  .nav-card:hover {
    transform: none;
  }
}
@media (max-width: 720px) {
  .nav-card {
    padding: 12px 13px;
  }
  /* 移动端网格为 2 单元列：1x1 占 1 列（两张一行），1x2/2x2 占满整行 */
  .nav-card.size-1-2,
  .nav-card.size-2-2 {
    grid-column: span 2;
  }
  .card-main {
    gap: 11px;
  }
  .icon-tile {
    width: 40px;
    height: 40px;
    border-radius: 11px;
  }
  .icon-tile.emoji {
    font-size: 23px;
  }
  .size-2-2 .icon-tile {
    width: 46px;
    height: 46px;
  }
  .card-name {
    font-size: 14.5px;
  }
  .card-name.center {
    font-size: 13px;
  }
  /* 编辑模式操作按钮移到卡片底部一排，触控目标 40px，不挤卡片名 */
  .nav-card.editing {
    padding-bottom: 54px;
  }
  .card-actions {
    top: auto;
    bottom: 7px;
    right: 7px;
    gap: 6px;
  }
  .card-actions .icon-btn {
    width: 40px;
    height: 40px;
    font-size: 15px;
    border-radius: 10px;
  }
  .size-1-1 .card-actions {
    flex-wrap: nowrap;
    width: auto;
    right: 4px;
    gap: 4px;
  }
  .size-1-1 .card-actions .icon-btn {
    width: 34px;
    height: 34px;
  }
  .menu-item {
    padding: 11px;
    font-size: 14px;
  }
}
</style>
