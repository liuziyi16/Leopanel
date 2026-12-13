<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api, ApiError } from '../api'
import type { WeatherData } from '../types'
import { weatherIcon, weatherText } from '../utils'

const weather = ref<WeatherData | null>(null)
const open = ref(false)
const root = ref<HTMLElement | null>(null)
let timer: number | undefined
let disposed = false
let loadInFlight = false
function stopPolling() {
  disposed = true
  if (timer) window.clearInterval(timer)
  timer = undefined
}

async function load() {
  if (disposed || loadInFlight) return
  loadInFlight = true
  try {
    const res = await api.weather()
    if (disposed) return
    // 契约：失败时 200 返回 {error}；已有旧数据则保留不消失，首次失败才隐藏
    if (!('error' in res)) weather.value = res
    else if (!weather.value) weather.value = null
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) stopPolling()
    if (!weather.value) weather.value = null
  } finally {
    loadInFlight = false
  }
}

function onDocClick(e: MouseEvent) {
  if (root.value && !root.value.contains(e.target as Node)) open.value = false
}

onMounted(() => {
  load()
  timer = window.setInterval(() => {
    if (!document.hidden) load()
  }, 10 * 60 * 1000)
  document.addEventListener('click', onDocClick)
})
onUnmounted(() => {
  stopPolling()
  document.removeEventListener('click', onDocClick)
})

const round = (n: number) => Math.round(n)

/* ---------- 未来 24 小时：温度曲线（SVG）+ 逐小时列表 ---------- */
const hourly = computed(() => (weather.value?.hourly ?? []).slice(0, 24))

const CURVE_W = 320
const CURVE_H = 64
const curve = computed(() => {
  const list = hourly.value
  if (list.length < 2) return null
  const temps = list.map((h) => h.tempC)
  const min = Math.min(...temps)
  const max = Math.max(...temps)
  const span = Math.max(1, max - min)
  const padX = 6
  const padTop = 12
  const padBottom = 8
  const points = list.map((h, i) => {
    const x = padX + (i / (list.length - 1)) * (CURVE_W - padX * 2)
    const y =
      padTop + (1 - (h.tempC - min) / span) * (CURVE_H - padTop - padBottom)
    return { x, y, temp: h.tempC }
  })
  const line = points.map((pt) => `${pt.x.toFixed(1)},${pt.y.toFixed(1)}`).join(' ')
  const area =
    `M ${points[0].x.toFixed(1)},${CURVE_H} ` +
    points.map((pt) => `L ${pt.x.toFixed(1)},${pt.y.toFixed(1)}`).join(' ') +
    ` L ${points[points.length - 1].x.toFixed(1)},${CURVE_H} Z`
  const maxIdx = temps.indexOf(max)
  const minIdx = temps.indexOf(min)
  return { points, line, area, min, max, maxPoint: points[maxIdx], minPoint: points[minIdx] }
})

function precipText(h: { precipProb: number | null; precipMm: number | null }): string {
  const parts: string[] = []
  if (h.precipProb !== null && h.precipProb !== undefined) parts.push(`${round(h.precipProb)}%`)
  if (h.precipMm !== null && h.precipMm !== undefined && h.precipMm > 0)
    parts.push(`${h.precipMm.toFixed(1)}mm`)
  return parts.join(' · ')
}
</script>

<template>
  <div v-if="weather" ref="root" class="weather-wrap">
    <button class="capsule" @click="open = !open">
      <span class="w-icon">{{ weatherIcon(weather.code) }}</span>
      <span class="w-temp">{{ round(weather.tempC) }}°</span>
      <span class="w-city">{{ weather.city }}</span>
    </button>

    <div v-if="open" class="popover glass">
      <div class="now-line">
        <span class="now-icon">{{ weatherIcon(weather.code) }}</span>
        <div>
          <div class="now-main">
            {{ weather.text || weatherText(weather.code) }} {{ round(weather.tempC) }}°
            <span class="muted small">{{ weather.city }}</span>
          </div>
          <div class="muted small">
            体感 {{ round(weather.feelsLikeC) }}° · 湿度 {{ round(weather.humidity) }}%
            <template v-if="weather.windText"> · {{ weather.windText }}</template>
          </div>
        </div>
      </div>
      <div class="hourly">
        <div class="hourly-head">
          <span>未来 24 小时</span>
          <span v-if="curve" class="faint small">
            {{ round(curve.min) }}° ~ {{ round(curve.max) }}°
          </span>
        </div>
        <template v-if="hourly.length">
          <svg
            v-if="curve"
            class="curve"
            :viewBox="`0 0 ${CURVE_W} ${CURVE_H}`"
            preserveAspectRatio="none"
            aria-hidden="true"
          >
            <path :d="curve.area" class="curve-area" />
            <polyline :points="curve.line" class="curve-line" />
            <circle :cx="curve.maxPoint.x" :cy="curve.maxPoint.y" r="2.6" class="curve-dot" />
            <circle :cx="curve.minPoint.x" :cy="curve.minPoint.y" r="2.6" class="curve-dot" />
          </svg>
          <div class="hour-scroll">
            <div v-for="(h, i) in hourly" :key="`${h.time}-${i}`" class="hour">
              <span class="hour-label">{{ h.label }}</span>
              <span class="hour-icon" :title="h.text || weatherText(h.code)">
                {{ weatherIcon(h.code) }}
              </span>
              <span class="hour-temp">{{ round(h.tempC) }}°</span>
              <span v-if="precipText(h)" class="hour-precip">💧{{ precipText(h) }}</span>
              <span v-else class="hour-precip empty">·</span>
            </div>
          </div>
        </template>
        <p v-else class="faint small hourly-empty">
          当前天气服务商未提供逐小时预报（Open-Meteo / 和风支持）。
        </p>
      </div>

      <div v-if="weather.daily.length" class="daily">
        <div v-for="d in weather.daily.slice(0, 3)" :key="d.date" class="day">
          <span class="day-label">{{ d.label }}</span>
          <span class="day-icon" :title="d.text || weatherText(d.code)">
            {{ weatherIcon(d.code) }}
          </span>
          <span class="day-temp">
            {{ round(d.tempMin) }}° ~ {{ round(d.tempMax) }}°
          </span>
          <span v-if="d.precipProb !== null" class="day-precip">
            💧 {{ round(d.precipProb) }}%
          </span>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.weather-wrap {
  position: relative;
}
.capsule {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  border: 1px solid var(--border);
  background: var(--surface);
  backdrop-filter: blur(12px);
  border-radius: 999px;
  padding: 6px 15px;
  font-size: 14.5px;
  color: var(--text);
  box-shadow: var(--shadow);
  transition: background 0.15s ease;
}
.capsule:hover {
  background: var(--surface-hover);
}
.w-temp {
  font-weight: 650;
}
.w-city {
  color: var(--text-2);
}
.popover {
  position: absolute;
  right: 0;
  top: calc(100% + 10px);
  width: min(348px, calc(100vw - 28px));
  padding: 16px 18px;
  z-index: 50;
  animation: modal-in 0.16s ease;
}
.now-line {
  display: flex;
  align-items: center;
  gap: 12px;
}
.now-icon {
  font-size: 34px;
  line-height: 1;
}
.now-main {
  font-size: 17px;
  font-weight: 650;
}
.hourly {
  margin-top: 14px;
  border-top: 1px solid var(--border);
  padding-top: 10px;
}
.hourly-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  font-size: 13px;
  font-weight: 650;
  color: var(--text-2);
  margin-bottom: 4px;
}
.curve {
  display: block;
  width: 100%;
  height: 56px;
}
.curve-area {
  fill: var(--accent-soft);
}
.curve-line {
  fill: none;
  stroke: var(--accent);
  stroke-width: 2;
  stroke-linejoin: round;
  stroke-linecap: round;
  vector-effect: non-scaling-stroke;
}
.curve-dot {
  fill: var(--accent);
}
.hour-scroll {
  display: flex;
  gap: 4px;
  overflow-x: auto;
  padding: 6px 0 4px;
  scrollbar-width: thin;
  -webkit-overflow-scrolling: touch;
}
.hour {
  flex: none;
  width: 52px;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 2px;
  font-size: 12.5px;
}
.hour-label {
  color: var(--text-3);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.hour-icon {
  font-size: 17px;
  line-height: 1.25;
}
.hour-temp {
  font-weight: 650;
  font-variant-numeric: tabular-nums;
}
.hour-precip {
  color: var(--text-3);
  font-size: 11px;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
.hour-precip.empty {
  opacity: 0.35;
}
.hourly-empty {
  margin: 4px 0 2px;
}
.daily {
  margin-top: 14px;
  border-top: 1px solid var(--border);
  padding-top: 10px;
  display: flex;
  flex-direction: column;
  gap: 7px;
}
.day {
  display: grid;
  grid-template-columns: 52px 30px 1fr auto;
  align-items: center;
  font-size: 14px;
}
.day-label {
  color: var(--text-2);
}
.day-temp {
  font-variant-numeric: tabular-nums;
}
.day-precip {
  color: var(--text-3);
  font-size: 12.5px;
}

@media (max-width: 720px) {
  .weather-wrap {
    margin-left: auto;
  }
  .popover {
    padding: 14px 15px;
  }
}
</style>
