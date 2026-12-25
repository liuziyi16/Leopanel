<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ApiError, peekSnapshot } from '../api'
import {
  NOTIFICATION_CATEGORY_LABELS,
  notificationsApi,
  type NotificationSummary,
} from '../notifications-api'

const emit = defineEmits<{ navigate: [tab: 'notifications'] }>()
const summary = ref<NotificationSummary | null>(
  peekSnapshot<NotificationSummary>('/api/notifications/summary'),
)
let timer: number | undefined
let disposed = false
let inFlight = false

async function load() {
  if (disposed || inFlight) return
  inFlight = true
  try {
    const next = await notificationsApi.summary()
    if (!disposed) summary.value = next
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      disposed = true
      if (timer) window.clearInterval(timer)
    }
    // 失败保留旧摘要，不闪烁消失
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

const unread = computed(() => summary.value?.unreadTotal ?? 0)
const latest = computed(() => summary.value?.latest ?? [])
</script>

<template>
  <button v-if="unread > 0" class="notify-entry" @click="emit('navigate', 'notifications')">
    <span class="bell" aria-hidden="true">🔔</span>
    <span class="entry-text">
      <strong>{{ unread }} 条未读通知</strong>
      <span v-for="n in latest" :key="n.id" class="entry-latest">
        <span v-if="n.pinned" aria-label="置顶">📌 </span>[{{ NOTIFICATION_CATEGORY_LABELS[n.category] ?? n.category }}] {{ n.title }}
      </span>
    </span>
    <span class="entry-arrow" aria-hidden="true">›</span>
  </button>
</template>

<style scoped>
.notify-entry {
  display: flex;
  align-items: center;
  gap: 12px;
  width: 100%;
  margin: 14px 0 2px;
  padding: 12px 16px;
  border: 1px solid color-mix(in srgb, var(--accent) 40%, transparent);
  background: var(--surface);
  color: var(--text);
  border-radius: var(--radius-sm);
  backdrop-filter: blur(12px);
  text-align: left;
  cursor: pointer;
  transition: background 0.15s ease;
}
.notify-entry:hover {
  background: var(--surface-hover);
}
.bell {
  font-size: 20px;
  flex: none;
}
.entry-text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
  font-size: 14px;
}
.entry-latest {
  color: var(--text-2);
  font-size: 13px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.entry-arrow {
  font-size: 20px;
  color: var(--text-3);
  flex: none;
}
@media (max-width: 720px) {
  .notify-entry {
    margin-top: 12px;
    padding: 12px 14px;
    min-height: 56px;
  }
}
</style>
