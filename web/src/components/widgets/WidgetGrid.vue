<script setup lang="ts">
import { computed, onActivated, onDeactivated, onMounted, onUnmounted, ref, watch } from 'vue'
import { ApiError, peekSnapshot, readLocalCache, writeLocalCache } from '../../api'
import { errorText, toast } from '../../composables/useToast'
import {
  widgetApi,
  type CatalogWidget,
  type WidgetData,
  type WidgetInstance,
  type WidgetSize,
} from '../../widget-api'
import ConfirmDialog from '../ConfirmDialog.vue'
import Modal from '../Modal.vue'
import OtherUrlsEditor from '../OtherUrlsEditor.vue'
import WidgetShell from './WidgetShell.vue'
import WidgetCollapseWrap from './WidgetCollapseWrap.vue'
import { isWidgetCollapsed } from '../../composables/useWidgetCollapse'
import { storageGet, storageSet } from '../../utils'
import { staleRetryDelay } from '../../status-snapshot'
import { widgetComponents } from './registry'

/**
 * 首页小组件区。editMode 由父级传入时跟随父级（HomeView 编辑模式）；
 * 不传则自带编辑开关，可独立挂载。
 */
const props = defineProps<{ editMode?: boolean }>()
const internalEdit = ref(false)
const editMode = computed(() => props.editMode ?? internalEdit.value)

/* 整区折叠（与服务区同款：标题 chevron + 持久化 + 折叠暂停轮询） */
const SECTION_COLLAPSE_KEY = 'leopanel-widget-section-collapsed'
const sectionCollapsed = ref(storageGet(SECTION_COLLAPSE_KEY) === '1')
function toggleSection() {
  sectionCollapsed.value = !sectionCollapsed.value
  storageSet(SECTION_COLLAPSE_KEY, sectionCollapsed.value ? '1' : '0')
  syncPolling()
}
/** 实例当前是否应轮询：启用 + 整区展开 + 自身未折叠（编辑模式忽略折叠） */
function shouldPoll(inst: WidgetInstance): boolean {
  if (!inst.enabled || sectionCollapsed.value) return false
  return editMode.value || !isWidgetCollapsed(inst.id)
}

/* SWR 快照首绘：catalog/instances 上次响应同步画出网格（高度即定型，
 * 下方卡片区不再被顶下去），load() 后台覆盖。 */
const snapCatalog = peekSnapshot<{ widgets: CatalogWidget[] }>('/api/widgets/catalog')
const snapInstances = peekSnapshot<{ instances: WidgetInstance[] }>('/api/widgets/instances')
const catalog = ref<CatalogWidget[]>(snapCatalog?.widgets ?? [])
const instances = ref<WidgetInstance[]>(
  [...(snapInstances?.instances ?? [])].map((i) => ({ ...i, params: i.params ?? {} }))
    .sort((a, b) => a.sort - b.sort),
)
const loading = ref(!(snapCatalog && snapInstances))
const loadError = ref('')
/* A4：有快照时刷新失败保留网格 + stale 横幅，不整块顶掉 */
const hasSnapshot = ref(!!(snapCatalog && snapInstances))

const catalogById = computed(() => {
  const map = new Map<string, CatalogWidget>()
  for (const w of catalog.value) map.set(w.id, w)
  return map
})

const visibleInstances = computed(() =>
  editMode.value ? instances.value : instances.value.filter((i) => i.enabled),
)

/* ---------- 数据轮询（按各小组件 refreshSec，页签隐藏跳过） ---------- */
const dataById = ref<Record<number, WidgetData>>(
  readLocalCache<Record<number, WidgetData>>('widget-data') ?? {},
)
const fetchingIds = ref<Record<number, boolean>>({})
const timers = new Map<number, number>()
let disposed = false
/** 每实例取数序号：force 刷新可超越在途轮询，旧响应丢弃 */
const fetchSeq = new Map<number, number>()

function refreshSecOf(inst: WidgetInstance): number {
  const param = Number(inst.params.refreshSec)
  const base = Number.isFinite(param) && param > 0
    ? param
    : (catalogById.value.get(inst.widgetId)?.refreshSec ?? 60)
  return Math.min(300, Math.max(5, base))
}

/* Docker 小组件拿到后端 stale 列表时短间隔再拉（有界），
 * 与绑定卡片同一口径，不干等刷新周期。 */
const staleRetryAttempts = new Map<number, number>()
const staleRetryTimers = new Map<number, number>()
function maybeStaleRetry(inst: WidgetInstance, data: WidgetData) {
  if (inst.widgetId !== 'docker-containers') return
  const payload = data.data as { stale?: boolean } | null
  if (!data.ok || !payload?.stale) {
    staleRetryAttempts.delete(inst.id)
    return
  }
  const attempt = staleRetryAttempts.get(inst.id) ?? 0
  const delay = staleRetryDelay(attempt)
  if (delay === null || staleRetryTimers.has(inst.id)) return
  staleRetryAttempts.set(inst.id, attempt + 1)
  const timer = window.setTimeout(() => {
    staleRetryTimers.delete(inst.id)
    if (!disposed && shouldPoll(inst)) void fetchData(inst)
  }, delay)
  staleRetryTimers.set(inst.id, timer)
}

async function fetchData(inst: WidgetInstance, force = false) {
  if (disposed) return
  if (fetchingIds.value[inst.id] && !force) return // per-id 在途守卫
  const seq = (fetchSeq.get(inst.id) ?? 0) + 1
  fetchSeq.set(inst.id, seq)
  fetchingIds.value[inst.id] = true
  try {
    const data = await widgetApi.data(inst.id, force)
    if (disposed || fetchSeq.get(inst.id) !== seq) return
    dataById.value[inst.id] = data
    if (data.ok) writeLocalCache('widget-data', dataById.value)
    maybeStaleRetry(inst, data)
  } catch (e) {
    if (disposed || fetchSeq.get(inst.id) !== seq) return
    if (e instanceof ApiError && e.status === 401) {
      stopAllPolling() // 已统一跳登录，停静默轮询
      return
    }
    if (!dataById.value[inst.id]) {
      dataById.value[inst.id] = {
        ok: false,
        error: errorText(e),
        fetchedAt: new Date().toISOString(),
        data: null,
      }
    }
  } finally {
    if (fetchSeq.get(inst.id) === seq) fetchingIds.value[inst.id] = false
  }
}

function stopAllPolling() {
  disposed = true
  for (const id of [...timers.keys()]) clearTimer(id)
  for (const timer of staleRetryTimers.values()) window.clearTimeout(timer)
  staleRetryTimers.clear()
}

function schedule(inst: WidgetInstance) {
  if (disposed) return
  clearTimer(inst.id)
  const timer = window.setTimeout(async () => {
    if (disposed) return
    if (document.hidden) {
      schedule(inst)
      return
    }
    const before = instances.value.find((i) => i.id === inst.id)
    if (!before || !shouldPoll(before)) return // 已折叠/停用：暂停轮询
    await fetchData(inst)
    if (disposed) return
    // 实例可能已被删除/停用
    const current = instances.value.find((i) => i.id === inst.id)
    if (current && shouldPoll(current)) schedule(current)
  }, refreshSecOf(inst) * 1000)
  timers.set(inst.id, timer)
}

function clearTimer(id: number) {
  const timer = timers.get(id)
  if (timer !== undefined) {
    window.clearTimeout(timer)
    timers.delete(id)
  }
}

/** 让轮询集合与当前启用的实例保持一致；新实例立即取一次数 */
function syncPolling() {
  if (disposed) return
  const pollingIds = new Set(instances.value.filter(shouldPoll).map((i) => i.id))
  for (const id of [...timers.keys()]) {
    if (!pollingIds.has(id)) clearTimer(id)
  }
  for (const inst of instances.value) {
    if (!shouldPoll(inst)) continue
    // 无数据立即取；本地缓存首绘但已超过一个刷新周期也立即后台
    // 刷新（重开页签不干等周期，旧数据带 stale 标识先画）。
    const env = dataById.value[inst.id]
    const ageMs = env?.fetchedAt ? Date.now() - Date.parse(env.fetchedAt) : Infinity
    if (!env || !(ageMs >= 0 && ageMs < refreshSecOf(inst) * 1000)) {
      void fetchData(inst)
    }
    if (!timers.has(inst.id)) schedule(inst)
  }
}
/* 进/出编辑模式时折叠语义变化，轮询集合跟着同步 */
watch(editMode, () => syncPolling())
/* 展开单个小组件：立即刷新一次并恢复轮询 */
function onWidgetExpand(inst: WidgetInstance) {
  if (!shouldPoll(inst)) return
  void fetchData(inst, true)
  schedule(inst)
}

onUnmounted(stopAllPolling)
/* KeepAlive：切走停轮询定时器，切回恢复并补一轮（数据已在屏上，纯后台刷新） */
let lastActivateFetch = 0
onDeactivated(() => { for (const id of [...timers.keys()]) clearTimer(id) })
onActivated(() => {
  syncPolling()
  if (Date.now() - lastActivateFetch > 30_000) {
    lastActivateFetch = Date.now()
    for (const inst of instances.value) if (shouldPoll(inst)) void fetchData(inst)
  }
})

async function load() {
  if (!instances.value.length && !hasSnapshot.value) loading.value = true
  try {
    const [cat, inst] = await Promise.all([widgetApi.catalog(), widgetApi.instances()])
    if (disposed) return
    catalog.value = cat
    instances.value = [...inst].sort((a, b) => a.sort - b.sort)
    hasSnapshot.value = true
    loadError.value = ''
    syncPolling()
  } catch (e) {
    if (!disposed) loadError.value = errorText(e)
  } finally {
    if (!disposed) loading.value = false
  }
}
onMounted(() => { syncPolling(); void load() })

function envelopeOf(inst: WidgetInstance): WidgetData | undefined {
  return dataById.value[inst.id]
}

/* 数据年龄外显：信封 fetchedAt 超过 2 个刷新周期+60s 仍未更新
 * （后端不可达/上游持续失败时引擎保留旧数据），卡片角落标注，
 * 旧数据不再冒充当前。nowTick 每 30s 推进以便年龄自行出现。 */
const nowTick = ref(Date.now())
const nowTimer = window.setInterval(() => { nowTick.value = Date.now() }, 30000)
onUnmounted(() => window.clearInterval(nowTimer))
function staleLabel(inst: WidgetInstance): string {
  const env = envelopeOf(inst)
  if (!env?.ok || !env.fetchedAt) return ''
  const ageSec = (nowTick.value - Date.parse(env.fetchedAt)) / 1000
  if (!Number.isFinite(ageSec) || ageSec < refreshSecOf(inst) * 2 + 60) return ''
  const mins = Math.floor(ageSec / 60)
  return mins >= 60 ? `数据 ${Math.floor(mins / 60)} 小时前` : `数据 ${mins} 分钟前`
}
/* 回前台立即补一轮取数，不等下一个周期 */
function onVisibility() {
  if (document.hidden || disposed) return
  for (const inst of instances.value) {
    if (shouldPoll(inst)) void fetchData(inst)
  }
}
onMounted(() => document.addEventListener('visibilitychange', onVisibility))
onUnmounted(() => document.removeEventListener('visibilitychange', onVisibility))

/* ---------- 容器启停开关（仅 session 可改，开启需确认） ---------- */
const controlEnabled = ref(false)
const controlEpoch = ref(0) // 变化时重挂 Docker 卡片以重读开关状态
const pendingEnableControl = ref(false)
onMounted(async () => {
  try {
    const enabled = await widgetApi.getContainerControl()
    if (!disposed) controlEnabled.value = enabled
  } catch {
    if (!disposed) controlEnabled.value = false
  }
})

async function setControl(enabled: boolean) {
  try {
    controlEnabled.value = await widgetApi.setContainerControl(enabled)
    controlEpoch.value++
    toast.success(enabled ? '容器启停已开启' : '容器启停已关闭')
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    pendingEnableControl.value = false
  }
}

function onControlToggle() {
  if (controlEnabled.value) {
    void setControl(false)
  } else {
    pendingEnableControl.value = true
  }
}

/* ---------- 编辑：添加 / 参数 / 删除 ---------- */
const showCatalog = ref(false)
const adding = ref(false)

async function addWidget(def: CatalogWidget) {
  adding.value = true
  try {
    const created = await widgetApi.createInstance({ widgetId: def.id })
    instances.value.push(created)
    showCatalog.value = false
    syncPolling()
    toast.success(`已添加「${def.name}」`)
    if (def.paramsSchema.length) openEditor(created)
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    adding.value = false
  }
}

interface EditorState {
  instance: WidgetInstance
  values: Record<string, string | number | string[]>
  size: WidgetSize
  enabled: boolean
}
const editor = ref<EditorState | null>(null)
const saving = ref(false)

function openEditor(inst: WidgetInstance) {
  const def = catalogById.value.get(inst.widgetId)
  const values: Record<string, string | number | string[]> = {}
  for (const p of def?.paramsSchema ?? []) {
    const v = inst.params[p.key]
    if (p.type === 'url-list') {
      const list = Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : []
      // 简报入口旧实例只有 urlWan/urlCustom：并入列表打开编辑不丢
      if (!list.length && inst.widgetId === 'briefing-link') {
        for (const key of ['urlWan', 'urlCustom']) {
          const old = inst.params[key]
          if (typeof old === 'string' && old.trim()) list.push(old)
        }
      }
      values[p.key] = list.length ? list : ['']
    } else {
      values[p.key] =
        typeof v === 'string' || typeof v === 'number' ? v : (p.default as string | number)
    }
  }
  editor.value = { instance: inst, values, size: inst.size, enabled: inst.enabled }
}

async function saveEditor() {
  const ed = editor.value
  if (!ed) return
  saving.value = true
  try {
    const updated = await widgetApi.updateInstance(ed.instance.id, {
      params: { ...ed.values },
      size: ed.size,
      enabled: ed.enabled,
    })
    replaceInstance(updated)
    editor.value = null
    toast.success('已保存')
    if (shouldPoll(updated)) {
      await fetchData(updated, true)
      schedule(updated)
    } else {
      clearTimer(updated.id)
    }
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    saving.value = false
  }
}

function replaceInstance(updated: WidgetInstance) {
  const idx = instances.value.findIndex((i) => i.id === updated.id)
  if (idx >= 0) instances.value[idx] = updated
}

const pendingDelete = ref<WidgetInstance | null>(null)
const deleting = ref(false)

async function confirmDelete() {
  const target = pendingDelete.value
  if (!target) return
  deleting.value = true
  try {
    await widgetApi.deleteInstance(target.id)
    instances.value = instances.value.filter((i) => i.id !== target.id)
    clearTimer(target.id)
    delete dataById.value[target.id]
    pendingDelete.value = null
    toast.success('已删除')
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    deleting.value = false
  }
}

async function toggleEnabled(inst: WidgetInstance) {
  try {
    const updated = await widgetApi.updateInstance(inst.id, { enabled: !inst.enabled })
    replaceInstance(updated)
    if (shouldPoll(updated)) {
      await fetchData(updated, true)
      schedule(updated)
    } else {
      clearTimer(updated.id)
    }
  } catch (e) {
    toast.error(errorText(e))
  }
}

const sizeCycle: WidgetSize[] = ['1x1', '2x1', '2x2', '4x2']
async function cycleSize(inst: WidgetInstance) {
  const next = sizeCycle[(sizeCycle.indexOf(inst.size) + 1) % sizeCycle.length]
  try {
    replaceInstance(await widgetApi.updateInstance(inst.id, { size: next }))
  } catch (e) {
    toast.error(errorText(e))
  }
}

/* ---------- 排序：拖拽（桌面）+ 上下移（触屏兜底） ---------- */
async function persistOrder() {
  instances.value.forEach((inst, i) => (inst.sort = i))
  try {
    await widgetApi.reorderInstances(instances.value.map((i) => i.id))
  } catch (e) {
    toast.error(`排序保存失败：${errorText(e)}`)
    load()
  }
}

async function moveBy(inst: WidgetInstance, delta: number) {
  const list = [...instances.value]
  const from = list.findIndex((i) => i.id === inst.id)
  const to = from + delta
  if (from < 0 || to < 0 || to >= list.length) return
  const [moved] = list.splice(from, 1)
  list.splice(to, 0, moved)
  instances.value = list
  await persistOrder()
}

const dragId = ref<number | null>(null)
const dropTarget = ref<{ id: number; pos: 'before' | 'after' } | null>(null)

function onDragStart(inst: WidgetInstance, e: DragEvent) {
  dragId.value = inst.id
  e.dataTransfer?.setData('text/plain', `widget:${inst.id}`)
  if (e.dataTransfer) e.dataTransfer.effectAllowed = 'move'
}

function onDragOver(inst: WidgetInstance, e: DragEvent) {
  if (dragId.value === null || dragId.value === inst.id) return
  e.preventDefault()
  const rect = (e.currentTarget as HTMLElement).getBoundingClientRect()
  const pos = e.clientX < rect.left + rect.width / 2 ? 'before' : 'after'
  dropTarget.value = { id: inst.id, pos }
  if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'
}

async function onDrop(inst: WidgetInstance, e: DragEvent) {
  e.preventDefault()
  const draggedId = dragId.value
  const pos = dropTarget.value?.id === inst.id ? dropTarget.value.pos : 'before'
  dragId.value = null
  dropTarget.value = null
  if (draggedId === null || draggedId === inst.id) return
  const list = instances.value.filter((i) => i.id !== draggedId)
  const dragged = instances.value.find((i) => i.id === draggedId)
  if (!dragged) return
  let insertAt = list.findIndex((i) => i.id === inst.id)
  if (insertAt < 0) insertAt = list.length
  else if (pos === 'after') insertAt += 1
  list.splice(insertAt, 0, dragged)
  instances.value = list
  await persistOrder()
}

function clearDrag() {
  dragId.value = null
  dropTarget.value = null
}

/** 编辑模式下卡片本身不可点（简报卡不跳转），编辑条按钮除外 */
function onCellClickCapture(e: MouseEvent) {
  if (!editMode.value) return
  const target = e.target as HTMLElement
  if (!target.closest('.edit-bar')) {
    e.preventDefault()
    e.stopPropagation()
  }
}

function widgetName(inst: WidgetInstance): string {
  return catalogById.value.get(inst.widgetId)?.name ?? inst.widgetId
}
</script>

<template>
  <section class="widget-section">
    <div class="section-head">
      <button
        class="section-title-btn text-panel"
        :aria-expanded="!sectionCollapsed"
        :aria-label="sectionCollapsed ? '展开小组件' : '折叠小组件'"
        :title="sectionCollapsed ? '展开小组件' : '折叠小组件'"
        @click="toggleSection"
      >
        <h2>小组件</h2>
        <span class="chevron" :class="{ folded: sectionCollapsed }" aria-hidden="true">▾</span>
      </button>
      <div class="head-actions">
        <template v-if="editMode">
          <label class="control-toggle small" title="开启后可在 Docker 容器卡片上启停容器">
            容器启停
            <button
              class="switch"
              :class="{ on: controlEnabled }"
              role="switch"
              :aria-checked="controlEnabled"
              aria-label="容器启停开关"
              @click="onControlToggle"
            />
          </label>
          <button class="btn btn-sm" @click="showCatalog = true">＋ 添加小组件</button>
        </template>
        <button
          v-if="props.editMode === undefined"
          class="btn btn-sm"
          :class="{ 'btn-primary': editMode }"
          @click="internalEdit = !internalEdit"
        >
          {{ editMode ? '完成' : '编辑' }}
        </button>
      </div>
    </div>

    <div v-if="loading" class="widget-grid" aria-hidden="true">
      <div class="widget-cell size-2-2"><div class="skeleton-cell" /></div>
      <div class="widget-cell"><div class="skeleton-cell" /></div>
      <div class="widget-cell"><div class="skeleton-cell" /></div>
      <div class="widget-cell size-2-1"><div class="skeleton-cell" /></div>
    </div>
    <div v-else-if="loadError && !hasSnapshot" class="empty-state load-failed">
      小组件加载失败：{{ loadError }}
      <div style="margin-top: 12px"><button class="btn" @click="load">重试</button></div>
    </div>
    <template v-else>
    <p v-if="loadError" class="stale-banner">
      <span>小组件刷新失败（{{ loadError }}），下方为上次数据，可能已过期。</span>
      <button class="btn btn-sm" @click="load">重试</button>
    </p>
    <div v-if="!visibleInstances.length" class="widget-empty faint small">
      <template v-if="editMode">还没有，点上方按钮添加。</template>
      <template v-else>还没有启用的，开启编辑模式添加。</template>
    </div>

    <div v-else-if="!sectionCollapsed || editMode" class="widget-grid">
      <div
        v-for="inst in visibleInstances"
        :key="inst.id"
        class="widget-cell"
        :class="[
          `size-${inst.size.replace('x', '-')}`,
          `widget-${inst.widgetId}`,
          {
            collapsed: !editMode && isWidgetCollapsed(inst.id),
            disabled: !inst.enabled,
            dragging: dragId === inst.id,
            'drop-before': dropTarget?.id === inst.id && dropTarget.pos === 'before',
            'drop-after': dropTarget?.id === inst.id && dropTarget.pos === 'after',
          },
        ]"
        :draggable="editMode"
        @dragstart="onDragStart(inst, $event)"
        @dragover="onDragOver(inst, $event)"
        @drop="onDrop(inst, $event)"
        @dragend="clearDrag"
        @click.capture="onCellClickCapture"
      >
        <!-- 注意：下方 WidgetShell 的 v-else 必须紧跟此 v-if，
             中间插入任何 v-if 元素（如 stale-age span）都会让 v-else
             改绑、空壳与真组件同时渲染出重影框（2026-12-17 事故） -->
        <WidgetCollapseWrap
          v-if="inst.enabled && widgetComponents[inst.widgetId]"
          :instance-id="inst.id"
          :edit-mode="editMode"
          @expand="onWidgetExpand(inst)"
        >
          <component
            :is="widgetComponents[inst.widgetId]"
            :key="inst.widgetId === 'docker-containers' ? controlEpoch : 0"
            :instance="inst"
            :data="envelopeOf(inst)?.data ?? null"
            :loading="!!fetchingIds[inst.id] && !envelopeOf(inst)"
            :error="envelopeOf(inst) && !envelopeOf(inst)!.ok ? envelopeOf(inst)!.error ?? '' : ''"
            @refresh="fetchData(inst, true)"
          />
        </WidgetCollapseWrap>
        <WidgetShell
          v-else
          :title="widgetName(inst)"
          :error="
            !inst.enabled
              ? '已停用'
              : `未知小组件（${inst.widgetId}），可删除`
          "
        />
        <span v-if="staleLabel(inst)" class="stale-age">{{ staleLabel(inst) }}</span>

        <div v-if="editMode" class="edit-bar">
          <button class="icon-btn dyn-btn" style="--dyn-w: 2.2em" aria-label="上移" @click="moveBy(inst, -1)">
            <span aria-hidden="true">↑</span><span class="dyn-label" aria-hidden="true">上移</span>
          </button>
          <button class="icon-btn dyn-btn" style="--dyn-w: 2.2em" aria-label="下移" @click="moveBy(inst, 1)">
            <span aria-hidden="true">↓</span><span class="dyn-label" aria-hidden="true">下移</span>
          </button>
          <button class="btn btn-ghost btn-sm size-btn dyn-btn" style="--dyn-w: 2.2em" aria-label="切换尺寸" @click="cycleSize(inst)">
            <span class="dyn-label dyn-label-lead" aria-hidden="true">尺寸</span><span aria-hidden="true">{{ inst.size }}</span>
          </button>
          <button
            class="switch"
            :class="{ on: inst.enabled }"
            role="switch"
            :aria-checked="inst.enabled"
            :aria-label="inst.enabled ? '停用' : '启用'"
            :title="inst.enabled ? '停用' : '启用'"
            @click="toggleEnabled(inst)"
          />
          <button class="icon-btn dyn-btn" style="--dyn-w: 4.2em" aria-label="编辑参数" @click="openEditor(inst)">
            <span aria-hidden="true">✎</span><span class="dyn-label" aria-hidden="true">编辑参数</span>
          </button>
          <button
            class="icon-btn danger dyn-btn"
            style="--dyn-w: 2.2em"
            aria-label="删除"
            @click="pendingDelete = inst"
          >
            <span aria-hidden="true">🗑</span><span class="dyn-label" aria-hidden="true">删除</span>
          </button>
        </div>
      </div>
    </div>

    </template>

    <!-- 添加：catalog 选择 -->
    <Modal v-if="showCatalog" title="添加小组件" @close="showCatalog = false">
      <div class="catalog-list">
        <button
          v-for="def in catalog"
          :key="def.id"
          class="catalog-item"
          :disabled="adding"
          @click="addWidget(def)"
        >
          <span class="catalog-name">
            {{ def.name }}
            <span class="chip">{{ def.defaultSize }}</span>
          </span>
          <span class="muted small">{{ def.description }}</span>
        </button>
      </div>
    </Modal>

    <!-- 参数编辑：按 paramsSchema 自动渲染 -->
    <Modal
      v-if="editor"
      :title="`编辑「${widgetName(editor.instance)}」`"
      :head-label="widgetName(editor.instance)"
      @close="editor = null"
    >
      <form @submit.prevent="saveEditor">
        <template
          v-for="p in catalogById.get(editor.instance.widgetId)?.paramsSchema ?? []"
          :key="p.key"
        >
        <OtherUrlsEditor
          v-if="p.type === 'url-list'"
          :model-value="editor.values[p.key] as string[]"
          :label="p.label"
          @update:model-value="editor.values[p.key] = $event"
        />
        <label v-else class="field">
          <span>{{ p.label }}</span>
          <input
            v-if="p.type === 'number'"
            v-model.number="editor.values[p.key]"
            type="number"
          />
          <input
            v-else-if="p.type === 'date'"
            v-model="editor.values[p.key]"
            type="date"
          />
          <input
            v-else-if="p.type === 'url'"
            v-model="editor.values[p.key]"
            type="text"
            inputmode="url"
            placeholder="http://…"
          />
          <input v-else v-model="editor.values[p.key]" type="text" />
        </label>
        </template>
        <div class="form-row">
          <label class="field">
            <span>尺寸</span>
            <div class="segmented">
              <button
                v-for="s in sizeCycle"
                :key="s"
                type="button"
                :class="{ active: editor.size === s }"
                @click="editor.size = s"
              >
                {{ s }}
              </button>
            </div>
          </label>
          <label class="field">
            <span>启用</span>
            <button
              type="button"
              class="switch"
              :class="{ on: editor.enabled }"
              role="switch"
              :aria-checked="editor.enabled"
              @click="editor.enabled = !editor.enabled"
            />
          </label>
        </div>
        <div class="modal-foot plain">
          <button type="button" class="btn" @click="editor = null">取消</button>
          <button type="submit" class="btn btn-primary" :disabled="saving">
            <span v-if="saving" class="spinner" />
            保存
          </button>
        </div>
      </form>
    </Modal>

    <ConfirmDialog
      v-if="pendingDelete"
      title="删除小组件"
      :message="`确定删除「${widgetName(pendingDelete)}」小组件？`"
      :busy="deleting"
      @confirm="confirmDelete"
      @cancel="pendingDelete = null"
    />
    <ConfirmDialog
      v-if="pendingEnableControl"
      title="开启容器启停"
      message="开启后，登录面板即可在 Docker 容器卡片上启动/停止/重启容器（经 docker.sock 执行，权限等同宿主机）。确定开启？"
      confirm-text="开启"
      @confirm="setControl(true)"
      @cancel="pendingEnableControl = false"
    />
  </section>
</template>

<style scoped>
.widget-section {
  margin-top: 28px;
}
.section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
}
.section-title-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 6px;
  margin: -4px -6px;
  border: none;
  border-radius: 10px;
  background: transparent;
  color: inherit;
  cursor: pointer;
}
.section-title-btn .chevron {
  color: var(--text-3);
  transition: transform 0.18s ease;
}
.section-title-btn .chevron.folded {
  transform: rotate(-90deg);
}
.section-head h2 {
  margin: 0;
  font-size: 16px;
  font-weight: 700;
}
.head-actions {
  display: flex;
  align-items: center;
  gap: 12px;
}
.control-toggle {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  color: var(--text-2);
}
.widget-grid {
  display: grid;
  /* 1x1 更小：标准 5 列（1600 宽约 305px/格，原 4 列约 385px），
     行高走密度变量（宽松 148 / 标准 128 / 紧凑 112） */
  grid-template-columns: repeat(5, 1fr);
  grid-auto-rows: var(--density-widget-row, 128px);
  gap: var(--density-widget-gap);
}
:root[data-density='loose'] .widget-grid { grid-template-columns: repeat(4, 1fr); }
:root[data-density='compact'] .widget-grid { grid-template-columns: repeat(6, 1fr); }
.widget-cell {
  position: relative;
  min-width: 0;
}
.widget-cell.size-2-1 {
  grid-column: span 2;
}
.widget-cell.size-2-2 {
  grid-column: span 2;
  grid-row: span 2;
}
/* 宽版（影视推荐横向拉长）：占 4 列 2 行；窄屏/手机退化为整行 */
.widget-cell.size-4-2 {
  grid-column: span 4;
  grid-row: span 2;
}
/* 折叠的小组件只占标题行高；dense 填充让后面的组件补位不留大洞 */
.widget-grid { grid-auto-flow: row dense; }
.widget-cell.collapsed {
  grid-row: span 1;
  align-self: start;
}
.skeleton-cell {
  height: 100%;
  min-height: var(--density-widget-row, 128px);
  border-radius: var(--radius);
  background: var(--surface);
  opacity: 0.55;
  animation: skeleton-pulse 1.4s ease-in-out infinite;
}
@keyframes skeleton-pulse { 50% { opacity: 0.3; } }
.widget-cell.disabled {
  opacity: 0.55;
}
.widget-cell.dragging {
  opacity: 0.45;
}
.widget-cell.drop-before {
  box-shadow: -3px 0 0 0 var(--accent);
  border-radius: var(--radius);
}
.widget-cell.drop-after {
  box-shadow: 3px 0 0 0 var(--accent);
  border-radius: var(--radius);
}
.edit-bar {
  position: absolute;
  left: 8px;
  right: 8px;
  bottom: 8px;
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 3px;
  padding: 4px 6px;
  border-radius: 10px;
  background: var(--popover-bg);
  border: 1px solid var(--border-strong);
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.22);
  backdrop-filter: blur(12px);
  -webkit-backdrop-filter: blur(12px);
  z-index: 2;
}
.edit-bar .switch {
  margin: 0 4px;
}
.size-btn {
  font-variant-numeric: tabular-nums;
  padding: 2px 7px;
  /* .btn 的 gap 会在标签折叠（宽 0）时仍占 6px，间距改由标签展开边距提供 */
  gap: 0;
}
/* 编辑条是卡内底部覆盖层、按钮右对齐：标签展开借条内左侧空白，不推挤网格。
   尺寸钮标签在数值前展开，间距方向与通用 .dyn-label 相反，单独修正 */
.edit-bar .dyn-btn {
  width: auto;
  min-width: 28px;
  padding-left: 6px;
  padding-right: 6px;
}
@media (hover: hover) and (min-width: 721px) {
  .edit-bar .dyn-btn:hover .dyn-label-lead,
  .edit-bar .dyn-btn:focus-visible .dyn-label-lead {
    margin-left: 0;
    margin-right: 4px;
  }
}
.widget-empty {
  border: 1px dashed var(--border-strong);
  border-radius: var(--radius);
  padding: 22px;
  text-align: center;
}
.catalog-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.catalog-item {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 3px;
  text-align: left;
  padding: 11px 13px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--surface);
  color: var(--text);
  transition: background 0.15s ease, border-color 0.15s ease;
}
.catalog-item:hover:not(:disabled) {
  background: var(--surface-hover);
  border-color: var(--border-strong);
}
.catalog-name {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-weight: 650;
  font-size: 14.5px;
}
@media (max-width: 1100px) {
  .widget-grid { grid-template-columns: repeat(4, 1fr); }
  :root[data-density='loose'] .widget-grid { grid-template-columns: repeat(3, 1fr); }
  :root[data-density='compact'] .widget-grid { grid-template-columns: repeat(5, 1fr); }
}
@media (max-width: 760px) {
  .widget-section {
    margin-top: 22px;
  }
  .section-head {
    flex-wrap: wrap;
  }
  .head-actions {
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: 8px;
    margin-left: auto;
  }
  .head-actions .btn,
  .modal-foot .btn {
    min-height: 40px;
  }
  /* 开关视觉轨不变，命中区扩到 40px 高 */
  .head-actions .switch,
  .edit-bar .switch,
  .form-row .switch {
    height: 40px;
    background: transparent;
  }
  .head-actions .switch::before,
  .edit-bar .switch::before,
  .form-row .switch::before {
    content: '';
    position: absolute;
    inset: 8.5px 0;
    border-radius: 999px;
    background: var(--border-strong);
  }
  .head-actions .switch.on::before,
  .edit-bar .switch.on::before,
  .form-row .switch.on::before {
    background: var(--green);
  }
  .head-actions .switch::after,
  .edit-bar .switch::after,
  .form-row .switch::after {
    top: 11.5px;
  }
  /* 手机自动排布（Jackie 2026-12-14 截图：NAS/待办半宽旁留空、
     magpie 全宽双高下半截全空）：
     - 2 列 + dense 填充：半宽 1x1 自动配对补位，不再被全宽组件
       隔开留半行空白（视觉顺序可能与排序略有出入，换空间利用）；
     - 行高自然（auto）：高度由内容决定，2x1/2x2 全宽但不再强制
       双高；列表型组件在各自样式里封顶滚动区高度防无限长；
     - 1x1/2x1 保底密度行高（136 标准），同行配对等高拉伸。 */
  .widget-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    grid-auto-rows: auto;
    grid-auto-flow: row dense;
  }
  :root[data-density='loose'] .widget-grid,
  :root[data-density='compact'] .widget-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .widget-cell {
    min-width: 0;
    min-height: var(--density-widget-row, 136px);
  }
  .widget-cell.collapsed {
    min-height: 0;
  }
  .widget-cell.size-2-2 {
    grid-row: auto;
    min-height: calc(var(--density-widget-row, 136px) * 2 + var(--density-widget-gap));
  }
  .widget-cell.size-4-2 {
    min-height: calc(var(--density-widget-row, 136px) * 2 + var(--density-widget-gap));
  }
  .widget-cell.size-4-2 {
    grid-column: span 2;
    grid-row: auto;
  }
  /* 编辑条：1x1 内 6 个控件放不下一行，改 3 列两行、每钮 40px */
  .edit-bar {
    display: grid;
    grid-template-columns: repeat(3, 40px);
    justify-content: end;
    justify-items: center;
    gap: 2px;
    padding: 4px;
  }
  .edit-bar .icon-btn,
  .edit-bar .size-btn {
    width: 100%;
    min-width: 40px;
    height: 40px;
  }
  .edit-bar .switch {
    margin: 0;
  }
  .catalog-item {
    min-height: 56px;
  }
  .segmented {
    flex-wrap: wrap;
  }
  .segmented button {
    min-height: 40px;
    padding: 6px 16px;
  }
  .field input {
    min-height: 44px;
    font-size: 16px; /* 防 iOS 聚焦自动放大 */
  }
}
.stale-age {
  position: absolute;
  right: 8px;
  bottom: 6px;
  z-index: 3;
  font-size: 10.5px;
  color: var(--amber, #d97706);
  background: color-mix(in srgb, var(--surface) 82%, transparent);
  padding: 1px 6px;
  border-radius: 999px;
  pointer-events: none;
}
</style>
