<script setup lang="ts">
import { computed } from 'vue'
import type { CountdownData, WidgetInstance } from '../../widget-api'
import WidgetShell from './WidgetShell.vue'
import { paramText } from './format'

const props = defineProps<{
  instance: WidgetInstance
  data: CountdownData | null
  loading: boolean
  error: string
}>()
const emit = defineEmits<{ refresh: [] }>()

const title = computed(
  () => props.data?.title || paramText(props.instance.params, 'title', '倒数日'),
)
</script>

<template>
  <WidgetShell
    :title="title"
    :loading="loading"
    :error="error"
    @refresh="emit('refresh')"
  >
    <template v-if="data">
      <div class="main">
        <template v-if="data.isToday">
          <span class="big accent">今天</span>
        </template>
        <template v-else>
          <span class="big" :class="{ past: data.isPast }">
            {{ Math.abs(data.daysLeft) }}
          </span>
          <span class="muted">{{ data.isPast ? '天前' : '天后' }}</span>
        </template>
      </div>
      <div class="foot faint small">{{ data.date }} · {{ data.label }}</div>
    </template>
    <div v-else class="faint small">加载中…</div>
  </WidgetShell>
</template>

<style scoped>
.main {
  display: flex;
  align-items: baseline;
  gap: 7px;
  flex: 1;
  align-content: center;
}
.big {
  font-size: 38px;
  font-weight: 750;
  line-height: 1.05;
  font-variant-numeric: tabular-nums;
}
.big.accent {
  color: var(--accent);
}
.big.past {
  color: var(--text-3);
}
.foot {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

@media (max-width: 760px) {
  .main { flex-wrap: wrap; gap: 4px 7px; min-width: 0; }
  .big { font-size: 34px; }
  .foot { font-size: 12.5px; }
}

</style>
