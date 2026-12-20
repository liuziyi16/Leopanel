<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api, ApiError, peekSnapshot } from '../api'
import {
  importantDateDisplayTitle,
  importantDateTypeIcon,
  normalizeImportantDates,
  sortImportantDates,
  type ImportantDate,
} from '../important-dates-api'
import type { Alerts } from '../types'
import ImportantDatesModal from './ImportantDatesModal.vue'

const emit = defineEmits<{ navigate: [tab: 'certs' | 'github'] }>()
const alerts = ref<Alerts | null>(peekSnapshot<Alerts>('/api/alerts'))
let timer: number | undefined
let disposed = false
let inFlight = false

async function load() {
  if (disposed || inFlight) return
  inFlight = true
  try {
    const next = await api.alerts()
    if (!disposed) alerts.value = next
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      disposed = true
      if (timer) window.clearInterval(timer)
    }
    // 失败保留旧提醒，不闪烁消失
  } finally {
    inFlight = false
  }
}
onMounted(() => {
  void load()
  timer = window.setInterval(() => {
    if (!document.hidden) void load()
  }, 60_000)
})
onUnmounted(() => {
  disposed = true
  if (timer) window.clearInterval(timer)
})

/** 提醒窗口内的重要日期（老后端无此字段时为空） */
const importantDates = computed<ImportantDate[]>(() =>
  sortImportantDates(normalizeImportantDates(alerts.value?.importantDates ?? [])),
)
const importantDatesOpen = ref(false)

function importantDateText(item: ImportantDate): string {
  const title = importantDateDisplayTitle(item)
  const base = item.isToday
    ? `${title} 就是今天`
    : item.daysRemaining > 0
      ? `${title} 还有 ${item.daysRemaining} 天`
      : `${title} ${-item.daysRemaining} 天前`
  return item.tip ? `${base} · ${item.tip}` : base
}

const hasAlerts = computed(
  () =>
    !!alerts.value &&
    (alerts.value.certExpiring.length > 0 ||
      alerts.value.githubNew.length > 0 ||
      importantDates.value.length > 0),
)
</script>

<template>
  <div v-if="hasAlerts && alerts" class="alerts-bar">
    <button
      v-for="c in alerts.certExpiring"
      :key="`cert-${c.domain}`"
      class="alert-item"
      :class="c.daysLeft <= 15 ? 'danger' : 'warn'"
      @click="emit('navigate', 'certs')"
    >
      <span aria-hidden="true">🔒</span>
      <span>
        {{ c.label || c.domain }} 证书
        <template v-if="c.daysLeft < 0">已过期 {{ -c.daysLeft }} 天</template>
        <template v-else>还有 {{ c.daysLeft }} 天到期</template>
      </span>
    </button>
    <button
      v-for="g in alerts.githubNew"
      :key="`gh-${g.fullName}`"
      class="alert-item info"
      @click="emit('navigate', 'github')"
    >
      <span class="dot" aria-hidden="true" />
      <span>{{ g.fullName }} 发布了 {{ g.latestTag }}</span>
    </button>
    <button
      v-for="d in importantDates"
      :key="`date-${d.id}`"
      class="alert-item"
      :class="d.isToday ? 'important-today' : 'warn'"
      title="打开重要日期管理"
      @click="importantDatesOpen = true"
    >
      <span aria-hidden="true">{{ importantDateTypeIcon(d.type) }}</span>
      <span>{{ importantDateText(d) }}</span>
    </button>
  </div>

  <ImportantDatesModal
    v-if="importantDatesOpen"
    @close="importantDatesOpen = false"
    @changed="load"
  />
</template>

<style scoped>
.alerts-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin: 14px 0 2px;
}
.alert-item {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--text);
  border-radius: 999px;
  padding: 5px 14px;
  font-size: 13px;
  backdrop-filter: blur(12px);
  transition: background 0.15s ease;
}
.alert-item:hover {
  background: var(--surface-hover);
}
.alert-item.danger {
  border-color: rgba(220, 38, 38, 0.45);
  color: var(--red);
  font-weight: 600;
}
.alert-item.warn {
  border-color: rgba(217, 119, 6, 0.45);
  color: var(--amber);
}
.alert-item.important-today {
  border-color: var(--accent);
  background: var(--accent-soft);
  color: var(--accent);
  font-weight: 650;
}
@media (max-width: 720px) {
  .alerts-bar {
    gap: 8px;
    margin-top: 12px;
  }
  .alert-item {
    /* 原 padding 5px/13px 字 => 高约 30px，触控不足；长域名/仓库名还会溢出 */
    min-height: 44px;
    max-width: 100%;
    padding: 9px 14px;
    border-radius: 18px;
    font-size: 13.5px;
    line-height: 1.45;
    text-align: left;
  }
  .alert-item > span:last-child {
    min-width: 0;
    overflow-wrap: anywhere;
  }
}
.alert-item .dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--red);
  flex: none;
}
</style>
