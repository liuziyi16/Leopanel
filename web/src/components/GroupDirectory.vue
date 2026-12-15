<script setup lang="ts">
import { ref } from 'vue'
import type { Group } from '../types'
import { storageGet, storageSet } from '../utils'
import PanelIcon from './PanelIcon.vue'

/**
 * 分组目录 / 快速跳转：
 * - 桌面（>720px）：左侧悬浮竖条，平时只露分组图标/首字，
 *   悬停整条时向右展开全称（左锚定展开，鼠标始终在条内，
 *   不会因宽度变化把鼠标"挤出去"造成闪动）；当前分组高亮；
 *   顶部按钮可收起为一个小钮，状态记 localStorage。
 * - 手机（≤720px）：分组区上方一行横向滚动胶囊，同款高亮，
 *   可收起为「目录」小钮。
 * 点击由 HomeView 处理（展开折叠分组 + 平滑滚动）。
 */
defineProps<{ groups: Group[]; activeId: number | null }>()
const emit = defineEmits<{ goto: [group: Group] }>()

const STORAGE_KEY = 'leopanel-group-directory-collapsed'
const collapsed = ref(storageGet(STORAGE_KEY) === '1')
function toggleCollapsed() {
  collapsed.value = !collapsed.value
  storageSet(STORAGE_KEY, collapsed.value ? '1' : '0')
}
function initialOf(group: Group): string {
  return (group.name.trim()[0] ?? '?').toUpperCase()
}
</script>

<template>
  <nav
    class="group-directory glass"
    :class="{ collapsed }"
    aria-label="分组目录"
  >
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
    <template v-if="!collapsed">
      <button
        v-for="group in groups"
        :key="group.id"
        class="dir-item"
        :class="{ active: group.id === activeId }"
        :aria-current="group.id === activeId ? 'true' : undefined"
        :title="group.name"
        @click="emit('goto', group)"
      >
        <span class="dir-icon">
          <PanelIcon v-if="group.icon" :icon="group.icon" :icon-style="group.iconStyle" :size="17" />
          <span v-else aria-hidden="true">{{ initialOf(group) }}</span>
        </span>
        <span class="dir-name">{{ group.name }}</span>
      </button>
    </template>
  </nav>
</template>

<style scoped>
/* ---------- 桌面：左侧悬浮竖条 ---------- */
.group-directory {
  position: fixed;
  left: 12px;
  top: 50%;
  transform: translateY(-50%);
  z-index: 55;
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 6px;
  border-radius: 18px;
  max-height: min(78vh, 640px);
  overflow-y: auto;
  overflow-x: hidden;
  scrollbar-width: none;
}
.group-directory::-webkit-scrollbar {
  display: none;
}
.dir-toggle,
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
.dir-toggle {
  justify-content: flex-start;
  color: var(--text-2);
}
.dir-item:hover,
.dir-toggle:hover {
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
/* 全称默认收起（只露图标列），悬停整条/键盘聚焦时向右展开。
   左锚定：条的左边缘不动、只向右长，鼠标不会被挤出条外。 */
.dir-name,
.dir-toggle-label {
  max-width: 0;
  overflow: hidden;
  opacity: 0;
  transition: max-width 0.24s ease, opacity 0.18s ease;
}
@media (hover: hover) and (min-width: 721px) {
  .group-directory:hover .dir-name,
  .group-directory:focus-within .dir-name,
  .group-directory:hover .dir-toggle-label,
  .group-directory:focus-within .dir-toggle-label {
    max-width: 148px;
    opacity: 1;
  }
}
.group-directory.collapsed .dir-toggle {
  width: 34px;
  padding: 0;
  justify-content: center;
}
.group-directory.collapsed .dir-toggle-label {
  display: none;
}

/* ---------- 手机：分组区上方一行胶囊 ---------- */
@media (max-width: 720px) {
  .group-directory {
    position: static;
    transform: none;
    flex-direction: row;
    align-items: center;
    max-height: none;
    margin-top: 14px;
    padding: 4px;
    border-radius: 999px;
    overflow-x: auto;
    overflow-y: hidden;
    overscroll-behavior-x: contain;
    -webkit-overflow-scrolling: touch;
  }
  .dir-toggle,
  .dir-item {
    flex: none;
    height: 32px;
    padding: 0 10px;
    border-radius: 999px;
  }
  .dir-icon {
    width: auto;
    height: auto;
    font-size: 12.5px;
  }
  /* 胶囊直接显示全称，不做悬停展开 */
  .dir-name,
  .dir-toggle-label {
    max-width: none;
    opacity: 1;
    transition: none;
  }
  .group-directory.collapsed {
    width: fit-content;
  }
  .group-directory.collapsed .dir-toggle {
    width: auto;
    padding: 0 10px;
  }
  .group-directory.collapsed .dir-toggle-label {
    display: inline;
  }
}
@media (prefers-reduced-motion: reduce) {
  .dir-name,
  .dir-toggle-label,
  .dir-item,
  .dir-toggle {
    transition: none;
  }
}
</style>
