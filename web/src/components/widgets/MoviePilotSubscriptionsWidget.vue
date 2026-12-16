<script setup lang="ts">
// MoviePilot 订阅：海报行列表（后端 moviepilot-subscriptions 小组件，
// params limit/type 由后端应用，前端再按 limit 截断兜底）。类型徽标
// 电影/电视剧、订阅状态、缺集/总集与进度条；未配置时提示去设置。
// 折叠/轮询/刷新走 WidgetShell + WidgetGrid 既有机制。
import { computed, ref } from 'vue'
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

/* 分类页签：全部/电影/电视剧，计数优先后端 counts（截断前总数），
   选择按实例记 localStorage。后端 all 时 limit 按类截断，
   前端再按当前页签截 limit，互不饿死。 */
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
  const c = props.data?.counts
  if (c) return { all: c.all ?? 0, movie: c.movie ?? 0, tv: c.tv ?? 0 }
  const list = props.data?.items ?? []
  return {
    all: list.length,
    movie: list.filter((i) => bucketOf(i) === 'movie').length,
    tv: list.filter((i) => bucketOf(i) === 'tv').length,
  }
})
const items = computed<MoviePilotSubscription[]>(() => {
  const list = (props.data?.items ?? []).filter(
    (i) => category.value === 'all' || bucketOf(i) === category.value,
  )
  const n = Number(props.instance.params.limit)
  return Number.isFinite(n) && n > 0 ? list.slice(0, n) : list
})
const emptyText = computed(() => {
  if (props.data?.error) return props.data.error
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
  const s = (item.state ?? '').trim()
  if (!s) return ''
  return STATE_LABELS[s.toUpperCase()] ?? s
}
function stateCls(item: MoviePilotSubscription): string {
  const label = stateLabel(item)
  if (label.includes('订阅中') || label.includes('进行')) return 'state-on'
  if (label.includes('暂停') || label.includes('停止')) return 'state-paused'
  return ''
}

/** 集数进度：缺集/总集齐全时按集数算，否则用 progress（0-100 或 0-1） */
function progressPct(item: MoviePilotSubscription): number | null {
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
  if (item.date) parts.push(item.date)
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
    <template v-if="data">
      <div v-if="unconfigured" class="empty">
        <span class="empty-icon faint" aria-hidden="true">🎬</span>
        <span class="small muted">
          {{ data.note || '未配置 MoviePilot，去「设置 → 服务集成」填写地址与 API Key。' }}
        </span>
      </div>
      <template v-else>
        <p v-if="data.note || data.error" class="note faint small" :title="data.note || data.error">
          {{ data.note || data.error }}
        </p>
        <div class="tabs" role="tablist" aria-label="订阅分类">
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
            {{ c.label }}<span class="tab-count">{{ counts[c.key] }}</span>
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
/* 1x1 窄：徽标让位标题，类型改元信息行首文字 */
.size-1-1 .type-badge {
  display: none;
}
.size-1-1 .meta-type {
  display: inline;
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
}
</style>
