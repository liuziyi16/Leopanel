<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { errorText, toast } from '../composables/useToast'
import {
  TODO_LIST_COLORS,
  dueDateStr,
  fmtDue,
  isOverdue,
  repeatLabel,
  todayStr,
  todoApi,
  type SmartCounts,
  type Todo,
  type TodoList,
  type TodoUpdateInput,
  type TodoView,
} from '../todo-api'
import { isImeComposing } from '../utils'
import ConfirmDialog from './ConfirmDialog.vue'

// 待办整页（微软 To Do 精简版）：左清单导航 + 主列表 + 详情侧栏。
// 整合者把本组件挂到顶栏导航即可，无必填 props。
const props = withDefaults(defineProps<{ initialView?: TodoView }>(), {
  initialView: 'myday',
})

const MAX_DEPTH = 5

const view = ref<TodoView>(props.initialView)
const lists = ref<TodoList[]>([])
const smart = ref<SmartCounts>({ myDay: 0, important: 0, planned: 0, done: 0, trash: 0 })
const todos = ref<Todo[]>([])
const loading = ref(true)
const loadError = ref('')
const quickAdd = ref('')
const collapsed = ref<Set<number>>(new Set())
const doneOpen = ref(false)

const selectedId = ref<number | null>(null)
const detail = ref<Todo | null>(null)
const detailDepth = ref(1)

const isTrash = computed(() => view.value === 'trash')
const isDoneView = computed(() => view.value === 'done')
const currentList = computed(() =>
  view.value.startsWith('list:')
    ? lists.value.find((l) => l.id === Number(view.value.slice(5))) ?? null
    : null,
)
const viewTitle = computed(() => {
  switch (view.value) {
    case 'myday':
      return '我的一天'
    case 'important':
      return '重要'
    case 'planned':
      return '计划内'
    case 'done':
      return '已完成'
    case 'trash':
      return '回收站'
    default:
      return currentList.value?.name ?? '清单'
  }
})
const viewSubtitle = computed(() => {
  if (view.value === 'myday') {
    const d = new Date()
    return `${d.getMonth() + 1}月${d.getDate()}日`
  }
  return ''
})

/* ---------- 加载 ---------- */

function findInTree(roots: Todo[], id: number): Todo | null {
  for (const t of roots) {
    if (t.id === id) return t
    const hit = findInTree(t.children, id)
    if (hit) return hit
  }
  return null
}

let loadListsSeq = 0
async function loadLists() {
  const seq = ++loadListsSeq
  const res = await todoApi.lists()
  if (seq !== loadListsSeq) return
  lists.value = res.lists
  smart.value = res.smart
}

let loadTodosSeq = 0
async function loadTodos() {
  const seq = ++loadTodosSeq
  const forView = view.value
  const res = await todoApi.list(forView)
  if (seq !== loadTodosSeq || view.value !== forView) return // 过期响应丢弃
  todos.value = res.todos
  // 详情快照与最新树同步；任务已不在当前视图时保留快照继续编辑
  if (selectedId.value !== null) {
    const fresh = findInTree(todos.value, selectedId.value)
    if (fresh) detail.value = fresh
  }
}

async function reloadAll() {
  await Promise.all([loadLists(), loadTodos()])
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    await reloadAll()
  } catch (e) {
    loadError.value = errorText(e)
  } finally {
    loading.value = false
  }
}
onMounted(load)

async function switchView(v: TodoView) {
  if (view.value === v) return
  view.value = v
  selectedId.value = null
  detail.value = null
  doneOpen.value = false
  loading.value = true
  try {
    await loadTodos()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    loading.value = false
  }
}

/* ---------- 列表行（树拍平 + 分组） ---------- */

interface Row {
  todo: Todo
  depth: number // 0 起
  childDone: number
  childTotal: number
}

function flatten(roots: Todo[], depth = 0): Row[] {
  const rows: Row[] = []
  for (const t of roots) {
    rows.push({
      todo: t,
      depth,
      childDone: t.children.filter((c) => c.doneAt).length,
      childTotal: t.children.length,
    })
    if (t.children.length && !collapsed.value.has(t.id)) {
      rows.push(...flatten(t.children, depth + 1))
    }
  }
  return rows
}

interface Section {
  key: string
  label: string
  overdue: boolean
  rows: Row[]
  collapsibleDone: boolean
}

const sections = computed<Section[]>(() => {
  const open = todos.value.filter((t) => !t.doneAt)
  const done = todos.value.filter((t) => t.doneAt)
  const doneSection: Section = {
    key: 'done',
    label: `已完成 ${done.length}`,
    overdue: false,
    rows: doneOpen.value ? flatten(done) : [],
    collapsibleDone: true,
  }
  if (isTrash.value) {
    return [{ key: 'trash', label: '', overdue: false, rows: flatten(todos.value), collapsibleDone: false }]
  }
  if (isDoneView.value) {
    return [{ key: 'done-all', label: '', overdue: false, rows: flatten(todos.value), collapsibleDone: false }]
  }
  if (view.value === 'planned') {
    const sorted = [...open].sort((a, b) => a.dueAt.localeCompare(b.dueAt))
    const groups = new Map<string, Todo[]>()
    for (const t of sorted) {
      const key = isOverdue(t) ? 'overdue' : dueDateStr(t.dueAt)
      if (!groups.has(key)) groups.set(key, [])
      groups.get(key)!.push(t)
    }
    const out: Section[] = []
    for (const [key, roots] of groups) {
      out.push({
        key,
        label: key === 'overdue' ? '逾期' : fmtDue(roots[0].dueAt).replace(/ \d{2}:\d{2}$/, ''),
        overdue: key === 'overdue',
        rows: flatten(roots),
        collapsibleDone: false,
      })
    }
    if (done.length) out.push(doneSection)
    return out
  }
  const out: Section[] = [
    { key: 'open', label: '', overdue: false, rows: flatten(open), collapsibleDone: false },
  ]
  if (done.length) out.push(doneSection)
  return out
})

const isEmpty = computed(() => !loading.value && todos.value.length === 0)

// 计划内视图分组标题已是日期，行内只显示时间；无具体时间则整项不显示
function rowDueText(todo: Todo, sectionKey: string): string {
  const full = fmtDue(todo.dueAt)
  if (view.value !== 'planned' || sectionKey === 'overdue') return full
  const m = /(\d{2}:\d{2})$/.exec(full)
  return m ? m[1] : ''
}

function toggleCollapse(id: number) {
  const next = new Set(collapsed.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  collapsed.value = next
}

function listName(listId: number): string {
  return lists.value.find((l) => l.id === listId)?.name ?? ''
}
function listColor(listId: number): string {
  return lists.value.find((l) => l.id === listId)?.color ?? '#64748b'
}

/* ---------- 任务操作 ---------- */

async function run(fn: () => Promise<void>) {
  try {
    await fn()
  } catch (e) {
    toast.error(errorText(e))
    load()
  }
}

async function submitQuickAdd() {
  const title = quickAdd.value.trim()
  if (!title) return
  quickAdd.value = ''
  await run(async () => {
    const input: Parameters<typeof todoApi.create>[0] = { title }
    if (view.value === 'myday') input.myDay = true
    else if (view.value === 'important') input.important = true
    else if (view.value === 'planned') {
      const d = new Date()
      d.setHours(9, 0, 0, 0)
      input.dueAt = d.toISOString()
    } else if (currentList.value) input.listId = currentList.value.id
    await todoApi.create(input)
    await reloadAll()
  })
}

const togglingIds = new Set<number>()
async function toggleDone(todo: Todo) {
  if (togglingIds.has(todo.id)) return
  togglingIds.add(todo.id)
  try {
    await run(async () => {
      const res = await todoApi.toggle(todo.id)
      if (res.next) toast.success(`已完成，下一条 ${fmtDue(res.next.dueAt)}`)
      await reloadAll()
    })
  } finally {
    togglingIds.delete(todo.id)
  }
}

async function toggleStar(todo: Todo) {
  todo.important = !todo.important // 即时反馈
  await run(async () => {
    await todoApi.update(todo.id, { important: todo.important })
    await reloadAll()
  })
}

function select(todo: Todo, depth: number) {
  selectedId.value = todo.id
  detail.value = todo
  detailDepth.value = depth + 1
}

function pruneFromTree(roots: Todo[], id: number): boolean {
  const idx = roots.findIndex((t) => t.id === id)
  if (idx >= 0) {
    roots.splice(idx, 1)
    return true
  }
  return roots.some((t) => pruneFromTree(t.children, id))
}

async function removeTodo(todo: Todo) {
  await run(async () => {
    await todoApi.remove(todo.id)
    if (selectedId.value === todo.id) {
      selectedId.value = null
      detail.value = null
    }
    toast.success('已移入回收站')
    await reloadAll()
    // 详情不在当前视图树里时，手动把已删子任务从详情快照摘掉
    if (detail.value && !findInTree(todos.value, detail.value.id)) {
      pruneFromTree(detail.value.children, todo.id)
      detail.value = { ...detail.value, children: [...detail.value.children] }
    }
  })
}

async function restoreTodo(todo: Todo) {
  await run(async () => {
    await todoApi.restore(todo.id)
    toast.success('已恢复')
    await reloadAll()
  })
}

const pendingPurge = ref<Todo | null>(null)
async function purgeTodo() {
  const target = pendingPurge.value
  if (!target) return
  pendingPurge.value = null
  await run(async () => {
    await todoApi.purge(target.id)
    toast.success('已彻底删除')
    await reloadAll()
  })
}

/* ---------- 拖拽排序（同级内，HTML5 DnD） ---------- */

const dragId = ref<number | null>(null)
const dropMark = ref<{ id: number; pos: 'before' | 'after' } | null>(null)
const canDrag = computed(() => !isTrash.value && view.value !== 'planned' && !isDoneView.value)

function siblingIds(todo: Todo): number[] {
  if (todo.parentId === 0) {
    return todos.value.filter((t) => !t.doneAt === !todo.doneAt).map((t) => t.id)
  }
  const parent = findInTree(todos.value, todo.parentId)
  if (parent) return parent.children.map((c) => c.id)
  if (detail.value && detail.value.id === todo.parentId) {
    return detail.value.children.map((c) => c.id)
  }
  return [todo.id]
}

function onDragStart(todo: Todo, e: DragEvent) {
  dragId.value = todo.id
  e.dataTransfer?.setData('text/plain', `todo:${todo.id}`)
  if (e.dataTransfer) e.dataTransfer.effectAllowed = 'move'
}

function onDragOver(todo: Todo, e: DragEvent) {
  if (dragId.value === null || dragId.value === todo.id) return
  const dragged = findInTree(todos.value, dragId.value) ?? detail.value?.children.find((c) => c.id === dragId.value)
  if (!dragged || dragged.parentId !== todo.parentId) return // 只允许同级
  e.preventDefault()
  const rect = (e.currentTarget as HTMLElement).getBoundingClientRect()
  dropMark.value = { id: todo.id, pos: e.clientY < rect.top + rect.height / 2 ? 'before' : 'after' }
  if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'
}

async function onDrop(todo: Todo, e: DragEvent) {
  e.preventDefault()
  const draggedId = dragId.value
  const pos = dropMark.value?.id === todo.id ? dropMark.value.pos : 'before'
  dragId.value = null
  dropMark.value = null
  if (draggedId === null || draggedId === todo.id) return
  const ids = siblingIds(todo).filter((id) => id !== draggedId)
  const at = ids.indexOf(todo.id)
  if (at < 0) return
  ids.splice(pos === 'before' ? at : at + 1, 0, draggedId)
  await run(async () => {
    await todoApi.reorder(ids)
    await loadTodos()
  })
}

/* ---------- 清单管理 ---------- */

const listEditor = ref<{ id: number | null; name: string; color: string } | null>(null)
const savingList = ref(false)
const pendingDeleteList = ref<TodoList | null>(null)

async function saveList() {
  const ed = listEditor.value
  if (!ed || !ed.name.trim() || savingList.value) return
  savingList.value = true
  try {
  await run(async () => {
    if (ed.id === null) {
      const created = await todoApi.createList(ed.name.trim(), ed.color)
      listEditor.value = null
      await loadLists()
      await switchView(`list:${created.id}`)
    } else {
      await todoApi.updateList(ed.id, ed.name.trim(), ed.color)
      listEditor.value = null
      await loadLists()
    }
  })
  } finally {
    savingList.value = false
  }
}

async function deleteList() {
  const target = pendingDeleteList.value
  if (!target) return
  pendingDeleteList.value = null
  await run(async () => {
    await todoApi.deleteList(target.id)
    toast.success(`清单「${target.name}」已删除，任务已移入其他清单`)
    if (view.value === `list:${target.id}`) view.value = 'myday'
    await reloadAll()
  })
}

/* ---------- 详情侧栏 ---------- */

const titleInput = ref('')
const noteInput = ref('')
const repeatChoice = ref('')
const customN = ref(2)
const customUnit = ref<'day' | 'week' | 'month'>('day')
const newSubtask = ref('')
const addingUnder = ref<{ id: number; depth: number; text: string } | null>(null)

watch(
  () => detail.value?.id,
  () => {
    const d = detail.value
    titleInput.value = d?.title ?? ''
    noteInput.value = d?.note ?? ''
    newSubtask.value = ''
    addingUnder.value = null
    const rule = d?.repeatRule ?? ''
    const m = /^every:(\d+):(day|week|month|year)$/.exec(rule)
    if (m) {
      repeatChoice.value = 'custom'
      customN.value = Number(m[1])
      customUnit.value = (m[2] === 'year' ? 'month' : m[2]) as typeof customUnit.value
    } else {
      repeatChoice.value = rule
    }
  },
)

const detailRows = computed<Row[]>(() =>
  detail.value ? flatten(detail.value.children) : [],
)
const inMyDay = computed(
  () => !!detail.value && detail.value.myDayDate === todayStr(),
)

function dueLocalValue(dueAt: string): string {
  if (!dueAt) return ''
  const d = new Date(dueAt)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`
}

async function saveDetail(patch: TodoUpdateInput) {
  const d = detail.value
  if (!d) return
  await run(async () => {
    const updated = await todoApi.update(d.id, patch)
    detail.value = { ...updated, children: d.children }
    await reloadAll()
  })
}

async function saveTitle() {
  const d = detail.value
  if (!d || titleInput.value.trim() === d.title) return
  if (!titleInput.value.trim()) {
    titleInput.value = d.title
    return
  }
  await saveDetail({ title: titleInput.value.trim() })
}

async function saveNote() {
  const d = detail.value
  if (!d || noteInput.value === d.note) return
  await saveDetail({ note: noteInput.value })
}

async function onDueChange(e: Event) {
  const v = (e.target as HTMLInputElement).value
  await saveDetail({ dueAt: v ? new Date(v).toISOString() : '' })
}

async function onRepeatChange() {
  const rule =
    repeatChoice.value === 'custom'
      ? `every:${Math.max(1, Math.min(365, customN.value || 1))}:${customUnit.value}`
      : repeatChoice.value
  await saveDetail({ repeatRule: rule })
}

async function addSubtask(parentId: number, title: string) {
  if (!title.trim()) return
  await run(async () => {
    const created = await todoApi.create({ title: title.trim(), parentId })
    await reloadAll()
    // 详情不在当前视图树里时，手动把新子任务并入详情快照的父节点
    if (detail.value && !findInTree(todos.value, detail.value.id)) {
      const parent =
        detail.value.id === parentId
          ? detail.value
          : findInTree(detail.value.children, parentId)
      if (parent) {
        if (!parent.children.some((c) => c.id === created.id))
          parent.children = [...parent.children, { ...created, children: created.children ?? [] }]
        detail.value = { ...detail.value, children: [...detail.value.children] }
      } else {
        toast.info('子任务已添加（切换到所属清单可查看）')
      }
    }
  })
}

async function submitNewSubtask() {
  if (!detail.value) return
  const text = newSubtask.value
  newSubtask.value = ''
  await addSubtask(detail.value.id, text)
}

async function submitAddingUnder() {
  const a = addingUnder.value
  if (!a) return
  addingUnder.value = null
  await addSubtask(a.id, a.text)
}

const smartItems = computed(() => [
  { view: 'myday' as TodoView, label: '我的一天', icon: '☀', count: smart.value.myDay },
  { view: 'important' as TodoView, label: '重要', icon: '★', count: smart.value.important },
  { view: 'planned' as TodoView, label: '计划内', icon: '◷', count: smart.value.planned },
  { view: 'done' as TodoView, label: '已完成', icon: '✓', count: smart.value.done },
])
</script>

<template>
  <div class="todo-layout" :class="{ 'with-detail': detail }">
    <!-- 左：清单导航 -->
    <aside class="todo-nav glass">
      <nav>
        <button
          v-for="item in smartItems"
          :key="item.view"
          class="nav-item"
          :class="{ active: view === item.view }"
          @click="switchView(item.view)"
        >
          <span class="nav-icon" aria-hidden="true">{{ item.icon }}</span>
          <span class="nav-label">{{ item.label }}</span>
          <span v-if="item.count" class="nav-count">{{ item.count }}</span>
        </button>
      </nav>
      <div class="nav-divider" />
      <nav>
        <div
          v-for="list in lists"
          :key="list.id"
          class="nav-item-wrap"
          :class="{ active: view === `list:${list.id}` }"
        >
          <button class="nav-item" @click="switchView(`list:${list.id}`)">
            <span class="list-dot" :style="{ background: list.color }" aria-hidden="true" />
            <span class="nav-label">{{ list.name }}</span>
            <span v-if="list.count" class="nav-count">{{ list.count }}</span>
          </button>
          <span class="nav-actions">
            <button
              class="icon-btn dyn-btn"
              style="--dyn-w: 3.2em"
              aria-label="重命名 / 改颜色"
              @click="listEditor = { id: list.id, name: list.name, color: list.color }"
            >
              <span aria-hidden="true">✎</span><span class="dyn-label" aria-hidden="true">重命名</span>
            </button>
            <button class="icon-btn danger dyn-btn" style="--dyn-w: 2.2em" aria-label="删除清单" @click="pendingDeleteList = list">
              <span aria-hidden="true">✕</span><span class="dyn-label" aria-hidden="true">删除</span>
            </button>
          </span>
        </div>
      </nav>

      <form v-if="listEditor" class="list-editor" @submit.prevent="saveList" @keydown.enter="isImeComposing($event) && $event.preventDefault()">
        <input v-model="listEditor.name" placeholder="清单名称" autofocus />
        <div class="color-row">
          <button
            v-for="c in TODO_LIST_COLORS"
            :key="c"
            type="button"
            class="color-dot"
            :class="{ picked: listEditor.color === c }"
            :style="{ background: c }"
            :aria-label="`颜色 ${c}`"
            @click="listEditor.color = c"
          />
        </div>
        <div class="list-editor-foot">
          <button type="button" class="btn btn-ghost btn-sm" @click="listEditor = null">取消</button>
          <button
            type="submit"
            class="btn btn-primary btn-sm"
            :disabled="!listEditor.name.trim() || savingList"
          >
            <span v-if="savingList" class="spinner" />
            保存
          </button>
        </div>
      </form>
      <button
        v-else
        class="btn btn-ghost btn-block new-list"
        @click="listEditor = { id: null, name: '', color: TODO_LIST_COLORS[lists.length % TODO_LIST_COLORS.length] }"
      >
        ＋ 新建清单
      </button>

      <div class="nav-divider" />
      <button
        class="nav-item"
        :class="{ active: view === 'trash' }"
        @click="switchView('trash')"
      >
        <span class="nav-icon" aria-hidden="true">⌫</span>
        <span class="nav-label">回收站</span>
        <span v-if="smart.trash" class="nav-count">{{ smart.trash }}</span>
      </button>
    </aside>

    <!-- 中：主列表 -->
    <section class="todo-main">
      <header class="main-head text-panel">
        <h2>
          <span
            v-if="currentList"
            class="list-dot big"
            :style="{ background: currentList.color }"
            aria-hidden="true"
          />
          {{ viewTitle }}
        </h2>
        <p v-if="viewSubtitle" class="muted small">{{ viewSubtitle }}</p>
      </header>

      <!-- 快速添加吸顶：任务列表很长时添加不用滚回顶部 -->
      <div v-if="!isTrash && !isDoneView" class="quick-add sticky-bar">
        <span class="quick-plus" aria-hidden="true">＋</span>
        <input
          v-model="quickAdd"
          placeholder="添加任务，回车创建"
          @keydown.enter="!isImeComposing($event) && submitQuickAdd()"
        />
      </div>

      <div v-if="loading" class="empty-state"><span class="spinner" /> 加载中…</div>
      <div v-else-if="loadError" class="empty-state">
        加载失败：{{ loadError }}
        <div style="margin-top: 12px"><button class="btn" @click="load">重试</button></div>
      </div>
      <div v-else-if="isEmpty" class="empty-state">
        {{ isTrash ? '回收站是空的' : '还没有任务' }}
      </div>

      <template v-else>
        <div v-for="section in sections" :key="section.key" class="todo-section">
          <button
            v-if="section.collapsibleDone"
            class="section-head done-head"
            @click="doneOpen = !doneOpen"
          >
            <span aria-hidden="true">{{ doneOpen ? '▾' : '▸' }}</span> {{ section.label }}
          </button>
          <h3 v-else-if="section.label" class="section-head" :class="{ overdue: section.overdue }">
            {{ section.label }}
          </h3>

          <ul class="todo-rows">
            <li
              v-for="row in section.rows"
              :key="row.todo.id"
              class="todo-row glass dyn-host"
              :class="{
                done: !!row.todo.doneAt,
                selected: selectedId === row.todo.id,
                dragging: dragId === row.todo.id,
                'drop-before': dropMark?.id === row.todo.id && dropMark.pos === 'before',
                'drop-after': dropMark?.id === row.todo.id && dropMark.pos === 'after',
              }"
              :style="{ marginLeft: `${row.depth * 24}px` }"
              :draggable="canDrag && !row.todo.doneAt"
              @click="!isTrash && select(row.todo, row.depth)"
              @dragstart="onDragStart(row.todo, $event)"
              @dragover="onDragOver(row.todo, $event)"
              @drop="onDrop(row.todo, $event)"
              @dragend="dragId = null; dropMark = null"
            >
              <span v-if="canDrag && !row.todo.doneAt" class="drag-handle" aria-hidden="true">⠿</span>
              <button
                v-if="row.childTotal"
                class="icon-btn collapse-btn"
                :aria-label="collapsed.has(row.todo.id) ? '展开子任务' : '折叠子任务'"
                @click.stop="toggleCollapse(row.todo.id)"
              >
                {{ collapsed.has(row.todo.id) ? '▸' : '▾' }}
              </button>
              <button
                v-if="!isTrash"
                class="check"
                :class="{ checked: !!row.todo.doneAt }"
                :aria-label="row.todo.doneAt ? '取消完成' : '标记完成'"
                @click.stop="toggleDone(row.todo)"
              >
                <span v-if="row.todo.doneAt" aria-hidden="true">✓</span>
              </button>
              <div class="row-body">
                <span class="row-title dyn-wrap">{{ row.todo.title }}</span>
                <span class="row-meta">
                  <span
                    v-if="row.todo.dueAt && rowDueText(row.todo, section.key)"
                    class="meta"
                    :class="{ overdue: isOverdue(row.todo) }"
                  >
                    ◷ {{ rowDueText(row.todo, section.key) }}
                  </span>
                  <span v-if="row.todo.repeatRule" class="meta">↻ {{ repeatLabel(row.todo.repeatRule) }}</span>
                  <span v-if="row.childTotal" class="meta">
                    子任务 {{ row.childDone }}/{{ row.childTotal }}
                  </span>
                  <span
                    v-if="row.todo.myDayDate === todayStr() && view !== 'myday'"
                    class="meta"
                  >
                    ☀ 我的一天
                  </span>
                  <span v-if="!currentList && listName(row.todo.listId)" class="meta">
                    <span class="list-dot" :style="{ background: listColor(row.todo.listId) }" />
                    {{ listName(row.todo.listId) }}
                  </span>
                  <span v-if="row.todo.note" class="meta" title="有备注">✎</span>
                  <span v-if="isTrash && row.todo.deletedAt" class="meta">
                    删除于 {{ fmtDue(row.todo.deletedAt) }}
                  </span>
                </span>
              </div>
              <template v-if="isTrash">
                <button class="btn btn-sm" @click.stop="restoreTodo(row.todo)">恢复</button>
                <button class="btn btn-sm btn-danger" @click.stop="pendingPurge = row.todo">
                  彻底删除
                </button>
              </template>
              <button
                v-else
                class="star-btn"
                :class="{ on: row.todo.important }"
                :aria-label="row.todo.important ? '取消重要' : '标为重要'"
                @click.stop="toggleStar(row.todo)"
              >
                {{ row.todo.important ? '★' : '☆' }}
              </button>
            </li>
          </ul>
        </div>
      </template>
    </section>

    <!-- 右：详情侧栏 -->
    <aside v-if="detail" class="todo-detail glass">
      <div class="detail-head">
        <button
          class="check big"
          :class="{ checked: !!detail.doneAt }"
          :aria-label="detail.doneAt ? '取消完成' : '标记完成'"
          @click="toggleDone(detail)"
        >
          <span v-if="detail.doneAt" aria-hidden="true">✓</span>
        </button>
        <input
          v-model="titleInput"
          class="detail-title"
          :class="{ done: !!detail.doneAt }"
          @blur="saveTitle"
          @keydown.enter="!isImeComposing($event) && ($event.target as HTMLInputElement).blur()"
        />
        <button
          class="star-btn big"
          :class="{ on: detail.important }"
          :aria-label="detail.important ? '取消重要' : '标为重要'"
          @click="toggleStar(detail)"
        >
          {{ detail.important ? '★' : '☆' }}
        </button>
        <button class="icon-btn dyn-btn detail-close" style="--dyn-w: 2.2em" aria-label="关闭详情" @click="detail = null; selectedId = null">
          <span aria-hidden="true">✕</span><span class="dyn-label" aria-hidden="true">关闭</span>
        </button>
      </div>

      <button class="detail-action" :class="{ on: inMyDay }" @click="saveDetail({ myDay: !inMyDay })">
        <span aria-hidden="true">☀</span>
        {{ inMyDay ? '已添加到我的一天' : '添加到我的一天' }}
        <span v-if="inMyDay" class="detail-action-x" aria-hidden="true">✕</span>
      </button>

      <label class="field">
        <span>截止日期时间</span>
        <div class="due-row">
          <input
            type="datetime-local"
            :value="dueLocalValue(detail.dueAt)"
            @change="onDueChange"
          />
          <button v-if="detail.dueAt" class="btn btn-ghost btn-sm" @click="saveDetail({ dueAt: '' })">
            清除
          </button>
        </div>
        <p v-if="detail.dueAt && isOverdue(detail)" class="field-hint overdue-text">
          已逾期
        </p>
      </label>

      <label class="field">
        <span>重复</span>
        <select v-model="repeatChoice" @change="onRepeatChange">
          <option value="">不重复</option>
          <option value="daily">每天</option>
          <option value="weekly">每周</option>
          <option value="monthly">每月</option>
          <option value="yearly">每年</option>
          <option value="custom">自定义…</option>
        </select>
        <div v-if="repeatChoice === 'custom'" class="repeat-custom">
          <span>每</span>
          <input v-model.number="customN" type="number" min="1" max="365" @change="onRepeatChange" />
          <select v-model="customUnit" @change="onRepeatChange">
            <option value="day">天</option>
            <option value="week">周</option>
            <option value="month">月</option>
          </select>
        </div>
        <p v-if="detail.repeatRule" class="field-hint">完成后自动生成下一条</p>
      </label>

      <div class="field remind-row">
        <span>提醒（站内标示）</span>
        <button
          class="switch"
          :class="{ on: detail.remind }"
          role="switch"
          :aria-checked="detail.remind"
          aria-label="提醒开关"
          @click="saveDetail({ remind: !detail.remind })"
        />
      </div>

      <label class="field">
        <span>所属清单</span>
        <select
          :value="detail.listId"
          @change="saveDetail({ listId: Number(($event.target as HTMLSelectElement).value) })"
        >
          <option v-for="list in lists" :key="list.id" :value="list.id">{{ list.name }}</option>
        </select>
      </label>

      <label class="field">
        <span>备注</span>
        <textarea v-model="noteInput" rows="3" placeholder="添加备注…" @blur="saveNote" />
      </label>

      <div class="subtasks">
        <h4>子任务<span v-if="detailRows.length" class="faint">（{{ detailRows.filter((r) => r.todo.doneAt).length }}/{{ detailRows.length }}）</span></h4>
        <ul class="todo-rows compact">
          <template v-for="row in detailRows" :key="row.todo.id">
            <li
              class="todo-row dyn-host"
              :class="{
                done: !!row.todo.doneAt,
                dragging: dragId === row.todo.id,
                'drop-before': dropMark?.id === row.todo.id && dropMark.pos === 'before',
                'drop-after': dropMark?.id === row.todo.id && dropMark.pos === 'after',
              }"
              :style="{ marginLeft: `${row.depth * 20}px` }"
              :draggable="!row.todo.doneAt"
              @click="select(row.todo, detailDepth + row.depth)"
              @dragstart="onDragStart(row.todo, $event)"
              @dragover="onDragOver(row.todo, $event)"
              @drop="onDrop(row.todo, $event)"
              @dragend="dragId = null; dropMark = null"
            >
              <button
                class="check"
                :class="{ checked: !!row.todo.doneAt }"
                :aria-label="row.todo.doneAt ? '取消完成' : '标记完成'"
                @click.stop="toggleDone(row.todo)"
              >
                <span v-if="row.todo.doneAt" aria-hidden="true">✓</span>
              </button>
              <div class="row-body">
                <span class="row-title dyn-wrap">{{ row.todo.title }}</span>
                <span v-if="row.todo.dueAt" class="row-meta">
                  <span class="meta" :class="{ overdue: isOverdue(row.todo) }">
                    ◷ {{ fmtDue(row.todo.dueAt) }}
                  </span>
                </span>
              </div>
              <button
                v-if="detailDepth + row.depth + 1 < MAX_DEPTH"
                class="icon-btn"
                title="添加子任务"
                @click.stop="addingUnder = { id: row.todo.id, depth: row.depth, text: '' }"
              >
                ＋
              </button>
              <button
                class="star-btn"
                :class="{ on: row.todo.important }"
                :aria-label="row.todo.important ? '取消重要' : '标为重要'"
                @click.stop="toggleStar(row.todo)"
              >
                {{ row.todo.important ? '★' : '☆' }}
              </button>
              <button class="icon-btn danger" title="删除子任务" @click.stop="removeTodo(row.todo)">
                ✕
              </button>
            </li>
            <li
              v-if="addingUnder && addingUnder.id === row.todo.id"
              class="subtask-add"
              :style="{ marginLeft: `${(row.depth + 1) * 20}px` }"
            >
              <input
                v-model="addingUnder.text"
                placeholder="子任务标题，回车添加"
                autofocus
                @keydown.enter="!isImeComposing($event) && submitAddingUnder()"
                @keydown.esc="addingUnder = null"
              />
            </li>
          </template>
        </ul>
        <div v-if="detailDepth < MAX_DEPTH" class="subtask-add">
          <span class="quick-plus" aria-hidden="true">＋</span>
          <input
            v-model="newSubtask"
            placeholder="添加子任务，回车创建"
            @keydown.enter="!isImeComposing($event) && submitNewSubtask()"
          />
        </div>
        <p v-else class="faint small">已到最深 {{ MAX_DEPTH }} 级，不能再加子任务</p>
      </div>

      <div class="detail-foot">
        <span class="faint small">创建于 {{ fmtDue(detail.createdAt) }}</span>
        <button class="btn btn-danger btn-sm" @click="removeTodo(detail)">删除任务</button>
      </div>
    </aside>

    <ConfirmDialog
      v-if="pendingDeleteList"
      title="删除清单"
      :message="`确定删除清单「${pendingDeleteList.name}」？其中任务会移入其他清单，不会丢失。`"
      @confirm="deleteList"
      @cancel="pendingDeleteList = null"
    />
    <ConfirmDialog
      v-if="pendingPurge"
      title="彻底删除"
      :message="`确定彻底删除「${pendingPurge.title}」及其子任务？此操作不可恢复。`"
      confirm-text="彻底删除"
      @confirm="purgeTodo"
      @cancel="pendingPurge = null"
    />
  </div>
</template>

<style scoped>
.todo-layout {
  display: grid;
  grid-template-columns: 216px minmax(0, 1fr);
  gap: 18px;
  align-items: start;
}
.todo-layout.with-detail {
  grid-template-columns: 216px minmax(0, 1fr) 320px;
}

/* 左导航 */
.todo-nav {
  padding: 12px 10px;
  position: sticky;
  /* 与吸顶条同一口径：顶栏实测高 + 间距（原写死 76px，顶栏
     高度变化/安全区时会错位） */
  top: calc(var(--topbar-height, 57px) + 16px);
}
.nav-item {
  display: flex;
  align-items: center;
  gap: 9px;
  width: 100%;
  border: none;
  background: transparent;
  color: var(--text);
  border-radius: var(--radius-sm);
  padding: 8px 10px;
  font-size: 14.5px;
  text-align: left;
  transition: background 0.13s ease;
}
.nav-item:hover {
  background: var(--chip-bg);
}
.nav-item.active,
.nav-item-wrap.active .nav-item {
  background: var(--accent-soft);
  font-weight: 600;
}
.nav-icon {
  width: 18px;
  text-align: center;
  color: var(--text-2);
  flex: none;
}
.nav-label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.nav-count {
  font-size: 12.5px;
  color: var(--text-3);
  font-variant-numeric: tabular-nums;
}
.nav-divider {
  height: 1px;
  background: var(--border);
  margin: 10px 6px;
}
.nav-item-wrap {
  position: relative;
  display: flex;
  align-items: center;
}
.nav-item-wrap .nav-item {
  flex: 1;
  min-width: 0;
}
.nav-actions {
  display: none;
  flex: none;
}
/* 键盘聚焦时同样露出操作钮（原仅 hover，display:none 的按钮键盘够不着） */
.nav-item-wrap:hover .nav-actions,
.nav-item-wrap:focus-within .nav-actions {
  display: inline-flex;
}
.nav-item-wrap:hover .nav-count,
.nav-item-wrap:focus-within .nav-count {
  display: none;
}
/* 动态展开：左导航定宽 216px，标签展开借清单名弹性空间；
   <=980px 导航改横向换行排布，展开会推挤相邻项，该宽度下抑制标签 */
.nav-actions .dyn-btn,
.detail-close {
  width: auto;
  min-width: 28px;
  padding: 0 6px;
}
@media (max-width: 980px) {
  .nav-actions .dyn-label,
  .detail-close .dyn-label {
    display: none;
  }
}
@media (max-width: 720px) {
  .nav-actions .dyn-btn,
  .detail-close {
    min-width: 40px;
    height: 40px;
  }
}
.list-dot {
  display: inline-block;
  width: 10px;
  height: 10px;
  border-radius: 50%;
  flex: none;
  vertical-align: -1px;
}
.list-dot.big {
  width: 13px;
  height: 13px;
  margin-right: 8px;
}
.new-list {
  margin-top: 6px;
  justify-content: flex-start;
  padding-left: 10px;
}
.list-editor {
  padding: 8px 6px 2px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.color-row {
  display: flex;
  gap: 7px;
  flex-wrap: wrap;
}
.color-dot {
  width: 20px;
  height: 20px;
  border-radius: 50%;
  border: 2px solid transparent;
  padding: 0;
}
.color-dot.picked {
  border-color: var(--surface-solid);
  box-shadow: 0 0 0 2px var(--text-3);
}
.list-editor-foot {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}

/* 主列表 */
.main-head h2 {
  margin: 2px 0 0;
  font-size: 24px;
  font-weight: 700;
  display: flex;
  align-items: center;
}
.main-head p {
  margin: 3px 0 0;
}
.quick-add {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 14px;
  margin: 16px 0 14px;
  /* 吸顶几何/实底走全局 .sticky-bar；这里只留布局。
     输入框在手机端字号须 >=16px 防 iOS 聚焦缩放，见下方媒体查询。 */
}
.quick-add input {
  border: none;
  background: transparent;
  box-shadow: none;
  padding: 8px 2px;
  font-size: 15px;
}
@media (max-width: 720px) {
  .quick-add {
    padding: 4px 12px;
  }
  .quick-add input {
    font-size: 16px;
    min-height: 40px;
  }
}
.quick-plus {
  color: var(--accent);
  font-weight: 700;
  flex: none;
}
.section-head {
  margin: 18px 2px 9px;
  font-size: 13.5px;
  font-weight: 650;
  color: var(--text-2);
}
.section-head.overdue {
  color: var(--red);
}
.done-head {
  border: none;
  background: transparent;
  padding: 0;
  cursor: pointer;
}
.done-head:hover {
  color: var(--text);
}
.todo-rows {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 7px;
}
.todo-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 11px 14px;
  cursor: pointer;
  position: relative;
  transition: background 0.13s ease, opacity 0.13s ease;
}
.todo-row:hover {
  background: var(--surface-hover);
}
.todo-row.selected {
  border-color: var(--accent);
  box-shadow: 0 0 0 2px var(--accent-soft);
}
.todo-row.dragging {
  opacity: 0.45;
}
.todo-row.drop-before::before,
.todo-row.drop-after::after {
  content: '';
  position: absolute;
  left: 6px;
  right: 6px;
  height: 2px;
  border-radius: 2px;
  background: var(--accent);
}
.todo-row.drop-before::before {
  top: -5px;
}
.todo-row.drop-after::after {
  bottom: -5px;
}
.drag-handle {
  color: var(--text-3);
  cursor: grab;
  flex: none;
  font-size: 13px;
  opacity: 0;
  transition: opacity 0.13s ease;
}
.todo-row:hover .drag-handle {
  opacity: 1;
}
.collapse-btn {
  flex: none;
  width: 20px;
  height: 20px;
  font-size: 11px;
}
.check {
  flex: none;
  width: 21px;
  height: 21px;
  border-radius: 50%;
  border: 1.8px solid var(--text-3);
  background: transparent;
  color: #fff;
  font-size: 12px;
  line-height: 1;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 0;
  transition: background 0.13s ease, border-color 0.13s ease;
}
.check:hover {
  border-color: var(--accent);
}
.check.checked {
  background: var(--accent);
  border-color: var(--accent);
}
.check.big {
  width: 24px;
  height: 24px;
  font-size: 14px;
}
.row-body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 1px;
}
.row-title {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.todo-row.done .row-title {
  color: var(--text-3);
  text-decoration: line-through;
}
.row-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 12px;
  font-size: 12.5px;
  color: var(--text-2);
}
.row-meta .meta {
  display: inline-flex;
  align-items: center;
  gap: 5px;
}
.row-meta .overdue,
.overdue-text {
  color: var(--red);
  font-weight: 600;
}
.star-btn {
  flex: none;
  border: none;
  background: transparent;
  color: var(--text-3);
  font-size: 18px;
  line-height: 1;
  padding: 4px;
  transition: color 0.13s ease, transform 0.13s ease;
}
.star-btn:hover {
  color: var(--amber);
  transform: scale(1.15);
}
.star-btn.on {
  color: var(--amber);
}
.star-btn.big {
  font-size: 22px;
}

/* 详情侧栏 */
.todo-detail {
  padding: 16px 18px;
  position: sticky;
  top: calc(var(--topbar-height, 57px) + 16px);
  max-height: calc(100vh - var(--topbar-height, 57px) - 32px);
  overflow-y: auto;
}
.detail-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 14px;
}
.detail-title {
  flex: 1;
  min-width: 0;
  border: none;
  background: transparent;
  box-shadow: none;
  font-size: 16.5px;
  font-weight: 650;
  padding: 6px 4px;
}
.detail-title:focus {
  background: var(--input-bg);
  border-radius: var(--radius-sm);
}
.detail-title.done {
  color: var(--text-3);
  text-decoration: line-through;
}
.detail-action {
  display: flex;
  align-items: center;
  gap: 9px;
  width: 100%;
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--text-2);
  border-radius: var(--radius-sm);
  padding: 9px 12px;
  font-size: 14px;
  margin-bottom: 16px;
  transition: background 0.13s ease, color 0.13s ease;
}
.detail-action:hover {
  background: var(--surface-hover);
}
.detail-action.on {
  color: var(--accent);
  border-color: var(--accent);
  background: var(--accent-soft);
  font-weight: 600;
}
.detail-action-x {
  margin-left: auto;
  color: var(--text-3);
}
.due-row {
  display: flex;
  gap: 8px;
  align-items: center;
}
.due-row input {
  flex: 1;
  min-width: 0;
}
.repeat-custom {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 8px;
}
.repeat-custom input {
  width: 76px;
}
.repeat-custom select {
  width: auto;
  flex: 1;
}
.remind-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 13px;
  color: var(--text-2);
}
.subtasks {
  border-top: 1px solid var(--border);
  padding-top: 12px;
  margin-top: 4px;
}
.subtasks h4 {
  margin: 0 0 10px;
  font-size: 13.5px;
  font-weight: 650;
  color: var(--text-2);
}
.todo-rows.compact {
  gap: 3px;
}
.todo-rows.compact .todo-row {
  padding: 7px 8px;
  border-radius: var(--radius-sm);
}
.subtask-add {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 8px;
}
.subtask-add input {
  border: none;
  background: transparent;
  box-shadow: none;
  padding: 6px 2px;
}
.detail-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  border-top: 1px solid var(--border);
  padding-top: 14px;
  margin-top: 16px;
}

@media (max-width: 980px) {
  .todo-layout,
  .todo-layout.with-detail {
    grid-template-columns: minmax(0, 1fr);
  }
  .todo-nav {
    position: static;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 2px;
  }
  .todo-nav nav {
    display: contents;
  }
  .nav-item {
    width: auto;
  }
  .nav-divider {
    display: none;
  }
  .new-list {
    width: auto;
  }
  .todo-detail {
    position: static;
    max-height: none;
  }
}
</style>
