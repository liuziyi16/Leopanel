<script setup lang="ts">
import { computed } from 'vue'
import type { HealthCheckData, WidgetInstance } from '../../widget-api'
import WidgetShell from './WidgetShell.vue'
import { paramText } from './format'

const props = defineProps<{
  instance: WidgetInstance
  data: HealthCheckData | null
  loading: boolean
  error: string
}>()
const emit = defineEmits<{ refresh: [] }>()

const title = computed(
  () => props.data?.name || paramText(props.instance.params, 'name', '健康检查'),
)
const status = computed<'ok' | 'bad' | 'none'>(() =>
  props.data ? (props.data.ok ? 'ok' : 'bad') : 'none',
)
</script>

<template>
  <WidgetShell
    :title="title"
    :status="status"
    :loading="loading"
    :error="error"
    @refresh="emit('refresh')"
  >
    <template v-if="data">
      <div class="main">
        <span class="state" :class="{ bad: !data.ok }">{{ data.ok ? '正常' : '异常' }}</span>
        <span v-if="data.ok" class="muted small">
          HTTP {{ data.statusCode }} · {{ data.latencyMs }} ms
        </span>
      </div>
      <div class="foot faint small" :data-float-tip="data.url">
        <template v-if="data.ok">{{ data.url }}</template>
        <template v-else>{{ data.error || data.url }}</template>
      </div>
    </template>
    <div v-else class="faint small">探活中…</div>
  </WidgetShell>
</template>

<style scoped>
.main {
  display: flex;
  align-items: baseline;
  gap: 9px;
  flex: 1;
  align-content: center;
  flex-wrap: wrap;
}
.state {
  font-size: 26px;
  font-weight: 700;
  color: var(--green);
  line-height: 1.15;
}
.state.bad {
  color: var(--red);
}
.foot {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

@media (max-width: 760px) {
  .main { gap: 4px 8px; min-width: 0; }
  .state { font-size: 24px; }
  .foot { font-size: 12.5px; }
}

</style>
