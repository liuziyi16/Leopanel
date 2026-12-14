<script setup lang="ts">
// Emby 播放记录（近 N 天）：总时长 + 按条目列表。数据来自后端抓帧差分落库。
import { onMounted, ref } from 'vue'
import { errorText } from '../composables/useToast'
import {
  serviceApi,
  type EmbyHistory,
  type ServiceStatusCard,
} from '../service-api'
import { normalizeUrl } from '../utils'
import { formatDateTime } from '../utils'

const daysOptions = [7, 30, 90]
const days = ref(30)
const data = ref<EmbyHistory | null>(null)
const loading = ref(true)
const loadError = ref('')

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    data.value = await serviceApi.embyHistory(days.value)
  } catch (e) {
    loadError.value = errorText(e)
    data.value = null
  } finally {
    loading.value = false
  }
}
onMounted(() => {
  load()
  loadLatest()
})

/* 最近入库（取 Emby 服务卡的 extra.latest，海报走后端代理） */
interface LatestItem {
  id: string
  title: string
  type: string
  year?: number
  dateCreated: string
  hasPoster: boolean
}
const latestCard = ref<ServiceStatusCard | null>(null)
const latestItems = ref<LatestItem[]>([])
async function loadLatest() {
  try {
    const cards = await serviceApi.serviceStatus()
    const card = cards.find(
      (c) =>
        c.type === 'emby' &&
        ((c.extra as { latest?: LatestItem[] } | null)?.latest?.length ?? 0) > 0,
    )
    if (card) {
      latestCard.value = card
      latestItems.value =
        (card.extra as { latest?: LatestItem[] }).latest ?? []
    }
  } catch {
    /* 最近入库是装饰区，失败静默 */
  }
}
function openLatest(item: LatestItem) {
  const base = normalizeUrl(latestCard.value?.openUrl || '')
  if (!base) return
  window.open(
    `${base.replace(/\/$/, '')}/web/index.html#!/item?id=${encodeURIComponent(item.id)}`,
    '_blank',
    'noopener',
  )
}

function setDays(d: number) {
  if (days.value === d) return
  days.value = d
  load()
}

function formatDuration(totalSeconds: number): string {
  const s = Math.max(0, Math.round(totalSeconds || 0))
  if (s < 60) return `${s} 秒`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m} 分钟`
  const h = Math.floor(m / 60)
  const rest = m % 60
  return rest ? `${h} 小时 ${rest} 分钟` : `${h} 小时`
}
</script>

<template>
  <section class="glass panel">
    <div class="panel-head">
      <h2>Emby 播放记录</h2>
      <div class="segmented" role="group" aria-label="统计天数">
        <button
          v-for="d in daysOptions"
          :key="d"
          :class="{ active: days === d }"
          @click="setDays(d)"
        >
          近 {{ d }} 天
        </button>
      </div>
    </div>

    <template v-if="latestItems.length && latestCard">
      <h3 class="latest-heading">最近入库</h3>
      <div class="latest-strip">
        <button
          v-for="item in latestItems"
          :key="item.id"
          class="latest-card"
          :title="item.title"
          @click="openLatest(item)"
        >
          <span class="latest-poster">
            <img
              v-if="item.hasPoster"
              :src="`/api/services/${latestCard.id}/emby/poster/${encodeURIComponent(item.id)}`"
              :alt="item.title"
              loading="lazy"
            />
            <span v-else class="latest-fallback">{{ item.title.slice(0, 1) }}</span>
          </span>
          <span class="latest-title">{{ item.title }}</span>
          <span class="latest-meta faint">
            {{ item.type === 'Movie' ? '电影' : item.type === 'Series' ? '剧集' : item.type }}
            · {{ formatDateTime(item.dateCreated) }}
          </span>
        </button>
      </div>
    </template>

    <div v-if="loading" class="empty-state"><span class="spinner" /> 加载中…</div>
    <p v-else-if="loadError" class="faint small note">
      播放记录加载失败：{{ loadError }}（需先在「设置 → 服务集成」添加 Emby）
    </p>
    <template v-else-if="data">
      <p class="total-line">
        近 {{ days }} 天共播放
        <strong>{{ formatDuration(data.totalSeconds) }}</strong>
        <span class="faint">· {{ data.items?.length ?? 0 }} 条记录</span>
      </p>
      <p v-if="!data.items?.length" class="faint small note">
        这段时间还没有播放记录（需先在「设置 → 服务集成」添加 Emby 并开启播放统计）。
      </p>
      <div v-else class="table-wrap">
        <table class="data">
          <thead>
            <tr>
              <th>内容</th>
              <th>用户</th>
              <th>播放时长</th>
              <th>次数</th>
              <th>最近播放</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(item, i) in data.items" :key="i">
              <td class="title-cell" :title="item.title">{{ item.title }}</td>
              <td class="muted">{{ item.user }}</td>
              <td>{{ formatDuration(item.playedSeconds) }}</td>
              <td>{{ item.plays }}</td>
              <td class="muted small">{{ formatDateTime(item.lastAt) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
  </section>
</template>

<style scoped>
.panel {
  padding: 20px 22px;
  margin-top: 18px;
}
.panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  flex-wrap: wrap;
  margin-bottom: 14px;
}
.panel-head h2 {
  margin: 0;
  font-size: 15.5px;
  font-weight: 650;
}
.segmented button {
  min-height: 32px;
}
.total-line {
  margin: 0 0 12px;
  color: var(--text-2);
  font-size: 14px;
}
.total-line strong {
  color: var(--text);
  font-size: 16px;
}
.note {
  margin: 0;
}
.latest-heading {
  margin: 0 0 10px;
  font-size: 14px;
  font-weight: 650;
}
.latest-strip {
  display: flex;
  gap: 12px;
  overflow-x: auto;
  padding-bottom: 6px;
  margin-bottom: 16px;
}
.latest-card {
  flex: none;
  width: 92px;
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
  aspect-ratio: 2 / 3;
  border-radius: 9px;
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
  font-size: 24px;
  font-weight: 700;
  color: var(--text-3);
}
.latest-title {
  font-size: 12.5px;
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
.title-cell {
  max-width: 360px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
@media (max-width: 720px) {
  .panel {
    padding: 16px;
  }
  .segmented button {
    min-height: 40px;
    padding: 4px 12px;
  }
  .title-cell {
    max-width: 180px;
  }
}
</style>
