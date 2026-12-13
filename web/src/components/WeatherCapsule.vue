<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { api } from '../api'
import type { WeatherData } from '../types'
import { weatherIcon, weatherText } from '../utils'

const weather = ref<WeatherData | null>(null)
const open = ref(false)
const root = ref<HTMLElement | null>(null)
let timer: number | undefined

async function load() {
  try {
    const res = await api.weather()
    // 契约：失败时 200 返回 {error}，胶囊隐藏
    weather.value = 'error' in res ? null : res
  } catch {
    weather.value = null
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
  if (timer) window.clearInterval(timer)
  document.removeEventListener('click', onDocClick)
})

const round = (n: number) => Math.round(n)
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
  width: 300px;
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
</style>
