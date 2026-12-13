<script setup lang="ts">
/** 小组件卡片外壳：标题行 + 状态点 + 刷新钮 + 内容区，统一降级显示 */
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
  <div class="widget-shell glass">
    <div class="widget-head">
      <span v-if="status !== 'none'" class="dot" :class="status" aria-hidden="true" />
      <span class="widget-title">{{ title }}</span>
      <span v-if="loading" class="spinner" aria-label="加载中" />
      <button
        class="icon-btn refresh-btn"
        aria-label="刷新"
        title="刷新"
        @click.stop="emit('refresh')"
      >
        ↻
      </button>
    </div>
    <div class="widget-body">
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
  width: 24px;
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
}
</style>
