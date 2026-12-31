<script setup lang="ts">
// 首页「服务」玻璃卡区：HA / Emby 状态四格；qBittorrent / Transmission 下载器卡
// （2×2 指标格 + 速度 sparkline，点击打开详情弹窗，↗ 打开 WebUI）。
// 轮询：有下载器卡时 3s（速率实时显示，后端下载器缓存 2s），否则 30s；页签隐藏跳过。
import { computed, onActivated, onDeactivated, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  formatBytes,
  formatSpeed,
  isDownloaderType,
  serviceApi,
  type ServiceStatusCard,
  type ServiceType,
} from '../service-api'
import { ApiError, peekSnapshot } from '../api'
import { borrowCardAddresses } from '../utils'
import { pickUrl } from '../composables/useNetwork'
import type { Card } from '../types'
import DownloaderDetailModal from './DownloaderDetailModal.vue'

/* SWR 快照首绘：上次服务状态同步画出（服务区高度即定型，不再等接口
 * 回来整块出现把下方 Docker 卡片顶下去），load() 后台覆盖。 */
const snapStatus = peekSnapshot<{ cards: ServiceStatusCard[] }>('/api/services/status')
const cards = ref<ServiceStatusCard[]>(snapStatus?.cards ?? [])
const statusLoaded = ref(!!snapStatus)
/* A4：刷新失败保留快照卡片 + stale 标识；无快照首载失败显示错误+重试，
 * 不整区消失冒充「没有服务集成」 */
const loadError = ref('')
const props = defineProps<{ navCards?: Card[] }>()
const emit = defineEmits<{ 'update:hasServices': [value: boolean] }>()
watch(() => cards.value.length > 0, (v) => emit('update:hasServices', v), { immediate: true })

/* 服务区折叠（与分组折叠同款：标题按钮 + chevron + grid 行高动画）；
   状态存 localStorage，默认展开。折叠时暂停轮询，展开立即刷新一次。 */
const COLLAPSE_KEY = 'leopanel-service-collapsed'
const collapsed = ref(false)
try {
  collapsed.value = localStorage.getItem(COLLAPSE_KEY) === '1'
} catch {
  /* localStorage 不可用时按默认展开 */
}
function toggleCollapsed() {
  collapsed.value = !collapsed.value
  try {
    localStorage.setItem(COLLAPSE_KEY, collapsed.value ? '1' : '0')
  } catch {
    /* 忽略持久化失败，本次会话内状态仍生效 */
  }
  if (!collapsed.value && !document.hidden) void load()
}

let timer: number | undefined
let disposed = false
let loadInFlight = false

/** 下载器速度采样（按集成 id 累积，保留最近 40 次轮询，供卡片 sparkline） */
interface SpeedSample {
  dl: number
  up: number
}
const samples = ref<Record<number, SpeedSample[]>>({})
const MAX_SAMPLES = 40

const detailCard = ref<ServiceStatusCard | null>(null)

/* HA 用电趋势 / Emby 最近入库（extra 扩展字段，本地类型） */
interface EnergyPoint { t: string; v: number }
interface DayEnergy { date: string; kwh: number | null; today?: boolean }
interface EnergyData {
  configured: boolean
  powerEntityId?: string
  energyEntityId?: string
  powerW: number | null
  todayKwh: number | null
  todayEstimated: boolean
  series24h: EnergyPoint[]
  series7d: EnergyPoint[]
  daily?: DayEnergy[]
  energyKind?: string
  error?: string
}
interface LatestItem {
  id: string
  title: string
  type: string
  year?: number
  dateCreated: string
  hasPoster: boolean
}
type CardExtra = NonNullable<ServiceStatusCard['extra']> & {
  energy?: EnergyData
  latest?: LatestItem[]
  latestError?: string
}
function extraOf(card: ServiceStatusCard): CardExtra {
  return (card.extra ?? {}) as CardExtra
}

const energyRange = ref<Record<number, '24h' | '7d'>>({})
function rangeOf(card: ServiceStatusCard): '24h' | '7d' {
  return energyRange.value[card.id] ?? '24h'
}
function setRange(card: ServiceStatusCard, range: '24h' | '7d') {
  energyRange.value = { ...energyRange.value, [card.id]: range }
}
function energySeries(card: ServiceStatusCard): EnergyPoint[] {
  const e = extraOf(card).energy
  if (!e) return []
  return rangeOf(card) === '24h' ? e.series24h ?? [] : e.series7d ?? []
}
function formatPower(w: number | null | undefined): string {
  if (w === null || w === undefined || !Number.isFinite(w)) return '—'
  return w >= 1000 ? `${(w / 1000).toFixed(2)} kW` : `${Math.round(w)} W`
}
/** 大格子用：数值与单位分开排版（单位小一号），无数据时只有 — */
interface ValueParts { value: string; unit: string }
function powerParts(w: number | null | undefined): ValueParts {
  if (w === null || w === undefined || !Number.isFinite(w)) return { value: '—', unit: '' }
  return w >= 1000
    ? { value: (w / 1000).toFixed(2), unit: 'kW' }
    : { value: String(Math.round(w)), unit: 'W' }
}
function kwhParts(kwh: number | null | undefined): ValueParts {
  if (kwh === null || kwh === undefined || !Number.isFinite(kwh)) return { value: '—', unit: '' }
  // 三位数以上少留一位小数，紧凑档窄格子里也不挤
  return { value: kwh >= 100 ? kwh.toFixed(1) : kwh.toFixed(2), unit: 'kWh' }
}
/** 用电折线点（viewBox 300×64，面积填充另算） */
function energyLine(card: ServiceStatusCard): string {
  const list = energySeries(card)
  if (list.length < 2) return ''
  const max = Math.max(...list.map((pt) => pt.v), 1) * 1.15
  return list
    .map((pt, i) => {
      const x = (i / (list.length - 1)) * 300
      const y = 60 - (pt.v / max) * 54
      return `${x.toFixed(1)},${y.toFixed(1)}`
    })
    .join(' ')
}
function energyArea(card: ServiceStatusCard): string {
  const line = energyLine(card)
  return line ? `0,64 ${line} 300,64` : ''
}
function energyPeak(card: ServiceStatusCard): string {
  const list = energySeries(card)
  if (!list.length) return ''
  return formatPower(Math.max(...list.map((pt) => pt.v)))
}
/** 峰值点坐标（viewBox 300×64，与 energyLine 同一缩放），图上打点标注 */
function energyPeakPoint(card: ServiceStatusCard): { x: number; y: number } | null {
  const list = energySeries(card)
  if (list.length < 2) return null
  const max = Math.max(...list.map((pt) => pt.v), 1) * 1.15
  let idx = 0
  list.forEach((pt, i) => {
    if (pt.v > list[idx].v) idx = i
  })
  return {
    x: (idx / (list.length - 1)) * 300,
    y: 60 - (list[idx].v / max) * 54,
  }
}
/** 趋势图横轴两端标签：24h 显示时刻，7d 显示日期，右端固定「现在」 */
function energyAxisStart(card: ServiceStatusCard): string {
  const list = energySeries(card)
  if (!list.length) return ''
  const d = new Date(list[0].t)
  if (!Number.isFinite(d.getTime())) return ''
  if (rangeOf(card) === '7d') return `${d.getMonth() + 1}/${d.getDate()}`
  return `${String(d.getHours()).padStart(2, '0')}:00`
}

/* 每日电量模式：无功率传感器（或功率不可用）时，只用电量实体按日展示 */
const dailyRange = ref<Record<number, 7 | 30>>({})
function dailyDaysOf(card: ServiceStatusCard): 7 | 30 {
  return dailyRange.value[card.id] ?? 7
}
function setDailyDays(card: ServiceStatusCard, days: 7 | 30) {
  dailyRange.value = { ...dailyRange.value, [card.id]: days }
}
function dailyMode(card: ServiceStatusCard): boolean {
  const e = extraOf(card).energy
  return !!e?.daily?.length && (e.powerW === null || e.powerW === undefined)
}
function dailyBars(card: ServiceStatusCard): DayEnergy[] {
  const daily = extraOf(card).energy?.daily ?? []
  return daily.slice(-dailyDaysOf(card))
}
function dailyMax(card: ServiceStatusCard): number {
  return Math.max(...dailyBars(card).map((d) => d.kwh ?? 0), 0.01)
}
function barHeightPct(card: ServiceStatusCard, d: DayEnergy): number {
  if (d.kwh === null) return 0
  return Math.max(3, (d.kwh / dailyMax(card)) * 100)
}
function yesterdayKwh(card: ServiceStatusCard): number | null {
  const daily = extraOf(card).energy?.daily ?? []
  return daily.length >= 2 ? daily[daily.length - 2].kwh : null
}
function formatKwh(kwh: number | null | undefined): string {
  if (kwh === null || kwh === undefined || !Number.isFinite(kwh)) return '—'
  return kwh >= 100 ? kwh.toFixed(1) : kwh.toFixed(2)
}
/** 柱下日期标签：7 天显示「周X」，30 天只标 1/5/10… 日与今天 */
function barLabel(card: ServiceStatusCard, d: DayEnergy, i: number): string {
  const date = new Date(`${d.date}T00:00:00`)
  if (Number.isNaN(date.getTime())) return ''
  if (dailyDaysOf(card) === 7) {
    return d.today ? '今天' : `周${'日一二三四五六'[date.getDay()]}`
  }
  if (d.today) return '今天'
  return date.getDate() === 1 || date.getDate() % 5 === 0 ? `${date.getDate()}` : ''
}
/* 柱悬停/点按提示：7 天与 30 天都显示日期+数值（原生 title 太慢且触屏没有） */
const activeBar = ref<Record<number, string>>({})
function setActiveBar(card: ServiceStatusCard, date: string | null) {
  activeBar.value = { ...activeBar.value, [card.id]: date ?? '' }
}
function toggleActiveBar(card: ServiceStatusCard, date: string) {
  setActiveBar(card, activeBar.value[card.id] === date ? null : date)
}
/* 触屏点按柱子只看数值不跳转：hover 激活只认鼠标指针，focus 激活只认键盘
   （:focus-visible），否则点按的 mouseenter/focus 先激活、click 再 toggle 关掉，
   提示一闪而过。点按靠 click toggle，再点同一根或点柱子以外任意处关闭。 */
function onBarPointerEnter(e: PointerEvent, card: ServiceStatusCard, date: string) {
  if (e.pointerType === 'mouse') setActiveBar(card, date)
}
function onBarPointerLeave(e: PointerEvent, card: ServiceStatusCard) {
  if (e.pointerType === 'mouse') setActiveBar(card, null)
}
function onBarFocus(e: FocusEvent, card: ServiceStatusCard, date: string) {
  if ((e.target as HTMLElement).matches(':focus-visible')) setActiveBar(card, date)
}
function onDocPointerDown(e: PointerEvent) {
  if (!(e.target as Element).closest?.('.daily-col')) activeBar.value = {}
}
function barTitle(d: DayEnergy): string {
  return d.kwh === null ? `${d.date} 无数据` : `${d.date} 用电 ${formatKwh(d.kwh)} kWh`
}
/** 底部汇总：所选窗口内有数据天数的合计与日均 */
function dailySummary(card: ServiceStatusCard): string {
  const vals = dailyBars(card).map((d) => d.kwh).filter((v): v is number => v !== null)
  if (!vals.length) return ''
  const total = vals.reduce((a, b) => a + b, 0)
  return `近 ${dailyDaysOf(card)} 天合计 ${formatKwh(total)} kWh · 日均 ${formatKwh(total / vals.length)} kWh`
}

/**
 * 服务卡片跳转地址：跟随内/外/自动（含自动 Tailscale 优先），与导航
 * 卡片同一 pickUrl。服务显式填的外网/自定义优先；没填时借同 host:port
 * 导航卡片的外网/自定义（如 DockerAPP 里的 qB 卡已维护的地址）。
 */
function serviceUrl(card: ServiceStatusCard): string {
  const explicit = card.openOtherUrls?.length
    ? card.openOtherUrls
    : [card.openUrlWan, card.openUrlCustom].filter(Boolean)
  const borrowed = explicit.length
    ? { others: [] as string[] }
    : borrowCardAddresses(card.openUrl || '', props.navCards ?? [])
  return pickUrl({
    lan: card.openUrl,
    others: explicit.length ? explicit : borrowed.others,
  })
}

function posterUrl(card: ServiceStatusCard, item: LatestItem): string {
  return `/api/services/${card.id}/emby/poster/${encodeURIComponent(item.id)}`
}
function openLatest(card: ServiceStatusCard, item: LatestItem) {
  const base = serviceUrl(card)
  if (!base) return
  window.open(
    `${base.replace(/\/$/, '')}/web/index.html#!/item?id=${encodeURIComponent(item.id)}`,
    '_blank',
    'noopener',
  )
}
function addedLabel(iso: string): string {
  const t = Date.parse(iso)
  if (!Number.isFinite(t)) return ''
  const days = Math.floor((Date.now() - t) / 86400000)
  if (days <= 0) return '今天入库'
  if (days === 1) return '昨天入库'
  if (days < 30) return `${days} 天前入库`
  const d = new Date(t)
  return `${d.getMonth() + 1}/${d.getDate()} 入库`
}
const TYPE_LABEL: Record<string, string> = { Movie: '电影', Series: '剧集', Episode: '单集' }

const hasDownloader = computed(() => cards.value.some((c) => isDownloaderType(c.type)))

async function load() {
  if (disposed || loadInFlight) return
  loadInFlight = true
  try {
    const next = await serviceApi.serviceStatus()
    if (disposed) return
    cards.value = next
    statusLoaded.value = true
    loadError.value = ''
    const acc = { ...samples.value }
    for (const card of next) {
      const dl = card.extra?.downloader
      if (isDownloaderType(card.type) && dl) {
        acc[card.id] = [
          ...(acc[card.id] ?? []),
          { dl: dl.dlSpeed || 0, up: dl.upSpeed || 0 },
        ].slice(-MAX_SAMPLES)
      }
    }
    samples.value = acc
  } catch (e) {
    // 401 已统一跳登录，停轮询防静默重试；其他失败保留上次数据并标 stale
    if (e instanceof ApiError && e.status === 401) stopPolling()
    else loadError.value = e instanceof Error ? e.message : String(e)
  } finally {
    loadInFlight = false
    statusLoaded.value = true
  }
}

function stopPolling() {
  disposed = true
  if (timer) window.clearTimeout(timer)
  timer = undefined
}

function schedule() {
  if (disposed) return
  // onMounted 与 onActivated 都会调 schedule：先清旧链，
  // 否则双链轮询且切走时清不掉孤儿链
  if (timer) window.clearTimeout(timer)
  timer = window.setTimeout(async () => {
    if (disposed) return
    if (!document.hidden && !collapsed.value) await load()
    if (!disposed) schedule()
  }, hasDownloader.value ? 3 * 1000 : 30 * 1000)
}

function onVisibility() {
  if (!disposed && !document.hidden && !collapsed.value) void load()
}

onMounted(async () => {
  document.addEventListener('visibilitychange', onVisibility)
  document.addEventListener('pointerdown', onDocPointerDown)
  await load() // 先拉一次再定轮询间隔（有下载器卡 3s / 否则 30s）
  if (!disposed) schedule()
})
onDeactivated(() => { if (timer) window.clearTimeout(timer); timer = undefined })
onActivated(() => { if (!disposed && !collapsed.value) { void load(); schedule() } })
onUnmounted(() => {
  stopPolling()
  document.removeEventListener('visibilitychange', onVisibility)
  document.removeEventListener('pointerdown', onDocPointerDown)
})

const TYPE_META: Record<ServiceType, { label: string; gradient: string }> = {
  ha: { label: 'Home Assistant', gradient: 'linear-gradient(135deg, #03a9f4, #0277bd)' },
  qb: { label: 'qBittorrent', gradient: 'linear-gradient(135deg, #3b82c4, #1d4e89)' },
  transmission: { label: 'Transmission', gradient: 'linear-gradient(135deg, #334155, #0f172a)' },
  emby: { label: 'Emby', gradient: 'linear-gradient(135deg, #52b54b, #2e7d32)' },
}

function isClickable(card: ServiceStatusCard): boolean {
  return isDownloaderType(card.type) || !!serviceUrl(card)
}

function openCard(card: ServiceStatusCard) {
  if (isDownloaderType(card.type)) {
    detailCard.value = card
    return
  }
  openWebUi(card)
}

function openWebUi(card: ServiceStatusCard) {
  const url = serviceUrl(card)
  if (url) window.open(url, '_blank', 'noopener')
}

/** progress 可能是 0–1 或 0–100，归一化到 0–100 的百分比宽度 */
function progressPct(progress: number): number {
  if (!Number.isFinite(progress)) return 0
  const pct = progress > 1 ? progress : progress * 100
  return Math.min(100, Math.max(0, pct))
}

/** sparkline 折线点（viewBox 300×56）；不足 2 个采样返回空串，模板画虚线基线 */
function sparkPoints(id: number, key: 'dl' | 'up'): string {
  const list = samples.value[id] ?? []
  if (list.length < 2) return ''
  let max = 0
  for (const s of list) max = Math.max(max, s.dl, s.up)
  const scale = max > 0 ? max * 1.15 : 1
  const w = 300
  const h = 56
  const pad = 4
  return list
    .map((s, i) => {
      const x = (i / (list.length - 1)) * w
      const y = h - pad - (s[key] / scale) * (h - pad * 2)
      return `${x.toFixed(1)},${y.toFixed(1)}`
    })
    .join(' ')
}
</script>

<template>
  <section v-if="!statusLoaded && !cards.length" class="service-section" aria-hidden="true">
    <header class="service-head"><span class="service-title text-panel"><h2>服务</h2></span></header>
    <div class="service-grid">
      <div v-for="n in 4" :key="n" class="service-card glass skeleton-card" />
    </div>
  </section>
  <section v-else-if="loadError && !cards.length" class="service-section">
    <header class="service-head">
      <span class="service-title text-panel"><h2>服务</h2></span>
    </header>
    <div class="empty-state load-failed">
      服务状态加载失败：{{ loadError }}
      <div style="margin-top: 12px"><button class="btn" @click="load">重试</button></div>
    </div>
  </section>
  <section v-else-if="cards.length" class="service-section" :class="{ collapsed }">
    <header class="service-head">
      <button
        class="service-title text-panel"
        :aria-expanded="!collapsed"
        :aria-label="`服务（${collapsed ? '展开服务' : '折叠服务'}）`"
        :title="collapsed ? '展开服务' : '折叠服务'"
        aria-controls="service-body"
        @click="toggleCollapsed"
      >
        <h2>服务</h2>
        <span class="chevron" aria-hidden="true">{{ collapsed ? '▸' : '▾' }}</span>
      </button>
    </header>
    <p v-if="loadError" class="stale-banner">
      <span>服务状态刷新失败（{{ loadError }}），下方为上次数据，可能已过期。</span>
      <button class="btn btn-sm" @click="load">重试</button>
    </p>
    <div id="service-body" class="service-body" :aria-hidden="collapsed || undefined">
      <div class="service-body-inner" :inert="collapsed || undefined">
    <div class="service-grid">
      <article
        v-for="card in cards"
        :key="`${card.id}-${card.extra?.chunk ?? 0}`"
        class="service-card glass dyn-status-host"
        :class="[{ offline: !card.online, clickable: isClickable(card) }, `type-${card.type}`]"
        :tabindex="isClickable(card) ? 0 : undefined"
        :title="isDownloaderType(card.type) ? `查看 ${card.name} 下载器详情` : undefined"
        :aria-label="card.name"
        @click="openCard(card)"
        @keydown.enter="openCard(card)"
      >
        <header class="card-head">
          <span
            class="type-tile"
            :style="{ background: TYPE_META[card.type]?.gradient }"
            aria-hidden="true"
          >
            <!-- HA：房子；qB：下载箭头；Transmission：上下传输箭头；Emby：播放三角 -->
            <svg v-if="card.type === 'ha'" viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M3 11.5 12 4l9 7.5" />
              <path d="M5.5 9.5V20h13V9.5" />
            </svg>
            <svg v-else-if="card.type === 'qb'" viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M12 4v11" />
              <path d="m6.5 10.5 5.5 5.5 5.5-5.5" />
              <path d="M4.5 20h15" />
            </svg>
            <svg v-else-if="card.type === 'transmission'" viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M8 20V7" />
              <path d="m4.5 10.5 3.5-3.5 3.5 3.5" />
              <path d="M16 4v13" />
              <path d="m12.5 13.5 3.5 3.5 3.5-3.5" />
            </svg>
            <svg v-else viewBox="0 0 24 24" width="20" height="20" fill="#fff">
              <path d="M8 5.5v13l11-6.5z" />
            </svg>
          </span>
          <div class="card-title">
            <span class="card-name">{{ card.name }}</span>
            <span class="card-type faint">
              {{
                isDownloaderType(card.type)
                  ? '下载器监控'
                  : (TYPE_META[card.type]?.label ?? card.type)
              }}
            </span>
          </div>
          <template v-if="isDownloaderType(card.type)">
            <span class="conn-state" :class="{ on: card.online }">
              <span class="conn-dot" />
              {{ card.online ? '已连接' : '离线' }}
            </span>
            <button
              v-if="serviceUrl(card)"
              class="icon-btn open-btn dyn-btn"
              style="--dyn-w: 5.6em"
              aria-label="打开 WebUI"
              @click.stop="openWebUi(card)"
              @keydown.enter.stop="openWebUi(card)"
            >
              <span aria-hidden="true">↗</span><span class="dyn-label" aria-hidden="true">打开 WebUI</span>
            </button>
          </template>
          <span v-else-if="!card.online" class="chip red">离线</span>
          <span v-else class="online-dot dyn-status" data-status="在线" role="img" aria-label="在线" />
        </header>

        <!-- 下载器卡：2×2 指标格 + 速度 sparkline -->
        <template v-if="isDownloaderType(card.type) && card.extra?.downloader">
          <div class="dl-tiles">
            <div class="dl-tile">
              <span class="dl-tile-label">下载速度</span>
              <span class="dl-tile-value">{{ formatSpeed(card.extra.downloader.dlSpeed) }}</span>
            </div>
            <div class="dl-tile">
              <span class="dl-tile-label">上传速度</span>
              <span class="dl-tile-value">{{ formatSpeed(card.extra.downloader.upSpeed) }}</span>
            </div>
            <div class="dl-tile">
              <span class="dl-tile-label">活动种子</span>
              <span class="dl-tile-value">{{ card.extra.downloader.activeTorrents }}</span>
            </div>
            <div class="dl-tile">
              <span class="dl-tile-label">可用空间</span>
              <span class="dl-tile-value">
                {{ formatBytes(card.extra.downloader.freeSpaceBytes) }}
              </span>
            </div>
          </div>
          <div
            class="spark-wrap"
            :data-float-tip="`下载 ${formatSpeed(card.extra.downloader.dlSpeed)} · 上传 ${formatSpeed(card.extra.downloader.upSpeed)}`"
          >
            <svg
              class="spark"
              viewBox="0 0 300 56"
              preserveAspectRatio="none"
              role="img"
              aria-label="下载与上传速度趋势"
            >
              <line x1="0" y1="28" x2="300" y2="28" class="spark-baseline" />
              <polyline v-if="sparkPoints(card.id, 'dl')" :points="sparkPoints(card.id, 'dl')" class="spark-dl" />
              <polyline v-if="sparkPoints(card.id, 'up')" :points="sparkPoints(card.id, 'up')" class="spark-up" />
            </svg>
          </div>
        </template>

        <template v-else>
          <div v-if="card.stats?.length" class="stats">
            <div v-for="(stat, i) in card.stats" :key="i" class="stat">
              <span class="stat-value" :data-float-tip="String(stat.value)">{{ stat.value }}</span>
              <span class="stat-label" :data-float-tip="stat.label">{{ stat.label }}</span>
            </div>
          </div>
          <p
            v-else-if="!extraOf(card).energy && !extraOf(card).latest?.length"
            class="no-stats faint small"
          >
            {{ card.online ? '暂无数据' : '服务不可达' }}
          </p>

          <!-- HA 用电趋势：当前功率 / 今日用电 / 24h·7d 折线。
               不整块 stop：点图以外（标题/数值格/汇总）照常跳转 HA，
               只有柱状图区与范围切换按钮拦截点击 -->
          <div v-if="card.type === 'ha' && extraOf(card).energy" class="energy">
            <div class="energy-head">
              <span class="energy-title">{{ dailyMode(card) ? '每日电量' : '用电趋势' }}</span>
              <div
                v-if="dailyMode(card)"
                class="segmented energy-range"
                role="group"
                aria-label="每日电量范围"
              >
                <button :class="{ active: dailyDaysOf(card) === 7 }" @click.stop="setDailyDays(card, 7)" @keydown.enter.stop>7天</button>
                <button :class="{ active: dailyDaysOf(card) === 30 }" @click.stop="setDailyDays(card, 30)" @keydown.enter.stop>30天</button>
              </div>
              <div v-else class="segmented energy-range" role="group" aria-label="用电趋势范围">
                <button :class="{ active: rangeOf(card) === '24h' }" @click.stop="setRange(card, '24h')" @keydown.enter.stop>24h</button>
                <button :class="{ active: rangeOf(card) === '7d' }" @click.stop="setRange(card, '7d')" @keydown.enter.stop>7d</button>
              </div>
            </div>
            <!-- 两个用电量并排大格子（与下载器指标格同一语言），数值单位完整不折行 -->
            <div class="energy-tiles">
              <div v-if="dailyMode(card)" class="energy-tile">
                <span class="energy-tile-label">昨日用电</span>
                <span class="energy-tile-value">
                  {{ kwhParts(yesterdayKwh(card)).value
                  }}<span v-if="kwhParts(yesterdayKwh(card)).unit" class="energy-unit">
                    {{ kwhParts(yesterdayKwh(card)).unit }}</span
                  >
                </span>
              </div>
              <div v-else class="energy-tile">
                <span class="energy-tile-label">当前功率</span>
                <span class="energy-tile-value">
                  {{ powerParts(extraOf(card).energy?.powerW).value
                  }}<span v-if="powerParts(extraOf(card).energy?.powerW).unit" class="energy-unit">
                    {{ powerParts(extraOf(card).energy?.powerW).unit }}</span
                  >
                </span>
              </div>
              <div class="energy-tile">
                <span class="energy-tile-label">
                  今日用电<span
                    v-if="extraOf(card).energy?.todayEstimated"
                    class="energy-est"
                    data-float-tip="无电量实体，按功率历史积分估算"
                    >估算</span
                  >
                </span>
                <span class="energy-tile-value">
                  {{ kwhParts(extraOf(card).energy?.todayKwh).value
                  }}<span v-if="kwhParts(extraOf(card).energy?.todayKwh).unit" class="energy-unit">
                    {{ kwhParts(extraOf(card).energy?.todayKwh).unit }}</span
                  >
                </span>
              </div>
            </div>
            <div v-if="dailyMode(card)" class="energy-chart-wrap daily-wrap">
              <!-- 柱状图区拦截点击：点柱看数值、点柱间空隙关提示，都不跳转 -->
              <div
                class="daily-bars"
                role="img"
                :aria-label="`近 ${dailyDaysOf(card)} 天每日电量，${dailySummary(card)}`"
                @click.stop="setActiveBar(card, null)"
              >
                <div
                  v-for="(d, i) in dailyBars(card)"
                  :key="d.date"
                  class="daily-col"
                  :class="{ active: activeBar[card.id] === d.date }"
                  tabindex="0"
                  role="button"
                  :aria-label="barTitle(d)"
                  :data-float-tip="barTitle(d)"
                  @pointerenter="onBarPointerEnter($event, card, d.date)"
                  @pointerleave="onBarPointerLeave($event, card)"
                  @focus="onBarFocus($event, card, d.date)"
                  @blur="setActiveBar(card, null)"
                  @click.stop="toggleActiveBar(card, d.date)"
                  @keydown.enter.stop.prevent="toggleActiveBar(card, d.date)"
                  @keydown.space.stop.prevent="toggleActiveBar(card, d.date)"
                >
                  <span
                    v-if="activeBar[card.id] === d.date"
                    class="daily-tip"
                    :class="{ 'tip-left': i < 2, 'tip-right': i >= dailyBars(card).length - 2 }"
                  >
                    {{ barTitle(d) }}
                  </span>
                  <span v-if="dailyDaysOf(card) === 7" class="daily-value">
                    {{ d.kwh === null ? '—' : formatKwh(d.kwh) }}
                  </span>
                  <span class="daily-track">
                    <span
                      class="daily-bar"
                      :class="{ today: d.today, empty: d.kwh === null }"
                      :style="{ height: `${barHeightPct(card, d)}%` }"
                    />
                  </span>
                  <span class="daily-label" :class="{ today: d.today }">
                    {{ barLabel(card, d, i) }}
                  </span>
                </div>
              </div>
              <div v-if="dailySummary(card)" class="energy-axis faint daily-summary">
                <span>{{ dailySummary(card) }}</span>
              </div>
            </div>
            <div v-else-if="energyLine(card)" class="energy-chart-wrap">
              <svg
                class="energy-chart"
                viewBox="0 0 300 64"
                preserveAspectRatio="none"
                role="img"
                :aria-label="`近 ${rangeOf(card)} 用电功率趋势，峰值 ${energyPeak(card)}`"
              >
                <defs>
                  <linearGradient :id="`energy-fill-${card.id}`" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0" stop-color="#03a9f4" stop-opacity="0.32" />
                    <stop offset="1" stop-color="#03a9f4" stop-opacity="0.02" />
                  </linearGradient>
                </defs>
                <line x1="0" y1="21" x2="300" y2="21" class="energy-grid" />
                <line x1="0" y1="42" x2="300" y2="42" class="energy-grid" />
                <polygon :points="energyArea(card)" :fill="`url(#energy-fill-${card.id})`" />
                <polyline :points="energyLine(card)" class="energy-line" />
                <circle
                  v-if="energyPeakPoint(card)"
                  :cx="energyPeakPoint(card)?.x"
                  :cy="energyPeakPoint(card)?.y"
                  r="3.2"
                  class="energy-peak-dot"
                />
              </svg>
              <div class="energy-axis faint">
                <span>{{ energyAxisStart(card) }}</span>
                <span v-if="energyPeak(card)" class="energy-axis-peak">
                  {{ rangeOf(card) }} 峰值 {{ energyPeak(card) }}
                </span>
                <span>现在</span>
              </div>
            </div>
            <p v-else class="faint small energy-note">
              {{
                extraOf(card).energy?.error ||
                (extraOf(card).energy?.energyEntityId
                  ? '暂无每日电量数据（HA recorder 可能未记录电量实体）'
                  : extraOf(card).energy?.powerEntityId
                    ? '暂无历史数据（HA recorder 可能未记录功率实体）'
                    : '在设置里填电量实体后按日显示用电量')
              }}
            </p>
          </div>

          <!-- Emby 最近入库：海报条，点击打开条目 -->
          <div v-if="card.type === 'emby' && extraOf(card).latest?.length" class="latest" @click.stop>
            <div class="energy-head"><span class="energy-title">最近入库</span></div>
            <div class="latest-strip">
              <button
                v-for="item in extraOf(card).latest"
                :key="item.id"
                class="latest-card"
                :data-float-tip="`${item.title} · ${addedLabel(item.dateCreated)}`"
                @click="openLatest(card, item)"
              >
                <span class="latest-poster">
                  <img v-if="item.hasPoster" :src="posterUrl(card, item)" :alt="item.title" loading="lazy" />
                  <span v-else class="latest-fallback">{{ item.title.slice(0, 1) }}</span>
                </span>
                <span class="latest-title">{{ item.title }}</span>
                <span class="latest-meta faint">
                  {{ TYPE_LABEL[item.type] ?? item.type }}{{ item.year ? ` · ${item.year}` : '' }} · {{ addedLabel(item.dateCreated) }}
                </span>
              </button>
            </div>
          </div>

          <div v-if="card.extra?.nowPlaying?.length" class="now-playing">
            <div
              v-for="(np, i) in card.extra.nowPlaying.slice(0, 5)"
              :key="i"
              class="np-row"
            >
              <span class="np-user">{{ np.user }}</span>
              <span class="np-title" :data-float-tip="np.title">{{ np.title }}</span>
              <span class="np-bar progress">
                <span
                  class="np-fill"
                  :style="{ width: `${progressPct(np.progress)}%` }"
                />
              </span>
            </div>
          </div>
        </template>

        <p v-if="!card.online && card.error" class="card-error" :data-float-tip="card.error">
          {{ card.error }}
        </p>
      </article>
    </div>
      </div>
    </div>

    <DownloaderDetailModal
      v-if="detailCard"
      :id="detailCard.id"
      :name="detailCard.name"
      :type="detailCard.type"
      :open-url="serviceUrl(detailCard)"
      @close="detailCard = null"
    />
  </section>
</template>

<style scoped>
.service-section {
  margin-top: 30px;
}
/* 折叠标题行：与分组折叠同款（标题按钮 + chevron，grid 行高 1fr→0fr 动画） */
.service-head {
  display: flex;
  align-items: center;
  margin-bottom: 14px;
  transition: margin-bottom 0.25s ease;
}
.service-section.collapsed .service-head {
  margin-bottom: 0;
}
.service-title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  border: none;
  background: transparent;
  color: inherit;
  padding: 2px 4px 2px 0;
  min-width: 0;
  cursor: pointer;
}
.service-title h2 {
  margin: 0;
  font-size: 16px;
  font-weight: 650;
  letter-spacing: 0.01em;
}
.service-title .chevron {
  flex: none;
  font-size: 13px;
  color: var(--text-2);
  line-height: 1;
}
.service-title:hover .chevron {
  color: var(--text);
}
.service-body {
  display: grid;
  grid-template-rows: 1fr;
  transition: grid-template-rows 0.25s ease, opacity 0.2s ease;
}
.service-body-inner {
  min-height: 0;
  min-width: 0;
}
.service-section.collapsed .service-body {
  grid-template-rows: 0fr;
  opacity: 0;
}
.service-section.collapsed .service-body-inner {
  overflow: hidden;
}
@media (prefers-reduced-motion: reduce) {
  .service-body,
  .service-head {
    transition: none;
  }
}
.service-grid {
  display: grid;
  /* 卡宽走密度变量（宽松 320 / 标准 288 / 紧凑 256）；
     同行等高按最高卡（Jackie 要求 Emby/下载器/HA 高度一致），
     卡内弹性区（趋势图/海报/sparkline）吃掉差值，不留底部空白 */
  grid-template-columns: repeat(auto-fill, minmax(var(--density-service-min, 288px), 1fr));
  gap: var(--density-widget-gap);
  align-items: stretch;
}
.skeleton-card {
  min-height: 252px;
  opacity: 0.55;
  animation: svc-skeleton-pulse 1.4s ease-in-out infinite;
}
@keyframes svc-skeleton-pulse { 50% { opacity: 0.3; } }
.service-card {
  min-height: 252px;
  display: flex;
  flex-direction: column;
  /* 等高靠网格 align-items:stretch，不用 height:100%（百分比对 auto 行高
     是循环定义，移动端单列时部分内核会把卡片固有高度算小，下半截被盖住） */
  min-width: 0;
  box-sizing: border-box;
  padding: calc(var(--density-card-pad-y) + 2px) calc(var(--density-card-pad-x) + 2px);
  transition: transform 0.15s ease, background 0.15s ease, opacity 0.15s ease;
}
.service-card.clickable {
  cursor: pointer;
}
.service-card.clickable:hover {
  background: var(--surface-hover);
  transform: translateY(-2px);
}
.service-card.offline {
  opacity: 0.62;
  filter: grayscale(0.55);
}
.card-head {
  display: flex;
  align-items: center;
  gap: 11px;
  margin-bottom: 10px;
}
.type-tile {
  flex: none;
  width: 38px;
  height: 38px;
  border-radius: 11px;
  display: flex;
  align-items: center;
  justify-content: center;
}
.card-title {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  line-height: 1.3;
}
.card-name {
  font-weight: 650;
  font-size: 15px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.card-type {
  font-size: 12px;
}
.online-dot {
  position: relative;
  flex: none;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--green);
}
.conn-state {
  flex: none;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  color: var(--text-3);
  white-space: nowrap;
}
.conn-state.on {
  color: var(--green);
}
.conn-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--red);
}
.conn-state.on .conn-dot {
  background: var(--green);
}
.open-btn {
  flex: none;
  font-size: 15px;
  /* 宽度随「打开 WebUI」标签展开生长，借卡片标题弹性空间；移动端下方定回 44px */
  width: auto;
  min-width: 28px;
  padding: 0 6px;
}
.stats {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 8px;
}
.stat {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.stat-value {
  font-size: 17px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  /* 长值（如实体状态带单位）换行完整显示，不再省略号截断 */
  overflow-wrap: anywhere;
  line-height: 1.3;
}
.stat-label {
  font-size: 12px;
  color: var(--text-3);
  overflow-wrap: anywhere;
  line-height: 1.35;
}
.dl-tiles {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}
.dl-tile {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 2px;
  padding: 8px 6px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--chip-bg);
  min-width: 0;
}
.dl-tile-label {
  font-size: 12.5px;
  color: var(--text-2);
  white-space: nowrap;
}
.dl-tile-value {
  font-size: 17px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 100%;
}
.spark-wrap {
  flex: 1;
  display: flex;
  margin-top: 8px;
  padding: 6px 8px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--chip-bg);
}
.spark {
  width: 100%;
  height: auto;
  min-height: 36px;
  flex: 1;
  display: block;
}
.spark-baseline {
  stroke: var(--border-strong);
  stroke-width: 1;
  stroke-dasharray: 5 5;
  vector-effect: non-scaling-stroke;
}
.spark-dl,
.spark-up {
  fill: none;
  stroke-width: 2;
  stroke-linejoin: round;
  stroke-linecap: round;
  vector-effect: non-scaling-stroke;
}
.spark-dl {
  stroke: #14b8a6;
}
.spark-up {
  stroke: #ec4899;
  stroke-dasharray: 6 4;
}
.no-stats {
  margin: 0;
}
.now-playing {
  margin-top: 10px;
  padding-top: 10px;
  border-top: 1px solid var(--border);
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.np-row {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 13px;
  min-width: 0;
}
.np-user {
  flex: none;
  color: var(--text-2);
  max-width: 88px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.np-title {
  flex: 1;
  min-width: 0;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.np-bar {
  flex: none;
  width: 84px;
  display: block;
}
.np-fill {
  display: block;
  height: 100%;
  border-radius: 999px;
  background: #52b54b;
  transition: width 0.4s ease;
}
.type-emby .stats {
  flex: 1;
  align-content: center;
  row-gap: 14px;
}
.type-emby .stat-value {
  font-size: 19px;
}
.energy,
.latest {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-height: 0;
  margin-top: 10px;
  padding-top: 10px;
  border-top: 1px solid var(--border);
}
.type-emby .latest {
  flex: none;
}
.energy-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 8px;
}
.energy-title {
  font-size: 13px;
  font-weight: 650;
  color: var(--text-2);
}
.energy-range button {
  min-height: 28px;
  min-width: 44px;
  padding: 2px 10px;
  font-size: 12px;
}
/* 两个用电量大格子：与下载器指标格同语言，数值+单位永不折行/截断 */
.energy-tiles {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
  margin-bottom: 8px;
}
.energy-tile {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 2px;
  padding: 9px 6px 8px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--chip-bg);
  min-width: 0;
}
.energy-tile-label {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12.5px;
  color: var(--text-2);
  white-space: nowrap;
}
.energy-est {
  font-size: 10.5px;
  line-height: 1.5;
  padding: 0 5px;
  border-radius: 999px;
  background: rgba(217, 119, 6, 0.14);
  color: var(--amber);
}
.energy-tile-value {
  font-size: 21px;
  font-weight: 700;
  line-height: 1.2;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.energy-unit {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--text-2);
  margin-left: 3px;
}
.energy-chart-wrap {
  flex: 1;
  display: flex;
  flex-direction: column;
  padding: 8px 10px 6px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--chip-bg);
}
.energy-chart {
  width: 100%;
  height: auto;
  min-height: 72px;
  flex: 1;
  display: block;
}
.energy-grid {
  stroke: var(--border-strong);
  stroke-width: 1;
  stroke-dasharray: 4 5;
  opacity: 0.55;
  vector-effect: non-scaling-stroke;
}
.energy-peak-dot {
  fill: #03a9f4;
  stroke: var(--surface-solid);
  stroke-width: 1.6;
  vector-effect: non-scaling-stroke;
}
.energy-axis {
  display: flex;
  justify-content: space-between;
  align-items: baseline;
  gap: 8px;
  margin-top: 5px;
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.energy-axis-peak {
  color: var(--text-2);
  font-weight: 600;
}
.energy-line {
  fill: none;
  stroke: #03a9f4;
  stroke-width: 2;
  stroke-linejoin: round;
  stroke-linecap: round;
  vector-effect: non-scaling-stroke;
}
.energy-note {
  margin: 0;
}
/* 每日电量柱状图：7 天带数值，30 天细柱+悬停看数值，今天高亮，缺数为空槽 */
.daily-bars {
  display: flex;
  align-items: stretch;
  gap: 4px;
  flex: 1;
  min-height: 96px;
  margin-top: 14px; /* 给悬停提示留出上浮空间，不被卡片裁掉 */
}
.daily-col {
  flex: 1 1 0;
  min-width: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 3px;
  position: relative;
  cursor: pointer;
  outline: none;
  touch-action: manipulation; /* 点按即响应，不等双击缩放判定 */
  -webkit-tap-highlight-color: transparent;
  user-select: none;
  -webkit-user-select: none;
}
.daily-col.active .daily-bar {
  background: #03a9f4;
}
/* 桌面悬停走 FloatingTip 全局浮层（不局限卡内）；卡内提示仅触屏点按时保留 */
@media (hover: hover) and (min-width: 721px) {
  .daily-tip {
    display: none;
  }
}
.daily-tip {
  position: absolute;
  bottom: calc(100% + 6px);
  left: 50%;
  transform: translateX(-50%);
  z-index: 5;
  padding: 5px 9px;
  border-radius: 8px;
  background: var(--surface-solid);
  border: 1px solid var(--border);
  box-shadow: var(--shadow);
  color: var(--text);
  font-size: 12px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  pointer-events: none;
}
.daily-tip.tip-left {
  left: 0;
  transform: none;
}
.daily-tip.tip-right {
  left: auto;
  right: 0;
  transform: none;
}
.daily-value {
  font-size: 11px;
  font-weight: 600;
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.daily-track {
  flex: 1;
  width: 100%;
  max-width: 34px;
  display: flex;
  align-items: flex-end;
  border-bottom: 1px solid var(--border-strong);
}
.daily-bar {
  display: block;
  width: 100%;
  min-height: 0;
  border-radius: 4px 4px 0 0;
  background: rgba(3, 169, 244, 0.45);
}
.daily-bar.today {
  background: #03a9f4;
}
.daily-bar.empty {
  height: 3px !important;
  background: repeating-linear-gradient(
    45deg,
    var(--border-strong) 0 3px,
    transparent 3px 6px
  );
  opacity: 0.6;
}
.daily-label {
  font-size: 11px;
  color: var(--text-3, var(--text-2));
  white-space: nowrap;
  min-height: 14px;
}
.daily-label.today {
  color: #03a9f4;
  font-weight: 700;
}
.daily-summary {
  justify-content: center;
}
@media (max-width: 760px) {
.daily-bars {
    min-height: 104px;
  }
  .daily-value {
    font-size: 10.5px;
  }
}
.latest-strip {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  overflow-x: auto;
  padding-bottom: 4px;
}
.latest-card {
  flex: none;
  width: 72px;
  display: flex;
  flex-direction: column;
  gap: 3px;
  padding: 0;
  border: none;
  background: transparent;
  color: inherit;
  text-align: left;
  cursor: pointer;
}
.latest-poster {
  display: block;
  /* 海报固定 2:3 不再被等高拉长；多余高度由上方四格区弹性吃掉（见 .type-emby .stats） */
  aspect-ratio: 2 / 3;
  width: 100%;
  border-radius: 8px;
  overflow: hidden;
  background: var(--chip-bg);
  border: 1px solid var(--border);
}
.latest-poster img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}
.latest-fallback {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 100%;
  font-size: 20px;
  font-weight: 700;
  color: var(--text-3);
}
.latest-title {
  font-size: 12px;
  line-height: 1.35;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.latest-meta {
  font-size: 11px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.card-error {
  margin: 12px 0 0;
  color: var(--red);
  font-size: 12.5px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
@media (hover: none) {
  .service-card.clickable:hover {
    transform: none;
  }
}
@media (max-width: 720px) {
  .service-section {
    /* 纵向节奏跟密度档走，手机上封顶免得宽松档留白过大 */
    margin-top: clamp(20px, var(--density-group-gap), 28px);
  }
  .service-head {
    margin-bottom: 12px;
  }
  .service-title {
    min-height: 44px;
    padding-right: 8px;
  }
  .service-title h2 {
    font-size: 15.5px;
  }
  .service-grid {
    /* minmax(0,1fr) 防卡内 nowrap 内容把轨道撑过容器被 overflow-x:clip 裁掉右半截 */
    grid-template-columns: minmax(0, 1fr);
    gap: var(--density-widget-gap);
    align-items: start;
  }
  .service-card { min-height: 216px; }
  .skeleton-card { min-height: 216px; }
  .service-card {
    /* 手机单列不需要等高：关掉桌面等高弹性结构，卡片按内容自然高度，
       避免 flex:1/min-height:0 子区在移动内核里固有高度算小、只显示一半 */
    height: auto;
    min-width: 0;
    /* 内边距跟密度档走（紧凑 11/13、标准 15/17、宽松封顶 16/18）；
       --svc-pad-x 供海报条出血到卡片边缘时对齐 */
    --svc-pad-x: min(calc(var(--density-card-pad-x) + 2px), 18px);
    padding: min(calc(var(--density-card-pad-y) + 2px), 16px) var(--svc-pad-x);
  }
  /* 等高弹性区全部定高/自然高：HA 电量、Emby 四格与海报、下载器 sparkline */
  .energy,
  .latest,
  .type-emby .stats,
  .spark-wrap,
  .energy-chart-wrap {
    flex: none;
    min-height: 0;
  }
  .type-emby .stats {
    align-content: start;
  }
  .spark {
    flex: none;
    height: 48px;
  }
  .energy-chart {
    flex: none;
    height: 88px;
  }
  .daily-bars {
    flex: none;
    height: 118px;
  }
  .card-head {
    gap: 9px;
    margin-bottom: 12px;
  }
  .type-tile {
    width: 36px;
    height: 36px;
    border-radius: 10px;
  }
  .card-name {
    font-size: clamp(14px, calc(var(--density-font-size) - 0.5px), 15px);
  }
  .conn-state {
    gap: 5px;
    font-size: 12px;
  }
  .open-btn {
    /* 触控目标 44px，负边距吃掉卡片内边距，不挤标题也不撑高卡头 */
    width: 44px;
    height: 44px;
    margin: -6px -8px -6px 0;
  }
  /* 下载器 2×2：收紧格距/内边距，值字号随屏宽缩放防省略号 */
  .dl-tiles {
    gap: min(var(--density-widget-gap), 10px);
  }
  .dl-tile {
    padding: 10px 6px;
    gap: 2px;
  }
  .dl-tile-label {
    font-size: 12px;
  }
  .dl-tile-value {
    font-size: clamp(15.5px, 4.6vw, 17px);
  }
  .spark-wrap {
    margin-top: 8px;
    padding: 7px 8px;
  }
.spark {
    min-height: 40px;
  }
  .stats {
    gap: 8px;
  }
  .stat-value {
    font-size: 16px;
  }
  /* 正在播放：用户名+标题一行，进度条整行，避免标题被挤成几个字 */
  .np-row {
    display: grid;
    grid-template-columns: minmax(0, auto) minmax(0, 1fr);
    gap: 4px 10px;
  }
  .np-user {
    max-width: 96px;
  }
  .np-bar {
    grid-column: 1 / -1;
    width: auto;
  }
  .energy,
  .latest {
    margin-top: 12px;
    padding-top: 11px;
  }
  .energy-head {
    margin-bottom: 6px;
  }
  .energy-range button {
    /* 原 26px 高点不准，提到与全站一致的 40px */
    min-height: 40px;
    min-width: 46px;
    padding: 4px 12px;
    font-size: 12.5px;
  }
  /* HA 两个用电量：手机整宽卡两格均分，数值放大完整显示 */
  .energy-tiles {
    gap: min(var(--density-widget-gap), 10px);
    margin-bottom: 10px;
  }
  .energy-tile {
    padding: 11px 8px 10px;
  }
  .energy-tile-label {
    font-size: 12.5px;
  }
  .energy-tile-value {
    font-size: clamp(20px, 6vw, 24px);
  }
  .energy-unit {
    font-size: 13px;
  }
  .energy-chart-wrap {
    padding: 9px 10px 7px;
  }
.energy-chart {
    min-height: 80px;
  }
  .energy-axis {
    font-size: 12px;
  }
  /* Emby 海报条：出血到卡片边缘横滑，下一张露头提示可滑；
     contain 防横滑带跑页面，隐藏滚动条，snap 对齐 */
  .latest-strip {
    gap: min(calc(var(--density-chip-gap) + 2px), 12px);
    margin-left: calc(-1 * var(--svc-pad-x));
    margin-right: calc(-1 * var(--svc-pad-x));
    padding-left: var(--svc-pad-x);
    padding-right: var(--svc-pad-x);
    padding-bottom: 2px;
    scroll-padding-left: var(--svc-pad-x);
    scroll-snap-type: x proximity;
    overscroll-behavior-x: contain;
    scrollbar-width: none;
  }
  .latest-strip::-webkit-scrollbar {
    display: none;
  }
  .latest-card {
    /* 360px→83px、390px→90px、430px→92px，恒露约 3.5 张 */
    width: clamp(80px, 23vw, 92px);
    scroll-snap-align: start;
  }
  .latest-title {
    font-size: 12.5px;
    /* 预留两行，1 行/2 行标题的 meta 都对齐 */
    min-height: calc(2 * 1.35em);
  }
  .latest-meta {
    /* 原单行省略号把「类型·年份·入库时间」截没，改两行完整显示 */
    white-space: normal;
    line-height: 1.35;
    min-height: calc(2 * 1.35em);
    overflow: visible;
    text-overflow: clip;
  }
  .card-error {
    /* 触屏没有 hover title，错误信息完整换行显示 */
    white-space: normal;
    overflow-wrap: anywhere;
  }
}
@media (max-width: 480px) {
  /* 四格在窄屏收成 2×2，值和标签都不挤 */
  .stats {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
