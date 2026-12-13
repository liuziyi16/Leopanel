<script setup lang="ts">
import { computed } from 'vue'
import { relativeTime } from '../../utils'
import type { MagpieUsageData, WidgetInstance } from '../../widget-api'
import {
  extractTokenTotals,
  formatTokensCn,
  MAGPIE_WINDOWS,
} from '../../magpie-tokens'
import WidgetShell from './WidgetShell.vue'

const props = defineProps<{
  instance: WidgetInstance
  data: MagpieUsageData | null
  loading: boolean
  error: string
}>()
const emit = defineEmits<{ refresh: [] }>()

/**
 * magpie_cache 的 'usage' 条目是控制台用量接口的整包快照
 * {usage:{today:{...},'7d':{...},'30d':{...},all:{...}}}：
 * 每个时间窗显示总计 token（中文计量）+ 输入/输出明细。
 * 形状对不上时回落到通用渲染。
 */
interface TokenRow {
  key: string
  label: string
  total: string
  detail: string
}

const tokenRows = computed<TokenRow[]>(() => {
  const entries = props.data?.entries ?? {}
  const snapshot = (entries['usage']?.value ?? null) as
    | { usage?: Record<string, unknown> }
    | null
  const usage = snapshot?.usage
  if (!usage || typeof usage !== 'object') return []
  const rows: TokenRow[] = []
  for (const w of MAGPIE_WINDOWS) {
    const t = extractTokenTotals(usage[w.key])
    if (!t) continue
    const parts: string[] = []
    if (t.input !== null) parts.push(`入 ${formatTokensCn(t.input)}`)
    if (t.output !== null) parts.push(`出 ${formatTokensCn(t.output)}`)
    rows.push({
      key: w.key,
      label: w.label,
      total: `${formatTokensCn(t.total)} token`,
      detail: parts.join(' · '),
    })
  }
  return rows
})

const lines = computed(() => {
  const entries = props.data?.entries ?? {}
  return Object.entries(entries)
    .slice(0, 4)
    .map(([key, entry]) => ({ key, text: summarize(entry.value) }))
})

function summarize(value: unknown): string {
  if (value === null || value === undefined) return '—'
  if (typeof value === 'number' || typeof value === 'string' || typeof value === 'boolean') {
    return String(value)
  }
  if (Array.isArray(value)) return `${value.length} 项`
  if (typeof value === 'object') {
    const parts = Object.entries(value as Record<string, unknown>)
      .filter(([, v]) => ['number', 'string', 'boolean'].includes(typeof v))
      .slice(0, 3)
      .map(([k, v]) => `${k} ${v}`)
    return parts.length ? parts.join(' · ') : '详情见控制台'
  }
  return '—'
}
</script>

<template>
  <WidgetShell
    title="magpie 用量"
    :loading="loading"
    :error="error"
    @refresh="emit('refresh')"
  >
    <template v-if="data">
      <div v-if="!data.configured" class="empty">
        <span class="faint">—</span>
        <span class="small muted">
          用量缓存未配置。{{ data.note }}，配置后这里显示概览。
        </span>
      </div>
      <template v-else>
        <div v-if="tokenRows.length" class="list">
          <div v-for="row in tokenRows" :key="row.key" class="row">
            <span class="key muted small">{{ row.label }}</span>
            <span class="value token-value">{{ row.total }}</span>
            <span v-if="row.detail" class="detail faint small">{{ row.detail }}</span>
          </div>
        </div>
        <div v-else class="list">
          <div v-for="line in lines" :key="line.key" class="row">
            <span class="key muted small">{{ line.key }}</span>
            <span class="value">{{ line.text }}</span>
          </div>
        </div>
        <div class="foot faint small">
          {{ data.note }}
          <span v-if="data.fetchedAt">· 更新于 {{ relativeTime(data.fetchedAt) }}</span>
        </div>
      </template>
    </template>
    <div v-else class="faint small">加载中…</div>
  </WidgetShell>
</template>

<style scoped>
.list {
  flex: 1;
  overflow-y: auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
  justify-content: center;
}
.row {
  display: flex;
  align-items: baseline;
  gap: 10px;
  padding: 2.5px 0;
  font-size: 13.5px;
}
.row .key {
  flex: none;
  max-width: 40%;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.row .value {
  flex: 1;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  font-variant-numeric: tabular-nums;
}
.token-value {
  font-weight: 700;
  flex: none;
}
.detail {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.foot {
  margin-top: 6px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.empty {
  display: flex;
  flex-direction: column;
  gap: 3px;
  justify-content: center;
  flex: 1;
}
</style>
