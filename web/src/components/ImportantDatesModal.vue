<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { errorText, toast } from '../composables/useToast'
import {
  IMPORTANT_DATE_KINDS,
  IMPORTANT_DATE_TYPES,
  JIEQI_NAMES,
  LUNAR_DAY_NAMES,
  LUNAR_MONTH_NAMES,
  WEEKDAY_NAMES,
  countdownLabel,
  fmtImportantDate,
  importantDateTypeIcon,
  importantDateTypeLabel,
  importantDatesApi,
  ruleSummary,
  solarMonthDays,
  sortImportantDates,
  validateImportantDateInput,
  type ImportantDate,
  type ImportantDateImportResult,
  type ImportantDateInput,
  type ImportantDateKind,
  type ImportantDateRecurrence,
  type ImportantDateType,
} from '../important-dates-api'
import ConfirmDialog from './ConfirmDialog.vue'
import Modal from './Modal.vue'

/**
 * 重要日期管理弹窗：列表 + 新增/编辑表单（规则型 kind）+ JSON 导入 + 删除确认。
 * 入口：重要日期小组件点击、提醒条、Ctrl+K「重要日期提醒」。
 * 任何增删改/导入成功后 emit('changed')，调用方据此刷新小组件/提醒条。
 */
const props = withDefaults(defineProps<{ startInAdd?: boolean }>(), {
  startInAdd: false,
})
const emit = defineEmits<{ close: []; changed: [] }>()

const items = ref<ImportantDate[]>([])
const loading = ref(true)
const loadError = ref('')
const view = ref<'list' | 'form' | 'import'>(props.startInAdd ? 'form' : 'list')
const editingId = ref<number | null>(null)
const saving = ref(false)
const formError = ref('')
const pendingDelete = ref<ImportantDate | null>(null)
const deleting = ref(false)

const sorted = computed(() => sortImportantDates(items.value))

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    items.value = await importantDatesApi.list()
  } catch (e) {
    // 后端未上线/接口缺失时给出可重试的错误态，不白屏
    loadError.value = errorText(e)
  } finally {
    loading.value = false
  }
}
onMounted(() => void load())

/* ---------- 表单 ---------- */
interface FormState {
  title: string
  who: string
  kind: ImportantDateKind
  type: ImportantDateType
  recurrence: ImportantDateRecurrence
  month: number
  day: number
  year: number
  lunarMonth: number
  lunarDay: number
  lunarLeap: boolean
  weekday: number
  nth: number
  jieqiName: string
  tip: string
  remindDaysBefore: number
  note: string
}

function blankForm(): FormState {
  const now = new Date()
  return {
    title: '',
    who: '',
    kind: 'solar',
    type: 'birthday',
    recurrence: 'yearly',
    month: now.getMonth() + 1,
    day: now.getDate(),
    year: now.getFullYear(),
    lunarMonth: 1,
    lunarDay: 1,
    lunarLeap: false,
    weekday: 6, // 周日
    nth: 1,
    jieqiName: '清明',
    tip: '',
    remindDaysBefore: 3,
    note: '',
  }
}
const form = ref<FormState>(blankForm())

function openAdd() {
  editingId.value = null
  form.value = blankForm()
  formError.value = ''
  view.value = 'form'
}

function openEdit(item: ImportantDate) {
  editingId.value = item.id
  form.value = {
    title: item.title,
    who: item.who,
    kind: item.kind,
    type: item.type,
    recurrence: item.recurrence,
    month: item.month,
    day: item.day,
    year: item.year || new Date().getFullYear(),
    lunarMonth: item.lunarMonth,
    lunarDay: item.lunarDay,
    lunarLeap: item.lunarLeap,
    weekday: item.weekday,
    nth: item.nth,
    jieqiName: item.jieqiName || '清明',
    tip: item.tip,
    remindDaysBefore: item.remindDaysBefore,
    note: item.note,
  }
  formError.value = ''
  view.value = 'form'
}

/** 阳历日下拉选项随月份/年份变化（每年重复时 2 月含 29 日） */
const solarDayOptions = computed(() => {
  const max = solarMonthDays(
    form.value.month,
    form.value.recurrence === 'none' ? form.value.year : 0,
  )
  return Array.from({ length: max }, (_, i) => i + 1)
})
watch(solarDayOptions, (options) => {
  if (form.value.day > options.length) form.value.day = options.length
})

/** 非阳历 kind 恒为每年重复，切过去时强制回 yearly */
watch(
  () => form.value.kind,
  (kind) => {
    if (kind !== 'solar') form.value.recurrence = 'yearly'
  },
)

/** 表单当前规则摘要预览（拼成临时条目复用 ruleSummary） */
const formRulePreview = computed(() =>
  ruleSummary({
    ...toInput(),
    id: 0,
    nextDate: '',
    daysRemaining: 0,
    isToday: false,
    createdAt: '',
    updatedAt: '',
  }),
)

function toInput(): ImportantDateInput {
  const f = form.value
  // 规则字段全量发送，无关字段清零，避免切换 kind 后旧规则残留
  return {
    title: f.title.trim(),
    who: f.who.trim(),
    kind: f.kind,
    type: f.type,
    recurrence: f.kind === 'solar' ? f.recurrence : 'yearly',
    month: f.kind === 'solar' || f.kind === 'nth_weekday' ? f.month : 0,
    day: f.kind === 'solar' ? f.day : 0,
    year: f.kind === 'solar' && f.recurrence === 'none' ? f.year : 0,
    lunarMonth: f.kind === 'lunar' ? f.lunarMonth : 0,
    lunarDay: f.kind === 'lunar' ? f.lunarDay : 0,
    lunarLeap: f.kind === 'lunar' && f.lunarLeap,
    weekday: f.kind === 'nth_weekday' ? f.weekday : 0,
    nth: f.kind === 'nth_weekday' ? f.nth : 0,
    jieqiName: f.kind === 'jieqi' ? f.jieqiName : '',
    note: f.note.trim(),
    tip: f.tip.trim(),
    remindDaysBefore: f.remindDaysBefore,
  }
}

async function save() {
  if (saving.value) return
  const input = toInput()
  const err = validateImportantDateInput(input)
  if (err) {
    formError.value = err
    return
  }
  formError.value = ''
  saving.value = true
  try {
    if (editingId.value !== null) {
      await importantDatesApi.update(editingId.value, input)
      toast.success('重要日期已更新')
    } else {
      await importantDatesApi.create(input)
      toast.success('重要日期已添加')
    }
    emit('changed')
    view.value = 'list'
    await load()
  } catch (e) {
    formError.value = `保存失败：${errorText(e)}`
  } finally {
    saving.value = false
  }
}

async function confirmDelete() {
  const target = pendingDelete.value
  if (!target || deleting.value) return
  deleting.value = true
  try {
    await importantDatesApi.remove(target.id)
    toast.success(`已删除「${target.title}」`)
    pendingDelete.value = null
    emit('changed')
    await load()
  } catch (e) {
    toast.error(`删除失败：${errorText(e)}`)
  } finally {
    deleting.value = false
  }
}

/* ---------- JSON 导入（备用入口，主要由 Hermes 经 MCP 导入） ---------- */
const importText = ref('')
const importFileName = ref('')
const importing = ref(false)
const importError = ref('')
const importResult = ref<ImportantDateImportResult | null>(null)
const importFileInput = ref<HTMLInputElement | null>(null)

const IMPORT_EXAMPLE = `[
  {"title":"中秋节","kind":"lunar","type":"festival","lunarMonth":8,"lunarDay":15,"remindDaysBefore":3,"tip":"记得买月饼"},
  {"title":"母亲节","kind":"nth_weekday","type":"festival","month":5,"nth":2,"weekday":6,"who":"妈妈","tip":"给妈妈打电话"},
  {"title":"清明","kind":"jieqi","type":"festival","jieqiName":"清明","remindDaysBefore":7}
]`

function openImport() {
  importError.value = ''
  importResult.value = null
  view.value = 'import'
}

async function onImportFile(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  importError.value = ''
  importResult.value = null
  if (file.size > 5 * 1024 * 1024) {
    importError.value = '文件太大（上限 5 MB），请确认是重要日期 JSON 文件。'
    return
  }
  try {
    importText.value = await file.text()
    importFileName.value = file.name
  } catch (err) {
    importError.value = `读取文件失败：${errorText(err)}`
  }
}

async function doImport() {
  if (importing.value) return
  importError.value = ''
  importResult.value = null
  let parsed: unknown
  try {
    parsed = JSON.parse(importText.value)
  } catch (e) {
    importError.value = `JSON 解析失败：${errorText(e)}`
    return
  }
  // 接受裸数组或 {items:[...]} 包裹
  const list =
    parsed && typeof parsed === 'object' && !Array.isArray(parsed)
      ? (parsed as Record<string, unknown>).items
      : parsed
  if (!Array.isArray(list) || !list.length) {
    importError.value = '内容需为非空 JSON 数组（或 {"items":[...]}）。'
    return
  }
  if (list.length > 500) {
    importError.value = `一次最多导入 500 条（当前 ${list.length} 条），请分批导入。`
    return
  }
  if (list.some((x) => !x || typeof x !== 'object' || Array.isArray(x))) {
    importError.value = '数组中每条都需为对象，如 {"title":"中秋节","kind":"lunar",...}。'
    return
  }
  importing.value = true
  try {
    importResult.value = await importantDatesApi.importItems(list)
    if (importResult.value.created > 0) {
      toast.success(`已导入 ${importResult.value.created} 个重要日期`)
      emit('changed')
      await load()
    }
  } catch (e) {
    importError.value = `导入失败：${errorText(e)}`
  } finally {
    importing.value = false
  }
}

/** 删除确认打开时 Esc 只关确认框，不连带关管理弹窗 */
function onClose() {
  if (!pendingDelete.value) emit('close')
}
</script>

<template>
  <Teleport to="body">
    <Modal title="重要日期提醒" wide foot="glass" @close="onClose">
      <!-- 列表视图 -->
      <template v-if="view === 'list'">
        <div v-if="loading" class="state faint">
          <span class="spinner" /> 加载中…
        </div>
        <div v-else-if="loadError" class="state">
          <p class="muted">加载失败：{{ loadError }}</p>
          <button class="btn" @click="load">重试</button>
        </div>
        <template v-else>
          <div v-if="!sorted.length" class="state">
            <div class="state-icon" aria-hidden="true">🎂</div>
            <p class="muted">
              还没有重要日期。添加生日、纪念日、节日或节气，到期前会在这里和首页提醒你。
            </p>
          </div>
          <div v-else class="date-list">
            <div
              v-for="item in sorted"
              :key="item.id"
              class="date-row"
              :class="{ today: item.isToday, past: item.daysRemaining < 0 }"
            >
              <span class="date-icon" aria-hidden="true">
                {{ importantDateTypeIcon(item.type) }}
              </span>
              <div class="date-main">
                <div class="date-title">
                  <span class="title-text">{{ item.title }}</span>
                  <span class="chip">{{ importantDateTypeLabel(item.type) }}</span>
                  <span v-if="ruleSummary(item)" class="chip rule">
                    {{ ruleSummary(item) }}
                  </span>
                  <span v-if="item.recurrence === 'yearly'" class="chip">每年</span>
                </div>
                <div class="date-sub faint small">
                  {{ fmtImportantDate(item.nextDate) }}
                  <template v-if="item.who"> · {{ item.who }}</template>
                  <template v-if="item.remindDaysBefore > 0">
                    · 提前 {{ item.remindDaysBefore }} 天提醒
                  </template>
                  <template v-if="item.note"> · {{ item.note }}</template>
                </div>
                <div v-if="item.tip" class="date-tip small">💡 {{ item.tip }}</div>
              </div>
              <span class="countdown" :class="{ today: item.isToday }">
                {{ countdownLabel(item) }}
              </span>
              <button
                class="icon-btn"
                title="编辑"
                :aria-label="`编辑 ${item.title}`"
                @click="openEdit(item)"
              >
                ✎
              </button>
              <button
                class="icon-btn danger"
                title="删除"
                :aria-label="`删除 ${item.title}`"
                @click="pendingDelete = item"
              >
                🗑
              </button>
            </div>
          </div>
        </template>
      </template>

      <!-- 新增/编辑表单 -->
      <form v-else-if="view === 'form'" @submit.prevent="save">
        <div class="form-row">
          <label class="field">
            <span>标题</span>
            <input
              v-model="form.title"
              placeholder="如：妈妈生日、中秋节"
              maxlength="100"
              autofocus
            />
          </label>
          <label class="field">
            <span>相关人物（可选）</span>
            <input v-model="form.who" placeholder="如：妈妈、全家" maxlength="100" />
          </label>
        </div>

        <div class="field">
          <span>日期类型</span>
          <div class="kind-picker" role="group" aria-label="日期类型">
            <button
              v-for="k in IMPORTANT_DATE_KINDS"
              :key="k.value"
              type="button"
              class="kind-btn"
              :class="{ active: form.kind === k.value }"
              :aria-pressed="form.kind === k.value"
              @click="form.kind = k.value"
            >
              {{ k.label }}
            </button>
          </div>
        </div>

        <!-- 阳历：月 + 日（仅一次时加年份） -->
        <div v-if="form.kind === 'solar'" class="form-row-3">
          <label v-if="form.recurrence === 'none'" class="field">
            <span>年份</span>
            <input
              v-model.number="form.year"
              type="number"
              min="1900"
              max="2100"
              step="1"
            />
          </label>
          <label class="field">
            <span>月份</span>
            <select v-model.number="form.month">
              <option v-for="m in 12" :key="m" :value="m">{{ m }}月</option>
            </select>
          </label>
          <label class="field">
            <span>日期</span>
            <select v-model.number="form.day">
              <option v-for="d in solarDayOptions" :key="d" :value="d">
                {{ d }}日
              </option>
            </select>
          </label>
        </div>

        <!-- 农历：月 + 日 + 闰月 -->
        <template v-else-if="form.kind === 'lunar'">
          <div class="form-row">
            <label class="field">
              <span>农历月份</span>
              <select v-model.number="form.lunarMonth">
                <option v-for="(name, i) in LUNAR_MONTH_NAMES" :key="name" :value="i + 1">
                  {{ name }}
                </option>
              </select>
            </label>
            <label class="field">
              <span>农历日期</span>
              <select v-model.number="form.lunarDay">
                <option v-for="(name, i) in LUNAR_DAY_NAMES" :key="name" :value="i + 1">
                  {{ name }}
                </option>
              </select>
            </label>
          </div>
          <div class="toggle-row">
            <div class="toggle-text">
              <span>闰月</span>
              <span class="field-hint">该农历日期在闰月时开启</span>
            </div>
            <button
              type="button"
              class="switch"
              :class="{ on: form.lunarLeap }"
              role="switch"
              :aria-checked="form.lunarLeap"
              aria-label="闰月"
              @click="form.lunarLeap = !form.lunarLeap"
            />
          </div>
        </template>

        <!-- 每月第 N 个星期 X -->
        <div v-else-if="form.kind === 'nth_weekday'">
          <div class="form-row-3">
            <label class="field">
              <span>月份</span>
              <select v-model.number="form.month">
                <option v-for="m in 12" :key="m" :value="m">{{ m }}月</option>
              </select>
            </label>
            <label class="field">
              <span>第几个</span>
              <select v-model.number="form.nth">
                <option v-for="n in 5" :key="n" :value="n">第{{ n }}个</option>
              </select>
            </label>
            <label class="field">
              <span>星期</span>
              <select v-model.number="form.weekday">
                <option v-for="(name, i) in WEEKDAY_NAMES" :key="name" :value="i">
                  {{ name }}
                </option>
              </select>
            </label>
          </div>
          <p class="field-hint kind-hint">如母亲节 = 5月第2个周日，父亲节 = 6月第3个周日。</p>
        </div>

        <!-- 除夕：无字段 -->
        <p v-else-if="form.kind === 'chuxi'" class="kind-info">
          除夕为农历腊月最后一天，每年自动计算，无需填写日期。
        </p>

        <!-- 节气 -->
        <div v-else-if="form.kind === 'jieqi'" class="form-row">
          <label class="field">
            <span>节气</span>
            <select v-model="form.jieqiName">
              <option v-for="name in JIEQI_NAMES" :key="name" :value="name">
                {{ name }}
              </option>
            </select>
          </label>
          <p class="field-hint kind-hint align-end">每年自动计算该节气的具体公历日期。</p>
        </div>

        <p v-if="formRulePreview" class="field-hint rule-preview">
          将按「{{ formRulePreview }}」{{ form.recurrence === 'yearly' ? '每年' : '' }}提醒
        </p>

        <div class="form-row">
          <label class="field">
            <span>类型</span>
            <select v-model="form.type">
              <option v-for="t in IMPORTANT_DATE_TYPES" :key="t.value" :value="t.value">
                {{ t.icon }} {{ t.label }}
              </option>
            </select>
          </label>
          <label class="field">
            <span>重复</span>
            <select v-model="form.recurrence" :disabled="form.kind !== 'solar'">
              <option value="yearly">每年重复</option>
              <option value="none">仅一次</option>
            </select>
            <div v-if="form.kind !== 'solar'" class="field-hint">
              该日期类型每年自动重复
            </div>
          </label>
        </div>

        <div class="form-row">
          <label class="field">
            <span>提前提醒（天）</span>
            <input
              v-model.number="form.remindDaysBefore"
              type="number"
              min="0"
              max="365"
              step="1"
            />
            <div class="field-hint">0 = 仅当天提醒</div>
          </label>
          <label class="field">
            <span>提醒语（可选）</span>
            <input
              v-model="form.tip"
              placeholder="如：记得提前订蛋糕、给妈妈打电话"
              maxlength="500"
            />
            <div class="field-hint">进入提醒窗口后显示在小组件和提醒条上</div>
          </label>
        </div>

        <label class="field note-field">
          <span>备注（可选）</span>
          <textarea
            v-model="form.note"
            rows="2"
            maxlength="500"
            placeholder="如：提前订蛋糕、准备礼物"
          />
        </label>
        <p v-if="formError" class="form-error">{{ formError }}</p>
      </form>

      <!-- JSON 导入 -->
      <div v-else>
        <p class="faint small import-intro">
          粘贴 JSON 数组（或选择 .json 文件）批量导入；字段同手动添加：
          kind 为 solar / lunar / nth_weekday / chuxi / jieqi，weekday 0=周一…6=周日。
          重复或无效的条目会被跳过并计数。
        </p>
        <label class="field">
          <span>JSON 内容</span>
          <textarea
            v-model="importText"
            class="import-text"
            rows="9"
            spellcheck="false"
            :placeholder="IMPORT_EXAMPLE"
          />
        </label>
        <div class="import-actions">
          <button class="btn btn-sm" :disabled="importing" @click="importFileInput?.click()">
            选择 JSON 文件…
          </button>
          <span v-if="importFileName" class="muted small">{{ importFileName }}</span>
          <input
            ref="importFileInput"
            type="file"
            accept=".json,application/json,text/plain"
            class="hidden-file"
            @change="onImportFile"
          />
        </div>
        <p v-if="importResult" class="import-result">
          导入完成：新建 <strong>{{ importResult.created }}</strong> 条，跳过
          <strong>{{ importResult.skipped }}</strong> 条。
        </p>
        <p v-if="importError" class="form-error">{{ importError }}</p>
      </div>

      <template #footer>
        <template v-if="view === 'list'">
          <button class="btn" @click="emit('close')">关闭</button>
          <button class="btn" @click="openImport">导入 JSON</button>
          <button class="btn btn-primary" @click="openAdd">＋ 添加重要日期</button>
        </template>
        <template v-else-if="view === 'form'">
          <button class="btn" :disabled="saving" @click="view = 'list'">返回列表</button>
          <button class="btn btn-primary" :disabled="saving" @click="save">
            <span v-if="saving" class="spinner" />
            {{ editingId !== null ? '保存修改' : '添加' }}
          </button>
        </template>
        <template v-else>
          <button class="btn" :disabled="importing" @click="view = 'list'">返回列表</button>
          <button
            class="btn btn-primary"
            :disabled="importing || !importText.trim()"
            @click="doImport"
          >
            <span v-if="importing" class="spinner" />
            开始导入
          </button>
        </template>
      </template>
    </Modal>

    <ConfirmDialog
      v-if="pendingDelete"
      title="删除重要日期"
      :message="`确定删除「${pendingDelete.title}」？删除后不再提醒。`"
      :busy="deleting"
      @confirm="confirmDelete"
      @cancel="pendingDelete = null"
    />
  </Teleport>
</template>

<style scoped>
.state {
  text-align: center;
  padding: 28px 16px;
}
.state-icon {
  font-size: 34px;
  margin-bottom: 6px;
}
.state p {
  margin: 0 0 14px;
}
.date-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
  max-height: min(56vh, 520px);
  overflow-y: auto;
}
.date-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--surface);
}
.date-row.today {
  border-color: var(--accent);
  background: var(--accent-soft);
}
.date-row.past {
  opacity: 0.62;
}
.date-icon {
  font-size: 20px;
  flex: none;
  width: 28px;
  text-align: center;
}
.date-main {
  flex: 1;
  min-width: 0;
}
.date-title {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}
.title-text {
  font-weight: 650;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.chip.rule {
  color: var(--accent);
  background: var(--accent-soft);
}
.date-sub {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.date-tip {
  color: var(--accent);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.countdown {
  flex: none;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  color: var(--text-2);
}
.countdown.today {
  color: var(--accent);
}
.kind-picker {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.kind-btn {
  border: 1px solid var(--border-strong);
  background: var(--surface);
  color: var(--text-2);
  border-radius: 999px;
  padding: 5px 14px;
  font-size: 13.5px;
  transition: background 0.15s ease, color 0.15s ease, border-color 0.15s ease;
}
.kind-btn:hover {
  background: var(--surface-hover);
}
.kind-btn.active {
  background: var(--accent);
  border-color: var(--accent);
  color: #fff;
  font-weight: 600;
}
.form-row-3 {
  display: grid;
  grid-template-columns: 1fr 1fr 1fr;
  gap: 12px;
}
.kind-info {
  margin: 0 0 14px;
  padding: 10px 12px;
  border: 1px dashed var(--border-strong);
  border-radius: var(--radius-sm);
  color: var(--text-2);
  font-size: 13.5px;
}
.kind-hint {
  margin: -6px 0 14px;
}
.kind-hint.align-end {
  align-self: center;
  margin: 0 0 14px;
}
.rule-preview {
  margin: -4px 0 14px;
  color: var(--accent);
}
.toggle-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 2px 0 12px;
}
.toggle-text {
  display: flex;
  flex-direction: column;
}
.toggle-text .field-hint {
  margin-top: 0;
}
.note-field {
  margin-bottom: 0;
}
textarea {
  resize: vertical;
}
.import-intro {
  margin: 0 0 12px;
  line-height: 1.6;
}
.import-text {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12.5px;
  line-height: 1.55;
}
.import-actions {
  display: flex;
  align-items: center;
  gap: 10px;
}
.hidden-file {
  display: none;
}
.import-result {
  margin: 14px 0 0;
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--accent-soft);
  color: var(--text);
  font-size: 14px;
}
@media (max-width: 720px) {
  .date-row {
    padding: 8px 9px;
    gap: 7px;
  }
  .countdown {
    font-size: 13px;
  }
  .form-row-3 {
    grid-template-columns: 1fr;
  }
}
</style>
