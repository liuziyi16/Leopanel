<script setup lang="ts">
import { computed } from 'vue'
import type { NasStatusData, WidgetInstance } from '../../widget-api'
import WidgetShell from './WidgetShell.vue'
import { formatBytes, formatPercent, formatUptime, percentColor } from './format'

const props = defineProps<{
  instance: WidgetInstance
  data: NasStatusData | null
  loading: boolean
  error: string
}>()
const emit = defineEmits<{ refresh: [] }>()

const status = computed<'ok' | 'warn' | 'bad' | 'none'>(() => {
  const d = props.data
  if (!d) return 'none'
  const worst = Math.max(d.cpuPercent ?? 0, d.memPercent ?? 0, d.diskPercent ?? 0)
  if (worst >= 90) return 'bad'
  if (worst >= 75) return 'warn'
  return 'ok'
})

const bars = computed(() => {
  const d = props.data
  if (!d) return []
  return [
    {
      label: 'CPU',
      percent: d.cpuPercent,
      detail:
        d.loadAvg.length === 3
          ? `负载 ${d.loadAvg.map((v) => v.toFixed(2)).join(' / ')}`
          : '',
    },
    {
      label: '内存',
      percent: d.memPercent,
      detail: `${formatBytes(d.memUsedBytes)} / ${formatBytes(d.memTotalBytes)}`,
    },
    {
      label: '磁盘',
      percent: d.diskPercent,
      detail: `${formatBytes(d.diskUsedBytes)} / ${formatBytes(d.diskTotalBytes)}`,
    },
  ]
})
</script>

<template>
  <WidgetShell
    :class="`size-${instance.size.replace('x', '-')}`"
    title="NAS 状态"
    :status="status"
    :loading="loading"
    :error="error"
    @refresh="emit('refresh')"
  >
    <template v-if="data">
      <div class="bars">
        <div v-for="bar in bars" :key="bar.label" class="bar-row">
          <span class="bar-label">{{ bar.label }}</span>
          <div class="progress bar-track">
            <div
              :style="{
                width: `${Math.min(100, Math.max(0, bar.percent ?? 0))}%`,
                background: percentColor(bar.percent),
              }"
            />
          </div>
          <span class="bar-value">{{ formatPercent(bar.percent) }}</span>
          <span class="bar-detail faint small">{{ bar.detail }}</span>
        </div>
      </div>
      <div class="foot faint small">
        <span>已运行 {{ formatUptime(data.uptimeSec) }}</span>
        <span v-if="data.tempC !== null">· {{ Math.round(data.tempC) }}°C</span>
        <span class="note" :data-float-tip="data.note">· {{ data.note }}</span>
      </div>
    </template>
    <div v-else class="faint small">加载中…</div>
  </WidgetShell>
</template>

<style scoped>
.bars {
  display: flex;
  flex-direction: column;
  gap: 9px;
  justify-content: center;
  flex: 1;
}
.bar-row {
  display: grid;
  grid-template-columns: 34px 1fr 42px minmax(0, auto);
  align-items: center;
  gap: 9px;
}
.bar-label {
  font-size: 13px;
  color: var(--text-2);
}
.bar-track {
  min-width: 40px;
}
.bar-value {
  font-variant-numeric: tabular-nums;
  font-weight: 650;
  text-align: right;
}
.bar-detail {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.foot {
  margin-top: 8px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
@media (max-width: 760px) {
  .bars {
    gap: 7px;
    min-width: 0;
    min-height: 0;
  }
  /* 原 34+40(min)+42+间距 在 360px 的 1x1 内宽里溢出 */
  .bar-row {
    grid-template-columns: 30px minmax(0, 1fr) 40px;
    gap: 7px;
  }
  .bar-track {
    min-width: 0;
  }
  .bar-label {
    font-size: 12.5px;
  }
  .bar-detail {
    display: none;
  }
  /* 2x1/2x2 手机上是全宽，明细放得下，不必跟 1x1 一起藏 */
  .size-2-1 .bar-row,
  .size-2-2 .bar-row {
    grid-template-columns: 34px minmax(0, 1fr) 42px minmax(0, auto);
  }
  .size-2-1 .bar-detail,
  .size-2-2 .bar-detail {
    display: block;
  }
  .foot {
    font-size: 12.5px;
    margin-top: 5px;
  }
}
</style>
