<script setup lang="ts">
import { computed } from 'vue'
import type { TodoSummaryData, WidgetInstance } from '../../widget-api'
import WidgetShell from './WidgetShell.vue'

const props = defineProps<{
  instance: WidgetInstance
  data: TodoSummaryData | null
  loading: boolean
  error: string
}>()
const emit = defineEmits<{ refresh: [] }>()

const status = computed<'ok' | 'bad' | 'none'>(() => {
  if (!props.data?.available) return 'none'
  return props.data.overdueCount > 0 ? 'bad' : 'ok'
})
</script>

<template>
  <WidgetShell
    title="待办概览"
    :status="status"
    :loading="loading"
    :error="error"
    @refresh="emit('refresh')"
  >
    <template v-if="data">
      <div v-if="!data.available" class="empty">
        <span class="faint">—</span>
        <span class="small muted">待办模块还没有数据，添加待办后这里会显示今日概览。</span>
      </div>
      <template v-else>
        <div class="summary">
          <span class="big">{{ data.todayCount }}</span>
          <span class="muted small">今日</span>
          <span v-if="data.overdueCount" class="chip red">
            逾期 {{ data.overdueCount }}
          </span>
          <span v-else class="chip green">无逾期</span>
        </div>
        <div class="list">
          <div v-for="(item, i) in data.items" :key="i" class="row dyn-host">
            <span v-if="item.important" class="star" aria-label="重要">★</span>
            <span class="title dyn-wrap" :class="{ overdue: item.overdue }">{{ item.title }}</span>
            <span v-if="item.overdue" class="chip red">逾期</span>
          </div>
          <div v-if="!data.items.length" class="faint small">今日没有待办 🎉</div>
        </div>
      </template>
    </template>
    <div v-else class="faint small">加载中…</div>
  </WidgetShell>
</template>

<style scoped>
.summary {
  display: flex;
  align-items: baseline;
  gap: 8px;
}
.big {
  font-size: 26px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  line-height: 1.1;
}
.list {
  margin-top: 5px;
  overflow-y: auto;
  min-height: 0;
}
.row {
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 2.5px 0;
  font-size: 13.5px;
}
.row .title {
  flex: 1;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.row .title.overdue {
  color: var(--red);
}
.star {
  color: var(--amber);
  font-size: 12px;
  flex: none;
}
.empty {
  display: flex;
  flex-direction: column;
  gap: 3px;
  justify-content: center;
  flex: 1;
}

@media (max-width: 760px) {
  .summary { flex-wrap: wrap; gap: 4px 8px; }
  .big { font-size: 24px; }
  .list { overscroll-behavior: contain; max-height: 150px; }
  .row { font-size: 13px; padding: 3px 0; min-width: 0; }
  .row .title { min-width: 0; }
  .row .chip { flex: none; padding: 1px 7px; font-size: 11.5px; }
}

</style>
