<script setup lang="ts">
// 首页「服务」玻璃卡区：HA / Emby 状态四格；qBittorrent / Transmission 下载器卡
// （2×2 指标格 + 速度 sparkline，点击打开详情弹窗，↗ 打开 WebUI）。
// 轮询：有下载器卡时 10s，否则 30s；页签隐藏跳过。无集成时整区隐藏。
import { computed, onMounted, onUnmounted, ref } from 'vue'
import {
  formatBytes,
  formatSpeed,
  isDownloaderType,
  serviceApi,
  type ServiceStatusCard,
  type ServiceType,
} from '../service-api'
import { ApiError } from '../api'
import { normalizeUrl } from '../utils'
import DownloaderDetailModal from './DownloaderDetailModal.vue'

const cards = ref<ServiceStatusCard[]>([])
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

const hasDownloader = computed(() => cards.value.some((c) => isDownloaderType(c.type)))

async function load() {
  if (disposed || loadInFlight) return
  loadInFlight = true
  try {
    const next = await serviceApi.serviceStatus()
    if (disposed) return
    cards.value = next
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
    // 401 已统一跳登录，停轮询防静默重试；其他失败保留上次数据
    if (e instanceof ApiError && e.status === 401) stopPolling()
  } finally {
    loadInFlight = false
  }
}

function stopPolling() {
  disposed = true
  if (timer) window.clearTimeout(timer)
  timer = undefined
}

function schedule() {
  if (disposed) return
  timer = window.setTimeout(async () => {
    if (disposed) return
    if (!document.hidden) await load()
    if (!disposed) schedule()
  }, hasDownloader.value ? 10 * 1000 : 30 * 1000)
}

function onVisibility() {
  if (!disposed && !document.hidden) void load()
}

onMounted(async () => {
  document.addEventListener('visibilitychange', onVisibility)
  await load() // 先拉一次再定轮询间隔（有下载器卡 10s / 否则 30s）
  if (!disposed) schedule()
})
onUnmounted(() => {
  stopPolling()
  document.removeEventListener('visibilitychange', onVisibility)
})

const TYPE_META: Record<ServiceType, { label: string; gradient: string }> = {
  ha: { label: 'Home Assistant', gradient: 'linear-gradient(135deg, #03a9f4, #0277bd)' },
  qb: { label: 'qBittorrent', gradient: 'linear-gradient(135deg, #3b82c4, #1d4e89)' },
  transmission: { label: 'Transmission', gradient: 'linear-gradient(135deg, #334155, #0f172a)' },
  emby: { label: 'Emby', gradient: 'linear-gradient(135deg, #52b54b, #2e7d32)' },
}

function isClickable(card: ServiceStatusCard): boolean {
  return isDownloaderType(card.type) || !!card.openUrl
}

function openCard(card: ServiceStatusCard) {
  if (isDownloaderType(card.type)) {
    detailCard.value = card
    return
  }
  openWebUi(card)
}

function openWebUi(card: ServiceStatusCard) {
  const url = normalizeUrl(card.openUrl || '')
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
  <section v-if="cards.length" class="service-section">
    <h2 class="section-title">服务</h2>
    <div class="service-grid">
      <article
        v-for="card in cards"
        :key="`${card.id}-${card.extra?.chunk ?? 0}`"
        class="service-card glass"
        :class="{ offline: !card.online, clickable: isClickable(card) }"
        :tabindex="isClickable(card) ? 0 : undefined"
        :title="
          isDownloaderType(card.type)
            ? `查看 ${card.name} 下载器详情`
            : card.openUrl
              ? `打开 ${card.name}`
              : card.name
        "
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
              v-if="card.openUrl"
              class="icon-btn open-btn"
              title="打开 WebUI"
              aria-label="打开 WebUI"
              @click.stop="openWebUi(card)"
              @keydown.enter.stop="openWebUi(card)"
            >
              ↗
            </button>
          </template>
          <span v-else-if="!card.online" class="chip red">离线</span>
          <span v-else class="online-dot" title="在线" aria-label="在线" />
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
            :title="`下载 ${formatSpeed(card.extra.downloader.dlSpeed)} · 上传 ${formatSpeed(card.extra.downloader.upSpeed)}`"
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
              <span class="stat-value" :title="String(stat.value)">{{ stat.value }}</span>
              <span class="stat-label" :title="stat.label">{{ stat.label }}</span>
            </div>
          </div>
          <p v-else class="no-stats faint small">
            {{ card.online ? '暂无数据' : '服务不可达' }}
          </p>

          <div v-if="card.extra?.nowPlaying?.length" class="now-playing">
            <div
              v-for="(np, i) in card.extra.nowPlaying.slice(0, 5)"
              :key="i"
              class="np-row"
            >
              <span class="np-user">{{ np.user }}</span>
              <span class="np-title" :title="np.title">{{ np.title }}</span>
              <span class="np-bar progress">
                <span
                  class="np-fill"
                  :style="{ width: `${progressPct(np.progress)}%` }"
                />
              </span>
            </div>
          </div>
        </template>

        <p v-if="!card.online && card.error" class="card-error" :title="card.error">
          {{ card.error }}
        </p>
      </article>
    </div>

    <DownloaderDetailModal
      v-if="detailCard"
      :id="detailCard.id"
      :name="detailCard.name"
      :type="detailCard.type"
      :open-url="detailCard.openUrl"
      @close="detailCard = null"
    />
  </section>
</template>

<style scoped>
.service-section {
  margin-top: 30px;
}
.section-title {
  margin: 0 0 14px;
  font-size: 16px;
  font-weight: 650;
  letter-spacing: 0.01em;
}
.service-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
  gap: 14px;
}
.service-card {
  padding: 16px 18px;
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
  margin-bottom: 14px;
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
}
.stats {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px 8px;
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
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.stat-label {
  font-size: 12px;
  color: var(--text-3);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.dl-tiles {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}
.dl-tile {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 3px;
  padding: 11px 8px;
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
  margin-top: 10px;
  padding: 8px 10px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--chip-bg);
}
.spark {
  width: 100%;
  height: 46px;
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
  margin-top: 14px;
  padding-top: 12px;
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
    margin-top: 24px;
  }
  .service-grid {
    grid-template-columns: 1fr;
  }
  .service-card {
    padding: 14px 16px;
    min-height: 44px;
  }
  .open-btn {
    width: 40px;
    height: 40px;
  }
}
@media (max-width: 480px) {
  /* 四格在窄屏收成 2×2，值和标签都不挤 */
  .stats {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .np-bar {
    width: 60px;
  }
}
</style>
