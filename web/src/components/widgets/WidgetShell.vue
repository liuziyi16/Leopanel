<script setup lang="ts">
import { computed, inject } from 'vue'
import {
  WIDGET_COLLAPSE_KEY,
  type WidgetCollapseContext,
} from '../../composables/useWidgetCollapse'

/** 小组件卡片外壳：标题行 + 状态点 + 折叠 chevron + 刷新钮 + 内容区，
 * 统一降级显示。折叠上下文由 WidgetGrid 包裹层注入（无注入时不折叠）。 */
const collapse = inject<WidgetCollapseContext | null>(WIDGET_COLLAPSE_KEY, null)
const collapsed = computed(() => !!collapse?.collapsed.value)
withDefaults(
  defineProps<{
    title: string
    /** 状态点：ok 绿 / warn 琥珀 / bad 红 / none 不显示 */
    status?: 'ok' | 'warn' | 'bad' | 'none'
    loading?: boolean
    /** 信封级错误（取数失败）：内容区显示错误文案 */
    error?: string
    fetchedAt?: string
  }>(),
  { status: 'none', loading: false, error: '', fetchedAt: '' },
)
const emit = defineEmits<{ refresh: [] }>()
</script>

<template>
  <div class="widget-shell glass" :class="{ collapsed }">
    <div class="widget-head">
      <span v-if="status !== 'none'" class="dot" :class="status" aria-hidden="true" />
      <!-- head 插槽：自定义标题行内容（如日历的年月导航），缺省显示 title -->
      <slot name="head"><span class="widget-title">{{ title }}</span></slot>
      <span v-if="loading && !collapsed" class="spinner" aria-label="加载中" />
      <button
        v-if="collapse"
        class="icon-btn collapse-btn"
        :aria-expanded="!collapsed"
        :aria-label="collapsed ? `展开${title}` : `折叠${title}`"
        :title="collapsed ? '展开' : '折叠'"
        @click.stop="collapse.toggle()"
      >
        <span class="chevron" :class="{ folded: collapsed }" aria-hidden="true">▾</span>
      </button>
      <button
        class="icon-btn refresh-btn dyn-btn"
        style="--dyn-w: 2.2em"
        aria-label="刷新"
        @click.stop="emit('refresh')"
      >
        <span aria-hidden="true">↻</span><span class="dyn-label" aria-hidden="true">刷新</span>
      </button>
    </div>
    <div v-if="!collapsed" class="widget-body">
      <div v-if="error" class="widget-error">
        <span class="faint">—</span>
        <span class="small muted">{{ error }}</span>
      </div>
      <slot v-else />
    </div>
  </div>
</template>

<style scoped>
.widget-shell {
  position: relative;
  height: 100%;
  display: flex;
  flex-direction: column;
  padding: var(--density-card-pad-y) var(--density-card-pad-x);
  overflow: hidden;
}
.widget-head {
  display: flex;
  align-items: center;
  gap: 7px;
  min-height: 22px;
}
.widget-title {
  font-size: 13.5px;
  font-weight: 650;
  color: var(--text-2);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  flex: 1;
}
.dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  flex: none;
}
.dot.ok {
  background: var(--green);
}
.dot.warn {
  background: var(--amber);
}
.dot.bad {
  background: var(--red);
}
.refresh-btn {
  /* 宽度随「刷新」标签展开生长，借标题弹性空间；移动端下方定回 40px */
  width: auto;
  min-width: 24px;
  padding: 0 5px;
  height: 24px;
  font-size: 13px;
  color: var(--text-3);
  opacity: 0;
  transition: opacity 0.15s ease;
}
.widget-shell:hover .refresh-btn,
.refresh-btn:focus-visible {
  opacity: 1;
}
.widget-shell.collapsed {
  height: auto;
}
.collapse-btn {
  flex: none;
  width: 24px;
  height: 24px;
  padding: 0;
  color: var(--text-3);
  opacity: 0;
  transition: opacity 0.15s ease;
}
.widget-shell:hover .collapse-btn,
.widget-shell.collapsed .collapse-btn,
.collapse-btn:focus-visible {
  opacity: 1;
}
.collapse-btn .chevron {
  display: inline-block;
  transition: transform 0.18s ease;
}
.collapse-btn .chevron.folded {
  transform: rotate(-90deg);
}
.widget-body {
  flex: 1;
  min-height: 0;
  margin-top: 6px;
  display: flex;
  flex-direction: column;
}
.widget-error {
  display: flex;
  flex-direction: column;
  gap: 2px;
  justify-content: center;
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}
@media (max-width: 760px) {
  .widget-shell {
    /* 宽松密度 20px 内边距在 1x1（约 159px 宽）太吃内容，封顶 */
    padding: min(var(--density-card-pad-y), 12px) min(var(--density-card-pad-x), 13px);
  }
  .widget-head {
    padding-right: 74px; /* 给绝对定位的折叠+刷新钮留位，标题不被压 */
  }
  .collapse-btn {
    position: absolute;
    top: 2px;
    right: 42px;
    width: 40px;
    height: 40px;
    font-size: 15px;
    opacity: 0.55;
  }
  .collapse-btn:active {
    opacity: 1;
  }
  .widget-shell.collapsed {
  height: auto;
}
.collapse-btn {
  flex: none;
  width: 24px;
  height: 24px;
  padding: 0;
  color: var(--text-3);
  opacity: 0;
  transition: opacity 0.15s ease;
}
.widget-shell:hover .collapse-btn,
.widget-shell.collapsed .collapse-btn,
.collapse-btn:focus-visible {
  opacity: 1;
}
.collapse-btn .chevron {
  display: inline-block;
  transition: transform 0.18s ease;
}
.collapse-btn .chevron.folded {
  transform: rotate(-90deg);
}
.widget-body {
    min-width: 0;
  }
  /* 刷新钮：40px 命中区、触屏常显（原 24px 且 hover 才显形），
     绝对定位不撑高标题行、不挤压内容区 */
  .refresh-btn {
    position: absolute;
    top: 2px;
    right: 2px;
    width: 40px;
    height: 40px;
    font-size: 15px;
    opacity: 0.55;
  }
  .refresh-btn:active {
    opacity: 1;
  }
}
</style>
