<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { Card } from '../types'
import { nameHue, normalizeUrl } from '../utils'

const props = defineProps<{
  card: Card
  editMode: boolean
  draggable: boolean
  dragging: boolean
  dropBefore: boolean
  dropAfter: boolean
}>()

const emit = defineEmits<{
  click: [card: Card]
  move: [card: Card, dir: -1 | 1]
  edit: [card: Card]
  remove: [card: Card]
  dragstart: [card: Card, e: DragEvent]
  dragover: [card: Card, e: DragEvent]
  drop: [card: Card, e: DragEvent]
  dragend: []
}>()

const initial = computed(() => (props.card.name.trim()[0] ?? '?').toUpperCase())

/**
 * 图标优先级：icon 字段存的站点图标地址 > 自动抓取的站点 favicon >
 * emoji > 首字母色块。图片加载失败自动回落，不留破图。
 */
const iconFailed = ref(false)
watch(
  () => [props.card.icon, props.card.lanUrl, props.card.wanUrl],
  () => (iconFailed.value = false),
)
const storedIconUrl = computed(() => {
  const icon = props.card.icon.trim()
  return icon.startsWith('/') || /^https?:\/\//i.test(icon) ? icon : ''
})
const autoIconUrl = computed(() => {
  if (props.card.icon.trim()) return ''
  const target = normalizeUrl(props.card.lanUrl || props.card.wanUrl)
  return target ? `/api/site-icon?url=${encodeURIComponent(target)}` : ''
})
const iconUrl = computed(() => storedIconUrl.value || autoIconUrl.value)
const showIconImage = computed(() => !!iconUrl.value && !iconFailed.value)
const tileStyle = computed(() => ({
  background: `linear-gradient(135deg, hsl(${nameHue(props.card.name)} 62% 52%), hsl(${(nameHue(props.card.name) + 36) % 360} 62% 42%))`,
}))
</script>

<template>
  <div
    class="nav-card glass"
    :class="{
      editing: editMode,
      dragging,
      'drop-before': dropBefore,
      'drop-after': dropAfter,
    }"
    :draggable="draggable"
    :title="editMode ? '拖拽排序，点击编辑' : card.note || card.name"
    @click="emit('click', card)"
    @dragstart="emit('dragstart', card, $event)"
    @dragover="emit('dragover', card, $event)"
    @drop="emit('drop', card, $event)"
    @dragend="emit('dragend')"
  >
    <div v-if="showIconImage" class="icon-tile image">
      <img :src="iconUrl" alt="" loading="lazy" @error="iconFailed = true" />
    </div>
    <div v-else-if="card.icon && !storedIconUrl" class="icon-tile emoji">{{ card.icon }}</div>
    <div v-else class="icon-tile letter" :style="tileStyle">{{ initial }}</div>
    <div class="card-text">
      <div class="card-name">{{ card.name }}</div>
      <div v-if="card.note" class="card-note">{{ card.note }}</div>
    </div>
    <div v-if="editMode" class="card-actions" @click.stop>
      <button class="icon-btn" title="上移" aria-label="上移" @click="emit('move', card, -1)">↑</button>
      <button class="icon-btn" title="下移" aria-label="下移" @click="emit('move', card, 1)">↓</button>
      <button class="icon-btn" title="编辑" @click="emit('edit', card)">✎</button>
      <button class="icon-btn danger" title="删除" @click="emit('remove', card)">✕</button>
    </div>
  </div>
</template>

<style scoped>
.nav-card {
  position: relative;
  display: flex;
  align-items: center;
  gap: 13px;
  padding: 15px 16px;
  cursor: pointer;
  transition: transform 0.15s ease, background 0.15s ease, opacity 0.15s ease;
  user-select: none;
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
}
.nav-card.drop-before::before {
  left: -7px;
}
.nav-card.drop-after::after {
  right: -7px;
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
}
.icon-tile.letter {
  color: #fff;
  font-size: 19px;
  font-weight: 700;
}
.card-text {
  min-width: 0;
  flex: 1;
}
.card-name {
  font-weight: 600;
  font-size: 15px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.card-note {
  color: var(--text-3);
  font-size: 12.5px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  margin-top: 1px;
}
.card-actions {
  position: absolute;
  top: 6px;
  right: 6px;
  display: flex;
  gap: 2px;
}
.card-actions .icon-btn {
  width: 24px;
  height: 24px;
  font-size: 12.5px;
  background: var(--surface-solid);
  border: 1px solid var(--border);
}

@media (hover: none) {
  .nav-card:hover {
    transform: none;
  }
}
@media (max-width: 720px) {
  .nav-card {
    padding: 13px 14px;
    gap: 11px;
    min-height: 72px;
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
  .icon-tile {
    width: 40px;
    height: 40px;
    border-radius: 11px;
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
    font-size: 23px;
  }
  .card-name {
    font-size: 14.5px;
  }
}
</style>
