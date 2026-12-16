<script setup lang="ts">
// MoviePilot 订阅：海报行列表（后端返回全部订阅，列表滚动查看、
// 搜索前端过滤，不再有条数上限）。类型徽标
// 电影/电视剧、订阅状态、缺集/总集与进度条；未配置时提示去设置。
// 折叠/轮询/刷新走 WidgetShell + WidgetGrid 既有机制。
import { computed, nextTick, ref } from 'vue'
import type {
  MoviePilotSubscription,
  MoviePilotSubscriptionsData,
} from '../../moviepilot-api'
import type { WidgetInstance } from '../../widget-api'
import WidgetShell from './WidgetShell.vue'

const props = defineProps<{
  instance: WidgetInstance
  data: MoviePilotSubscriptionsData | null
  loading: boolean
  error: string
}>()
const emit = defineEmits<{ refresh: [] }>()

/* 模式切换（标题行右上角）：订阅中/已完成，后端一次带回两份数据
   （history 5 分钟缓存），切换即时、不再请求。分类页签
   全部/电影/电视剧计数随模式切换（已完成为 X-Total-Count 总数）。
   两项选择都按实例记 localStorage。后端返回全部条目（历史分页
   拉全），前端按页签+搜索词过滤，滚动可达全部。 */
type Mode = 'active' | 'done'
const MODES: { key: Mode; label: string }[] = [
  { key: 'active', label: '订阅中' },
  { key: 'done', label: '已完成' },
]
const modeKey = `leopanel-mp-subs-mode-${props.instance.id}`
const mode = ref<Mode>(
  ((): Mode => {
    try {
      return localStorage.getItem(modeKey) === 'done' ? 'done' : 'active'
    } catch {
      return 'active'
    }
  })(),
)
function setMode(m: Mode) {
  mode.value = m
  try {
    localStorage.setItem(modeKey, m)
  } catch {
    /* private mode */
  }
}
const modeItems = computed<MoviePilotSubscription[]>(() =>
  mode.value === 'done'
    ? (props.data?.history?.items ?? [])
    : (props.data?.items ?? []),
)
const historyError = computed(() =>
  mode.value === 'done' ? (props.data?.history?.error ?? '') : '',
)
type Category = 'all' | 'movie' | 'tv'
const CATEGORIES: { key: Category; label: string }[] = [
  { key: 'all', label: '全部' },
  { key: 'movie', label: '电影' },
  { key: 'tv', label: '电视剧' },
]
const storageKey = `leopanel-mp-subs-cat-${props.instance.id}`
const category = ref<Category>(
  ((): Category => {
    try {
      const v = localStorage.getItem(storageKey)
      return v === 'movie' || v === 'tv' ? v : 'all'
    } catch {
      return 'all'
    }
  })(),
)
function setCategory(c: Category) {
  category.value = c
  try {
    localStorage.setItem(storageKey, c)
  } catch {
    /* private mode */
  }
}
function bucketOf(item: MoviePilotSubscription): 'movie' | 'tv' {
  return typeLabel(item) === '电影' ? 'movie' : 'tv'
}
const counts = computed<Record<Category, number>>(() => {
  const c =
    mode.value === 'done' ? props.data?.history?.counts : props.data?.counts
  if (c) return { all: c.all ?? 0, movie: c.movie ?? 0, tv: c.tv ?? 0 }
  const list = modeItems.value
  return {
    all: list.length,
    movie: list.filter((i) => bucketOf(i) === 'movie').length,
    tv: list.filter((i) => bucketOf(i) === 'tv').length,
  }
})
/* 快捷搜索：标题行搜索钮展开输入行，按标题/年份过滤（两种模式、
   三个页签都生效）；页签计数显示 过滤后/总数，Esc 关闭并清空。 */
const searchOpen = ref(false)
const query = ref('')
const searchInput = ref<HTMLInputElement | null>(null)
async function toggleSearch() {
  searchOpen.value = !searchOpen.value
  if (searchOpen.value) {
    await nextTick()
    searchInput.value?.focus()
  } else {
    query.value = ''
  }
}
function closeSearch() {
  searchOpen.value = false
  query.value = ''
}
const searching = computed(() => query.value.trim() !== '')
function matchesQuery(item: MoviePilotSubscription): boolean {
  const q = query.value.trim().toLowerCase()
  if (!q) return true
  return (
    item.name.toLowerCase().includes(q) ||
    String(item.year ?? '').includes(q)
  )
}
const filteredCounts = computed<Record<Category, number>>(() => {
  const list = modeItems.value.filter(matchesQuery)
  return {
    all: list.length,
    movie: list.filter((i) => bucketOf(i) === 'movie').length,
    tv: list.filter((i) => bucketOf(i) === 'tv').length,
  }
})
const items = computed<MoviePilotSubscription[]>(() =>
  modeItems.value.filter(
    (i) =>
      (category.value === 'all' || bucketOf(i) === category.value) &&
      matchesQuery(i),
  ),
)
const emptyText = computed(() => {
  if (searching.value) return `没有匹配「${query.value.trim()}」的订阅。`
  if (historyError.value) return `历史订阅拉取失败：${historyError.value}`
  if (props.data?.error) return props.data.error
  if (mode.value === 'done') {
    if (category.value === 'movie') return '还没有已完成的电影订阅。'
    if (category.value === 'tv') return '还没有已完成的电视剧订阅。'
    return '还没有已完成的订阅。'
  }
  if (category.value === 'movie') return 'MoviePilot 里还没有电影订阅。'
  if (category.value === 'tv') return 'MoviePilot 里还没有电视剧订阅。'
  return 'MoviePilot 里还没有订阅，去影视推荐详情里点「订阅」添加。'
})
const unconfigured = computed(() => props.data?.configured === false)
const status = computed<'ok' | 'warn' | 'none'>(() => {
  if (!props.data) return 'none'
  if (unconfigured.value || props.data.error) return 'warn'
  return items.value.length ? 'ok' : 'none'
})

/** type 归一化：后端给中文或 movie/tv 都显示中文徽标，未知值原样 */
function typeLabel(item: MoviePilotSubscription): string {
  const t = (item.type ?? '').trim()
  if (!t) return ''
  if (t === 'movie' || t.includes('影')) return '电影'
  if (t === 'tv' || t.includes('视') || t.includes('剧')) return '电视剧'
  return t
}
function isTv(item: MoviePilotSubscription): boolean {
  return typeLabel(item) === '电视剧'
}

/** state 归一化：中文文案原样；MP 原始状态码映射中文 */
const STATE_LABELS: Record<string, string> = {
  N: '待处理',
  R: '订阅中',
  S: '已暂停',
  P: '已暂停',
}
function stateLabel(item: MoviePilotSubscription): string {
  if (mode.value === 'done') return '已完成'
  const label = (item.stateLabel ?? '').trim()
  if (label) return label
  const s = (item.state ?? '').trim()
  if (!s) return ''
  return STATE_LABELS[s.toUpperCase()] ?? s
}
function stateCls(item: MoviePilotSubscription): string {
  const label = stateLabel(item)
  if (label.includes('已完成')) return 'state-done'
  if (label.includes('订阅中') || label.includes('进行')) return 'state-on'
  if (label.includes('暂停') || label.includes('停止')) return 'state-paused'
  return ''
}

/** 集数进度：缺集/总集齐全时按集数算，否则用 progress（0-100 或 0-1） */
function progressPct(item: MoviePilotSubscription): number | null {
  if (mode.value === 'done') return null
  const total = item.totalEpisode ?? 0
  const lack = item.lackEpisode
  if (total > 0 && lack != null) {
    return Math.min(100, Math.max(0, ((total - lack) / total) * 100))
  }
  if (item.progress != null && item.progress > 0) {
    const pct = item.progress <= 1 ? item.progress * 100 : item.progress
    return Math.min(100, pct)
  }
  return total > 0 ? 0 : null
}
function episodeText(item: MoviePilotSubscription): string {
  if (mode.value === 'done') return ''
  const total = item.totalEpisode ?? 0
  const lack = item.lackEpisode
  if (total <= 0) return ''
  if (lack != null && lack <= 0) return `已齐集 · 共 ${total} 集`
  if (lack != null) return `缺 ${lack} / 共 ${total} 集`
  return `共 ${total} 集`
}
function metaLine(item: MoviePilotSubscription): string {
  const parts: string[] = []
  if (item.year) parts.push(String(item.year))
  if (isTv(item) && item.season) parts.push(`第 ${item.season} 季`)
  const ep = episodeText(item)
  if (ep) parts.push(ep)
  if (item.date) {
    parts.push(
      mode.value === 'done' ? `${item.date.slice(0, 10)} 完成` : item.date,
    )
  }
  return parts.join(' · ')
}
function voteLabel(item: MoviePilotSubscription): string {
  const v = Number(item.vote)
  return Number.isFinite(v) && v > 0 ? `★ ${v.toFixed(1)}` : ''
}
function itemTip(item: MoviePilotSubscription): string {
  const head = item.name + (item.year ? ` (${item.year})` : '')
  return item.overview ? `${head}\n${item.overview}` : head
}

/* 海报加载失败退回首字占位（MP 海报多为 TMDB 图，网络不通时不留破图） */
const failedPosters = ref<Set<string>>(new Set())
function posterKey(item: MoviePilotSubscription): string {
  return `${item.id}-${item.name}`
}
function onPosterError(item: MoviePilotSubscription) {
  failedPosters.value = new Set(failedPosters.value).add(posterKey(item))
}
</script>

<template>
  <WidgetShell
    :class="`size-${instance.size.replace('x', '-')}`"
    title="MoviePilot 订阅"
    :status="status"
    :loading="loading"
    :error="error"
    @refresh="emit('refresh')"
  >
    <template #head>
      <span class="widget-title">MoviePilot 订阅</span>
      <button
        type="button"
        class="search-btn"
        :class="{ active: searchOpen }"
        aria-label="搜索订阅"
        :aria-expanded="searchOpen"
        title="搜索订阅"
        @click.stop="toggleSearch"
      >
        <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" aria-hidden="true"><circle cx="11" cy="11" r="7" /><path d="m20 20-3.8-3.8" /></svg>
      </button>
      <span class="mode-toggle" role="tablist" aria-label="订阅状态">
        <button
          v-for="m in MODES"
          :key="m.key"
          type="button"
          role="tab"
          class="mode-btn"
          :class="{ active: mode === m.key }"
          :aria-selected="mode === m.key"
          @click.stop="setMode(m.key)"
        >
          {{ m.label }}
        </button>
      </span>
    </template>
    <template v-if="data">
      <div v-if="unconfigured" class="empty">
        <span class="empty-icon faint" aria-hidden="true">🎬</span>
        <span class="small muted">
          {{ data.note || '未配置 MoviePilot，去「设置 → 服务集成」填写地址与 API Key。' }}
        </span>
      </div>
      <template v-else>
        <p
          v-if="historyError || data.note || data.error"
          class="note faint small"
          :title="historyError || data.note || data.error"
        >
          {{ historyError ? `历史订阅拉取失败：${historyError}` : data.note || data.error }}
        </p>
        <div v-if="searchOpen" class="search-row">
          <input
            ref="searchInput"
            v-model="query"
            type="search"
            class="search-input"
            placeholder="搜索标题或年份…"
            aria-label="搜索订阅标题或年份"
            @keydown.esc.stop="closeSearch"
          />
          <span v-if="searching" class="search-count">
            {{ filteredCounts[category] }}/{{ counts[category] }}
          </span>
          <button
            v-if="query"
            type="button"
            class="search-clear"
            aria-label="清除搜索"
            title="清除"
            @click="query = ''"
          >
            ×
          </button>
        </div>
        <div class="tabs" role="tablist" aria-label="订阅分类">
          <span class="mode-toggle mode-toggle-inline" role="tablist" aria-label="订阅状态">
            <button
              v-for="m in MODES"
              :key="m.key"
              type="button"
              role="tab"
              class="mode-btn"
              :class="{ active: mode === m.key }"
              :aria-selected="mode === m.key"
              @click.stop="setMode(m.key)"
            >
              {{ m.label }}
            </button>
          </span>
          <button
            v-for="c in CATEGORIES"
            :key="c.key"
            type="button"
            role="tab"
            class="tab"
            :class="{ active: category === c.key }"
            :aria-selected="category === c.key"
            @click="setCategory(c.key)"
          >
            {{ c.label }}<span class="tab-count">{{ searching ? `${filteredCounts[c.key]}/${counts[c.key]}` : counts[c.key] }}</span>
          </button>
        </div>
        <div v-if="items.length" class="rows">
          <div
            v-for="item in items"
            :key="posterKey(item)"
            class="row"
            :data-float-tip="itemTip(item)"
          >
            <span class="poster-wrap">
              <img
                v-if="item.posterUrl && !failedPosters.has(posterKey(item))"
                :src="item.posterUrl"
                :alt="item.name"
                loading="lazy"
                referrerpolicy="no-referrer"
                @error="onPosterError(item)"
              />
              <span v-else class="poster-fallback">{{ item.name.slice(0, 1) }}</span>
            </span>
            <span class="main">
              <span class="title-line">
                <span class="name">{{ item.name }}</span>
                <span v-if="typeLabel(item)" class="chip type-badge">{{ typeLabel(item) }}</span>
                <span v-if="voteLabel(item)" class="vote">{{ voteLabel(item) }}</span>
              </span>
              <span class="meta muted">
                <span v-if="typeLabel(item)" class="meta-type">{{ typeLabel(item) }} · </span>
                <span v-if="stateLabel(item)" :class="stateCls(item)">{{ stateLabel(item) }}</span>
                <template v-if="metaLine(item)">
                  <span v-if="stateLabel(item)"> · </span>{{ metaLine(item) }}
                </template>
              </span>
              <span
                v-if="progressPct(item) != null"
                class="progress"
                role="progressbar"
                :aria-valuenow="Math.round(progressPct(item) ?? 0)"
                aria-valuemin="0"
                aria-valuemax="100"
                :aria-label="`${item.name} 集数进度`"
              >
                <span
                  class="progress-fill"
                  :class="{ done: (progressPct(item) ?? 0) >= 100 }"
                  :style="{ width: `${progressPct(item)}%` }"
                />
              </span>
            </span>
          </div>
        </div>
        <div v-else class="empty">
          <span class="empty-icon faint" aria-hidden="true">🎬</span>
          <span class="small muted">
            {{ emptyText }}
          </span>
        </div>
      </template>
    </template>
    <div v-else class="faint small">加载中…</div>
  </WidgetShell>
</template>

<style scoped>
/* 尺寸审计（桌面行高 标准128/紧凑112/宽松148，shell 内边距+标题行
   +body 上边距 标准54/紧凑46/宽松64）：
   内容区高 1 行尺寸 74/66/84，2 行尺寸 216/187/252。
   默认行：海报 34×51 + 上下 padding 6 = 63px（标题/元信息/进度条
   在海报高内）→ 2x2 紧凑 187 可见 2 整行+第三行探头滚动，
   标准 216 可见 3 整行；note 行（~24）出现时仍 ≥2 整行。
   1 行尺寸改紧凑行：海报 28×42 + padding 5 = 52px，藏进度条/评分/
   note，紧凑内容区 66 仍完整露出首行。4x2 双列行用满宽度。
   1x1 宽约 200-308：类型徽标藏起、改在元信息行首以文字呈现，
   标题优先省略。手机行高自然、列表封顶滚动（见媒体查询）。 */
/* 标题行：标题弹性省略，模式切换贴右（折叠/刷新钮在其后） */
.widget-title {
  font-size: 13.5px;
  font-weight: 650;
  color: var(--text-2);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  flex: 1;
  min-width: 0;
}
.mode-toggle {
  flex: none;
  display: inline-flex;
  padding: 2px;
  border: 1px solid var(--border);
  border-radius: 999px;
  background: var(--chip-bg);
}
.mode-btn {
  padding: 1px 9px;
  border: none;
  border-radius: 999px;
  background: transparent;
  color: var(--text-2, inherit);
  font-size: 11.5px;
  line-height: 1.5;
  cursor: pointer;
  white-space: nowrap;
}
.mode-btn.active {
  background: var(--accent);
  color: var(--on-accent, #fff);
  font-weight: 650;
}
.mode-toggle-inline {
  display: none;
}
.search-btn {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  padding: 0;
  border: 1px solid var(--border);
  border-radius: 999px;
  background: var(--chip-bg);
  color: var(--text-2, inherit);
  cursor: pointer;
}
.search-btn.active {
  background: var(--accent);
  border-color: var(--accent);
  color: var(--on-accent, #fff);
}
.search-row {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 0 0 6px;
  flex: none;
}
.search-input {
  flex: 1;
  min-width: 0;
  height: 28px;
  padding: 0 10px;
  border: 1px solid var(--border);
  border-radius: 999px;
  background: var(--chip-bg);
  color: inherit;
  font-size: 12.5px;
  outline: none;
}
.search-input:focus {
  border-color: var(--accent);
}
.search-count {
  flex: none;
  font-size: 11.5px;
  color: var(--text-3);
  font-variant-numeric: tabular-nums;
}
.search-clear {
  flex: none;
  width: 22px;
  height: 22px;
  padding: 0;
  border: none;
  border-radius: 999px;
  background: transparent;
  color: var(--text-3);
  font-size: 15px;
  line-height: 1;
  cursor: pointer;
}
.tabs {
  display: flex;
  gap: 4px;
  margin: 0 0 6px;
  flex: none;
}
.tab {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 10px;
  border: 1px solid var(--border);
  border-radius: 999px;
  background: transparent;
  color: var(--text-2, inherit);
  font-size: 12px;
  line-height: 1.5;
  cursor: pointer;
}
.tab.active {
  background: var(--accent);
  border-color: var(--accent);
  color: var(--on-accent, #fff);
  font-weight: 650;
}
.tab-count {
  font-size: 11px;
  opacity: 0.75;
  font-variant-numeric: tabular-nums;
}
.note {
  margin: 0 0 6px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.rows {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
  scrollbar-width: none;
}
.rows::-webkit-scrollbar {
  display: none;
}
.size-4-2 .rows {
  display: grid;
  grid-template-columns: 1fr 1fr;
  column-gap: 18px;
  align-content: start;
}
.row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 6px 4px;
  border-bottom: 1px solid var(--border);
  min-width: 0;
}
.row:last-child {
  border-bottom: none;
}
.poster-wrap {
  flex: none;
  width: 34px;
  aspect-ratio: 2 / 3;
  border-radius: 6px;
  overflow: hidden;
  background: var(--chip-bg);
  border: 1px solid var(--border);
}
.poster-wrap img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}
.poster-fallback {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 100%;
  font-size: 15px;
  font-weight: 700;
  color: var(--text-3);
}
.main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.title-line {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}
.name {
  flex: 1;
  min-width: 0;
  font-size: 13.5px;
  font-weight: 650;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.type-badge {
  flex: none;
  padding: 0 7px;
  font-size: 11px;
}
.vote {
  flex: none;
  font-size: 12px;
  font-weight: 650;
  color: #f59e0b;
  font-variant-numeric: tabular-nums;
}
.meta {
  font-size: 12px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.meta-type {
  display: none;
}
.state-done {
  color: var(--green);
  font-weight: 650;
}
.state-on {
  color: var(--green);
  font-weight: 650;
}
.state-paused {
  color: var(--amber);
  font-weight: 650;
}
.progress {
  display: block;
  height: 4px;
  margin-top: 3px;
  border-radius: 999px;
  background: var(--chip-bg);
  overflow: hidden;
}
.progress-fill {
  display: block;
  height: 100%;
  border-radius: 999px;
  background: var(--accent);
}
.progress-fill.done {
  background: var(--green);
}
.empty {
  display: flex;
  flex-direction: column;
  gap: 4px;
  justify-content: center;
  flex: 1;
  min-height: 0;
  overflow-wrap: anywhere;
}
.empty-icon {
  font-size: 18px;
}

/* 1 行高尺寸（1x1 / 2x1）：紧凑行，首行完整露出、余下滚动 */
.size-1-1 .tabs,
.size-2-1 .tabs,
.size-1-1 .note,
.size-2-1 .note,
.size-1-1 .progress,
.size-2-1 .progress,
.size-1-1 .vote,
.size-2-1 .vote,
.size-1-1 .empty-icon,
.size-2-1 .empty-icon {
  display: none;
}
.size-1-1 .row,
.size-2-1 .row {
  gap: 8px;
  padding: 5px 2px;
}
.size-1-1 .poster-wrap,
.size-2-1 .poster-wrap {
  width: 28px;
}
.size-1-1 .name,
.size-2-1 .name {
  font-size: 13px;
}
.size-1-1 .meta,
.size-2-1 .meta {
  font-size: 11.5px;
}
/* 1x1 窄：切换钮收紧内边距，标题先省略、切换完整露出 */
.size-1-1 .mode-btn {
  padding: 1px 6px;
  font-size: 11px;
}
/* 1x1 窄：徽标让位标题，类型改元信息行首文字 */
.size-1-1 .type-badge {
  display: none;
}
.size-1-1 .meta-type {
  display: inline;
}

/* 桌面 1 行高：搜索行浮层覆盖列表顶部，不挤占首行高度
   （内容区紧凑 66，搜索行 34 在流内会把 52 的首行切掉） */
@media (min-width: 761px) {
  .size-1-1 .search-row,
  .size-2-1 .search-row {
    position: absolute;
    left: var(--density-card-pad-x);
    right: var(--density-card-pad-x);
    bottom: 6px;
    z-index: 5;
    margin: 0;
    padding: 4px;
    border: 1px solid var(--border);
    border-radius: 999px;
    background: var(--surface-solid);
    box-shadow: var(--shadow);
  }
  .size-1-1 .search-input,
  .size-2-1 .search-input {
    height: 24px;
  }
}
@media (max-width: 760px) {
  /* 手机：2 列网格，1x1 半宽、其余全宽，行高自然；
     列表封顶滚动防整卡无限长（与趋势榜/影视推荐同档） */
  .rows {
    max-height: 324px;
  }
  .size-4-2 .rows {
    grid-template-columns: 1fr;
  }
  /* 2x1 全宽：恢复默认行高（海报 34、进度条/评分），封顶约 3 行 */
  .size-2-1 .tabs {
    display: flex;
  }
  .size-2-1 .rows {
    max-height: 196px;
  }
  .size-2-1 .row {
    gap: 10px;
    padding: 6px 4px;
  }
  .size-2-1 .poster-wrap {
    width: 34px;
  }
  .size-2-1 .name {
    font-size: 13.5px;
  }
  .size-2-1 .meta {
    font-size: 12px;
  }
  .size-2-1 .progress {
    display: block;
  }
  .size-2-1 .vote {
    display: inline;
  }
  .size-2-1 .note {
    display: block;
  }
  .size-2-1 .empty-icon {
    display: block;
  }
  /* 1x1 半宽保底行高 136：内容区约 84，紧凑行 52 完整露出首行 */
  .size-1-1 .rows {
    max-height: 96px;
  }
  /* 手机 1x1 半宽：标题行右上角已被折叠/刷新钮占满，模式切换
     移到分类行行首（分类页签一并恢复，行高 24+6+紧凑行 52≈82，
     内容区 84 内完整露出首行） */
  .size-1-1 .mode-toggle:not(.mode-toggle-inline) {
    display: none;
  }
  .size-1-1 .tabs {
    display: flex;
    flex-wrap: wrap;
  }
  .size-1-1 .mode-toggle-inline {
    display: inline-flex;
  }
  .size-1-1 .tab {
    padding: 2px 7px;
  }
}
</style>
