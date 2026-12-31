<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useCardMenu } from '../composables/useCardMenu'
import type { Card, CardHealth } from '../types'
import CardContextMenu from './CardContextMenu.vue'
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
    /** 容器数据为快照/后端 stale（更新中）：变淡 + 空心点，不冒充实时 */
    containerStale?: boolean
    /** 健康点为快照首绘（更新中） */
    healthStale?: boolean
  }>(),
  {
    container: null,
    containerMissing: false,
    preview: false,
    health: null,
    containerStale: false,
    healthStale: false,
  },
)

const emit = defineEmits<{
  click: [card: Card]
  /** 右键菜单指定地址打开：lan / wan / custom */
  'open-url': [card: Card, target: string]
  /** 右键菜单「在小窗口打开」（默认地址） */
  'open-window': [card: Card]
  duplicate: [card: Card]
  /** 右键菜单「复制链接」（当前网络模式的地址） */
  'copy-link': [card: Card, url: string]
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
  () => [props.card.icon, props.card.iconStyle, props.card.lanUrl, props.card.wanUrl, props.card.customUrl, ...(props.card.otherUrls ?? []), ...(props.card.labelUrls ?? [])],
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
  const target = normalizeUrl(props.card.lanUrl || props.card.labelUrls?.[0] || props.card.otherUrls?.[0] || props.card.wanUrl || props.card.customUrl)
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
  const base = (() => {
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
  })()
  return props.containerStale ? `${base} · 上次状态，更新中` : base
})
/* ---------- 健康状态点（非容器卡；绑定容器时用上面的容器点，不叠加） ---------- */
const showHealthDot = computed(
  () =>
    !bound.value &&
    !props.card.healthCheckOff &&
    !!props.health &&
    !!(props.card.lanUrl.trim() || props.card.otherUrls?.length || props.card.labelUrls?.length || props.card.wanUrl.trim() || props.card.customUrl?.trim()),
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
  const suffix = props.healthStale ? ' · 上次状态，更新中' : ''
  if (h.status === 'ok') {
    const code = h.statusCode ? ` · HTTP ${h.statusCode}` : ''
    return `在线 · ${h.responseMs ?? '—'}ms${code}${time ? ` · ${time} 检查` : ''}${suffix}`
  }
  return `无法访问${h.statusCode ? ` · HTTP ${h.statusCode}` : ''}${time ? ` · ${time} 检查` : ''}${suffix}`
})

/** 悬浮提示全文（FloatingTip 渲染到 body，不受卡片裁剪）：状态 + 备注 */
const floatTip = computed(() => {
  const status = bound.value ? statusText.value : showHealthDot.value ? healthTitle.value : ''
  return [status, props.card.note?.trim()].filter(Boolean).join(' · ')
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

/* ---------- 右键 / 长按菜单（与紧凑书签 chip 共用 useCardMenu） ---------- */
const {
  menu,
  menuItems,
  onMenuItem,
  onContextMenu,
  onPointerDown,
  onPointerMove,
  onPointerUp,
  consumeSuppressClick,
} = useCardMenu(
  () => props.card,
  {
    openUrl: (c, target) => emit('open-url', c, target),
    openWindow: (c) => emit('open-window', c),
    duplicate: (c) => emit('duplicate', c),
    copyLink: (c, target) => emit('copy-link', c, target),
    edit: (c) => emit('edit', c),
    remove: (c) => emit('remove', c),
  },
  () => props.preview,
)

function onClick() {
  if (consumeSuppressClick()) return
  if (props.preview) return
  emit('click', props.card)
}
</script>

<template>
  <div
    class="nav-card glass dyn-status-host"
    :class="[
      `size-${size.replace('x', '-')}`,
      {
        editing: editMode,
        dragging,
        bound,
        preview,
        'drop-before': dropBefore,
        'drop-after': dropAfter,
      },
    ]"
    :draggable="draggable"
    :data-float-tip="floatTip || undefined"
    :title="editMode ? '拖拽排序，点击编辑' : undefined"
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
    <!-- 状态点：悬停信息走 FloatingTip 全局浮层（data-float-tip 全文），不挂 title 防重复 -->
    <span
      v-if="bound && size !== '2x2'"
      class="status-dot dyn-status"
      :class="[dotClass, { stale: containerStale && !!container }]"
      :data-status="statusText"
      aria-hidden="true"
    />
    <span
      v-else-if="showHealthDot"
      class="status-dot dyn-status"
      :class="[healthDotClass, { stale: healthStale }]"
      :data-status="healthTitle"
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
      <div v-if="bound" class="mini-cpu" :class="{ stale: containerStale }">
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
          <div v-if="showMetrics" class="metrics" :class="{ stale: containerStale }">
            <div class="metric">
              <span class="metric-label">CPU: {{ cpuText }}</span>
              <span class="metric-bar"><i :style="{ width: `${cpuBarWidth}%` }" /></span>
            </div>
            <div class="metric">
              <span class="metric-label">RAM: {{ ramText }}</span>
              <span class="metric-bar"><i :style="{ width: `${ramBarWidth}%` }" /></span>
            </div>
          </div>
          <template v-else-if="size !== '2x2'">
            <div v-if="showStopped" class="container-state" :class="{ stale: containerStale }">已停止<template v-if="containerStale"> · 更新中</template></div>
            <div v-else-if="containerMissing" class="container-state faint-state">未找到容器 · 离线</div>
            <div v-else class="container-state faint-state">容器状态加载中…</div>
          </template>
          <div v-if="size === '2x2'" class="status-line">
            <span class="status-dot inline" :class="[dotClass, { stale: containerStale }]" aria-hidden="true" />
            {{ statusText }}<span v-if="card.containerName && card.containerName !== card.name" class="status-container"> · {{ card.containerName }}</span>
          </div>
        </div>
      </div>
    </template>

    <div v-if="editMode" class="card-actions" @click.stop>
      <button class="icon-btn dyn-btn" style="--dyn-w: 2.2em" aria-label="上移" @click="emit('move', card, -1)"><span aria-hidden="true">↑</span><span class="dyn-label" aria-hidden="true">上移</span></button>
      <button class="icon-btn dyn-btn" style="--dyn-w: 2.2em" aria-label="下移" @click="emit('move', card, 1)"><span aria-hidden="true">↓</span><span class="dyn-label" aria-hidden="true">下移</span></button>
      <button class="icon-btn dyn-btn" style="--dyn-w: 2.2em" aria-label="编辑" @click="emit('edit', card)"><span aria-hidden="true">✎</span><span class="dyn-label" aria-hidden="true">编辑</span></button>
      <button class="icon-btn danger dyn-btn" style="--dyn-w: 2.2em" aria-label="删除" @click="emit('remove', card)"><span aria-hidden="true">✕</span><span class="dyn-label" aria-hidden="true">删除</span></button>
    </div>

    <CardContextMenu :menu="menu" :items="menuItems" @select="onMenuItem" />
  </div>
</template>

<style scoped>
.nav-card {
  position: relative;
  height: 100%;
  min-width: 0;
  padding: var(--density-card-pad-y) var(--density-card-pad-x);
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
/* stale（快照首绘/后端旧数据）：空心环 + 变淡，桌面移动都看得出
   是上次状态而非实时；新鲜数据到达后类移除、恢复实心。 */
.status-dot.stale {
  background: transparent;
  opacity: 0.75;
  box-shadow: inset 0 0 0 2px var(--text-3);
}
.status-dot.running.stale {
  box-shadow: inset 0 0 0 2px var(--green);
}
.status-dot.transitional.stale {
  box-shadow: inset 0 0 0 2px var(--amber);
}
.status-dot.health-ok.stale {
  box-shadow: inset 0 0 0 2px var(--green);
}
.status-dot.health-down.stale {
  box-shadow: inset 0 0 0 2px var(--red);
}
.metrics.stale,
.mini-cpu.stale,
.container-state.stale {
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
  width: auto;
  min-width: 24px;
  height: 24px;
  padding: 0 5px;
  font-size: 12.5px;
  background: var(--surface-solid);
  border: 1px solid var(--border);
}
/* 编辑条是右上角覆盖层，标签展开向左生长覆盖卡面，不推挤网格；
   1x1 卡太窄（操作区 2x2 排布），标签不展开、只保留图标；
   编辑模式下操作条盖住状态点，悬浮提示同步抑制（FloatingTip） */
.size-1-1 .card-actions .dyn-label {
  display: none;
}

:root[data-density='loose'] .card-name {
  font-size: 16px;
}
:root[data-density='compact'] .card-name {
  font-size: 14px;
}
:root[data-density='compact'] .card-name.center {
  font-size: 12.5px;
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
  /* 移动端网格为 2 单元列：1x1/1x2 占 1 列（两张一行，含绑定容器的
     CPU/RAM 卡），2x2 内容多（名称+备注+指标+状态行）保留占满整行。
     编辑器预览 stage 自带列宽，不参与半宽排布 */
  .nav-card.size-1-2:not(.preview) {
    grid-column: span 1;
  }
  .nav-card.size-2-2 {
    grid-column: span 2;
  }
  /* 半宽 1x2（360 屏卡宽约 160px）：内边距收紧给内容让宽 */
  .nav-card.size-1-2:not(.preview) {
    padding: 10px 11px;
  }
  /* 普通 1x2：图标略缩，名称/备注在剩余约 90px 内省略号截断 */
  .nav-card.size-1-2:not(.bound):not(.preview) .card-main {
    gap: 9px;
  }
  .nav-card.size-1-2:not(.bound):not(.preview) .icon-tile {
    width: 36px;
    height: 36px;
    border-radius: 10px;
  }
  .nav-card.size-1-2:not(.bound):not(.preview) .card-note {
    font-size: 12px;
  }
  /* 绑定容器 1x2 半宽：横排（图标列+指标）指标只剩约 60px 必截断，
     改竖排——图标+名称一行，CPU/RAM 整宽在下，数值完整显示 */
  .nav-card.bound.size-1-2:not(.preview) .card-main {
    flex-direction: column;
    align-items: stretch;
    justify-content: center;
    gap: 8px;
  }
  .nav-card.bound.size-1-2:not(.preview) .icon-col {
    flex-direction: row;
    align-items: center;
    gap: 8px;
    /* 右上角状态点留位，名称不被压住 */
    padding-right: 12px;
  }
  .nav-card.bound.size-1-2:not(.preview) .icon-tile {
    width: 34px;
    height: 34px;
    border-radius: 10px;
  }
  .nav-card.bound.size-1-2:not(.preview) .card-name.under-icon {
    flex: 1;
    max-width: none;
    font-size: 13.5px;
    text-align: left;
  }
  .nav-card.bound.size-1-2:not(.preview) .metrics {
    gap: 5px;
  }
  .nav-card.bound.size-1-2:not(.preview) .metric-label {
    /* 数值不截断：半宽整行约 138px，CPU: 100% / RAM: 1023 MB 均放得下 */
    overflow: visible;
    text-overflow: clip;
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
  /* 次级文字原 10.5-12.5px 在手机上偏小，统一抬到 >=12px */
  .card-note {
    font-size: 13px;
  }
  .metric-label,
  .mini-cpu,
  .card-name.under-icon {
    font-size: 12px;
  }
  .card-name.under-icon {
    max-width: 76px;
  }
  .status-line {
    overflow: hidden;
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
  /* 1x1/半宽 1x2 卡宽约 160px（360 屏），4x40px 一行放不下：
     改 2x2 网格，卡片底部预留相应高度 */
  .nav-card.size-1-1.editing,
  .nav-card.size-1-2:not(.preview).editing {
    padding-bottom: 100px;
  }
  .size-1-1 .card-actions,
  .size-1-2:not(.preview) .card-actions {
    display: grid;
    grid-template-columns: repeat(2, 40px);
    width: auto;
    right: 7px;
    gap: 6px;
  }
  .size-1-1 .card-actions .icon-btn,
  .size-1-2:not(.preview) .card-actions .icon-btn {
    width: 40px;
    height: 40px;
  }
}
</style>
