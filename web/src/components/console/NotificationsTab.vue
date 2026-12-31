<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { errorText, toast } from '../../composables/useToast'
import {
  NOTIFICATION_CATEGORY_LABELS,
  NOTIFICATION_CATEGORY_ORDER,
  notificationTimeText,
  notificationsApi,
  type NotificationArchiveMonth,
  type NotificationCategory,
  type NotificationLevel,
  type NotificationMute,
  type PanelNotification,
} from '../../notifications-api'
import ConfirmDialog from '../ConfirmDialog.vue'
import { useEscapeClose } from '../../composables/useOverlay'

const PAGE_SIZE = 50

const items = ref<PanelNotification[]>([])
const total = ref(0)
const unreadTotal = ref(0)
const pinnedTotal = ref(0)
const categoryCounts = ref(
  new Map<string, { total: number; unread: number; mutedUnread: number }>(),
)
const sources = ref<
  { source: string; category: string; total: number; unread: number; mutedUnread: number }[]
>([])
const mutes = ref<NotificationMute[]>([])
const archiveMonths = ref<NotificationArchiveMonth[]>([])
const loading = ref(true)
const loadingMore = ref(false)
/* A4：首载失败与空数据区分；筛选/刷新/加载更多失败保留现有列表 + stale 横幅 */
const loadError = ref('')
const loadedOnce = ref(false)
const loadMoreFailed = ref(false)

const view = ref<'inbox' | 'archive'>('inbox')
const month = ref('')
const category = ref<'' | NotificationCategory>('')
const source = ref('')
const unreadOnly = ref(false)
const search = ref('')
let searchTimer: number | undefined

const selected = ref<Set<number>>(new Set())
const batchBusy = ref(false)
const pendingBatchDelete = ref(false)
const imageFailed = ref<Set<number>>(new Set())

async function load(reset = true) {
  // 已有数据时 silent 刷新：不整块切回 loading 顶掉列表
  if (reset && !loadedOnce.value) loading.value = true
  else if (!reset) loadingMore.value = true
  try {
    const res = await notificationsApi.list({
      category: category.value,
      source: source.value,
      unreadOnly: view.value === 'inbox' && unreadOnly.value,
      archived: view.value === 'archive',
      month: view.value === 'archive' ? month.value : '', 
      q: search.value.trim(),
      limit: PAGE_SIZE,
      offset: reset ? 0 : items.value.length,
    })
    items.value = reset ? res.items : [...items.value, ...res.items]
    total.value = res.total
    unreadTotal.value = res.unreadTotal
    pinnedTotal.value = res.pinnedTotal
    categoryCounts.value = new Map(
      res.categories.map((c) => [
        c.category,
        { total: c.total, unread: c.unread, mutedUnread: c.mutedUnread ?? 0 },
      ]),
    )
    sources.value = res.sources
    mutes.value = res.mutes
    archiveMonths.value = res.archiveMonths
    if (reset) selected.value = new Set()
    loadedOnce.value = true
    loadError.value = ''
    loadMoreFailed.value = false
  } catch (e) {
    loadError.value = errorText(e)
    loadMoreFailed.value = !reset
  } finally {
    loading.value = false
    loadingMore.value = false
  }
}
onMounted(() => void load())

watch([category, source, unreadOnly, view, month], () => void load())
watch(search, () => {
  window.clearTimeout(searchTimer)
  searchTimer = window.setTimeout(() => void load(), 300)
})

const visibleCategories = computed(() =>
  NOTIFICATION_CATEGORY_ORDER.filter((c) => categoryCounts.value.has(c) || category.value === c),
)
const externalSources = computed(() => sources.value.filter((s) => s.category === 'external'))
const hasMore = computed(() => items.value.length < total.value)

const allVisibleSelected = computed(
  () => items.value.length > 0 && items.value.every((n) => selected.value.has(n.id)),
)
const someVisibleSelected = computed(
  () => items.value.some((n) => selected.value.has(n.id)) && !allVisibleSelected.value,
)
const selectAllRef = ref<HTMLInputElement | null>(null)
watch([allVisibleSelected, someVisibleSelected], async () => {
  await nextTick()
  if (selectAllRef.value) selectAllRef.value.indeterminate = someVisibleSelected.value
})

function toggleSelect(id: number) {
  const next = new Set(selected.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  selected.value = next
}
function toggleSelectAll() {
  selected.value = allVisibleSelected.value
    ? new Set()
    : new Set(items.value.map((n) => n.id))
}

async function markRead(ids: number[]) {
  if (!ids.length) return
  try {
    await notificationsApi.markRead(ids)
    const set = new Set(ids)
    items.value = items.value.map((n) => (set.has(n.id) ? { ...n, read: true } : n))
    if (unreadOnly.value) items.value = items.value.filter((n) => !set.has(n.id))
    selected.value = new Set([...selected.value].filter((id) => !set.has(id)))
    await loadCountsOnly()
  } catch (e) {
    toast.error(errorText(e))
  }
}

async function markUnread(ids: number[]) {
  if (!ids.length) return
  batchBusy.value = true
  try {
    const res = await notificationsApi.markUnread(ids)
    toast.success(
      res.count ? `已恢复 ${res.count} 条未读，将继续提醒` : '所选通知已是未读',
    )
    // 恢复后排序（置顶未读最前）与归档归属都会变，整表刷新同置顶操作；
    // 角标随列表 unreadTotal 更新，首页入口下次轮询同源 summary。
    await load()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    batchBusy.value = false
  }
}

async function loadCountsOnly() {
  try {
    const res = await notificationsApi.summary()
    unreadTotal.value = res.unreadTotal
    pinnedTotal.value = res.pinnedTotal
    categoryCounts.value = new Map(
      res.categories.map((c) => [
        c.category,
        { total: c.total, unread: c.unread, mutedUnread: c.mutedUnread ?? 0 },
      ]),
    )
  } catch {
    // 计数刷新失败不打扰，下次加载列表会校正
  }
}

async function markAllRead() {
  batchBusy.value = true
  try {
    const res = await notificationsApi.markAllRead(category.value)
    toast.success(
      res.count
        ? `已标记 ${res.count} 条已读${pinnedTotal.value ? '，置顶条仍常驻首页' : ''}`
        : '没有未读通知',
    )
    await load()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    batchBusy.value = false
  }
}

async function confirmBatchDelete() {
  const ids = [...selected.value]
  if (!ids.length) return
  batchBusy.value = true
  try {
    const res = await notificationsApi.deleteBatch(ids)
    toast.success(`已删除 ${res.count} 条通知`)
    pendingBatchDelete.value = false
    await load()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    batchBusy.value = false
  }
}

async function deleteOne(n: PanelNotification) {
  try {
    await notificationsApi.deleteOne(n.id)
    items.value = items.value.filter((x) => x.id !== n.id)
    total.value = Math.max(0, total.value - 1)
    await loadCountsOnly()
  } catch (e) {
    toast.error(errorText(e))
  }
}

function onImageError(id: number) {
  imageFailed.value = new Set([...imageFailed.value, id])
}


// --- 免打扰 / 置顶 / 手动发送 / 归档 ---
const showMutePanel = ref(false)
const showManual = ref(false)
const muteBusy = ref(false)
const manualBusy = ref(false)
const archiveBusy = ref(false)
const pendingDeleteMonth = ref(false)
const manual = ref({
  category: 'system' as NotificationCategory,
  source: '手动发送',
  title: '',
  body: '',
  imageUrl: '',
  link: '',
  level: 'info' as NotificationLevel,
})

const archiveTotal = computed(() => archiveMonths.value.reduce((a, m) => a + m.total, 0))
function isMuted(kind: 'category' | 'source', value: string) {
  return mutes.value.some((m) => m.kind === kind && m.value === value)
}
async function toggleMute(kind: 'category' | 'source', value: string) {
  muteBusy.value = true
  try {
    const res = await notificationsApi.setMute(kind, value, !isMuted(kind, value))
    mutes.value = res.mutes
    toast.success(isMuted(kind, value) ? '已开启免打扰，不再计入未读提醒' : '已恢复提醒')
    await load()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    muteBusy.value = false
  }
}

async function pinItems(ids: number[], pinned: boolean) {
  if (!ids.length) return
  const categoryPinnedSelected = items.value.some(
    (n) => ids.includes(n.id) && n.categoryPinned,
  )
  try {
    await notificationsApi.pin(ids, pinned, 'item')
    toast.success(
      pinned
        ? `已本条置顶 ${ids.length} 条，常驻首页`
        : `已取消本条置顶${categoryPinnedSelected ? '（本类置顶不受影响，需单条取消）' : ''}`,
    )
    await load()
  } catch (e) {
    toast.error(errorText(e))
  }
}

/* 单条置顶菜单：本条置顶 / 本类置顶二选一可叠加、互相独立取消。
 * Teleport + fixed 定位钳制视口，移动端不被列表裁剪。 */
const pinMenu = ref<{ n: PanelNotification; x: number; y: number } | null>(null)
const pinMenuOpen = computed(() => pinMenu.value !== null)
useEscapeClose(() => (pinMenu.value = null), pinMenuOpen)
function openPinMenu(n: PanelNotification, e: MouseEvent) {
  if (pinMenu.value?.n.id === n.id) {
    pinMenu.value = null
    return
  }
  const rect = (e.currentTarget as HTMLElement).getBoundingClientRect()
  const width = 272
  const height = 196
  const x = Math.max(8, Math.min(rect.right - width, window.innerWidth - width - 8))
  const y =
    rect.bottom + 6 + height <= window.innerHeight
      ? rect.bottom + 6
      : Math.max(8, rect.top - height - 6)
  pinMenu.value = { n, x, y }
}
function onPinMenuOutside(e: PointerEvent) {
  const el = e.target as HTMLElement
  if (!el.closest('.pin-menu') && !el.closest('[aria-haspopup="menu"]'))
    pinMenu.value = null
}
watch(pinMenu, (m) => {
  if (m) {
    document.addEventListener('pointerdown', onPinMenuOutside, true)
    window.addEventListener('scroll', closePinMenu, true)
    window.addEventListener('resize', closePinMenu)
  } else {
    document.removeEventListener('pointerdown', onPinMenuOutside, true)
    window.removeEventListener('scroll', closePinMenu, true)
    window.removeEventListener('resize', closePinMenu)
  }
})
function closePinMenu() {
  pinMenu.value = null
}
async function togglePin(n: PanelNotification, scope: 'item' | 'category') {
  const cat = NOTIFICATION_CATEGORY_LABELS[n.category] ?? n.category
  const next = scope === 'item' ? !n.pinned : !n.categoryPinned
  pinMenu.value = null
  try {
    const res = await notificationsApi.pin([n.id], next, scope)
    if (scope === 'item') {
      toast.success(
        next
          ? n.archived
            ? '已本条置顶并移回收件箱，常驻首页'
            : '已本条置顶，常驻首页（已读也不消失）'
          : n.categoryPinned
            ? '已取消本条置顶（本类置顶仍在）'
            : '已取消本条置顶',
      )
    } else if (next) {
      toast.success(
        (res.replaced
          ? `已设为${cat}类置顶，顶替「${res.replaced.title}」；同类新消息将自动顶替本条`
          : `已设为${cat}类置顶；同类新消息将自动顶替本条`) +
          (n.muted ? '（当前静音，恢复提醒后才上首页）' : ''),
      )
    } else {
      toast.success(
        n.pinned ? `已取消${cat}类置顶（本条置顶仍在）` : `已取消${cat}类置顶`,
      )
    }
    await load()
  } catch (e) {
    toast.error(errorText(e))
  }
}

async function sendManual() {
  if (!manual.value.title.trim()) {
    toast.error('标题不能为空')
    return
  }
  manualBusy.value = true
  try {
    await notificationsApi.manualSend({ ...manual.value, title: manual.value.title.trim() })
    toast.success('测试通知已发送')
    manual.value.title = ''
    manual.value.body = ''
    manual.value.imageUrl = ''
    manual.value.link = ''
    view.value = 'inbox'
    await load()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    manualBusy.value = false
  }
}

async function archiveRead() {
  archiveBusy.value = true
  try {
    const res = await notificationsApi.archiveRead()
    toast.success(
      res.count
        ? `已归档 ${res.count} 条已读通知${pinnedTotal.value ? '（置顶条未归档）' : ''}`
        : pinnedTotal.value
          ? '没有可归档的已读通知（置顶条不归档）'
          : '没有可归档的已读通知',
    )
    await load()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    archiveBusy.value = false
  }
}

async function confirmDeleteMonth() {
  archiveBusy.value = true
  try {
    const res = await notificationsApi.deleteArchiveMonth(month.value)
    toast.success(`已删除 ${month.value} 归档 ${res.count} 条`)
    pendingDeleteMonth.value = false
    month.value = ''
    await load()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    archiveBusy.value = false
  }
}

function switchView(v: 'inbox' | 'archive') {
  view.value = v
  if (v === 'archive' && !month.value && archiveMonths.value.length) {
    month.value = archiveMonths.value[0].month
  }
}

function levelLabel(level: string): string {
  return level === 'danger' ? '重要' : level === 'warn' ? '警告' : ''
}
</script>

<template>
  <div>
    <div class="toolbar text-panel">
      <div class="view-row">
        <div class="view-switch" role="tablist" aria-label="收件箱或归档">
          <button class="view-btn" :class="{ active: view === 'inbox' }" @click="switchView('inbox')">
            收件箱
            <span v-if="unreadTotal" class="unread-badge">{{ unreadTotal }}</span>
          </button>
          <button class="view-btn" :class="{ active: view === 'archive' }" @click="switchView('archive')">
            已归档{{ archiveTotal ? `（${archiveTotal}）` : '' }}
          </button>
        </div>
        <span class="spacer" />
        <button class="btn btn-sm" :class="{ 'btn-primary': showMutePanel }" @click="showMutePanel = !showMutePanel">
          🔕 免打扰
        </button>
        <button class="btn btn-sm" :class="{ 'btn-primary': showManual }" @click="showManual = !showManual">
          ✉ 手动发测试通知
        </button>
        <button v-if="view === 'inbox'" class="btn btn-sm" :disabled="archiveBusy" @click="archiveRead">
          归档已读
        </button>
      </div>

      <div v-if="showMutePanel" class="panel-box">
        <p class="panel-hint">免打扰的消息仍入库可查，但不计入未读角标和首页提醒（置顶条静音时也不上首页）；静音新消息不会顶替本类置顶。点击即生效。</p>
        <div class="mute-group">
          <span class="mute-label">按分类</span>
          <button
            v-for="c in NOTIFICATION_CATEGORY_ORDER"
            :key="c"
            class="cat-chip"
            :class="{ active: isMuted('category', c) }"
            :disabled="muteBusy"
            @click="toggleMute('category', c)"
          >
            {{ isMuted('category', c) ? '🔕' : '🔔' }} {{ NOTIFICATION_CATEGORY_LABELS[c] }}
            <span v-if="categoryCounts.get(c)?.mutedUnread" class="faint">
              {{ categoryCounts.get(c)?.mutedUnread }} 条静音未读
            </span>
          </button>
        </div>
        <div v-if="externalSources.length" class="mute-group">
          <span class="mute-label">按外部服务</span>
          <button
            v-for="src in externalSources"
            :key="src.source"
            class="cat-chip"
            :class="{ active: isMuted('source', src.source) }"
            :disabled="muteBusy"
            @click="toggleMute('source', src.source)"
          >
            {{ isMuted('source', src.source) ? '🔕' : '🔔' }} {{ src.source }}
          </button>
        </div>
      </div>

      <div v-if="showManual" class="panel-box manual-form">
        <p class="panel-hint">在控制台手动发一条通知，验证展示与图片；分类可任选（接口推送固定为外部服务）。</p>
        <div class="manual-grid">
          <label>分类
            <select v-model="manual.category">
              <option v-for="c in NOTIFICATION_CATEGORY_ORDER" :key="c" :value="c">
                {{ NOTIFICATION_CATEGORY_LABELS[c] }}
              </option>
            </select>
          </label>
          <label>来源<input v-model="manual.source" placeholder="手动发送" /></label>
          <label>级别
            <select v-model="manual.level">
              <option value="info">普通</option>
              <option value="warn">警告</option>
              <option value="danger">重要（自动本条置顶）</option>
            </select>
          </label>
          <label class="manual-wide">标题<input v-model="manual.title" placeholder="测试通知标题" /></label>
          <label class="manual-wide">正文<textarea v-model="manual.body" rows="2" placeholder="可空" /></label>
          <label>图片 URL<input v-model="manual.imageUrl" placeholder="https://…（可空）" /></label>
          <label>跳转链接<input v-model="manual.link" placeholder="https://…（可空）" /></label>
        </div>
        <div class="manual-actions">
          <button class="btn btn-primary" :disabled="manualBusy" @click="sendManual">
            <span v-if="manualBusy" class="spinner" /> 发送
          </button>
        </div>
      </div>

      <div v-if="view === 'archive'" class="cat-chips" aria-label="归档月份">
        <button class="cat-chip" :class="{ active: month === '' }" @click="month = ''">全部月份</button>
        <button
          v-for="m in archiveMonths"
          :key="m.month"
          class="cat-chip"
          :class="{ active: month === m.month }"
          @click="month = m.month"
        >
          {{ m.month }}（{{ m.total }}）
        </button>
        <span v-if="!archiveMonths.length" class="faint small">还没有归档。已读通知超 30 天或收件箱已读超 1000 条会自动归档，也可点「归档已读」立即归档；置顶条（本条/本类）免归档，取消置顶后才按正常规则走。</span>
        <span class="spacer" />
        <button
          v-if="month"
          class="btn btn-sm btn-danger"
          :disabled="archiveBusy"
          @click="pendingDeleteMonth = true"
        >
          删除 {{ month }} 整月归档
        </button>
      </div>

      <div class="cat-chips" role="tablist" aria-label="通知分类">
        <button
          class="cat-chip"
          :class="{ active: category === '' }"
          @click="category = ''; source = ''"
        >
          全部
          <span v-if="view === 'inbox' && unreadTotal" class="unread-badge">{{ unreadTotal }}</span>
        </button>
        <button
          v-for="c in visibleCategories"
          :key="c"
          class="cat-chip"
          :class="{ active: category === c }"
          @click="category = c; source = ''"
        >
          {{ NOTIFICATION_CATEGORY_LABELS[c] }}
          <span v-if="view === 'inbox' && categoryCounts.get(c)?.unread" class="unread-badge">
            {{ categoryCounts.get(c)?.unread }}
          </span>
        </button>
      </div>
      <div class="toolbar-row">
        <input v-model="search" placeholder="搜索标题 / 正文 / 来源" class="search-input" />
        <select v-if="category === 'external' && externalSources.length" v-model="source" class="source-select">
          <option value="">全部服务</option>
          <option v-for="s in externalSources" :key="s.source" :value="s.source">
            {{ s.source }}{{ s.unread ? `（${s.unread} 未读）` : '' }}
          </option>
        </select>
        <label v-if="view === 'inbox'" class="unread-toggle">
          <input v-model="unreadOnly" type="checkbox" />
          只看未读
        </label>
        <span class="spacer" />
        <button v-if="view === 'inbox'" class="btn btn-sm" :disabled="batchBusy" @click="markAllRead">
          全部已读{{ category ? `（${NOTIFICATION_CATEGORY_LABELS[category]}）` : '' }}
        </button>
        <button class="btn btn-sm" @click="load()">↻ 刷新</button>
      </div>
    </div>

    <div v-if="selected.size" class="batch-bar glass">
      <span>已选 {{ selected.size }} 条</span>
      <button v-if="view === 'inbox'" class="btn btn-sm btn-primary" :disabled="batchBusy" @click="markRead([...selected])">
        批量已读
      </button>
      <button class="btn btn-sm" :disabled="batchBusy" @click="markUnread([...selected])">
        批量恢复未读
      </button>
      <button class="btn btn-sm" :disabled="batchBusy" @click="pinItems([...selected], true)">
        批量本条置顶
      </button>
      <button class="btn btn-sm" :disabled="batchBusy" @click="pinItems([...selected], false)">
        取消本条置顶
      </button>
      <button class="btn btn-sm btn-danger" :disabled="batchBusy" @click="pendingBatchDelete = true">
        批量删除
      </button>
      <button class="btn btn-sm btn-ghost" @click="selected = new Set()">清除选择</button>
    </div>

    <div v-if="loading" class="empty-state"><span class="spinner" /> 加载中…</div>
    <div v-else-if="loadError && !loadedOnce" class="empty-state load-failed">
      通知加载失败：{{ loadError }}
      <div style="margin-top: 12px"><button class="btn" @click="load()">重试</button></div>
    </div>
    <template v-else>
    <p v-if="loadError" class="stale-banner">
      <span>{{ loadMoreFailed ? '加载更多失败' : '刷新失败' }}（{{ loadError }}），下方为上次数据，可能已过期。</span>
      <button class="btn btn-sm" @click="load(!loadMoreFailed)">重试</button>
    </p>
    <div v-if="!items.length" class="empty-state glass">
      {{ view === 'archive' ? '该月份/筛选下没有归档通知' : unreadOnly || search || category ? '没有符合条件的通知' : '还没有通知。到期日、GitHub 新版、证书到期会自动出现在这里，局域网服务也可经接口推送。' }}
    </div>
    <template v-else>
      <div class="list-head">
        <label class="select-all">
          <input
            ref="selectAllRef"
            type="checkbox"
            :checked="allVisibleSelected"
            title="全选当前列表"
            @change="toggleSelectAll"
          />
          全选
        </label>
        <span class="faint small">
          共 {{ total }} 条<template v-if="view === 'inbox'">，未读 {{ unreadTotal }} 条（静音不计）<template v-if="pinnedTotal">，📌 {{ pinnedTotal }} 条置顶常驻首页</template></template>
        </span>
      </div>
      <ul class="notify-list">
        <li
          v-for="n in items"
          :key="n.id"
          class="notify-item glass"
          :class="{ unread: !n.read, pinned: n.pinned || n.categoryPinned, muted: n.muted, [`level-${n.level}`]: true }"
        >
          <input
            type="checkbox"
            class="item-check"
            :checked="selected.has(n.id)"
            :title="`选择「${n.title}」`"
            @change="toggleSelect(n.id)"
          />
          <div class="item-main">
            <div class="item-title-row">
              <span v-if="!n.read" class="unread-dot" aria-label="未读" />
              <span class="item-title">{{ n.title }}</span>
              <span v-if="levelLabel(n.level)" class="chip" :class="n.level === 'danger' ? 'red' : 'amber'">
                {{ levelLabel(n.level) }}
              </span>
              <span v-if="n.pinned" class="chip pin-chip">📌 本条置顶</span>
              <span v-if="n.categoryPinned" class="chip pin-chip">
                📌 {{ NOTIFICATION_CATEGORY_LABELS[n.category] ?? n.category }}类置顶
              </span>
              <span v-if="n.muted" class="chip">🔕 静音</span>
            </div>
            <p v-if="n.body" class="item-body">{{ n.body }}</p>
            <img
              v-if="n.imageUrl && !imageFailed.has(n.id)"
              :src="n.imageUrl"
              class="item-image"
              alt=""
              loading="lazy"
              @error="onImageError(n.id)"
            />
            <div class="item-meta">
              <span class="chip">{{ NOTIFICATION_CATEGORY_LABELS[n.category] ?? n.category }}</span>
              <span>{{ n.source }}</span>
              <span :title="n.createdAt">{{ notificationTimeText(n.createdAt) }}</span>
              <a v-if="n.link" :href="n.link" target="_blank" rel="noopener noreferrer">打开链接 ↗</a>
            </div>
          </div>
          <div class="item-actions">
            <button
              class="btn btn-ghost btn-sm"
              aria-haspopup="menu"
              :aria-expanded="pinMenu?.n.id === n.id"
              title="置顶方式：本条置顶 / 本类置顶"
              @click.stop="openPinMenu(n, $event)"
            >
              {{ n.pinned || n.categoryPinned ? '📌 置顶' : '置顶' }} ▾
            </button>
            <button v-if="!n.read" class="btn btn-ghost btn-sm" @click="markRead([n.id])">已读</button>
            <button
              v-if="n.read || n.archived"
              class="btn btn-ghost btn-sm"
              :disabled="batchBusy"
              :title="n.archived ? '恢复未读并移回收件箱，继续提醒' : '恢复未读，继续提醒'"
              @click="markUnread([n.id])"
            >
              恢复未读
            </button>
            <button class="icon-btn danger" title="删除" @click="deleteOne(n)">✕</button>
          </div>
        </li>
      </ul>
      <div v-if="hasMore" class="load-more">
        <button class="btn" :disabled="loadingMore" @click="load(false)">
          <span v-if="loadingMore" class="spinner" />
          加载更多（{{ items.length }} / {{ total }}）
        </button>
      </div>
    </template>
    </template>

    <Teleport to="body">
      <div
        v-if="pinMenu"
        class="pin-menu glass"
        role="menu"
        aria-label="置顶方式"
        :style="{ left: `${pinMenu.x}px`, top: `${pinMenu.y}px` }"
      >
        <button class="pin-menu-item" role="menuitem" @click="togglePin(pinMenu.n, 'item')">
          <span class="pin-menu-check">{{ pinMenu.n.pinned ? '✓' : '' }}</span>
          <span class="pin-menu-text">
            <strong>{{ pinMenu.n.pinned ? '取消本条置顶' : '本条置顶' }}</strong>
            <small>粘在这一条上，已读也常驻首页</small>
          </span>
        </button>
        <button class="pin-menu-item" role="menuitem" @click="togglePin(pinMenu.n, 'category')">
          <span class="pin-menu-check">{{ pinMenu.n.categoryPinned ? '✓' : '' }}</span>
          <span class="pin-menu-text">
            <strong>
              {{
                pinMenu.n.categoryPinned
                  ? `取消${NOTIFICATION_CATEGORY_LABELS[pinMenu.n.category] ?? pinMenu.n.category}类置顶`
                  : `${NOTIFICATION_CATEGORY_LABELS[pinMenu.n.category] ?? pinMenu.n.category}类置顶`
              }}
            </strong>
            <small>同类新消息自动顶替本条，首页始终提示最新一条</small>
          </span>
        </button>
      </div>
    </Teleport>

    <ConfirmDialog
      v-if="pendingDeleteMonth"
      title="删除整月归档"
      :message="`确定永久删除 ${month} 的归档通知？置顶条（本条/本类）不会被删，其余删除后不可恢复，相关图片缓存会一并清理。`"
      confirm-text="删除整月"
      :busy="archiveBusy"
      @confirm="confirmDeleteMonth"
      @cancel="pendingDeleteMonth = false"
    />
    <ConfirmDialog
      v-if="pendingBatchDelete"
      title="批量删除通知"
      :message="`确定删除选中的 ${selected.size} 条通知？删除后不可恢复。`"
      confirm-text="批量删除"
      :busy="batchBusy"
      @confirm="confirmBatchDelete"
      @cancel="pendingBatchDelete = false"
    />
  </div>
</template>

<style scoped>
.toolbar {
  padding: 10px 14px;
  margin-bottom: 14px;
  border-radius: var(--radius-sm);
}
.cat-chips {
  display: flex;
  gap: 6px;
  flex-wrap: wrap;
  margin-bottom: 10px;
}
.cat-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--text-2);
  border-radius: 999px;
  padding: 5px 14px;
  min-height: 36px;
  font-size: 13.5px;
  cursor: pointer;
}
.cat-chip.active {
  color: var(--text);
  font-weight: 650;
  border-color: var(--accent);
  background: var(--accent-soft);
}
.unread-badge {
  background: var(--red);
  color: #fff;
  border-radius: 999px;
  padding: 0 7px;
  font-size: 12px;
  font-weight: 700;
  line-height: 18px;
}
.toolbar-row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.search-input {
  max-width: 320px;
  border-radius: 999px;
  background: var(--surface);
}
.source-select {
  width: auto;
}
.unread-toggle {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13.5px;
  color: var(--text-2);
  cursor: pointer;
}
.unread-toggle input {
  width: auto;
  accent-color: var(--accent);
}
.spacer {
  flex: 1;
}
.batch-bar {
  position: sticky;
  top: calc(var(--topbar-height, 57px) + 8px);
  z-index: 40;
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  padding: 9px 14px;
  margin-bottom: 10px;
  border-radius: var(--radius-sm);
  font-size: 13.5px;
  background: var(--surface-solid);
  border: 1px solid var(--border-strong);
  box-shadow: 0 10px 28px rgba(0, 0, 0, 0.22);
}
.list-head {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 10px;
  padding: 0 4px;
}
.select-all {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13.5px;
  cursor: pointer;
}
.select-all input {
  width: auto;
  accent-color: var(--accent);
  cursor: pointer;
}
.notify-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.notify-item {
  display: flex;
  gap: 12px;
  padding: 14px 16px;
  border-radius: var(--radius-sm);
  align-items: flex-start;
}
.notify-item.unread {
  border-color: color-mix(in srgb, var(--accent) 45%, transparent);
}
.notify-item.level-danger {
  border-left: 3px solid var(--red);
}
.notify-item.level-warn {
  border-left: 3px solid var(--amber);
}
.item-check {
  width: auto;
  margin-top: 4px;
  accent-color: var(--accent);
  cursor: pointer;
  flex: none;
}
.item-main {
  flex: 1;
  min-width: 0;
}
.item-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.unread-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--red);
  flex: none;
}
.item-title {
  font-weight: 650;
  font-size: 15px;
  overflow-wrap: anywhere;
}
.notify-item:not(.unread) .item-title {
  font-weight: 550;
  color: var(--text-2);
}
.item-body {
  margin: 6px 0 0;
  font-size: 13.5px;
  line-height: 1.6;
  color: var(--text-2);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.item-image {
  display: block;
  margin-top: 10px;
  max-width: min(100%, 480px);
  max-height: 320px;
  object-fit: contain;
  border-radius: 10px;
}
.item-meta {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  margin-top: 10px;
  font-size: 12.5px;
  color: var(--text-3);
}
.item-actions {
  display: flex;
  align-items: center;
  gap: 4px;
  flex: none;
}
.load-more {
  text-align: center;
  margin-top: 16px;
}
@media (max-width: 720px) {
  .toolbar {
    padding: 10px 12px;
  }
  .cat-chips {
    flex-wrap: nowrap;
    overflow-x: auto;
    scrollbar-width: none;
    -webkit-overflow-scrolling: touch;
    padding-bottom: 2px;
  }
  .cat-chip {
    flex: none;
    min-height: 44px;
  }
  .search-input {
    max-width: none;
    flex: 1 1 160px;
  }
  .batch-bar {
    top: calc(var(--topbar-height, 63px) + 6px);
  }
  .batch-bar .btn {
    min-height: 40px;
  }
  .notify-item {
    padding: 12px;
    gap: 10px;
  }
  .item-image {
    max-width: 100%;
  }
  .item-actions {
    flex-wrap: wrap;
    justify-content: flex-end;
    max-width: 48%;
  }
  .item-actions .btn {
    min-height: 40px;
  }
}

.view-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  margin-bottom: 10px;
}
.view-switch {
  display: inline-flex;
  border: 1px solid var(--border);
  border-radius: 999px;
  overflow: hidden;
}
.view-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  border: 0;
  background: var(--surface);
  color: var(--text-2);
  padding: 6px 16px;
  min-height: 36px;
  font-size: 13.5px;
  cursor: pointer;
}
.view-btn.active {
  color: var(--text);
  font-weight: 650;
  background: var(--accent-soft);
}
.panel-box {
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  padding: 12px 14px;
  margin-bottom: 10px;
  background: var(--surface);
}
.panel-hint {
  margin: 0 0 10px;
  font-size: 13px;
  color: var(--text-2);
}
.mute-group {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  margin-bottom: 8px;
}
.mute-label {
  font-size: 13px;
  color: var(--text-3);
  min-width: 76px;
}
.manual-grid {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 10px;
}
.manual-grid label {
  display: flex;
  flex-direction: column;
  gap: 5px;
  font-size: 13px;
  color: var(--text-2);
}
.manual-wide {
  grid-column: span 3;
}
.manual-actions {
  margin-top: 12px;
  text-align: right;
}
.notify-item.pinned {
  border-color: color-mix(in srgb, var(--amber) 55%, transparent);
  background: color-mix(in srgb, var(--amber) 6%, var(--surface));
}
.notify-item.pinned.unread {
  border-color: var(--amber);
  box-shadow: 0 4px 18px rgba(0, 0, 0, 0.12);
}
.notify-item.muted {
  opacity: 0.72;
}
.pin-chip {
  color: var(--amber);
  border-color: color-mix(in srgb, var(--amber) 50%, transparent);
}
.pin-menu {
  position: fixed;
  z-index: 320;
  width: 272px;
  max-width: calc(100vw - 16px);
  padding: 6px;
  border-radius: 14px;
  background: var(--surface-solid);
  border: 1px solid var(--border-strong);
  box-shadow: var(--shadow-lg);
  animation: modal-in 0.12s ease;
  overscroll-behavior: contain;
}
.pin-menu-item {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  width: 100%;
  text-align: left;
  border: none;
  background: transparent;
  color: var(--text);
  font: inherit;
  padding: 10px;
  border-radius: 10px;
  cursor: pointer;
  min-height: 52px;
}
.pin-menu-item:hover {
  background: var(--chip-bg);
}
.pin-menu-check {
  flex: none;
  width: 16px;
  color: var(--amber);
  font-weight: 700;
  line-height: 1.5;
}
.pin-menu-text {
  display: flex;
  flex-direction: column;
  gap: 1px;
  min-width: 0;
}
.pin-menu-text strong {
  font-size: 14px;
}
.pin-menu-text small {
  color: var(--text-3);
  font-size: 12px;
  line-height: 1.45;
}
@media (max-width: 720px) {
  .manual-grid {
    grid-template-columns: 1fr;
  }
  .manual-wide {
    grid-column: span 1;
  }
  .view-btn {
    min-height: 44px;
  }
  .mute-label {
    min-width: 0;
    width: 100%;
  }
}
</style>
