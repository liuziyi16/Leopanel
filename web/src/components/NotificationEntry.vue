<script setup lang="ts">
import { computed, onActivated, onMounted, onUnmounted, ref } from 'vue'
import { ApiError, peekSnapshot } from '../api'
import {
  NOTIFICATION_CATEGORY_LABELS,
  notificationsApi,
  type NotificationSummary,
  type PanelNotification,
} from '../notifications-api'

const emit = defineEmits<{ navigate: [tab: 'notifications'] }>()
const summary = ref<NotificationSummary | null>(
  peekSnapshot<NotificationSummary>('/api/notifications/summary'),
)
/* A4：加载失败不冒充「没有通知」；有快照保留并标 stale，无快照显示失败入口 */
const loadFailed = ref(false)
let timer: number | undefined
let disposed = false
let inFlight = false

async function load() {
  if (disposed || inFlight) return
  inFlight = true
  try {
    const next = await notificationsApi.summary()
    if (!disposed) {
      summary.value = next
      loadFailed.value = false
    }
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      disposed = true
      if (timer) window.clearInterval(timer)
    } else if (!disposed) {
      loadFailed.value = true
    }
    // 失败保留旧摘要，不闪烁消失
  } finally {
    inFlight = false
  }
}
function onVisibility() {
  if (!document.hidden) void load()
}
onMounted(() => {
  void load()
  timer = window.setInterval(() => {
    if (!document.hidden) void load()
  }, 60_000)
  document.addEventListener('visibilitychange', onVisibility)
})
// 首页 KeepAlive 保活：从控制台改完置顶/已读回来立刻刷新，不等 60s 轮询
onActivated(() => void load())
onUnmounted(() => {
  disposed = true
  if (timer) window.clearInterval(timer)
  document.removeEventListener('visibilitychange', onVisibility)
})

const unread = computed(() => summary.value?.unreadTotal ?? 0)
const pinnedTotal = computed(() => summary.value?.pinnedTotal ?? 0)
const pinnedMore = computed(() => summary.value?.pinnedMore ?? 0)
const pinned = computed(() => summary.value?.pinned ?? [])
const latest = computed(() => summary.value?.latest ?? [])
const visible = computed(
  () => unread.value > 0 || pinnedTotal.value > 0 || loadFailed.value,
)
const headline = computed(() => {
  if (unread.value > 0 && pinnedTotal.value > 0)
    return `${unread.value} 条未读通知 · 📌 ${pinnedTotal.value} 条置顶`
  if (pinnedTotal.value > 0) return `📌 ${pinnedTotal.value} 条置顶通知`
  return `${unread.value} 条未读通知`
})

function pinLabel(n: PanelNotification): string {
  const cat = NOTIFICATION_CATEGORY_LABELS[n.category] ?? n.category
  if (n.categoryPinned && n.pinned) return `📌 ${cat}类置顶 · 本条置顶`
  if (n.categoryPinned) return `📌 ${cat}类置顶`
  return '📌 本条置顶'
}
</script>

<template>
  <button
    v-if="visible"
    class="notify-entry"
    @click="loadFailed && !summary ? load() : emit('navigate', 'notifications')"
  >
    <span class="bell" aria-hidden="true">{{ loadFailed && !summary ? '⚠️' : unread > 0 ? '🔔' : '📌' }}</span>
    <span class="entry-text">
      <strong v-if="loadFailed && !summary">通知加载失败，点击重试</strong>
      <strong v-else>{{ headline }}{{ loadFailed ? '（数据可能已过期）' : '' }}</strong>
      <span
        v-for="n in pinned"
        :key="`pin-${n.id}`"
        class="entry-latest entry-pinned"
        :class="{ 'is-read': n.read }"
      >
        <span class="pin-tag">{{ pinLabel(n) }}</span>
        [{{ NOTIFICATION_CATEGORY_LABELS[n.category] ?? n.category }}] {{ n.title }}
        <span v-if="n.read" class="read-tag">已读</span>
      </span>
      <span v-if="pinnedMore > 0" class="entry-latest entry-more">
        还有 {{ pinnedMore }} 条置顶，去通知中心查看
      </span>
      <span v-for="n in latest" :key="n.id" class="entry-latest">
        [{{ NOTIFICATION_CATEGORY_LABELS[n.category] ?? n.category }}] {{ n.title }}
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
.entry-pinned {
  color: var(--text);
}
.entry-pinned.is-read {
  color: var(--text-2);
}
.pin-tag {
  color: var(--amber);
  font-weight: 650;
}
.read-tag {
  color: var(--text-3);
  font-size: 11.5px;
  border: 1px solid var(--border);
  border-radius: 999px;
  padding: 0 6px;
  margin-left: 4px;
}
.entry-more {
  color: var(--amber);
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
