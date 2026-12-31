<script setup lang="ts">
import { onActivated, onDeactivated, onMounted, onUnmounted, ref } from 'vue'
import { ApiError } from '../api'
import { fmtDue, isOverdue, todoApi, type TodoSummary } from '../todo-api'

// 首页待办小组件：今日/逾期计数 + 前几条。点击任意处 emit('open')，
// 由整合者在 HomeView/App 里切到待办页。
const emit = defineEmits<{ open: [] }>()

const summary = ref<TodoSummary | null>(null)
const failed = ref(false)
let timer: number | undefined
let disposed = false
let inFlight = false
let active = true
onDeactivated(() => { active = false })
onActivated(() => { active = true; void load() })

async function load() {
  if (disposed || inFlight) return
  inFlight = true
  try {
    const next = await todoApi.summary()
    if (disposed) return
    summary.value = next
    failed.value = false
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      disposed = true
      if (timer) window.clearInterval(timer)
    }
    failed.value = true // 有旧数据保留显示 + stale 标识，无数据显示失败
  } finally {
    inFlight = false
  }
}
onMounted(() => {
  void load()
  timer = window.setInterval(() => {
    if (!document.hidden && active) void load()
  }, 60_000)
})
onUnmounted(() => {
  disposed = true
  if (timer) window.clearInterval(timer)
})
</script>

<template>
  <section class="todo-widget glass" @click="emit('open')">
    <header>
      <span class="title">☀ 待办</span>
      <span v-if="summary" class="counts">
        <span>今日 {{ summary.myDayCount }}</span>
        <span v-if="summary.overdueCount" class="overdue">
          逾期 {{ summary.overdueCount }}
        </span>
        <span v-if="failed" class="overdue">数据可能已过期</span>
      </span>
    </header>
    <p v-if="failed && !summary" class="empty">待办加载失败，点开重试</p>
    <p v-else-if="!summary" class="empty"><span class="spinner" /> 加载中…</p>
    <p v-else-if="!summary.items.length" class="empty">今天没有待办，点开添加一条</p>
    <ul v-else>
      <li v-for="item in summary.items" :key="item.id">
        <span class="dot" :class="{ important: item.important }" aria-hidden="true" />
        <span class="item-title">{{ item.title }}</span>
        <span
          v-if="item.dueAt"
          class="due"
          :class="{ overdue: isOverdue({ dueAt: item.dueAt, doneAt: '' }) }"
        >
          {{ fmtDue(item.dueAt) }}
        </span>
        <span v-if="item.important" class="star" aria-label="重要">★</span>
      </li>
    </ul>
  </section>
</template>

<style scoped>
.todo-widget {
  /* 与 ServiceCards(30) / WidgetGrid(28) / 分组(30) 统一的纵向节奏 */
  margin-top: 28px;
  min-height: 132px;
  box-sizing: border-box;
  padding: 16px 18px;
  cursor: pointer;
  transition: background 0.15s ease;
}
.todo-widget:hover {
  background: var(--surface-hover);
}
header {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 10px;
}
.title {
  font-weight: 650;
  font-size: 15px;
}
.counts {
  display: inline-flex;
  gap: 10px;
  font-size: 13px;
  color: var(--text-2);
}
.counts .overdue {
  color: var(--red);
  font-weight: 600;
}
.empty {
  margin: 4px 0 2px;
  color: var(--text-3);
  font-size: 13.5px;
}
ul {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 7px;
}
li {
  display: flex;
  align-items: center;
  gap: 9px;
  font-size: 14px;
  min-width: 0;
}
.dot {
  flex: none;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  border: 1.5px solid var(--text-3);
}
.dot.important {
  border-color: var(--amber);
  background: var(--amber);
}
.item-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.due {
  flex: none;
  font-size: 12.5px;
  color: var(--text-2);
}
.due.overdue {
  color: var(--red);
  font-weight: 600;
}
.star {
  flex: none;
  color: var(--amber);
  font-size: 13px;
}
@media (max-width: 720px) {
  .todo-widget {
    margin-top: 22px;
  }
}

@media (max-width: 760px) {
  .todo-widget {
    padding: 14px;
  }
  header {
    flex-wrap: wrap;
    gap: 4px 12px;
    margin-bottom: 8px;
  }
  .counts {
    flex-wrap: wrap;
    gap: 4px 10px;
  }
  .empty {
    display: flex;
    align-items: center;
    min-height: 40px;
    margin: 0;
  }
  ul {
    gap: 4px;
  }
  li {
    min-height: 28px;
    font-size: 13.5px;
    gap: 8px;
  }
  .due {
    white-space: nowrap;
    font-size: 12px;
  }
}

</style>
