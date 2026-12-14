<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { ApiError } from '../../api'
import { panelSettings } from '../../composables/useSettings'
import { isImeComposing } from '../../utils'
import { errorText, toast } from '../../composables/useToast'
import {
  countdownLabel,
  importantDateDisplayTitle,
  importantDateTypeIcon,
  importantDatesApi,
  type ImportantDate,
} from '../../important-dates-api'
import { toLunar } from '../../lunar'
import { dueDateStr, todayStr, todoApi, type Todo } from '../../todo-api'
import type { CalendarWidgetData, WidgetInstance } from '../../widget-api'
import WidgetShell from './WidgetShell.vue'

/**
 * 日历小组件：月历网格 + 农历小字 + 待办截止点 + 重要日期整格紫色底（nextDate 当天）。
 * weekStart/showLunar 以后端 data 为准，缺失时回落全局设置/默认；
 * 待办走 todo-api（计划内 + 我的一天合并去重），点日期看当天待办并可快速添加。
 */
const props = defineProps<{
  instance: WidgetInstance
  data: CalendarWidgetData | null
  loading: boolean
  error: string
}>()
const emit = defineEmits<{ refresh: [] }>()

const size = computed(() => props.instance.size || '2x2')
const weekStart = computed(
  () => props.data?.weekStart ?? panelSettings.value?.calendarWeekStart ?? 'monday',
)
const showLunar = computed(() => props.data?.showLunar !== false && size.value === '2x2')

function parseToday(): Date {
  const t = props.data?.today
  if (t && /^\d{4}-\d{2}-\d{2}$/.test(t)) {
    const [y, m, d] = t.split('-').map(Number)
    return new Date(y, m - 1, d)
  }
  return new Date()
}
const today = ref(parseToday())
const viewYear = ref(today.value.getFullYear())
const viewMonth = ref(today.value.getMonth()) // 0-11
const navigated = ref(false)
// 后端 today 到达后校准一次（用户已翻月则不打扰）
watch(
  () => props.data?.today,
  () => {
    today.value = parseToday()
    if (!navigated.value) {
      viewYear.value = today.value.getFullYear()
      viewMonth.value = today.value.getMonth()
    }
  },
)

function shiftMonth(delta: number) {
  navigated.value = true
  const d = new Date(viewYear.value, viewMonth.value + delta, 1)
  viewYear.value = d.getFullYear()
  viewMonth.value = d.getMonth()
  selected.value = null
}
function backToToday() {
  navigated.value = false
  today.value = parseToday()
  viewYear.value = today.value.getFullYear()
  viewMonth.value = today.value.getMonth()
  selected.value = null
}
const isCurrentMonth = computed(
  () => viewYear.value === today.value.getFullYear() && viewMonth.value === today.value.getMonth(),
)
const title = computed(() => `日历 · ${viewYear.value}年${viewMonth.value + 1}月`)
const todayLunar = computed(() => toLunar(today.value))

const weekdayLabels = computed(() =>
  weekStart.value === 'monday'
    ? ['一', '二', '三', '四', '五', '六', '日']
    : ['日', '一', '二', '三', '四', '五', '六'],
)

interface Cell {
  date: Date
  key: string
  inMonth: boolean
  isToday: boolean
  lunarLabel: string
  todoCount: number
  hasOverdue: boolean
  importantCount: number
  importantTitles: string
}

const todos = ref<Todo[]>([])
const todosLoaded = ref(false)

function flatten(list: Todo[], out: Todo[] = []): Todo[] {
  for (const t of list) {
    out.push(t)
    if (t.children?.length) flatten(t.children, out)
  }
  return out
}

let todosInFlight = false
let disposed = false
async function loadTodos() {
  if (disposed || todosInFlight) return
  todosInFlight = true
  try {
    const [planned, myDay] = await Promise.all([
      todoApi.list('planned'),
      todoApi.list('myday'),
    ])
    if (disposed) return
    const byId = new Map<number, Todo>()
    for (const t of [...flatten(planned.todos), ...flatten(myDay.todos)]) {
      if (!t.doneAt && !t.deletedAt) byId.set(t.id, t)
    }
    todos.value = [...byId.values()]
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      disposed = true
      if (refreshTimer) window.clearInterval(refreshTimer)
    }
    // 待办拉不到时保留旧圆点；首次失败则无圆点照常显示日历
  } finally {
    todosInFlight = false
    if (!disposed) todosLoaded.value = true
  }
}
/* ---------- 重要日期圆点：按 nextDate 标记，接口缺失时静默无点 ---------- */
const importantDates = ref<ImportantDate[]>([])
let importantInFlight = false
async function loadImportantDates() {
  if (disposed || importantInFlight) return
  importantInFlight = true
  try {
    const list = await importantDatesApi.list()
    if (!disposed) importantDates.value = list
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) disposed = true
    // 拉不到保留旧圆点；首次失败则无重要日期点照常显示日历
  } finally {
    importantInFlight = false
  }
}

let refreshTimer: number | undefined
onMounted(() => {
  void loadTodos()
  void loadImportantDates()
  refreshTimer = window.setInterval(() => {
    if (!document.hidden) {
      void loadTodos()
      void loadImportantDates()
    }
  }, 60_000)
})
onUnmounted(() => {
  disposed = true
  if (refreshTimer) window.clearInterval(refreshTimer)
})
// 小组件数据轮询 tick（data 信封变化）时同步刷新待办/重要日期圆点
watch(
  () => props.data,
  () => {
    void loadTodos()
    void loadImportantDates()
  },
)

const todosByDate = computed(() => {
  const map = new Map<string, Todo[]>()
  for (const t of todos.value) {
    const dates = new Set<string>()
    if (t.dueAt) dates.add(dueDateStr(t.dueAt))
    if (t.myDayDate) dates.add(t.myDayDate)
    for (const d of dates) {
      if (!d) continue
      const list = map.get(d) ?? []
      list.push(t)
      map.set(d, list)
    }
  }
  return map
})

const importantByDate = computed(() => {
  const map = new Map<string, ImportantDate[]>()
  for (const item of importantDates.value) {
    if (!item.nextDate) continue
    const list = map.get(item.nextDate) ?? []
    list.push(item)
    map.set(item.nextDate, list)
  }
  return map
})

const cells = computed<Cell[]>(() => {
  const first = new Date(viewYear.value, viewMonth.value, 1)
  // 网格首日：回退到本周起始日
  const dow = first.getDay() // 0=周日
  const lead = weekStart.value === 'monday' ? (dow + 6) % 7 : dow
  const start = new Date(viewYear.value, viewMonth.value, 1 - lead)
  const todayKey = todayStr(today.value)
  const out: Cell[] = []
  for (let i = 0; i < 42; i++) {
    const date = new Date(start.getFullYear(), start.getMonth(), start.getDate() + i)
    const key = todayStr(date)
    const dayTodos = todosByDate.value.get(key) ?? []
    out.push({
      date,
      key,
      inMonth: date.getMonth() === viewMonth.value,
      isToday: key === todayKey,
      lunarLabel: showLunar.value ? (toLunar(date)?.label ?? '') : '',
      todoCount: dayTodos.length,
      hasOverdue: dayTodos.some((t) => t.dueAt && dueDateStr(t.dueAt) === key && key < todayKey),
      importantCount: importantByDate.value.get(key)?.length ?? 0,
      importantTitles: (importantByDate.value.get(key) ?? [])
        .map((i) => importantDateDisplayTitle(i))
        .join('、'),
    })
  }
  return out
})

/** 日期格悬停详情 pill 文案：重要日期标题 + 待办数（原仅重要标题挂 title） */
function cellDetail(cell: Cell): string {
  const parts: string[] = []
  if (cell.importantTitles) parts.push(cell.importantTitles)
  if (cell.todoCount) parts.push(`${cell.todoCount} 项待办${cell.hasOverdue ? '（含逾期）' : ''}`)
  return parts.join(' · ')
}

const monthTodoCount = computed(() => {
  const prefix = `${viewYear.value}-${String(viewMonth.value + 1).padStart(2, '0')}-`
  const ids = new Set<number>() // 同一待办 due+myDay 同月只计一次
  for (const [date, list] of todosByDate.value) {
    if (date.startsWith(prefix)) for (const t of list) ids.add(t.id)
  }
  return ids.size
})

const todayImportant = computed(
  () => importantByDate.value.get(todayStr(today.value)) ?? [],
)

const monthImportantCount = computed(() => {
  const prefix = `${viewYear.value}-${String(viewMonth.value + 1).padStart(2, '0')}-`
  return importantDates.value.filter((i) => i.nextDate.startsWith(prefix)).length
})

/* ---------- 点选日期：当天待办 + 快速添加 ---------- */
const selected = ref<string | null>(null)
const selectedTodos = computed(() =>
  selected.value ? (todosByDate.value.get(selected.value) ?? []) : [],
)
const selectedImportant = computed(() =>
  selected.value ? (importantByDate.value.get(selected.value) ?? []) : [],
)
const selectedLabel = computed(() => {
  if (!selected.value) return ''
  const [y, m, d] = selected.value.split('-').map(Number)
  const lunar = toLunar(new Date(y, m - 1, d))
  return `${m}月${d}日${lunar ? ` · ${lunar.full}` : ''}`
})
const quickTitle = ref('')
const adding = ref(false)

function onCellClick(cell: Cell) {
  selected.value = selected.value === cell.key ? null : cell.key
  quickTitle.value = ''
}

async function quickAdd() {
  const titleText = quickTitle.value.trim()
  if (!titleText || !selected.value || adding.value) return
  adding.value = true
  try {
    const [y, m, d] = selected.value.split('-').map(Number)
    const due = new Date(y, m - 1, d, 9, 0, 0)
    await todoApi.create({ title: titleText, dueAt: due.toISOString() })
    quickTitle.value = ''
    await loadTodos()
    toast.success('待办已添加')
  } catch (e) {
    toast.error(`添加失败：${errorText(e)}`)
  } finally {
    adding.value = false
  }
}

function onRefresh() {
  emit('refresh')
  void loadTodos()
  void loadImportantDates()
}
</script>

<template>
  <WidgetShell :title="title" :loading="loading" :error="error" @refresh="onRefresh">
    <!-- 1x1 降级：只显示今天 -->
    <div v-if="size === '1x1'" class="mini">
      <div class="mini-day" :class="{ important: todayImportant.length }" :title="todayImportant.map((i) => importantDateDisplayTitle(i)).join('、') || undefined">{{ today.getDate() }}</div>
      <div class="mini-sub">
        {{ today.getMonth() + 1 }}月 · 周{{ '日一二三四五六'[today.getDay()] }}
      </div>
      <div v-if="todayLunar" class="mini-lunar">{{ todayLunar.full }}</div>
      <div v-if="todosLoaded" class="mini-todos faint small">
        本月 {{ monthTodoCount }} 项待办
        <template v-if="monthImportantCount">
          · {{ monthImportantCount }} 个重要日期
        </template>
      </div>
    </div>

    <template v-else>
      <div class="cal-nav">
        <button class="icon-btn nav-btn dyn-btn" style="--dyn-w: 2.2em" aria-label="上个月" @click="shiftMonth(-1)"><span aria-hidden="true">‹</span><span class="dyn-label" aria-hidden="true">上月</span></button>
        <span class="cal-lunar muted small" :title="todayLunar?.full">
          {{ todayLunar ? todayLunar.full : '' }}
        </span>
        <button
          v-if="!isCurrentMonth"
          class="btn btn-ghost btn-sm today-btn"
          @click="backToToday"
        >
          回到今天
        </button>
        <button class="icon-btn nav-btn dyn-btn" style="--dyn-w: 2.2em" aria-label="下个月" @click="shiftMonth(1)"><span aria-hidden="true">›</span><span class="dyn-label" aria-hidden="true">下月</span></button>
      </div>

      <div class="cal-grid" :class="{ compact: size === '2x1' }">
        <span v-for="w in weekdayLabels" :key="w" class="weekday">{{ w }}</span>
        <button
          v-for="cell in cells"
          :key="cell.key"
          type="button"
          class="cell"
          :class="{
            'other-month': !cell.inMonth,
            today: cell.isToday,
            important: cell.importantCount > 0,
            selected: selected === cell.key,
          }"
          :aria-label="`${cell.key}${cell.todoCount ? `，${cell.todoCount} 项待办` : ''}${cell.importantTitles ? `，重要日期：${cell.importantTitles}` : ''}`"
          @click="onCellClick(cell)"
        >
          <span v-if="cellDetail(cell)" class="cell-detail" aria-hidden="true">{{ cellDetail(cell) }}</span>
          <span class="cell-day">{{ cell.date.getDate() }}</span>
          <span v-if="cell.lunarLabel" class="cell-lunar">{{ cell.lunarLabel }}</span>
          <span v-if="cell.todoCount" class="cell-dots" aria-hidden="true">
            <i
              v-for="i in Math.min(cell.todoCount, 3)"
              :key="`todo-${i}`"
              :class="{ overdue: cell.hasOverdue }"
            />
          </span>
        </button>
      </div>

      <!-- 当天待办浮层 -->
      <div v-if="selected" class="day-panel">
        <div class="day-head">
          <span class="day-title">{{ selectedLabel }}</span>
          <button class="icon-btn" aria-label="关闭" @click="selected = null">✕</button>
        </div>
        <div class="day-todos">
          <div v-for="d in selectedImportant" :key="`date-${d.id}`" class="day-todo">
            <span aria-hidden="true">{{ importantDateTypeIcon(d.type) }}</span>
            <span class="day-todo-title" :title="d.tip || undefined">
              {{ importantDateDisplayTitle(d) }}
              <template v-if="d.tip"> · 💡{{ d.tip }}</template>
            </span>
            <span class="chip" :class="{ amber: d.isToday }">{{ countdownLabel(d) }}</span>
          </div>
          <div v-for="t in selectedTodos" :key="t.id" class="day-todo">
            <span v-if="t.important" class="star" aria-label="重要">★</span>
            <span class="day-todo-title">{{ t.title }}</span>
          </div>
          <div v-if="!selectedTodos.length && !selectedImportant.length" class="faint small">
            这一天没有待办
          </div>
        </div>
        <form class="quick-add" @submit.prevent="quickAdd" @keydown.enter="isImeComposing($event) && $event.preventDefault()">
          <input
            v-model="quickTitle"
            placeholder="添加待办到这一天…"
            maxlength="200"
            aria-label="快速添加待办"
          />
          <button class="btn btn-sm btn-primary" type="submit" :disabled="adding || !quickTitle.trim()">
            <span v-if="adding" class="spinner" />
            添加
          </button>
        </form>
      </div>
    </template>
  </WidgetShell>
</template>

<style scoped>
.mini {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  text-align: center;
  min-height: 0;
}
.mini-day {
  font-size: 38px;
  padding: 2px 14px;
  border-radius: 14px;
  font-weight: 750;
  line-height: 1.05;
  font-variant-numeric: tabular-nums;
}
.mini-sub {
  font-size: 13px;
  color: var(--text-2);
}
.mini-lunar {
  font-size: 12.5px;
  color: var(--text-3);
  margin-top: 2px;
}
.mini-todos {
  margin-top: 4px;
}

.cal-nav {
  display: flex;
  align-items: center;
  gap: 4px;
  margin-bottom: 4px;
}
.nav-btn {
  /* 宽度随「上月/下月」标签展开生长，借农历弹性空间；移动端下方定回 40px */
  width: auto;
  min-width: 26px;
  padding: 0 5px;
  height: 26px;
  font-size: 17px;
  line-height: 1;
}
/* 日期格详情：桌面悬停/聚焦时在格上方展开覆盖 pill（重要日期+待办数），
   不占网格布局；边缘两列向内对齐防被小组件外壳裁切。
   网格子元素 = 7 个星期标题 + 42 个日期格，故列位置用 nth-child 推算 */
.cell-detail {
  display: none;
}
@media (hover: hover) and (min-width: 721px) {
  .cell-detail {
    display: block;
    position: absolute;
    bottom: calc(100% + 3px);
    left: 50%;
    transform: translate(-50%, 3px);
    z-index: 5;
    width: max-content;
    max-width: 176px;
    padding: 4px 9px;
    border: 1px solid var(--border-strong);
    border-radius: 10px;
    background: var(--surface-solid);
    box-shadow: var(--shadow);
    color: var(--text);
    font-size: 11.5px;
    font-weight: 550;
    line-height: 1.4;
    text-align: left;
    overflow-wrap: anywhere;
    opacity: 0;
    visibility: hidden;
    pointer-events: none;
    transition: opacity 0.16s ease, transform 0.16s ease, visibility 0s linear 0.16s;
  }
  .cell:hover .cell-detail,
  .cell:focus-visible .cell-detail {
    opacity: 1;
    visibility: visible;
    transform: translate(-50%, 0);
    transition: opacity 0.16s ease, transform 0.16s ease, visibility 0s;
  }
  /* 左两列（子元素 8/15… 与 9/16…）左对齐，右两列（13/20… 与 14/21…）右对齐 */
  .cell:nth-child(7n + 8) .cell-detail,
  .cell:nth-child(7n + 9) .cell-detail {
    left: 0;
    transform: translate(0, 3px);
  }
  .cell:nth-child(7n + 8):hover .cell-detail,
  .cell:nth-child(7n + 8):focus-visible .cell-detail,
  .cell:nth-child(7n + 9):hover .cell-detail,
  .cell:nth-child(7n + 9):focus-visible .cell-detail {
    transform: translate(0, 0);
  }
  .cell:nth-child(7n + 13) .cell-detail,
  .cell:nth-child(7n) .cell-detail {
    left: auto;
    right: 0;
    transform: translate(0, 3px);
  }
  .cell:nth-child(7n + 13):hover .cell-detail,
  .cell:nth-child(7n + 13):focus-visible .cell-detail,
  .cell:nth-child(7n):hover .cell-detail,
  .cell:nth-child(7n):focus-visible .cell-detail {
    transform: translate(0, 0);
  }
}
@media (prefers-reduced-motion: reduce) {
  .cell-detail {
    transition: none;
  }
}
.cal-lunar {
  flex: 1;
  text-align: center;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.today-btn {
  padding: 2px 8px;
  font-size: 12.5px;
}

.cal-grid {
  flex: 1;
  min-height: 0;
  display: grid;
  grid-template-columns: repeat(7, 1fr);
  grid-template-rows: auto repeat(6, 1fr);
  gap: 1px;
}
.weekday {
  text-align: center;
  font-size: 11px;
  color: var(--text-3);
  padding: 1px 0 3px;
}
.cell {
  position: relative;
  border: none;
  background: transparent;
  color: var(--text);
  border-radius: 8px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 0;
  padding: 1px 0;
  min-height: 0;
  line-height: 1.15;
}
.cell:hover {
  background: var(--chip-bg);
}
/* 重要日期：整格紫色底 + 紫色描边，一眼可辨（与待办点/逾期点区分） */
.cell.important {
  background: rgba(147, 51, 234, 0.2);
  box-shadow: inset 0 0 0 1px rgba(147, 51, 234, 0.55);
  font-weight: 650;
}
.cell.important:hover {
  background: rgba(147, 51, 234, 0.3);
}
.cell.important .cell-lunar {
  color: #a855f7;
}
.mini-day.important {
  background: rgba(147, 51, 234, 0.2);
  box-shadow: inset 0 0 0 1.5px rgba(147, 51, 234, 0.55);
}
.cell.other-month {
  color: var(--text-3);
  opacity: 0.55;
}
.cell.today {
  background: var(--accent);
  color: #fff;
  font-weight: 700;
}
/* 今天 + 重要日期：橙→紫渐变 + 紫环，两重身份都读得出 */
.cell.today.important {
  background: linear-gradient(135deg, var(--accent) 45%, #9333ea);
  box-shadow: inset 0 0 0 1.5px #c084fc;
}
.cell.today.important .cell-lunar {
  color: rgba(255, 255, 255, 0.9);
}
.cell.today .cell-lunar {
  color: rgba(255, 255, 255, 0.85);
}
.cell.selected {
  box-shadow: inset 0 0 0 1.5px var(--accent);
}
.cell-day {
  font-size: 13.5px;
  font-variant-numeric: tabular-nums;
}
.cell-lunar {
  font-size: 9.5px;
  color: var(--text-3);
  white-space: nowrap;
  transform: scale(0.95);
}
.cell-dots {
  display: inline-flex;
  gap: 2px;
  height: 4px;
  margin-top: 1px;
}
.cell-dots i {
  width: 4px;
  height: 4px;
  border-radius: 50%;
  background: var(--accent);
}
.cell.today .cell-dots i {
  background: #fff;
}
.cell-dots i.overdue {
  background: var(--red);
}
.cal-grid.compact .cell-day {
  font-size: 12px;
}
.cal-grid.compact .weekday {
  padding-bottom: 1px;
}

.day-panel {
  position: absolute;
  left: 10px;
  right: 10px;
  bottom: 10px;
  z-index: 3;
  background: var(--surface-solid);
  border: 1px solid var(--border-strong);
  border-radius: 12px;
  box-shadow: var(--shadow-lg);
  padding: 10px 12px;
  animation: modal-in 0.14s ease;
}
.day-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.day-title {
  font-size: 13.5px;
  font-weight: 650;
}
.day-head .icon-btn {
  width: 24px;
  height: 24px;
}
.day-todos {
  max-height: 96px;
  overflow-y: auto;
  margin: 4px 0 8px;
}
.day-todo {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13.5px;
  padding: 2px 0;
}
.day-todo .star {
  color: var(--amber);
  font-size: 12px;
  flex: none;
}
.day-todo-title {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.quick-add {
  display: flex;
  gap: 8px;
}
.quick-add input {
  flex: 1;
  min-width: 0;
  padding: 6px 10px;
  font-size: 13.5px;
}

@media (max-width: 760px) {
  .mini-day {
    font-size: 34px;
  }
  .mini-sub,
  .mini-lunar,
  .mini-todos {
    max-width: 100%;
    overflow-wrap: anywhere;
  }
  .mini-todos {
    font-size: 12.5px;
  }
  /* 翻月/回到今天命中区 40px（原 26px / 约 24px） */
  .cal-nav {
    gap: 2px;
    margin-bottom: 2px;
  }
  .nav-btn {
    width: 40px;
    height: 40px;
    flex: none;
    font-size: 19px;
  }
  .today-btn {
    min-height: 40px;
    padding: 6px 10px;
    flex: none;
  }
  .cal-lunar {
    min-width: 0;
    font-size: 12.5px;
  }
  .weekday {
    font-size: 11.5px;
    padding: 0 0 2px;
  }
  /* 2x1 手机上已升为全宽双高（WidgetGrid），不再用桌面紧凑字号 */
  .cal-grid.compact .cell-day {
    font-size: 13.5px;
  }
  .cell-day {
    font-size: 13.5px;
  }
  .cell-lunar {
    font-size: 10px;
    transform: none;
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .day-panel {
    left: 8px;
    right: 8px;
    bottom: 8px;
    max-height: calc(100% - 16px);
    overflow-y: auto;
    overscroll-behavior: contain;
    padding: 8px 10px 10px;
  }
  .day-title {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .day-head .icon-btn {
    width: 40px;
    height: 40px;
    flex: none;
    margin: -6px -8px -6px 0;
  }
  .day-todos {
    overscroll-behavior: contain;
  }
  .day-todo {
    min-width: 0;
    padding: 3px 0;
  }
  .day-todo-title {
    flex: 1;
    min-width: 0;
  }
  .day-todo .chip {
    flex: none;
    padding: 1px 7px;
    font-size: 11.5px;
  }
  .quick-add {
    gap: 6px;
  }
  .quick-add input {
    min-height: 44px;
    font-size: 16px; /* 防 iOS 聚焦自动放大 */
    padding: 8px 10px;
  }
  .quick-add .btn {
    min-height: 44px;
    padding: 6px 14px;
    flex: none;
  }
}

</style>
