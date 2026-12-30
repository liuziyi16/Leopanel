<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useCardMenu } from '../composables/useCardMenu'
import type { Card, CardHealth } from '../types'
import { nameHue, resolveCardIcon } from '../utils'
import CardContextMenu from './CardContextMenu.vue'

/**
 * 紧凑书签 chip：小图标 + 标题的密集排布（分组 displayMode=compact）。
 * 点击/右键/长按/拖拽语义与 NavCard 一致，事件签名相同，HomeView 可直接复用处理函数。
 */
const props = withDefaults(
  defineProps<{
    card: Card
    editMode: boolean
    draggable: boolean
    dragging: boolean
    dropBefore: boolean
    dropAfter: boolean
    health?: CardHealth | null
    /** 健康点为快照首绘（更新中）：空心变淡 */
    healthStale?: boolean
  }>(),
  { health: null, healthStale: false },
)

const emit = defineEmits<{
  click: [card: Card]
  'open-url': [card: Card, target: string]
  'open-window': [card: Card]
  duplicate: [card: Card]
  'copy-link': [card: Card, url: string]
  move: [card: Card, dir: -1 | 1]
  edit: [card: Card]
  remove: [card: Card]
  dragstart: [card: Card, e: DragEvent]
  dragover: [card: Card, e: DragEvent]
  drop: [card: Card, e: DragEvent]
  dragend: []
}>()

const initial = computed(() => (props.card.name.trim()[0] ?? '?').toUpperCase())
const iconFailed = ref(false)
watch(
  () => [props.card.icon, props.card.iconStyle, props.card.lanUrl, props.card.wanUrl],
  () => (iconFailed.value = false),
)
const resolved = computed(() => resolveCardIcon(props.card))
const showImage = computed(() => !!resolved.value.imageUrl && !iconFailed.value)
const tileStyle = computed(() => ({
  background: `linear-gradient(135deg, hsl(${nameHue(props.card.name)} 62% 52%), hsl(${(nameHue(props.card.name) + 36) % 360} 62% 42%))`,
}))

const healthDotClass = computed(() => {
  if (!props.health || props.card.healthCheckOff) return ''
  if (props.health.status === 'ok') return 'health-ok'
  if (props.health.status === 'down') return 'health-down'
  return 'health-unknown'
})
const healthText = computed(() => {
  if (!props.health) return ''
  const base =
    props.health.status === 'ok'
      ? '在线'
      : props.health.status === 'down'
        ? '无法访问'
        : '健康状态检测中…'
  return props.healthStale ? `${base} · 上次状态，更新中` : base
})

const {
  menu,
  menuItems,
  onMenuItem,
  onContextMenu,
  onPointerDown,
  onPointerMove,
  onPointerUp,
  consumeSuppressClick,
} = useCardMenu(() => props.card, {
  openUrl: (c, target) => emit('open-url', c, target),
  openWindow: (c) => emit('open-window', c),
  duplicate: (c) => emit('duplicate', c),
  copyLink: (c, target) => emit('copy-link', c, target),
  edit: (c) => emit('edit', c),
  remove: (c) => emit('remove', c),
})

function onClick() {
  if (consumeSuppressClick()) return
  emit('click', props.card)
}
</script>

<template>
  <div
    class="compact-chip glass dyn-status-host"
    :class="{ editing: editMode, dragging, 'drop-before': dropBefore, 'drop-after': dropAfter }"
    :draggable="draggable"
    :data-float-tip="[healthText, card.note?.trim()].filter(Boolean).join(' · ') || undefined"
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
    <span v-if="showImage" class="chip-icon image">
      <img :src="resolved.imageUrl" alt="" loading="lazy" @error="iconFailed = true" />
    </span>
    <span v-else-if="resolved.text" class="chip-icon text">{{ resolved.text }}</span>
    <span v-else class="chip-icon letter" :style="tileStyle">{{ initial }}</span>
    <span class="chip-name">{{ card.name }}</span>
    <span v-if="healthDotClass" class="chip-health dyn-status" :class="[healthDotClass, { stale: healthStale }]" :data-status="healthText" aria-hidden="true" />

    <span v-if="editMode" class="chip-actions" @click.stop>
      <button class="icon-btn" title="前移" aria-label="前移" @click="emit('move', card, -1)">←</button>
      <button class="icon-btn" title="后移" aria-label="后移" @click="emit('move', card, 1)">→</button>
      <button class="icon-btn" title="编辑" aria-label="编辑" @click="emit('edit', card)">✎</button>
      <button class="icon-btn danger" title="删除" aria-label="删除" @click="emit('remove', card)">✕</button>
    </span>

    <CardContextMenu :menu="menu" :items="menuItems" @select="onMenuItem" />
  </div>
</template>

<style scoped>
.compact-chip {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 8px;
  flex: 1 1 168px;
  max-width: 272px;
  min-width: 0;
  min-height: 42px;
  padding: 6px 12px 6px 8px;
  border-radius: 999px;
  cursor: pointer;
  user-select: none;
  -webkit-touch-callout: none;
  transition: background 0.15s ease, transform 0.15s ease, opacity 0.15s ease;
}
.compact-chip:hover {
  background: var(--surface-hover);
  transform: translateY(-1px);
}
.compact-chip.editing {
  cursor: grab;
  padding-right: 8px;
  flex-basis: 230px;
}
.compact-chip.editing:hover {
  transform: none;
}
.compact-chip.dragging {
  opacity: 0.35;
}
.compact-chip.drop-before {
  box-shadow: -3px 0 0 0 var(--accent);
}
.compact-chip.drop-after {
  box-shadow: 3px 0 0 0 var(--accent);
}
.chip-icon {
  flex: none;
  width: 26px;
  height: 26px;
  border-radius: 50%;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
}
.chip-icon.image {
  background: var(--chip-bg);
}
.chip-icon.image img {
  width: 100%;
  height: 100%;
  object-fit: contain;
  padding: 3px;
}
.chip-icon.text {
  background: var(--chip-bg);
  font-size: 14px;
  white-space: nowrap;
}
.chip-icon.letter {
  color: #fff;
  font-size: 12.5px;
  font-weight: 700;
}
.chip-name {
  flex: 1;
  min-width: 0;
  font-size: 13.5px;
  font-weight: 550;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.chip-health {
  position: relative;
  flex: none;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--text-3);
}
.chip-health.health-ok {
  background: var(--green);
}
.chip-health.health-down {
  background: var(--red);
}
.chip-health.stale {
  background: transparent;
  opacity: 0.75;
  box-shadow: inset 0 0 0 2px var(--text-3);
}
.chip-health.health-ok.stale {
  box-shadow: inset 0 0 0 2px var(--green);
}
.chip-health.health-down.stale {
  box-shadow: inset 0 0 0 2px var(--red);
}
.chip-actions {
  display: inline-flex;
  gap: 1px;
  flex: none;
}
.chip-actions .icon-btn {
  width: 24px;
  height: 24px;
  font-size: 12px;
}
:root[data-density='loose'] .compact-chip {
  min-height: 48px;
  flex-basis: 190px;
}
:root[data-density='compact'] .compact-chip {
  min-height: 38px;
  flex-basis: 148px;
  padding-top: 4px;
  padding-bottom: 4px;
}
@media (hover: none) {
  .compact-chip:hover {
    transform: none;
  }
}
@media (max-width: 720px) {
  .compact-chip {
    flex-basis: calc(50% - var(--density-chip-gap) / 2);
    max-width: none;
    min-height: 44px;
  }
  /* compact 密度只收间距/字号，触控高度不低于标准档 */
  :root[data-density='compact'] .compact-chip {
    min-height: 44px;
  }
  .chip-name {
    font-size: 14px;
  }
  .compact-chip.editing {
    flex-basis: 100%;
    min-height: 56px;
    padding-top: 8px;
    padding-bottom: 8px;
  }
  .chip-actions {
    gap: 4px;
  }
  .chip-actions .icon-btn {
    width: 40px;
    height: 40px;
    font-size: 14px;
  }
}
</style>
