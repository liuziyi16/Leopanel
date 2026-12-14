<script setup lang="ts">
import { computed } from 'vue'
import type { Group } from '../types'
import PanelIcon from './PanelIcon.vue'

/** 隐藏标题只在有图标时生效，否则标题照常显示（避免只剩折叠箭头） */
const props = defineProps<{
  group: Group
  editMode: boolean
  dropAppend: boolean
  groupDrop: 'before' | 'after' | null
  groupDragging: boolean
  collapsed?: boolean
}>()
const showTitle = computed(() => !(props.group.hideTitle && props.group.icon?.trim()))

const emit = defineEmits<{
  'add-card': [group: Group]
  'toggle-collapse': [group: Group]
  'move-group': [group: Group, dir: -1 | 1]
  rename: [group: Group]
  'toggle-display-mode': [group: Group]
  remove: [group: Group]
  'group-dragstart': [group: Group, e: DragEvent]
  'section-dragover': [group: Group, e: DragEvent]
  'section-drop': [group: Group, e: DragEvent]
  'group-dragend': []
}>()
</script>

<template>
  <section
    class="group-section"
    :class="{
      collapsed,
      'drop-append': dropAppend,
      'group-drop-before': groupDrop === 'before',
      'group-drop-after': groupDrop === 'after',
      'group-dragging': groupDragging,
    }"
    @dragover="emit('section-dragover', group, $event)"
    @drop="emit('section-drop', group, $event)"
  >
    <header class="group-head">
      <span
        v-if="editMode"
        class="drag-handle"
        title="拖拽排序分组"
        draggable="true"
        @dragstart="emit('group-dragstart', group, $event)"
        @dragend="emit('group-dragend')"
      >
        ⠿
      </span>
      <button
        class="group-title"
        :aria-expanded="!collapsed"
        :aria-label="`${group.name}（${collapsed ? '展开分组' : '折叠分组'}）`"
        :title="showTitle ? (collapsed ? '展开分组' : '折叠分组') : group.name"
        @click="emit('toggle-collapse', group)"
      >
        <PanelIcon
          v-if="group.icon?.trim()"
          :icon="group.icon"
          :icon-style="group.iconStyle"
          :size="20"
        />
        <h2 v-if="showTitle">{{ group.name }}</h2>
        <span class="chevron" aria-hidden="true">{{ collapsed ? '▸' : '▾' }}</span>
      </button>
      <div class="group-actions">
        <template v-if="editMode">
          <button class="icon-btn" title="分组上移" aria-label="分组上移" @click="emit('move-group', group, -1)">↑</button>
          <button class="icon-btn" title="分组下移" aria-label="分组下移" @click="emit('move-group', group, 1)">↓</button>
        </template>
        <button
          class="icon-btn add-btn"
          title="添加卡片"
          aria-label="添加卡片"
          @click="emit('add-card', group)"
        >
          ＋
        </button>
        <template v-if="editMode">
          <button
            class="icon-btn display-mode-btn"
            :title="group.displayMode === 'compact' ? '当前紧凑书签，切换为普通卡片' : '当前普通卡片，切换为紧凑书签'"
            :aria-label="group.displayMode === 'compact' ? '切换为普通卡片' : '切换为紧凑书签'"
            @click="emit('toggle-display-mode', group)"
          >
            {{ group.displayMode === 'compact' ? '▦' : '☰' }}
          </button>
          <button class="icon-btn" title="编辑分组" aria-label="编辑分组" @click="emit('rename', group)">✎</button>
          <button class="icon-btn danger" title="删除分组" aria-label="删除分组" @click="emit('remove', group)">✕</button>
        </template>
      </div>
    </header>
    <div class="group-body">
      <div class="group-body-inner">
        <slot />
      </div>
    </div>
  </section>
</template>

<style scoped>
.group-section {
  position: relative;
  margin-top: var(--density-group-gap);
  border-radius: var(--radius);
  transition: opacity 0.15s ease;
}
.group-section.drop-append {
  outline: 2px dashed var(--accent);
  outline-offset: 6px;
}
.group-section.group-dragging {
  opacity: 0.4;
}
.group-section.group-drop-before::before,
.group-section.group-drop-after::after {
  content: '';
  position: absolute;
  left: 0;
  right: 0;
  height: 3px;
  border-radius: 3px;
  background: var(--accent);
}
.group-section.group-drop-before::before {
  top: -16px;
}
.group-section.group-drop-after::after {
  bottom: -16px;
}
.group-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 14px;
  transition: margin-bottom 0.25s ease;
}
.group-section.collapsed .group-head {
  margin-bottom: 0;
}
.group-title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  border: none;
  background: transparent;
  color: inherit;
  padding: 2px 4px 2px 0;
  min-width: 0;
}
.group-title h2 {
  margin: 0;
  font-size: 16px;
  font-weight: 650;
  letter-spacing: 0.01em;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.chevron {
  flex: none;
  font-size: 13px;
  color: var(--text-2);
  line-height: 1;
}
.group-title:hover .chevron {
  color: var(--text);
}
.drag-handle {
  cursor: grab;
  color: var(--text-3);
  padding: 2px 4px;
  user-select: none;
}
.drag-handle:active {
  cursor: grabbing;
}
.group-actions {
  display: flex;
  align-items: center;
  gap: 2px;
  margin-left: auto;
}
.add-btn {
  font-size: 16px;
}
.display-mode-btn {
  font-size: 13px;
}
/* 折叠动画：grid 行高 1fr→0fr，展开时 overflow 可见以免裁掉拖拽指示/hover 位移 */
.group-body {
  display: grid;
  grid-template-rows: 1fr;
  transition: grid-template-rows 0.25s ease, opacity 0.2s ease;
}
.group-body-inner {
  min-height: 0;
  min-width: 0;
}
.group-section.collapsed .group-body {
  grid-template-rows: 0fr;
  opacity: 0;
}
.group-section.collapsed .group-body-inner {
  overflow: hidden;
}

@media (max-width: 720px) {
  .group-section {
    /* 随密度档位（compact 18 / 标准 30 / loose 32），不再固定 24px */
    margin-top: var(--density-group-gap);
  }
  .group-head {
    margin-bottom: 12px;
    flex-wrap: wrap;
    row-gap: 4px;
  }
  .group-title h2 {
    font-size: 15.5px;
    min-width: 0;
  }
  .group-title {
    flex: 1 1 auto;
    min-width: 44px;
    min-height: 44px;
    padding-right: 8px;
  }
  /* 编辑模式 6 个 40px 按钮 = 260px，与标题同行会把组名挤到只剩一两字；
     操作区整行下移右对齐（drag-handle 仅编辑模式渲染，移动端隐藏但可作 :has 标记） */
  .group-head:has(.drag-handle) .group-actions {
    flex-basis: 100%;
    margin-left: 0;
    justify-content: flex-end;
  }
  /* 触屏拖拽不可用，隐藏拖拽手柄，靠上下移按钮排序 */
  .drag-handle {
    display: none;
  }
  .group-actions {
    flex: none;
    gap: 4px;
  }
  .group-actions .icon-btn {
    width: 40px;
    height: 40px;
    font-size: 15px;
  }
  .group-actions .add-btn {
    font-size: 18px;
  }
}
</style>
