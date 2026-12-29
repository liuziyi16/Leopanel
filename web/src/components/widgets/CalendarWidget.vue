<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { ApiError } from '../../api'
import { panelSettings } from '../../composables/useSettings'
import { isImeComposing } from '../../utils'
import { errorText, toast } from '../../composables/useToast'
import { useEscapeClose } from '../../composables/useOverlay'
import {
  countdownLabel,
  importantDateDisplayTitle,
  importantDateTypeIcon,
  importantDatesApi,
  type ImportantDate,
} from '../../important-dates-api'
import { marksByDate, type AlmanacMark } from '../../almanac'
import { loadAlmanac } from '../../almanac-api'
import { toLunar } from '../../lunar'
import { dueDateStr, todayStr, todoApi, type Todo } from '../../todo-api'
import type { CalendarWidgetData, WidgetInstance } from '../../widget-api'
import WidgetShell from './WidgetShell.vue'

/**
 * 日历小组件：月历网格 + 农历小字 + 节气/节日标记 + 待办截止点 +
 * 重要日期整格紫色底（nextDate 当天）。
 * weekStart/showLunar 以后端 data 为准，缺失时回落全局设置/默认；
 * 节气/节日走 /api/almanac（后端与重要日期同一历法表），格子小字优先
 * 显示主标记名（节气绿/节日红），农历让位；2x1 无小字时日期数字着色，
 * 完整名单在悬停提示与点选面板里。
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
const showLunar = computed(() => props.data?.showLunar !== false)
/** 格子小字（农历/节气节日名）只在双高尺寸放得下；2x1 靠数字着色+提示 */
const showSubLabel = computed(() => size.value === '2x2' || size.value === '4x2')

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
  pickerOpen.value = false
  navigated.value = true
  const d = new Date(viewYear.value, viewMonth.value + delta, 1)
  viewYear.value = d.getFullYear()
  viewMonth.value = d.getMonth()
  selected.value = null
}
function backToToday() {
  pickerOpen.value = false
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

/**
 * 标题行阴历文案（与阳历年月、左右按钮同一行）：
 * 当月显示今天的农历月日；翻到其他月份显示该阳历月跨的农历月（起~止）。
 * 干支全称放悬停提示，行内只留月日避免窄卡截断。
 */
const headerLunar = computed(() => {
  if (isCurrentMonth.value) {
    const l = todayLunar.value
    return l ? { text: `${l.monthName}${l.dayName}`, tip: l.full } : null
  }
  const first = toLunar(new Date(viewYear.value, viewMonth.value, 1))
  const last = toLunar(new Date(viewYear.value, viewMonth.value + 1, 0))
  if (!first) return null
  if (!last || last.monthName === first.monthName) {
    return { text: first.monthName, tip: `${first.ganZhi}年${first.monthName}` }
  }
  return {
    text: `${first.monthName}~${last.monthName}`,
    tip: `${first.ganZhi}年${first.monthName} ~ ${last.ganZhi}年${last.monthName}`,
  }
})

/* ---------- 年月选择器：点阳历标题弹出，直接跳某年某月 ---------- */
const pickerOpen = ref(false)
const pickerYear = ref(viewYear.value)
function togglePicker() {
  pickerOpen.value = !pickerOpen.value
  if (pickerOpen.value) pickerYear.value = viewYear.value
}
function clampPickerYear() {
  // 农历表 1900-2100，超出钳制（阳历本身不受限，但阴历小字会空）
  if (!Number.isFinite(pickerYear.value)) pickerYear.value = viewYear.value
  pickerYear.value = Math.min(2100, Math.max(1900, Math.trunc(pickerYear.value)))
}
function jumpTo(year: number, month: number) {
  viewYear.value = year
  viewMonth.value = month
  navigated.value = !(year === today.value.getFullYear() && month === today.value.getMonth())
  selected.value = null
  pickerOpen.value = false
}
function onPickerKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') pickerOpen.value = false
}
// 焦点不在面板内时 Esc 也能关（进 Esc 栈，弹窗在上层时先关弹窗）
useEscapeClose(() => (pickerOpen.value = false), pickerOpen)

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
  /** 格子小字：节气/节日主标记名优先，其次农历 */
  subLabel: string
  markKind: 'jieqi' | 'festival' | ''
  markNames: string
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

/* ---------- 节气/节日标记：按年拉取（含相邻年，跨年月历格子要用） ---------- */
const almanacMarks = ref<AlmanacMark[]>([])
const almanacYearsLoaded = new Set<number>()
async function loadAlmanacYears(centerYear: number) {
  const years = [centerYear - 1, centerYear, centerYear + 1].filter(
    (y) => y >= 1900 && y <= 2100 && !almanacYearsLoaded.has(y),
  )
  if (!years.length) return
  years.forEach((y) => almanacYearsLoaded.add(y))
  const lists = await Promise.all(years.map((y) => loadAlmanac(y)))
  if (disposed) return
  const seen = new Set(almanacMarks.value.map((m) => `${m.date}|${m.name}`))
  for (const list of lists) {
    for (const m of list) {
      if (!seen.has(`${m.date}|${m.name}`)) almanacMarks.value.push(m)
    }
  }
}
watch(viewYear, (y) => void loadAlmanacYears(y), { immediate: true })
const almanacByDate = computed(() => marksByDate(almanacMarks.value))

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
    const dayMarks = almanacByDate.value.get(key) ?? []
    out.push({
      date,
      key,
      inMonth: date.getMonth() === viewMonth.value,
      isToday: key === todayKey,
      subLabel: showSubLabel.value
        ? (dayMarks[0]?.name ?? (showLunar.value ? (toLunar(date)?.label ?? '') : ''))
        : '',
      markKind: dayMarks[0]?.kind ?? '',
      markNames: dayMarks.map((m) => m.name).join('、'),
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

/** 日期格悬停详情文案（FloatingTip 全局浮层）：节气/节日 + 重要日期标题 + 待办数 */
function cellDetail(cell: Cell): string {
  const parts: string[] = []
  // 重要日期条目常与内置节日同名（如中秋节/清明），提示里不重复列
  const markNames = cell.markNames
    .split('、')
    .filter((n) => n && !cell.importantTitles.includes(n))
    .join('、')
  if (markNames) parts.push(markNames)
  if (cell.importantTitles) parts.push(cell.importantTitles)
  if (cell.todoCount) parts.push(`${cell.todoCount} 项待办${cell.hasOverdue ? '（含逾期）' : ''}`)
  return parts.join(' · ')
}

const todayMarks = computed(() => almanacByDate.value.get(todayStr(today.value)) ?? [])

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
/** 点选日的节气/节日（与重要日期同名的不重复列，重要日期行已展示） */
const selectedMarks = computed(() => {
  if (!selected.value) return []
  const titles = selectedImportant.value.map((i) => importantDateDisplayTitle(i))
  return (almanacByDate.value.get(selected.value) ?? []).filter(
    (m) => !titles.some((t) => t.includes(m.name)),
  )
})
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
    <!-- 标题行一行：‹ 阳历年月（点开年月选择器）阴历 [回到今天] › -->
    <template v-if="size !== '1x1'" #head>
      <div class="cal-head">
        <button class="icon-btn nav-btn dyn-btn" style="--dyn-w: 2.2em" aria-label="上个月" @click="shiftMonth(-1)"><span aria-hidden="true">‹</span><span class="dyn-label" aria-hidden="true">上月</span></button>
        <button
          type="button"
          class="cal-solar"
          aria-haspopup="dialog"
          :aria-expanded="pickerOpen"
          aria-label="选择年月"
          @click="togglePicker"
        >
          {{ viewYear }}年{{ viewMonth + 1 }}月<span class="cal-solar-caret" :class="{ open: pickerOpen }" aria-hidden="true">▾</span>
        </button>
        <span
          v-if="headerLunar"
          class="cal-lunar muted small"
          :data-float-tip="headerLunar.tip"
        >{{ headerLunar.text }}</span>
        <button
          v-if="!isCurrentMonth"
          class="btn btn-ghost btn-sm today-btn"
          @click="backToToday"
        ><span class="today-full">回到今天</span><span class="today-short">今天</span></button>
        <button class="icon-btn nav-btn dyn-btn" style="--dyn-w: 2.2em" aria-label="下个月" @click="shiftMonth(1)"><span aria-hidden="true">›</span><span class="dyn-label" aria-hidden="true">下月</span></button>
      </div>
    </template>
    <!-- 1x1 降级：只显示今天 -->
    <div v-if="size === '1x1'" class="mini">
      <div class="mini-day" :class="{ important: todayImportant.length }" :data-float-tip="todayImportant.map((i) => importantDateDisplayTitle(i)).join('、') || undefined">{{ today.getDate() }}</div>
      <div class="mini-sub">
        {{ today.getMonth() + 1 }}月 · 周{{ '日一二三四五六'[today.getDay()] }}
      </div>
      <div v-if="todayLunar" class="mini-lunar">{{ todayLunar.full }}</div>
      <div v-if="todayMarks.length" class="mini-mark" :class="todayMarks[0].kind">
        {{ todayMarks.map((m) => m.name).join(' · ') }}
      </div>
      <div v-if="todosLoaded" class="mini-todos faint small">
        本月 {{ monthTodoCount }} 项待办
        <template v-if="monthImportantCount">
          · {{ monthImportantCount }} 个重要日期
        </template>
      </div>
    </div>

    <template v-else>
      <!-- 年月选择器浮层 -->
      <template v-if="pickerOpen">
        <div class="picker-backdrop" @click="pickerOpen = false" />
        <div class="picker-panel" role="dialog" aria-label="选择年月" @keydown="onPickerKeydown">
          <div class="picker-year">
            <button class="icon-btn picker-step" aria-label="上一年" @click="pickerYear--; clampPickerYear()">‹</button>
            <input
              v-model.number="pickerYear"
              type="number"
              min="1900"
              max="2100"
              aria-label="年份"
              @change="clampPickerYear"
            />
            <span class="muted small">年</span>
            <button class="icon-btn picker-step" aria-label="下一年" @click="pickerYear++; clampPickerYear()">›</button>
          </div>
          <div class="picker-months">
            <button
              v-for="m in 12"
              :key="m"
              type="button"
              class="picker-month"
              :class="{
                current: pickerYear === viewYear && m - 1 === viewMonth,
                'is-today-month': pickerYear === today.getFullYear() && m - 1 === today.getMonth(),
              }"
              @click="jumpTo(pickerYear, m - 1)"
            >{{ m }}月</button>
          </div>
          <div class="picker-foot">
            <button class="btn btn-ghost btn-sm" @click="backToToday">回到今天</button>
            <button class="btn btn-ghost btn-sm" @click="pickerOpen = false">关闭</button>
          </div>
        </div>
      </template>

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
            'has-mark': !!cell.markKind,
            'mark-jieqi': cell.markKind === 'jieqi',
            'mark-festival': cell.markKind === 'festival',
          }"
          :aria-label="`${cell.key}${cell.markNames ? `，${cell.markNames}` : ''}${cell.todoCount ? `，${cell.todoCount} 项待办` : ''}${cell.importantTitles ? `，重要日期：${cell.importantTitles}` : ''}`"
          :data-float-tip="cellDetail(cell) || undefined"
          @click="onCellClick(cell)"
        >
          <span class="cell-day">{{ cell.date.getDate() }}</span>
          <span
            v-if="cell.subLabel"
            class="cell-lunar"
            :class="{ 'sub-mark': !!cell.markKind }"
          >{{ cell.subLabel }}</span>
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
          <div v-for="m in selectedMarks" :key="`mark-${m.name}`" class="day-todo">
            <span class="mark-badge" :class="m.kind">{{ m.kind === 'jieqi' ? '节气' : '节日' }}</span>
            <span class="day-todo-title">{{ m.name }}</span>
          </div>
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
          <div v-if="!selectedTodos.length && !selectedImportant.length && !selectedMarks.length" class="faint small">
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
.mini-mark {
  font-size: 12.5px;
  font-weight: 650;
  margin-top: 2px;
  max-width: 100%;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.mini-mark.jieqi {
  color: var(--green);
}
.mini-mark.festival {
  color: var(--red);
}
.mini-todos {
  margin-top: 4px;
}

/* 标题行：‹ 阳历年月 阴历 [回到今天] › 一行（刷新钮在外壳右侧） */
.cal-head {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 4px;
}
.cal-solar {
  flex: none;
  border: none;
  background: transparent;
  color: var(--text);
  font-size: 14px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  padding: 2px 4px;
  border-radius: 8px;
  white-space: nowrap;
  cursor: pointer;
}
.cal-solar:hover {
  background: var(--chip-bg);
}
.cal-solar-caret {
  display: inline-block;
  margin-left: 2px;
  font-size: 11px;
  color: var(--text-3);
  transition: transform 0.18s ease;
}
.cal-solar-caret.open {
  transform: rotate(180deg);
}
.today-short {
  display: none;
}

/* 年月选择器浮层 */
.picker-backdrop {
  position: absolute;
  inset: 0;
  z-index: 4;
}
.picker-panel {
  position: absolute;
  left: 10px;
  right: 10px;
  top: 38px;
  z-index: 5;
  background: var(--surface-solid);
  border: 1px solid var(--border-strong);
  border-radius: 12px;
  box-shadow: var(--shadow-lg);
  padding: 10px 12px;
  animation: modal-in 0.14s ease;
}
.picker-year {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  margin-bottom: 8px;
}
.picker-year input {
  width: 76px;
  text-align: center;
  font-size: 15px;
  font-weight: 650;
  font-variant-numeric: tabular-nums;
  padding: 4px 6px;
}
.picker-step {
  width: 30px;
  height: 30px;
  font-size: 17px;
  flex: none;
}
.picker-months {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 6px;
}
.picker-month {
  position: relative;
  border: 1px solid var(--border);
  background: transparent;
  color: var(--text);
  border-radius: 9px;
  min-height: 34px;
  font-size: 13.5px;
  cursor: pointer;
}
.picker-month:hover {
  background: var(--chip-bg);
}
.picker-month.current {
  background: var(--accent);
  border-color: var(--accent);
  color: #fff;
  font-weight: 700;
}
.picker-month.is-today-month:not(.current) {
  box-shadow: inset 0 0 0 1.5px var(--accent);
}
.picker-foot {
  display: flex;
  justify-content: space-between;
  margin-top: 8px;
}
@media (prefers-reduced-motion: reduce) {
  .cal-solar-caret {
    transition: none;
  }
  .picker-panel {
    animation: none;
  }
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
.cal-lunar {
  flex: 1;
  min-width: 0;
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
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
}
/* 节气/节日小字着色（压过重要日期紫字：名称本身就是信息） */
.cell.mark-jieqi .cell-lunar.sub-mark {
  color: var(--green);
  font-weight: 650;
}
.cell.mark-festival .cell-lunar.sub-mark {
  color: var(--red);
  font-weight: 650;
}
/* 今天格底色 accent，标记小字保持白色可读 */
.cell.today .cell-lunar.sub-mark {
  color: rgba(255, 255, 255, 0.92);
}
/* 2x1 无小字：日期数字着色示意节气/节日，详情看悬停/点选 */
.cal-grid.compact .cell.mark-jieqi:not(.today) .cell-day {
  color: var(--green);
  font-weight: 700;
}
.cal-grid.compact .cell.mark-festival:not(.today) .cell-day {
  color: var(--red);
  font-weight: 700;
}
.mark-badge {
  flex: none;
  font-size: 11px;
  font-weight: 650;
  padding: 1px 6px;
  border-radius: 999px;
  border: 1px solid currentColor;
}
.mark-badge.jieqi {
  color: var(--green);
}
.mark-badge.festival {
  color: var(--red);
}
/* 深色主题下 --green/--red 偏暗，小字提亮一档 */
:global(:root[data-theme='dark']) .cell.mark-jieqi:not(.today) .cell-lunar.sub-mark,
:global(:root[data-theme='dark']) .cal-grid.compact .cell.mark-jieqi:not(.today) .cell-day,
:global(:root[data-theme='dark']) .mini-mark.jieqi,
:global(:root[data-theme='dark']) .mark-badge.jieqi {
  color: #4ade80;
}
:global(:root[data-theme='dark']) .cell.mark-festival:not(.today) .cell-lunar.sub-mark,
:global(:root[data-theme='dark']) .cal-grid.compact .cell.mark-festival:not(.today) .cell-day,
:global(:root[data-theme='dark']) .mini-mark.festival,
:global(:root[data-theme='dark']) .mark-badge.festival {
  color: #f87171;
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
  .mini { justify-content: flex-start; line-height: 1.25; }
  .mini-day {
    font-size: 30px;
    line-height: 1.1;
  }
  .mini-todos {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    max-width: 100%;
  }
  /* 网格行高自然：日期格保底 34px，月历高度由内容决定不塌陷 */
  .cell { line-height: 1.1; min-height: 34px; }
  .mini-sub,
  .mini-lunar,
  .mini-todos {
    max-width: 100%;
    overflow-wrap: anywhere;
  }
  .mini-todos {
    font-size: 12.5px;
  }
  /* 标题行一行：翻月/回到今天命中高 40px，宽度收紧给阳历+阴历留位 */
  .cal-head {
    gap: 2px;
  }
  .nav-btn {
    width: 34px;
    height: 40px;
    flex: none;
    font-size: 19px;
  }
  .cal-solar {
    font-size: 14.5px;
    min-height: 40px;
    padding: 2px 2px;
  }
  .today-btn {
    min-height: 40px;
    padding: 6px 8px;
    flex: none;
  }
  .today-full {
    display: none;
  }
  .today-short {
    display: inline;
  }
  .picker-panel {
    left: 8px;
    right: 8px;
    top: 50px;
    padding: 10px;
  }
  .picker-step {
    width: 40px;
    height: 40px;
  }
  .picker-year input {
    min-height: 40px;
    font-size: 16px; /* 防 iOS 聚焦自动放大 */
  }
  .picker-month {
    min-height: 42px;
    font-size: 14px;
  }
  .picker-foot .btn {
    min-height: 40px;
    padding: 6px 12px;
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
