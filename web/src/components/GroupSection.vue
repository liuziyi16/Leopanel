<script setup lang="ts">
import type { Group } from '../types'

defineProps<{
  group: Group
  editMode: boolean
  /** 拖卡片悬停在本组空白区（落到组尾） */
  dropAppend: boolean
  /** 拖分组时的插入指示 */
  groupDrop: 'before' | 'after' | null
  groupDragging: boolean
}>()

const emit = defineEmits<{
  'add-card': [group: Group]
  'move-group': [group: Group, dir: -1 | 1]
  rename: [group: Group]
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
      <h2>{{ group.name }}</h2>
      <div v-if="editMode" class="group-actions">
        <button class="icon-btn" title="分组上移" aria-label="分组上移" @click="emit('move-group', group, -1)">↑</button>
        <button class="icon-btn" title="分组下移" aria-label="分组下移" @click="emit('move-group', group, 1)">↓</button>
        <button class="btn btn-ghost btn-sm" @click="emit('add-card', group)">＋ 卡片</button>
        <button class="icon-btn" title="重命名分组" @click="emit('rename', group)">✎</button>
        <button class="icon-btn danger" title="删除分组" @click="emit('remove', group)">✕</button>
      </div>
    </header>
    <slot />
  </section>
</template>

<style scoped>
.group-section {
  position: relative;
  margin-top: 30px;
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
}
.group-head h2 {
  margin: 0;
  font-size: 16px;
  font-weight: 650;
  letter-spacing: 0.01em;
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

@media (max-width: 720px) {
  .group-section {
    margin-top: 24px;
  }
  .group-head {
    flex-wrap: wrap;
    margin-bottom: 12px;
  }
  .group-head h2 {
    font-size: 15.5px;
  }
  /* 触屏拖拽不可用，隐藏拖拽手柄，靠上下移按钮排序 */
  .drag-handle {
    display: none;
  }
  .group-actions {
    gap: 4px;
  }
  .group-actions .icon-btn {
    width: 40px;
    height: 40px;
    font-size: 15px;
  }
  .group-actions .btn {
    min-height: 40px;
  }
}
</style>
