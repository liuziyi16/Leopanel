<script setup lang="ts">
// 首页「服务」四格玻璃卡区：HA / qBittorrent / Emby 状态，30s 轮询（页签隐藏跳过）。
// 无集成（或状态接口不可用且从未拉到数据）时整区隐藏，不占位、不报错打扰首页。
import { onMounted, onUnmounted, ref } from 'vue'
import { serviceApi, type ServiceStatusCard, type ServiceType } from '../service-api'
import { normalizeUrl } from '../utils'

const cards = ref<ServiceStatusCard[]>([])
let timer: number | undefined

async function load() {
  try {
    cards.value = await serviceApi.serviceStatus()
  } catch {
    // 拉取失败保留上次数据；从未拉到则整区隐藏
  }
}

function onVisibility() {
  if (!document.hidden) load()
}

onMounted(() => {
  load()
  timer = window.setInterval(() => {
    if (!document.hidden) load()
  }, 30 * 1000)
  document.addEventListener('visibilitychange', onVisibility)
})
onUnmounted(() => {
  if (timer) window.clearInterval(timer)
  document.removeEventListener('visibilitychange', onVisibility)
})

const TYPE_META: Record<ServiceType, { label: string; gradient: string }> = {
  ha: { label: 'Home Assistant', gradient: 'linear-gradient(135deg, #03a9f4, #0277bd)' },
  qb: { label: 'qBittorrent', gradient: 'linear-gradient(135deg, #3b82c4, #1d4e89)' },
  emby: { label: 'Emby', gradient: 'linear-gradient(135deg, #52b54b, #2e7d32)' },
}

function openCard(card: ServiceStatusCard) {
  const url = normalizeUrl(card.openUrl || '')
  if (url) window.open(url, '_blank', 'noopener')
}

/** progress 可能是 0–1 或 0–100，归一化到 0–100 的百分比宽度 */
function progressPct(progress: number): number {
  if (!Number.isFinite(progress)) return 0
  const pct = progress > 1 ? progress : progress * 100
  return Math.min(100, Math.max(0, pct))
}
</script>

<template>
  <section v-if="cards.length" class="service-section">
    <h2 class="section-title">服务</h2>
    <div class="service-grid">
      <article
        v-for="card in cards"
        :key="card.id"
        class="service-card glass"
        :class="{ offline: !card.online, clickable: !!card.openUrl }"
        :tabindex="card.openUrl ? 0 : undefined"
        :title="card.openUrl ? `打开 ${card.name}` : card.name"
        @click="openCard(card)"
        @keydown.enter="openCard(card)"
      >
        <header class="card-head">
          <span
            class="type-tile"
            :style="{ background: TYPE_META[card.type]?.gradient }"
            aria-hidden="true"
          >
            <!-- HA：房子；qB：下载箭头；Emby：播放三角 -->
            <svg v-if="card.type === 'ha'" viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M3 11.5 12 4l9 7.5" />
              <path d="M5.5 9.5V20h13V9.5" />
            </svg>
            <svg v-else-if="card.type === 'qb'" viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M12 4v11" />
              <path d="m6.5 10.5 5.5 5.5 5.5-5.5" />
              <path d="M4.5 20h15" />
            </svg>
            <svg v-else viewBox="0 0 24 24" width="20" height="20" fill="#fff">
              <path d="M8 5.5v13l11-6.5z" />
            </svg>
          </span>
          <div class="card-title">
            <span class="card-name">{{ card.name }}</span>
            <span class="card-type faint">{{ TYPE_META[card.type]?.label ?? card.type }}</span>
          </div>
          <span v-if="!card.online" class="chip red">离线</span>
          <span v-else class="online-dot" title="在线" aria-label="在线" />
        </header>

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

        <p v-if="!card.online && card.error" class="card-error" :title="card.error">
          {{ card.error }}
        </p>
      </article>
    </div>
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
