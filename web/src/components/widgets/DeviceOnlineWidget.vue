<script setup lang="ts">
import { computed } from 'vue'
import type { DeviceOnlineData, WidgetInstance } from '../../widget-api'
import WidgetShell from './WidgetShell.vue'
import { paramText } from './format'

const props = defineProps<{
  instance: WidgetInstance
  data: DeviceOnlineData | null
  loading: boolean
  error: string
}>()
const emit = defineEmits<{ refresh: [] }>()

const title = computed(
  () => props.data?.name || paramText(props.instance.params, 'name', '设备状态'),
)
const status = computed<'ok' | 'warn' | 'none'>(() =>
  props.data ? (props.data.online ? 'ok' : 'warn') : 'none',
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
        <span class="state" :class="{ off: !data.online }">{{ data.statusText }}</span>
        <span v-if="data.online" class="muted small">{{ data.latencyMs }} ms</span>
      </div>
      <div class="foot faint small">
        <template v-if="data.host">{{ data.host }}:{{ data.port }}</template>
        <template v-else>{{ data.error || '未配置主机，编辑小组件填写' }}</template>
        <span v-if="!data.online && data.host"> · 睡眠/关机都会未响应</span>
      </div>
    </template>
    <div v-else class="faint small">探测中…</div>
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
.state.off {
  color: var(--text-3);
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
