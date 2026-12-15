<script setup lang="ts">
import { ref, watch } from 'vue'
import type { Card } from '../types'
import { nameHue, resolveCardIcon } from '../utils'

/**
 * 最近常用置顶条：刻意做矮（整条约 40px）——一行小 chips 横向滚动，
 * 不占卡片区的纵向空间。数据由 HomeView 按点击统计排序后传入；
 * 无统计时 HomeView 不渲染本组件。编辑模式下 chip 带 ×（移出常用），
 * 条尾有「清空统计」。
 */
export interface FrequentItem {
  card: Card
  clickCount: number
}

const props = defineProps<{ items: FrequentItem[]; editMode: boolean }>()
const emit = defineEmits<{
  open: [card: Card]
  remove: [card: Card]
  reset: []
}>()

const failedIcons = ref<Set<number>>(new Set())
watch(
  () => props.items.map((i) => i.card.id).join(','),
  () => (failedIcons.value = new Set()),
)
function iconOf(card: Card) {
  return resolveCardIcon(card)
}
function tileStyle(card: Card) {
  const h = nameHue(card.name)
  return {
    background: `linear-gradient(135deg, hsl(${h} 62% 52%), hsl(${(h + 36) % 360} 62% 42%))`,
  }
}
</script>

<template>
  <nav class="frequent-bar glass" aria-label="最近常用">
    <span class="frequent-label" aria-hidden="true">常用</span>
    <div class="frequent-scroll">
      <span v-for="item in items" :key="item.card.id" class="frequent-chip-wrap">
        <button
          class="frequent-chip"
          :title="`${item.card.name}（已打开 ${item.clickCount} 次）`"
          @click="emit('open', item.card)"
        >
          <span
            v-if="iconOf(item.card).imageUrl && !failedIcons.has(item.card.id)"
            class="frequent-icon image"
          >
            <img
              :src="iconOf(item.card).imageUrl"
              alt=""
              loading="lazy"
              @error="failedIcons.add(item.card.id)"
            />
          </span>
          <span v-else-if="iconOf(item.card).text" class="frequent-icon text">
            {{ iconOf(item.card).text }}
          </span>
          <span v-else class="frequent-icon letter" :style="tileStyle(item.card)">
            {{ (item.card.name.trim()[0] ?? '?').toUpperCase() }}
          </span>
          <span class="frequent-name">{{ item.card.name }}</span>
        </button>
        <button
          v-if="editMode"
          class="frequent-remove"
          :aria-label="`把「${item.card.name}」移出常用`"
          title="移出常用（不删卡片）"
          @click="emit('remove', item.card)"
        >
          ✕
        </button>
      </span>
    </div>
    <button
      v-if="editMode"
      class="frequent-reset"
      title="清空全部点击统计，常用条随之隐藏"
      @click="emit('reset')"
    >
      清空统计
    </button>
  </nav>
</template>

<style scoped>
.frequent-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 40px;
  padding: 0 10px 0 12px;
  margin-top: 12px;
  border-radius: 999px;
}
.frequent-label {
  flex: none;
  font-size: 12px;
  font-weight: 700;
  letter-spacing: 0.08em;
  color: var(--text-2);
}
.frequent-scroll {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 6px;
  overflow-x: auto;
  overflow-y: hidden;
  scrollbar-width: none;
  overscroll-behavior-x: contain;
  -webkit-overflow-scrolling: touch;
}
.frequent-scroll::-webkit-scrollbar {
  display: none;
}
.frequent-chip-wrap {
  flex: none;
  display: inline-flex;
  align-items: center;
}
.frequent-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 30px;
  max-width: 168px;
  padding: 0 11px 0 5px;
  border: 1px solid var(--border);
  border-radius: 999px;
  background: var(--chip-bg);
  color: var(--text);
  font-size: 13px;
  font-weight: 550;
  cursor: pointer;
  transition: background 0.15s ease, transform 0.15s ease;
}
.frequent-chip:hover {
  background: var(--surface-hover);
  transform: translateY(-1px);
}
.frequent-icon {
  flex: none;
  width: 20px;
  height: 20px;
  border-radius: 50%;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  font-size: 11px;
}
.frequent-icon.image {
  background: var(--surface-solid);
}
.frequent-icon.image img {
  width: 100%;
  height: 100%;
  object-fit: contain;
  padding: 2px;
}
.frequent-icon.text {
  background: var(--surface-solid);
  white-space: nowrap;
}
.frequent-icon.letter {
  color: #fff;
  font-weight: 700;
}
.frequent-name {
  min-width: 0;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.frequent-remove {
  flex: none;
  width: 22px;
  height: 22px;
  margin-left: -4px;
  border: none;
  border-radius: 50%;
  background: var(--chip-bg);
  color: var(--text-2);
  font-size: 11px;
  cursor: pointer;
}
.frequent-remove:hover {
  color: var(--danger, #dc2626);
}
.frequent-reset {
  flex: none;
  height: 28px;
  padding: 0 10px;
  border: none;
  border-radius: 999px;
  background: transparent;
  color: var(--text-2);
  font-size: 12.5px;
  cursor: pointer;
}
.frequent-reset:hover {
  background: var(--chip-bg);
  color: var(--text);
}
@media (max-width: 720px) {
  .frequent-bar {
    height: 42px;
    margin-top: 10px;
    padding-left: 10px;
  }
  .frequent-chip {
    height: 32px;
    max-width: 140px;
  }
}
@media (prefers-reduced-motion: reduce) {
  .frequent-chip {
    transition: none;
  }
}
</style>
