<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api, ApiError } from '../api'
import type { Alerts } from '../types'

const emit = defineEmits<{ navigate: [tab: 'certs' | 'github'] }>()
const alerts = ref<Alerts | null>(null)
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

const hasAlerts = computed(
  () =>
    !!alerts.value &&
    (alerts.value.certExpiring.length > 0 || alerts.value.githubNew.length > 0),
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
  </div>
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
.alert-item .dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--red);
  flex: none;
}
</style>
