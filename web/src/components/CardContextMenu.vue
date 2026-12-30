<script setup lang="ts">
import { CARD_MENU_WIDTH, type CardMenuItem } from '../composables/useCardMenu'

/** 卡片右键/长按菜单渲染（Teleport 到 body，玻璃质感），逻辑在 useCardMenu */
defineProps<{ menu: { x: number; y: number } | null; items: CardMenuItem[] }>()
const emit = defineEmits<{ select: [item: CardMenuItem] }>()
</script>

<template>
  <Teleport to="body">
    <div
      v-if="menu"
      class="card-context-menu"
      role="menu"
      :style="{ left: `${menu.x}px`, top: `${menu.y}px`, width: `${CARD_MENU_WIDTH}px` }"
      @contextmenu.prevent
    >
      <template v-for="item in items" :key="item.key">
        <div v-if="item.dividerBefore" class="menu-divider" />
        <button
          class="menu-item"
          :class="{ danger: item.danger }"
          role="menuitem"
          :title="item.title"
          @click="emit('select', item)"
        >
          {{ item.label }}
        </button>
      </template>
    </div>
  </Teleport>
</template>

<style scoped>
.card-context-menu {
  position: fixed;
  z-index: 300;
  padding: 5px;
  border-radius: 12px;
  background: var(--popover-bg);
  border: 1px solid var(--border-strong);
  box-shadow: var(--shadow-lg);
  backdrop-filter: blur(18px) saturate(1.5);
  -webkit-backdrop-filter: blur(18px) saturate(1.5);
  animation: menu-in 0.12s ease;
  max-height: calc(100dvh - 16px);
  overflow-y: auto;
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
@media (max-width: 720px) {
  .menu-item {
    padding: 11px;
    font-size: 14px;
  }
}
</style>
