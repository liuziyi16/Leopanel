<script setup lang="ts">
// 下载器详情弹窗（qBittorrent / Transmission 共用）：运行概览四格、传输趋势（打开期间
// 5s 轮询累积采样）、种子分布、运行状态、任务管理（搜索 + 状态页签 + 种子列表）。
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ApiError } from '../api'
import { errorText } from '../composables/useToast'
import {
  SERVICE_TYPE_LABELS,
  formatBytes,
  formatEta,
  formatSpeed,
  serviceApi,
  type DownloaderDetail,
  type ServiceType,
  type Torrent,
  type TorrentState,
} from '../service-api'
import { normalizeUrl } from '../utils'
import Modal from './Modal.vue'

const props = defineProps<{
  id: number
  name: string
  type: ServiceType
  openUrl: string
}>()
const emit = defineEmits<{ close: [] }>()

const detail = ref<DownloaderDetail | null>(null)
const loading = ref(true)
const refreshing = ref(false)
const loadError = ref('')
let timer: number | undefined
let disposed = false
let loadInFlight = false

interface SpeedSample {
  dl: number
  up: number
}
const samples = ref<SpeedSample[]>([])
const windowSize = ref<40 | 120>(40)
const MAX_SAMPLES = 120

async function load(manual = false) {
  if (disposed || loadInFlight) return
  loadInFlight = true
  if (manual) refreshing.value = true
  try {
    const d = await serviceApi.downloaderDetail(props.id)
    if (disposed) return
    detail.value = d
    loadError.value = ''
    if (d.online) {
      samples.value = [...samples.value, { dl: d.dlSpeed || 0, up: d.upSpeed || 0 }].slice(
        -MAX_SAMPLES,
      )
    }
  } catch (e) {
    if (disposed) return
    if (e instanceof ApiError && e.status === 401) stopPolling()
    // 已有数据时保留旧画面并在顶部提示；首次失败整页报错可重试
    loadError.value = errorText(e)
  } finally {
    loadInFlight = false
    if (!disposed) {
      loading.value = false
      refreshing.value = false
    }
  }
}
function stopPolling() {
  disposed = true
  if (timer) window.clearInterval(timer)
  timer = undefined
}

onMounted(() => {
  load()
  timer = window.setInterval(() => {
    if (!document.hidden) load()
  }, 3 * 1000)
})
onUnmounted(stopPolling)

const title = computed(() => `下载器监控 - ${props.name}`)
const typeLabel = computed(() => SERVICE_TYPE_LABELS[props.type] ?? props.type)
const gradient = computed(() =>
  props.type === 'transmission'
    ? 'linear-gradient(135deg, #334155, #0f172a)'
    : 'linear-gradient(135deg, #3b82c4, #1d4e89)',
)
const online = computed(() => !!detail.value?.online)
const offlineText = computed(() => detail.value?.error || loadError.value || '服务不可达')
const activeTorrents = computed(() => {
  const d = detail.value
  if (!d) return 0
  return d.torrents.filter(
    (t) => t.state === 'downloading' || t.state === 'seeding' || t.dlSpeed > 0 || t.upSpeed > 0,
  ).length
})
const updatedText = computed(() => {
  const iso = detail.value?.updatedAt
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
})

function openWebUi() {
  const url = normalizeUrl(props.openUrl || '')
  if (url) window.open(url, '_blank', 'noopener')
}

// --- 传输趋势图（SVG 折线 + 下载面积填充）---
const chartSamples = computed(() => samples.value.slice(-windowSize.value))
const chartMax = computed(() => {
  let max = 0
  for (const s of chartSamples.value) max = Math.max(max, s.dl, s.up)
  return max > 0 ? max * 1.15 : 1
})

function chartPoints(key: 'dl' | 'up'): string {
  const list = chartSamples.value
  if (list.length < 2) return ''
  const w = 600
  const h = 180
  const pad = 6
  return list
    .map((s, i) => {
      const x = (i / (list.length - 1)) * w
      const y = h - pad - (s[key] / chartMax.value) * (h - pad * 2)
      return `${x.toFixed(1)},${y.toFixed(1)}`
    })
    .join(' ')
}
const dlPoints = computed(() => chartPoints('dl'))
const upPoints = computed(() => chartPoints('up'))
const dlArea = computed(() =>
  dlPoints.value ? `0,180 ${dlPoints.value} 600,180` : '',
)

// --- 种子分布：由 counts.total + torrents 状态推导四类 ---
const distribution = computed(() => {
  const d = detail.value
  const total = d?.counts.total ?? 0
  let download = 0
  let seeding = 0
  let paused = 0
  let other = 0
  for (const t of d?.torrents ?? []) {
    if (
      t.state === 'downloading' ||
      t.state === 'queued' ||
      t.state === 'checking' ||
      t.state === 'stalled'
    )
      download++
    else if (t.state === 'seeding' || t.state === 'completed') seeding++
    else if (t.state === 'paused') paused++
    else other++
  }
  // torrents 可能被后端截断：差额并入「其他」，保证四类之和 = counts.total
  const counted = download + seeding + paused + other
  if (total > counted) other += total - counted
  const rows = [
    { label: '下载队列', value: download, color: '#2dd4bf' },
    { label: '做种队列', value: seeding, color: '#f472b6' },
    { label: '暂停 / 停止', value: paused, color: '#a3b18a' },
    { label: '其他状态', value: other, color: '#9ca3af' },
  ]
  return { total, rows }
})
function distPct(value: number): number {
  const total = distribution.value.total
  return total > 0 ? (value / total) * 100 : 0
}

// --- 任务管理 ---
type TaskTab = 'all' | 'unfinished' | 'completed' | 'paused'
const taskTab = ref<TaskTab>('all')
const search = ref('')
const RENDER_CAP = 100

const STATE_LABELS: Record<TorrentState, string> = {
  downloading: '下载中',
  seeding: '做种中',
  paused: '已暂停',
  queued: '排队中',
  checking: '校验中',
  stalled: '停滞',
  error: '异常',
  completed: '已完成',
}

function tabCount(tab: TaskTab): number {
  const c = detail.value?.counts
  if (!c) return 0
  return tab === 'all'
    ? c.total
    : tab === 'unfinished'
      ? c.unfinished
      : tab === 'completed'
        ? c.completed
        : c.paused
}

const filteredTorrents = computed<Torrent[]>(() => {
  const list = detail.value?.torrents ?? []
  const kw = search.value.trim().toLowerCase()
  return list.filter((t) => {
    if (taskTab.value === 'unfinished' && t.progress >= 1) return false
    if (taskTab.value === 'completed' && t.progress < 1) return false
    if (taskTab.value === 'paused' && t.state !== 'paused') return false
    if (kw && !t.name.toLowerCase().includes(kw) && !(t.category || '').toLowerCase().includes(kw))
      return false
    return true
  })
})
const visibleTorrents = computed(() => filteredTorrents.value.slice(0, RENDER_CAP))

function progressPct(t: Torrent): number {
  if (!Number.isFinite(t.progress)) return 0
  return Math.min(100, Math.max(0, t.progress * 100))
}
function stateCls(state: TorrentState): string {
  if (state === 'downloading' || state === 'seeding') return 'green'
  if (state === 'error') return 'red'
  if (state === 'stalled' || state === 'checking' || state === 'queued') return 'amber'
  return ''
}
</script>

<template>
  <Modal wide :title="title" @close="emit('close')">
    <div class="dl-modal">
      <header class="dl-head">
        <span class="type-tile" :style="{ background: gradient }" aria-hidden="true">
          <svg viewBox="0 0 24 24" width="24" height="24" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 4v11" />
            <path d="m6.5 10.5 5.5 5.5 5.5-5.5" />
            <path d="M4.5 20h15" />
          </svg>
        </span>
        <div class="dl-title">
          <span class="faint small">
            {{ typeLabel }}<template v-if="detail?.version"> {{ detail.version }}</template>
          </span>
          <span class="dl-name">{{ name }}</span>
        </div>
        <span class="spacer" />
        <span v-if="detail" class="chip" :class="online ? 'green' : 'red'">
          <span class="dot" :class="{ on: online }" />
          {{ online ? '已连接' : '离线' }}
        </span>
        <span v-if="updatedText" class="faint small updated">最后更新 {{ updatedText }}</span>
        <button v-if="openUrl" class="btn btn-sm" @click="openWebUi">↗ 打开</button>
        <button class="btn btn-sm" :disabled="refreshing" @click="load(true)">
          <span v-if="refreshing" class="spinner" />
          ⟳ 刷新
        </button>
      </header>

      <div v-if="loading && !detail" class="empty-state"><span class="spinner" /> 加载中…</div>

      <div v-else-if="!detail" class="empty-state">
        <p>下载器详情加载失败：{{ loadError || '未知错误' }}</p>
        <button class="btn btn-sm" @click="load(true)">重试</button>
      </div>

      <template v-else>
        <p v-if="!online || loadError" class="notice">
          {{ online ? `刷新失败，显示上次数据：${loadError}` : `下载器离线：${offlineText}` }}
          <button class="btn btn-sm notice-retry" @click="load(true)">重试</button>
        </p>

        <h4 class="section-h">运行概览</h4>
        <div class="overview">
          <div class="tile tile-dl">
            <span class="tile-label">↓ 下载速度</span>
            <span class="tile-value">{{ formatSpeed(detail.dlSpeed) }}</span>
          </div>
          <div class="tile tile-up">
            <span class="tile-label">↑ 上传速度</span>
            <span class="tile-value">{{ formatSpeed(detail.upSpeed) }}</span>
          </div>
          <div class="tile tile-active">
            <span class="tile-label">≋ 活动种子</span>
            <span class="tile-value">{{ activeTorrents }}</span>
          </div>
          <div class="tile tile-free">
            <span class="tile-label">▭ 可用空间</span>
            <span class="tile-value">{{ formatBytes(detail.freeSpaceBytes) }}</span>
          </div>
        </div>

        <h4 class="section-h">传输与状态</h4>
        <div class="panels">
          <section class="panel chart-panel">
            <div class="panel-head">
              <h5>传输趋势</h5>
              <select v-model.number="windowSize" class="window-select" aria-label="采样窗口">
                <option :value="40">最近 40 次采样</option>
                <option :value="120">最近 120 次采样</option>
              </select>
            </div>
            <div v-if="chartSamples.length < 2" class="chart-empty">正在收集速度数据…</div>
            <template v-else>
              <svg
                class="chart"
                viewBox="0 0 600 180"
                preserveAspectRatio="none"
                role="img"
                aria-label="下载与上传速度趋势图"
              >
                <line x1="0" y1="45" x2="600" y2="45" class="grid-line" />
                <line x1="0" y1="90" x2="600" y2="90" class="grid-line" />
                <line x1="0" y1="135" x2="600" y2="135" class="grid-line" />
                <polygon :points="dlArea" class="dl-area" />
                <polyline :points="dlPoints" class="dl-line" />
                <polyline :points="upPoints" class="up-line" />
              </svg>
              <div class="chart-legend faint small">
                <span><span class="legend-dot dl" />下载 {{ formatSpeed(detail.dlSpeed) }}</span>
                <span><span class="legend-dot up" />上传 {{ formatSpeed(detail.upSpeed) }}</span>
                <span class="spacer" />
                <span>峰值 {{ formatSpeed(chartMax / 1.15) }}</span>
              </div>
            </template>
            <div class="cumulative">
              <div>
                <span class="cum-label dl-text">累计下载</span>
                <span class="cum-value">{{ formatBytes(detail.totalDownloaded) }}</span>
              </div>
              <div>
                <span class="cum-label up-text">累计上传</span>
                <span class="cum-value">{{ formatBytes(detail.totalUploaded) }}</span>
              </div>
            </div>
          </section>

          <section class="panel">
            <div class="panel-head">
              <h5>种子分布</h5>
              <span class="faint small">{{ distribution.total }} 个</span>
            </div>
            <div class="dist-bar" role="img" aria-label="种子状态分布">
              <span
                v-for="row in distribution.rows"
                :key="row.label"
                :style="{ width: `${distPct(row.value)}%`, background: row.color }"
              />
            </div>
            <ul class="dist-rows">
              <li v-for="row in distribution.rows" :key="row.label">
                <span class="legend-dot" :style="{ background: row.color }" />
                <span class="dist-label">{{ row.label }}</span>
                <span class="dist-value">{{ row.value }}</span>
              </li>
            </ul>
          </section>

          <section class="panel">
            <div class="panel-head"><h5>运行状态</h5></div>
            <dl class="status-rows">
              <div>
                <dt>传输网络</dt>
                <dd>{{ detail.connectionStatus || '—' }}</dd>
              </div>
              <div>
                <dt>DHT 节点</dt>
                <dd>{{ detail.dht >= 0 ? detail.dht : '—' }}</dd>
              </div>
              <div>
                <dt>异常种子</dt>
                <dd :class="{ 'error-text': detail.counts.error > 0 }">
                  {{ detail.counts.error }}
                </dd>
              </div>
              <div>
                <dt>累计下载</dt>
                <dd>{{ formatBytes(detail.totalDownloaded) }}</dd>
              </div>
              <div>
                <dt>累计上传</dt>
                <dd>{{ formatBytes(detail.totalUploaded) }}</dd>
              </div>
            </dl>
          </section>
        </div>

        <h4 class="section-h">任务管理</h4>
        <!-- 搜索/筛选吸顶：种子列表长（手机端整弹窗滚动）时不用
             滚回任务区顶部；top 略小于弹窗吸顶头高，工具栏滑入
             头下方被遮住一截，不留透出内容的缝 -->
        <div class="task-toolbar">
          <label class="search-field">
            <span class="faint small">搜索种子</span>
            <input v-model="search" placeholder="按名称搜索" />
          </label>
          <div class="task-tabs" role="tablist" aria-label="任务筛选">
            <button :class="{ active: taskTab === 'all' }" @click="taskTab = 'all'">
              全部 {{ tabCount('all') }}
            </button>
            <button :class="{ active: taskTab === 'unfinished' }" @click="taskTab = 'unfinished'">
              未完成 {{ tabCount('unfinished') }}
            </button>
            <button :class="{ active: taskTab === 'completed' }" @click="taskTab = 'completed'">
              已完成 {{ tabCount('completed') }}
            </button>
            <button :class="{ active: taskTab === 'paused' }" @click="taskTab = 'paused'">
              已暂停 {{ tabCount('paused') }}
            </button>
          </div>
        </div>

        <div v-if="!filteredTorrents.length" class="empty-state small-empty">
          {{ detail.torrents.length ? '没有符合条件的种子' : '暂无种子任务' }}
        </div>
        <ul v-else class="torrent-list">
          <li v-for="(t, i) in visibleTorrents" :key="`${t.name}-${i}`" class="torrent-row">
            <div class="torrent-main">
              <span class="torrent-name" :title="t.name">{{ t.name }}</span>
              <span class="chip" :class="stateCls(t.state)">
                {{ STATE_LABELS[t.state] ?? t.state }}
              </span>
              <span v-if="t.category" class="chip">{{ t.category }}</span>
            </div>
            <div class="torrent-progress">
              <span class="progress torrent-bar">
                <span
                  class="torrent-fill"
                  :class="{ done: progressPct(t) >= 100 }"
                  :style="{ width: `${progressPct(t)}%` }"
                />
              </span>
              <span class="pct">{{ progressPct(t).toFixed(1).replace(/\.0$/, '') }}%</span>
            </div>
            <div class="torrent-meta faint small">
              <span>↓ {{ formatSpeed(t.dlSpeed) }}</span>
              <span>↑ {{ formatSpeed(t.upSpeed) }}</span>
              <span>大小 {{ formatBytes(t.sizeBytes) }}</span>
              <span v-if="t.progress < 1">剩余 {{ formatBytes(t.leftBytes) }}</span>
              <span v-if="t.progress < 1">ETA {{ formatEta(t.etaSeconds) }}</span>
              <span>分享率 {{ Number.isFinite(t.ratio) ? t.ratio.toFixed(2) : '—' }}</span>
            </div>
          </li>
        </ul>
        <p v-if="filteredTorrents.length > RENDER_CAP" class="faint small cap-note">
          共 {{ filteredTorrents.length }} 条，仅显示前 {{ RENDER_CAP }} 条，可用搜索缩小范围
        </p>
      </template>
    </div>
  </Modal>
</template>

<style scoped>
.dl-modal {
  min-width: 0;
}
.dl-head {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 6px;
}
.type-tile {
  flex: none;
  width: 46px;
  height: 46px;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
}
.dl-title {
  display: flex;
  flex-direction: column;
  line-height: 1.25;
  min-width: 0;
}
.dl-name {
  font-size: 21px;
  font-weight: 750;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.spacer {
  flex: 1;
}
.dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--red);
  display: inline-block;
}
.dot.on {
  background: var(--green);
}
.notice {
  margin: 12px 0 0;
  padding: 9px 12px;
  border-radius: var(--radius-sm);
  font-size: 13px;
  color: var(--amber);
  background: rgba(217, 119, 6, 0.1);
  border: 1px solid rgba(217, 119, 6, 0.35);
  word-break: break-all;
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.notice-retry {
  margin-left: auto;
}
.section-h {
  margin: 22px 0 12px;
  font-size: 16px;
  font-weight: 700;
}
.overview {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
}
.tile {
  border-radius: var(--radius);
  padding: 14px 16px;
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
}
.tile-label {
  font-size: 13px;
  font-weight: 600;
}
.tile-value {
  font-size: 22px;
  font-weight: 750;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.tile-dl {
  background: rgba(13, 148, 136, 0.16);
  color: #0f766e;
}
.tile-up {
  background: rgba(219, 39, 119, 0.13);
  color: #be185d;
}
.tile-active {
  background: rgba(101, 163, 13, 0.15);
  color: #4d7c0f;
}
.tile-free {
  background: var(--chip-bg);
  color: var(--text-2);
}
.tile .tile-value {
  color: var(--text);
}
.panels {
  display: grid;
  grid-template-columns: 1.5fr 1fr 1fr;
  gap: 12px;
  align-items: stretch;
}
.panel {
  border: 1px solid var(--border);
  border-radius: var(--radius);
  padding: 15px 16px;
  min-width: 0;
  display: flex;
  flex-direction: column;
}
.panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 12px;
}
.panel-head h5 {
  margin: 0;
  font-size: 14.5px;
  font-weight: 650;
}
.window-select {
  padding: 5px 8px;
  border-radius: 999px;
  border: 1px solid var(--border-strong);
  background: var(--chip-bg);
  color: var(--text);
  font: inherit;
  font-size: 12.5px;
}
.chart {
  width: 100%;
  height: 150px;
  display: block;
}
.grid-line {
  stroke: var(--border);
  stroke-width: 1;
  vector-effect: non-scaling-stroke;
}
.dl-area {
  fill: rgba(45, 212, 191, 0.18);
  stroke: none;
}
.dl-line,
.up-line {
  fill: none;
  stroke-width: 2;
  stroke-linejoin: round;
  stroke-linecap: round;
  vector-effect: non-scaling-stroke;
}
.dl-line {
  stroke: #14b8a6;
}
.up-line {
  stroke: #ec4899;
}
.chart-empty {
  flex: 1;
  min-height: 150px;
  display: flex;
  align-items: center;
  justify-content: center;
  border: 1px dashed var(--border-strong);
  border-radius: var(--radius-sm);
  color: var(--text-3);
  font-size: 13.5px;
}
.chart-legend {
  display: flex;
  align-items: center;
  gap: 14px;
  margin-top: 8px;
  flex-wrap: wrap;
}
.legend-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  display: inline-block;
  margin-right: 5px;
  flex: none;
}
.legend-dot.dl {
  background: #14b8a6;
}
.legend-dot.up {
  background: #ec4899;
}
.cumulative {
  display: flex;
  gap: 44px;
  margin-top: 14px;
  flex-wrap: wrap;
}
.cumulative > div {
  display: flex;
  flex-direction: column;
  gap: 3px;
}
.cum-label {
  font-size: 12.5px;
  font-weight: 600;
}
.dl-text {
  color: #0f766e;
}
.up-text {
  color: #be185d;
}
.cum-value {
  font-size: 16px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}
.dist-bar {
  display: flex;
  height: 10px;
  border-radius: 999px;
  overflow: hidden;
  background: var(--chip-bg);
  margin-bottom: 14px;
}
.dist-bar > span {
  display: block;
  height: 100%;
  transition: width 0.4s ease;
}
.dist-rows {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 11px;
  font-size: 13.5px;
}
.dist-rows li {
  display: flex;
  align-items: center;
}
.dist-label {
  color: var(--text-2);
}
.dist-value {
  margin-left: auto;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}
.status-rows {
  margin: 0;
  display: flex;
  flex-direction: column;
}
.status-rows > div {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 8px 0;
  border-bottom: 1px solid var(--border);
  font-size: 13.5px;
}
.status-rows > div:last-child {
  border-bottom: none;
}
.status-rows dt {
  color: var(--text-2);
}
.status-rows dd {
  margin: 0;
  font-weight: 650;
  font-variant-numeric: tabular-nums;
  text-align: right;
  word-break: break-all;
}
.error-text {
  color: var(--amber);
}
.task-toolbar {
  display: flex;
  gap: 12px;
  align-items: flex-end;
  flex-wrap: wrap;
  margin-bottom: 12px;
  position: sticky;
  top: 54px;
  z-index: 5;
  /* 负边距吃掉弹窗 padding，实底铺满卡宽 */
  margin-left: -24px;
  margin-right: -24px;
  padding: 8px 24px;
  background: var(--bar-bg);
  border-bottom: 1px solid var(--border-strong);
  box-shadow: 0 14px 28px -14px rgba(0, 0, 0, 0.35);
}
.search-field {
  flex: 1;
  min-width: 220px;
  display: flex;
  flex-direction: column;
  gap: 5px;
}
.task-tabs {
  display: flex;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-sm);
  overflow: hidden;
  flex-wrap: wrap;
}
.task-tabs button {
  border: none;
  background: transparent;
  color: var(--text-2);
  font: inherit;
  font-size: 13.5px;
  padding: 10px 16px;
  cursor: pointer;
  font-variant-numeric: tabular-nums;
}
.task-tabs button + button {
  border-left: 1px solid var(--border);
}
.task-tabs button.active {
  background: rgba(13, 148, 136, 0.16);
  color: #0f766e;
  font-weight: 650;
}
.small-empty {
  padding: 26px 0;
}
.torrent-list {
  list-style: none;
  margin: 0;
  padding: 0;
  max-height: 420px;
  overflow-y: auto;
  overscroll-behavior: contain;
  display: flex;
  flex-direction: column;
}
.torrent-row {
  padding: 11px 4px;
  border-bottom: 1px solid var(--border);
}
.torrent-row:last-child {
  border-bottom: none;
}
.torrent-main {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.torrent-name {
  flex: 1;
  min-width: 0;
  font-size: 13.5px;
  font-weight: 600;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.torrent-progress {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-top: 8px;
}
.torrent-bar {
  flex: 1;
  display: block;
}
.torrent-fill {
  display: block;
  height: 100%;
  border-radius: 999px;
  background: #14b8a6;
  transition: width 0.4s ease;
}
.torrent-fill.done {
  background: #a3b18a;
}
.pct {
  flex: none;
  font-size: 12.5px;
  font-variant-numeric: tabular-nums;
  color: var(--text-2);
  min-width: 44px;
  text-align: right;
}
.torrent-meta {
  display: flex;
  gap: 16px;
  flex-wrap: wrap;
  margin-top: 6px;
  font-variant-numeric: tabular-nums;
}
.cap-note {
  margin: 10px 0 0;
}
@media (max-width: 900px) {
  .panels {
    grid-template-columns: 1fr 1fr;
  }
  .chart-panel {
    grid-column: 1 / -1;
  }
}
@media (max-width: 720px) {
  /* 卡头：图标+名称+状态一行，打开/刷新整行均分（原 btn-sm 仅约 28px 高且换行参差） */
  .dl-head {
    gap: 8px;
  }
  .type-tile {
    width: 40px;
    height: 40px;
  }
  .dl-title {
    flex: 1;
  }
  .dl-name {
    font-size: 17px;
  }
  .dl-head .spacer {
    display: none;
  }
  .dl-head .chip {
    font-size: 11.5px;
    padding: 2px 8px;
  }
  .dl-head .btn {
    order: 5;
    flex: 1 1 40%;
    min-height: 44px;
    font-size: 14px;
  }
  .updated {
    display: none;
  }
  .notice-retry {
    min-height: 40px;
    flex: none;
  }
  .section-h {
    margin: 18px 0 10px;
    font-size: 15.5px;
  }
  /* 运行概览 2×2：值字号随屏宽缩放（原 22px 在 360 屏「123.4 MB/s」被省略号截断） */
  .overview {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: min(var(--density-widget-gap), 10px);
  }
  .tile {
    padding: 12px;
    gap: 5px;
  }
  .tile-label {
    font-size: 12.5px;
  }
  .tile-value {
    font-size: clamp(17px, 5.2vw, 20px);
  }
  .panels {
    grid-template-columns: 1fr;
    gap: min(var(--density-widget-gap), 12px);
  }
  .panel {
    padding: 13px 14px;
  }
  .panel-head {
    margin-bottom: 10px;
  }
  .window-select {
    /* 触控 40px；16px 字号防 iOS 聚焦自动缩放（与搜索框一致） */
    min-height: 40px;
    max-width: 62%;
    padding: 6px 10px;
    font-size: 16px;
  }
  /* 趋势图在窄屏降高，图例/累计不再被 150px 高图挤到一屏外 */
  .chart {
    height: 112px;
  }
  .chart-empty {
    min-height: 112px;
  }
  .chart-legend {
    gap: 6px 12px;
    font-size: 12.5px;
  }
  .cumulative {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 12px;
    margin-top: 12px;
  }
  .cum-value {
    font-size: 15px;
    white-space: nowrap;
  }
  .dist-rows {
    gap: 9px;
    font-size: 13px;
  }
  .status-rows > div {
    padding: 7px 0;
    font-size: 13px;
  }
  .task-toolbar {
    gap: 10px;
    /* 玻璃悬浮头下沿在 66px（top10+高56），toolbar 内容
     * 起点 = top+8 padding，与头下沿齐平不被玻璃盖住 */
    top: 58px;
    margin-left: -16px;
    margin-right: -16px;
    padding: 8px 16px;
  }
  .search-field {
    flex: 1 1 100%;
    min-width: 0;
  }
  .search-field input {
    min-height: 44px;
    font-size: 16px;
  }
  .task-tabs {
    width: 100%;
  }
  .task-tabs button {
    flex: 1;
    min-width: 0;
    padding: 11px 4px;
    min-height: 44px;
    font-size: 13px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  /* 种子列表不再内嵌滚动（原 50vh 套在弹窗滚动里是双重滚动陷阱），整弹窗一起滚 */
  .torrent-list {
    max-height: none;
    overflow-y: visible;
  }
  .torrent-row {
    padding: 12px 2px;
  }
  /* 种子名整行两行显示（触屏无 hover 看全名），状态/分类 chip 排到下一行 */
  .torrent-main {
    flex-wrap: wrap;
    gap: 5px 8px;
  }
  .torrent-name {
    flex: 1 1 100%;
    white-space: normal;
    overflow-wrap: anywhere;
    display: -webkit-box;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    line-height: 1.4;
    font-size: 14px;
  }
  .torrent-meta {
    gap: 4px 12px;
    font-size: 12.5px;
  }
}
</style>
