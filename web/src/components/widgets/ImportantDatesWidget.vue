<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  countdownLabel,
  fmtImportantDate,
  importantDateDisplayTitle,
  importantDateTypeIcon,
  importantDateTypeLabel,
  isWithinRemindWindow,
  normalizeImportantDates,
  ruleSummary,
  sortImportantDates,
  type ImportantDate,
} from '../../important-dates-api'
import type { ImportantDatesData, WidgetInstance } from '../../widget-api'
import ImportantDatesModal from '../ImportantDatesModal.vue'
import WidgetShell from './WidgetShell.vue'

/**
 * 重要日期小组件：按距下一次发生天数排序的倒计时列表。
 * 点击卡片（或空状态「添加」）打开管理弹窗；增删改后强制刷新取数。
 * 1x1 只突出最近一个，2x1 显示前 3 个，2x2 显示可滚动全列表。
 */
const props = defineProps<{
  instance: WidgetInstance
  data: ImportantDatesData | null
  loading: boolean
  error: string
}>()
const emit = defineEmits<{ refresh: [] }>()

const size = computed(() => props.instance.size || '2x1')
const items = computed<ImportantDate[]>(() =>
  sortImportantDates(normalizeImportantDates(props.data?.items ?? [])),
)
const visible = computed(() =>
  size.value === '2x1' ? items.value.slice(0, 3) : items.value,
)
const nearest = computed(() => items.value[0] ?? null)
const hasToday = computed(() => items.value.some((i) => i.isToday))

const modalOpen = ref(false)
const modalStartInAdd = ref(false)
function openModal(startInAdd = false) {
  modalStartInAdd.value = startInAdd
  modalOpen.value = true
}
function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Enter' || e.key === ' ') {
    e.preventDefault()
    openModal(items.value.length === 0)
  }
}
</script>

<template>
  <WidgetShell
    :class="`size-${instance.size.replace('x', '-')}`"
    title="重要日期"
    :status="hasToday ? 'warn' : 'none'"
    :loading="loading"
    :error="error"
    @refresh="emit('refresh')"
  >
    <div
      v-if="data"
      class="body"
      role="button"
      tabindex="0"
      aria-label="打开重要日期管理"
      title="点击管理重要日期"
      @click="openModal(items.length === 0)"
      @keydown="onKeydown"
    >
      <!-- 空状态 -->
      <div v-if="!items.length" class="empty">
        <span class="empty-icon" aria-hidden="true">🎂</span>
        <span class="small muted">还没有，添加后提醒</span>
        <button class="btn btn-sm btn-primary" @click.stop="openModal(true)">
          ＋ 添加
        </button>
      </div>

      <!-- 1x1：突出最近一个 -->
      <div v-else-if="size === '1x1' && nearest" class="mini dyn-host">
        <div class="mini-title">
          <span aria-hidden="true">{{ importantDateTypeIcon(nearest.type) }}</span>
          <span class="mini-name">{{ importantDateDisplayTitle(nearest) }}</span>
        </div>
        <div class="mini-count" :class="{ today: nearest.isToday }">
          <template v-if="nearest.isToday">今天</template>
          <template v-else>
            {{ Math.abs(nearest.daysRemaining) }}
            <span class="mini-unit">{{ nearest.daysRemaining > 0 ? '天后' : '天前' }}</span>
          </template>
        </div>
        <div class="faint small mini-sub dyn-wrap">
          {{ fmtImportantDate(nearest.nextDate) }}
          <template v-if="ruleSummary(nearest)"> · {{ ruleSummary(nearest) }}</template>
        </div>
        <div
          v-if="nearest.tip && isWithinRemindWindow(nearest)"
          class="small mini-tip dyn-wrap"
        >
          💡 {{ nearest.tip }}
        </div>
        <div v-if="items.length > 1" class="faint small mini-more">还有 {{ items.length - 1 }} 个日期</div>
      </div>

      <!-- 2x1 / 2x2：倒计时列表 -->
      <div v-else class="list">
        <div
          v-for="item in visible"
          :key="item.id"
          class="row dyn-host"
          :class="{ today: item.isToday, past: item.daysRemaining < 0 }"
        >
          <span class="row-icon" aria-hidden="true">
            {{ importantDateTypeIcon(item.type) }}
          </span>
          <div class="row-main">
            <div class="row-title">
              <span class="title-text">{{ item.title }}</span>
              <span v-if="item.who && !item.title.includes(item.who)" class="who">
                {{ item.who }}
              </span>
              <span v-if="size === '2x2'" class="chip">
                {{ importantDateTypeLabel(item.type) }}
              </span>
            </div>
            <div class="faint small row-sub dyn-wrap">
              {{ fmtImportantDate(item.nextDate) }}
              <template v-if="ruleSummary(item)"> · {{ ruleSummary(item) }}</template>
            </div>
            <div v-if="item.tip && isWithinRemindWindow(item)" class="small row-tip dyn-wrap">
              💡 {{ item.tip }}
            </div>
          </div>
          <span class="countdown" :class="{ today: item.isToday }">
            {{ countdownLabel(item) }}
          </span>
        </div>
        <div v-if="items.length > visible.length" class="faint small more">
          还有 {{ items.length - visible.length }} 个，点击查看全部
        </div>
      </div>
    </div>
    <div v-else class="faint small">加载中…</div>
  </WidgetShell>

  <ImportantDatesModal
    v-if="modalOpen"
    :start-in-add="modalStartInAdd"
    @close="modalOpen = false"
    @changed="emit('refresh')"
  />
</template>

<style scoped>
.body {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  cursor: pointer;
  border-radius: 8px;
  outline: none;
}
.body:focus-visible {
  box-shadow: 0 0 0 2px var(--accent);
}
.empty {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 7px;
  text-align: center;
}
.empty-icon {
  font-size: 26px;
  line-height: 1;
}
.mini {
  flex: 1;
  display: flex;
  flex-direction: column;
  justify-content: center;
  min-height: 0;
}
.mini-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13.5px;
  font-weight: 650;
}
.mini-name {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.mini-count {
  font-size: 36px;
  font-weight: 750;
  line-height: 1.12;
  font-variant-numeric: tabular-nums;
}
.mini-count.today {
  color: var(--accent);
}
.mini-unit {
  font-size: 14px;
  font-weight: 600;
  color: var(--text-2);
}
.mini-sub {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.list {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.row {
  display: flex;
  align-items: center;
  gap: 9px;
  padding: 5px 8px;
  border-radius: 10px;
}
.row.today {
  background: var(--accent-soft);
  box-shadow: inset 0 0 0 1px var(--accent);
}
.row.past {
  opacity: 0.62;
}
.row-icon {
  font-size: 18px;
  flex: none;
  width: 24px;
  text-align: center;
}
.row-main {
  flex: 1;
  min-width: 0;
}
.row-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 14px;
  font-weight: 620;
}
.title-text {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.who {
  color: var(--text-3);
  font-size: 12.5px;
  font-weight: 500;
  white-space: nowrap;
}
.mini-tip,
.row-tip {
  color: var(--accent);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.row-sub {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.countdown {
  flex: none;
  font-weight: 700;
  font-size: 13.5px;
  font-variant-numeric: tabular-nums;
  color: var(--text-2);
}
.countdown.today {
  color: var(--accent);
}
.more {
  padding: 2px 8px;
}

@media (max-width: 760px) {
  .list { overscroll-behavior: contain; max-height: 220px; }
  .row { gap: 8px; padding: 6px; min-width: 0; }
  .row-icon { width: 22px; font-size: 17px; }
  .row-title { min-width: 0; font-size: 13.5px; }
  .title-text { min-width: 0; }
  .who { overflow: hidden; text-overflow: ellipsis; min-width: 0; }
  .row-title .chip { flex: none; padding: 1px 7px; font-size: 11.5px; }
  .countdown { font-size: 13px; white-space: nowrap; }
  /* 1x1：标题+大字+日期+提醒已占满，收小大字并藏「还有 N 个」防裁切 */
  .mini-count { font-size: 30px; }
  .mini-more { display: none; }
  .mini-sub, .mini-tip { font-size: 12.5px; }
  .empty .btn { min-height: 40px; padding: 6px 16px; }
}

</style>
