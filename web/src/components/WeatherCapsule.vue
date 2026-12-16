<script lang="ts">
/**
 * 常驻天气面板（原天气胶囊升级版）。
 *
 * 设计取舍：不再有「胶囊 + 点击展开浮层」与小组件两套 UI——
 * 首页 hero 区常驻宽版面板（variant=hero），小组件系统里的
 * WeatherWidget 复用同一面板（variant=widget，按 1x1/2x1/2x2 收缩），
 * 避免重复与困惑。取数走模块级共享单例：hero 与小组件实例同时
 * 存在时只发一份请求、共用一个 10 分钟轮询。
 *
 * 降水分析（analyzePrecip）纯函数导出，供 WeatherWidget 做状态点，
 * 也便于单测：基于逐小时天气码 / 降水概率 / 降水量判断雨/雪/雨夹雪、
 * 下一次降水时间与持续窗口、带伞提醒。高德无逐小时时降级用逐日预报。
 */
import {
  computed,
  defineComponent,
  onMounted,
  onUnmounted,
  ref,
  type PropType,
} from 'vue'
import { api, ApiError } from '../api'
import type { WeatherData, WeatherHourly } from '../types'
import { weatherIcon, weatherText } from '../utils'

/* ================= 降水分析 ================= */

export type PrecipKind = 'rain' | 'snow' | 'sleet'
export type UmbrellaLevel = 'now' | 'soon' | 'later' | 'maybe' | 'none' | 'unknown'

const SNOW_CODES = new Set([71, 73, 75, 77, 85, 86])
const SLEET_CODES = new Set([56, 57, 66, 67]) // 冻毛毛雨 / 冻雨
const RAIN_CODES = new Set([51, 53, 55, 61, 63, 65, 80, 81, 82, 95, 96, 99])

export const precipKindName: Record<PrecipKind, string> = {
  rain: '降雨',
  snow: '降雪',
  sleet: '雨夹雪',
}

/** 天气码/文案 → 降水类型；非降水返回 null。文案优先（高德/和风中文文案更准）。 */
export function precipKindOf(code: number, text = ''): PrecipKind | null {
  if (/雨夹雪|冻雨|冰粒/.test(text)) return 'sleet'
  if (text.includes('雪')) return 'snow'
  if (text.includes('雨') || text.includes('雷阵')) return 'rain'
  if (SLEET_CODES.has(code)) return 'sleet'
  if (SNOW_CODES.has(code)) return 'snow'
  if (RAIN_CODES.has(code)) return 'rain'
  return null
}

/**
 * 单小时降水等级：2 明显 / 1 有 / 0 无（含「可能」）。
 * 概率与量任一达标即算；天气码是降水但概率很低时只算「可能」，
 * 避免码与概率打架时误报带伞。
 */
export function precipLevel(h: WeatherHourly): 0 | 1 | 2 {
  const prob = h.precipProb
  const mm = h.precipMm
  if ((mm !== null && mm >= 0.5) || (prob !== null && prob >= 70)) return 2
  if (mm !== null && mm >= 0.1) return 1
  if (prob !== null && prob >= 40) return 1
  // 降水码但概率 25~39% 只算「可能」（见 precipPossible），不误报确定降雨
  if (precipKindOf(h.code, h.text) && prob === null) return 1
  return 0
}

/** 等级 0 但值得一提的「可能降水」：概率 ≥25%，或降水码 + 概率 ≥15%。 */
export function precipPossible(h: WeatherHourly): boolean {
  if (precipLevel(h) > 0) return false
  if (h.precipProb !== null && h.precipProb >= 25) return true
  return !!precipKindOf(h.code, h.text) && (h.precipProb ?? 0) >= 15
}

/** 逐小时 time（本地墙钟 "2026-12-14T15:00" 或带偏移 RFC3339）→ 本地 Date。 */
function parseHourTime(time: string): Date | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(time)
  if (!m) return null
  return new Date(+m[1], +m[2] - 1, +m[3], +m[4], +m[5])
}

function dayLabelOf(d: Date, now: Date): string {
  const start = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime()
  const diff = Math.round((start(d) - start(now)) / 86400000)
  if (diff <= 0) return '今天'
  if (diff === 1) return '明天'
  if (diff === 2) return '后天'
  return `${d.getMonth() + 1}月${d.getDate()}日`
}

export interface PrecipOutlook {
  /** 是否有逐小时数据（高德为 false，走逐日降级） */
  hasHourly: boolean
  /** 当前正在下的降水类型 */
  currentKind: PrecipKind | null
  /** 下一次明确降水（等级 ≥1）；无则 null */
  next: {
    kind: PrecipKind
    /** 如「今天 18时」 */
    whenText: string
    hoursAhead: number
    /** 连续降水小时数 */
    durationHours: number
    maxProb: number | null
    totalMm: number | null
  } | null
  /** 未来 12 小时温度范围与最大降水概率（逐小时要点） */
  next12: { tempMin: number; tempMax: number; maxProb: number | null } | null
  umbrella: { level: UmbrellaLevel; text: string }
  /** 一行摘要：下一次降水 / 无降水 / 降级说明 */
  summary: string
}

export function analyzePrecip(w: WeatherData, now = new Date()): PrecipOutlook {
  const hourly = (w.hourly ?? []).slice(0, 24)
  const currentKind = precipKindOf(w.code, w.text)

  if (!hourly.length) {
    // 高德降级：无逐小时，用逐日预报粗判
    const daily = w.daily ?? []
    const firstWet = daily.findIndex(
      (d) => precipKindOf(d.code, d.text) || (d.precipProb !== null && d.precipProb >= 40),
    )
    let umbrella: PrecipOutlook['umbrella']
    if (currentKind) {
      umbrella = { level: 'now', text: `正在${precipKindName[currentKind]}，出门带伞` }
    } else if (firstWet === 0) {
      umbrella = { level: 'soon', text: '今天有降水预报，出门记得带伞' }
    } else if (firstWet === 1) {
      umbrella = { level: 'later', text: '明天有降水预报，提前备伞' }
    } else {
      umbrella = { level: 'unknown', text: '当前服务商无逐小时预报，带伞提醒不可用' }
    }
    const summary =
      firstWet >= 0
        ? `最近一次降水：${daily[firstWet].label} ${daily[firstWet].text || weatherText(daily[firstWet].code)}（逐日预报）`
        : '未来 3 天无明显降水（逐日预报）'
    return { hasHourly: false, currentKind, next: null, next12: null, umbrella, summary }
  }

  const entries = hourly.map((h, i) => {
    const at = parseHourTime(h.time)
    const level = precipLevel(h)
    // 概率/量达标但天气码非降水时，按温度粗分雨雪
    const kind =
      precipKindOf(h.code, h.text) ?? (level > 0 ? (h.tempC <= 0.5 ? 'snow' : 'rain') : null)
    return {
      h,
      i,
      at,
      level,
      kind,
      possible: precipPossible(h),
      hoursAhead: at ? Math.max(0, (at.getTime() - now.getTime()) / 3600000) : i,
    }
  })

  const next12List = entries.slice(0, 12)
  const probs12 = next12List
    .map((e) => e.h.precipProb)
    .filter((p): p is number => p !== null)
  const next12 = {
    tempMin: Math.min(...next12List.map((e) => e.h.tempC)),
    tempMax: Math.max(...next12List.map((e) => e.h.tempC)),
    maxProb: probs12.length ? Math.max(...probs12) : null,
  }

  const first = entries.find((e) => e.level >= 1 && e.kind)
  let next: PrecipOutlook['next'] = null
  if (first && first.kind) {
    // 连续降水窗口（等级 ≥1 不间断）
    let duration = 0
    let totalMm = 0
    let hasMm = false
    let maxProb: number | null = null
    for (let j = first.i; j < entries.length && entries[j].level >= 1; j++) {
      duration++
      const mm = entries[j].h.precipMm
      if (mm !== null) {
        totalMm += mm
        hasMm = true
      }
      const p = entries[j].h.precipProb
      if (p !== null) maxProb = maxProb === null ? p : Math.max(maxProb, p)
    }
    next = {
      kind: first.kind,
      whenText: first.at
        ? `${dayLabelOf(first.at, now)} ${first.at.getHours()}时`
        : first.h.label,
      hoursAhead: first.hoursAhead,
      durationHours: duration,
      maxProb,
      totalMm: hasMm ? totalMm : null,
    }
  }
  const possible = entries.find((e) => e.possible)

  let umbrella: PrecipOutlook['umbrella']
  if (currentKind) {
    umbrella = {
      level: 'now',
      text:
        currentKind === 'snow'
          ? '正在下雪，出门带伞、防滑保暖'
          : `正在${precipKindName[currentKind]}，出门带伞`,
    }
  } else if (next && next.hoursAhead <= 12) {
    umbrella = {
      level: 'soon',
      text: `${next.whenText}起${precipKindName[next.kind]}，出门记得带伞`,
    }
  } else if (possible && possible.hoursAhead <= 8) {
    const kind = precipKindOf(possible.h.code, possible.h.text) ?? 'rain'
    const when = possible.at
      ? `${dayLabelOf(possible.at, now)} ${possible.at.getHours()}时`
      : possible.h.label
    umbrella = {
      level: 'maybe',
      text: `${when}可能${precipKindName[kind]}${
        possible.h.precipProb !== null ? `（概率 ${Math.round(possible.h.precipProb)}%）` : ''
      }，建议带伞`,
    }
  } else if (next) {
    umbrella = {
      level: 'later',
      text: `${next.whenText}起${precipKindName[next.kind]}，提前备伞`,
    }
  } else {
    umbrella = { level: 'none', text: '未来 24 小时无明显降水，不用带伞' }
  }

  let summary: string
  if (next) {
    const parts = [`下一次${precipKindName[next.kind]}：${next.whenText}起`]
    if (next.durationHours > 1) parts.push(`持续约 ${next.durationHours} 小时`)
    if (next.maxProb !== null) parts.push(`概率最高 ${Math.round(next.maxProb)}%`)
    if (next.totalMm !== null && next.totalMm >= 0.1)
      parts.push(`约 ${next.totalMm.toFixed(1)}mm`)
    summary = parts.join(' · ')
  } else if (possible) {
    summary = '未来 24 小时无明确降水，仅个别时段概率偏高'
  } else {
    summary = '未来 24 小时无明显降水'
  }

  return { hasHourly: true, currentKind, next, next12, umbrella, summary }
}

/* ================= 共享取数单例 ================= */

const sharedWeather = ref<WeatherData | null>(null)
const sharedError = ref('')
const sharedLoading = ref(true) // 首帧即加载态，避免闪「暂不可用」
let subscribers = 0
let pollTimer: number | undefined
let loadInFlight = false
let authStopped = false

export async function reloadWeather(): Promise<void> {
  if (loadInFlight || authStopped) return
  loadInFlight = true
  if (!sharedWeather.value) sharedLoading.value = true
  try {
    const res = await api.weather()
    // 契约：失败时 200 返回 {error}；已有旧数据则保留，首次失败才报错占位
    if (!('error' in res)) {
      sharedWeather.value = res
      sharedError.value = ''
    } else if (!sharedWeather.value) {
      sharedError.value = res.error || '天气暂不可用'
    }
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      authStopped = true
      if (pollTimer) window.clearInterval(pollTimer)
      pollTimer = undefined
    }
    if (!sharedWeather.value) sharedError.value = '天气暂不可用'
  } finally {
    loadInFlight = false
    sharedLoading.value = false
  }
}

/** 订阅共享天气：首个订阅者启动轮询，最后一个离开时停。 */
export function useSharedWeather() {
  onMounted(() => {
    subscribers++
    if (subscribers === 1 && !authStopped) {
      void reloadWeather()
      pollTimer = window.setInterval(() => {
        if (!document.hidden) void reloadWeather()
      }, 10 * 60 * 1000)
    }
  })
  onUnmounted(() => {
    subscribers = Math.max(0, subscribers - 1)
    if (subscribers === 0 && pollTimer) {
      window.clearInterval(pollTimer)
      pollTimer = undefined
    }
  })
  return {
    weather: sharedWeather,
    error: sharedError,
    loading: sharedLoading,
    reload: reloadWeather,
  }
}

/** data prop 是否为完整 WeatherData（小组件后端信封可能只是占位标记）。 */
export function isWeatherData(v: unknown): v is WeatherData {
  return (
    !!v &&
    typeof v === 'object' &&
    typeof (v as WeatherData).tempC === 'number' &&
    typeof (v as WeatherData).city === 'string'
  )
}

const PROVIDER_NAMES: Record<string, string> = {
  openmeteo: 'Open-Meteo',
  gaode: '高德',
  qweather: '和风',
}

export default defineComponent({
  name: 'WeatherCapsule',
  props: {
    /** hero=首页常驻宽版；widget=小组件格内（按 size 收缩） */
    variant: { type: String as PropType<'hero' | 'widget'>, default: 'hero' },
    size: { type: String as PropType<'1x1' | '2x1' | '2x2' | '4x2'>, default: '2x1' },
    /** 外部数据（小组件后端信封）；不传/占位时用共享单例自取 */
    data: { type: Object as PropType<WeatherData | null>, default: null },
  },
  setup(props, { expose }) {
    const shared = useSharedWeather()
    const w = computed<WeatherData | null>(() =>
      isWeatherData(props.data) ? props.data : shared.weather.value,
    )
    const outlook = computed(() => (w.value ? analyzePrecip(w.value) : null))
    const hourly = computed(() => (w.value?.hourly ?? []).slice(0, 24))
    const stripCount = computed(() =>
      props.variant === 'hero' ? 12 : props.size === '2x2' ? 12 : 10,
    )
    const strip = computed(() => hourly.value.slice(0, stripCount.value))
    const today = computed(() => w.value?.daily?.[0] ?? null)
    const updatedText = computed(() => {
      if (!w.value?.updatedAt) return ''
      const d = new Date(w.value.updatedAt)
      if (Number.isNaN(d.getTime())) return ''
      const pad = (n: number) => String(n).padStart(2, '0')
      return `${pad(d.getHours())}:${pad(d.getMinutes())} 更新`
    })
    const providerText = computed(() =>
      w.value ? (PROVIDER_NAMES[w.value.provider] ?? w.value.provider) : '',
    )

    /* 2x2 温度曲线（未来 24 小时） */
    const CURVE_W = 320
    const CURVE_H = 56
    const curve = computed(() => {
      const list = hourly.value
      if (list.length < 2) return null
      const temps = list.map((h) => h.tempC)
      const min = Math.min(...temps)
      const max = Math.max(...temps)
      const span = Math.max(1, max - min)
      const padX = 6
      const padTop = 10
      const padBottom = 6
      const points = list.map((h, i) => ({
        x: padX + (i / (list.length - 1)) * (CURVE_W - padX * 2),
        y: padTop + (1 - (h.tempC - min) / span) * (CURVE_H - padTop - padBottom),
      }))
      const line = points.map((p) => `${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ')
      const area =
        `M ${points[0].x.toFixed(1)},${CURVE_H} ` +
        points.map((p) => `L ${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ') +
        ` L ${points[points.length - 1].x.toFixed(1)},${CURVE_H} Z`
      return { line, area, min, max }
    })

    expose({ reload: reloadWeather })
    return {
      w,
      outlook,
      hourly,
      strip,
      today,
      updatedText,
      providerText,
      curve,
      CURVE_W,
      CURVE_H,
      sharedLoading: shared.loading,
      sharedError: shared.error,
      reload: reloadWeather,
      round: (n: number) => Math.round(n),
      weatherIcon,
      weatherText,
      precipLevel,
      precipPossible,
    }
  },
})
</script>

<template>
  <section
    class="weather-panel glass"
    :class="[variant, `size-${size.replace('x', '-')}`]"
    aria-label="天气"
  >
    <template v-if="w && outlook">
      <!-- 当前天气 -->
      <div class="now">
        <span class="now-icon" aria-hidden="true">{{ weatherIcon(w.code) }}</span>
        <div class="now-text">
          <div class="now-main">
            <span class="now-temp">{{ round(w.tempC) }}°</span>
            <span class="now-cond">{{ w.text || weatherText(w.code) }}</span>
            <span class="now-city">{{ w.city }}</span>
          </div>
          <div class="now-meta muted">
            体感 {{ round(w.feelsLikeC) }}° · 湿度 {{ round(w.humidity) }}%
            <template v-if="w.windText"> · {{ w.windText }}</template>
            <template v-if="today">
              · 今日 {{ round(today.tempMin) }}°~{{ round(today.tempMax) }}°
            </template>
          </div>
        </div>
      </div>

      <div class="main">
        <!-- 带伞提醒 + 下一次降水 -->
        <div class="alert" :class="`level-${outlook.umbrella.level}`" role="status">
          <span class="alert-icon" aria-hidden="true">{{
            outlook.umbrella.level === 'none'
              ? '✓'
              : outlook.umbrella.level === 'unknown'
                ? 'ℹ️'
                : '☂️'
          }}</span>
          <span class="alert-text">{{ outlook.umbrella.text }}</span>
          <span v-if="outlook.summary !== outlook.umbrella.text" class="alert-summary">
            {{ outlook.summary }}
          </span>
        </div>

        <!-- 逐小时要点 -->
        <div v-if="strip.length" class="hour-strip">
          <div
            v-for="(h, i) in strip"
            :key="`${h.time}-${i}`"
            class="hour"
            :class="{ wet: precipLevel(h) >= 1, maybe: precipPossible(h) }"
            :title="`${h.label} ${h.text || weatherText(h.code)} ${round(h.tempC)}°${
              h.precipProb !== null ? ` · 降水概率 ${round(h.precipProb)}%` : ''
            }${h.precipMm !== null && h.precipMm > 0 ? ` · ${h.precipMm.toFixed(1)}mm` : ''}`"
          >
            <span class="hour-label">{{ i === 0 ? '现在' : h.label }}</span>
            <span class="hour-icon" aria-hidden="true">{{ weatherIcon(h.code) }}</span>
            <span class="hour-temp">{{ round(h.tempC) }}°</span>
            <span class="hour-precip">
              <template v-if="h.precipProb !== null">{{ round(h.precipProb) }}%</template>
              <template v-else-if="h.precipMm !== null && h.precipMm > 0">
                {{ h.precipMm.toFixed(1) }}mm
              </template>
              <template v-else>·</template>
            </span>
            <span class="prob-bar" aria-hidden="true">
              <span
                :style="{ width: `${Math.min(100, Math.max(0, h.precipProb ?? 0))}%` }"
              />
            </span>
          </div>
        </div>
        <p v-else class="no-hourly faint small">
          当前服务商（{{ providerText }}）未提供逐小时预报，下方为逐日预报；切换
          Open-Meteo / 和风可获得逐小时与带伞提醒。
        </p>

        <!-- 2x2 温度曲线 -->
        <svg
          v-if="variant === 'widget' && size === '2x2' && curve"
          class="curve"
          :viewBox="`0 0 ${CURVE_W} ${CURVE_H}`"
          preserveAspectRatio="none"
          aria-hidden="true"
        >
          <path :d="curve.area" class="curve-area" />
          <polyline :points="curve.line" class="curve-line" />
        </svg>

        <!-- 逐日 + 要点（hero / 2x2 显示；2x1 收起省高） -->
        <div v-if="variant === 'hero' || size === '2x2'" class="foot">
          <span v-for="d in w.daily.slice(0, 3)" :key="d.date" class="day-chip">
            {{ d.label }} {{ weatherIcon(d.code) }} {{ round(d.tempMin) }}°~{{
              round(d.tempMax)
            }}°
            <template v-if="d.precipProb !== null">💧{{ round(d.precipProb) }}%</template>
          </span>
          <span v-if="outlook.next12" class="foot-stats faint">
            未来 12 小时 {{ round(outlook.next12.tempMin) }}°~{{
              round(outlook.next12.tempMax)
            }}°
            <template v-if="outlook.next12.maxProb !== null">
              · 最大降水概率 {{ round(outlook.next12.maxProb) }}%
            </template>
          </span>
          <span class="foot-src faint">{{ providerText }} · {{ updatedText }}</span>
        </div>
      </div>
    </template>

    <!-- 常驻占位：加载 / 失败不消失，可重试 -->
    <div v-else class="placeholder">
      <template v-if="sharedLoading">
        <span class="spinner" /> <span class="muted">天气加载中…</span>
      </template>
      <template v-else>
        <span class="muted">🌡️ {{ sharedError || '天气暂不可用' }}</span>
        <button class="btn btn-sm" @click="reload">重试</button>
      </template>
    </div>
  </section>
</template>

<style scoped>
.weather-panel {
  --rain: #3b82f6;
  display: flex;
  gap: 18px;
  padding: var(--density-card-pad-y) var(--density-card-pad-x);
  min-width: 0;
}
.weather-panel.hero {
  height: 100%;
  align-items: stretch;
}
.weather-panel.widget {
  height: 100%;
  border: none;
  background: transparent;
  box-shadow: none;
  backdrop-filter: none;
  -webkit-backdrop-filter: none;
  padding: 0;
  gap: 12px;
}

/* 当前天气 */
.now {
  display: flex;
  align-items: center;
  gap: 12px;
  flex: none;
}
.hero .now {
  flex-direction: column;
  align-items: flex-start;
  justify-content: center;
  gap: 2px;
  min-width: 168px;
}
.now-icon {
  font-size: 40px;
  line-height: 1.1;
}
.hero .now-icon {
  font-size: 34px;
}
.now-main {
  display: flex;
  align-items: baseline;
  gap: 8px;
  white-space: nowrap;
}
.now-temp {
  font-size: 40px;
  font-weight: 750;
  line-height: 1.05;
  font-variant-numeric: tabular-nums;
}
.now-cond {
  font-size: 16px;
  font-weight: 650;
}
.now-city {
  color: var(--text-2);
  font-size: 13.5px;
}
.now-meta {
  font-size: 12.5px;
  margin-top: 3px;
  line-height: 1.5;
}

/* 主区 */
.main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
  justify-content: center;
}
.alert {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 4px 10px;
  border-radius: var(--radius-sm);
  padding: 7px 12px;
  font-size: 13.5px;
  background: var(--chip-bg);
}
.alert-text {
  font-weight: 650;
}
.alert-summary {
  color: var(--text-2);
  font-size: 12.5px;
}
.alert.level-now,
.alert.level-soon {
  background: rgba(217, 119, 6, 0.16);
  color: var(--amber);
}
.alert.level-now .alert-summary,
.alert.level-soon .alert-summary {
  color: inherit;
  opacity: 0.85;
}
.alert.level-maybe,
.alert.level-later {
  background: rgba(59, 130, 246, 0.13);
}
.alert.level-none {
  background: rgba(22, 163, 74, 0.1);
}
.alert.level-none .alert-icon {
  color: var(--green);
  font-weight: 700;
}

/* 逐小时 */
.hour-strip {
  display: flex;
  gap: 4px;
  overflow-x: auto;
  scrollbar-width: thin;
  -webkit-overflow-scrolling: touch;
  padding-bottom: 2px;
}
.hour {
  flex: 1 0 46px;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 1px;
  padding: 5px 2px 6px;
  border-radius: 10px;
  font-size: 12.5px;
}
.hour.wet {
  background: rgba(59, 130, 246, 0.14);
}
.hour.maybe {
  background: rgba(59, 130, 246, 0.06);
}
.hour-label {
  color: var(--text-3);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.hour-icon {
  font-size: 17px;
  line-height: 1.3;
}
.hour-temp {
  font-weight: 650;
  font-variant-numeric: tabular-nums;
}
.hour-precip {
  color: var(--text-3);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.hour.wet .hour-precip {
  color: var(--rain);
  font-weight: 650;
}
.prob-bar {
  display: block;
  width: 26px;
  height: 3px;
  border-radius: 999px;
  background: var(--chip-bg);
  overflow: hidden;
  margin-top: 2px;
}
.prob-bar > span {
  display: block;
  height: 100%;
  border-radius: 999px;
  background: var(--rain);
}
.no-hourly {
  margin: 0;
}

/* 曲线 / 底部 */
.curve {
  display: block;
  width: 100%;
  height: 44px;
  flex: none;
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
.foot {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 14px;
  font-size: 12.5px;
  color: var(--text-2);
}
.day-chip {
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
.foot-src {
  margin-left: auto;
  white-space: nowrap;
}

.placeholder {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  min-height: 72px;
  font-size: 14px;
}

/* 小组件尺寸收缩 */
.widget.size-2-1 .now {
  flex-direction: column;
  align-items: flex-start;
  justify-content: center;
  gap: 0;
}
.widget.size-2-1 .now-icon {
  font-size: 26px;
}
.widget.size-2-1 .now-temp {
  font-size: 30px;
}
.widget.size-2-1 .now-meta {
  display: none;
}
/* 2x1 格高 148px（含外壳标题行）：逐小时条压紧，概率条收起（% 文字保留） */
.widget .main {
  gap: 6px;
}
.widget.size-2-1 .alert {
  padding: 5px 10px;
  font-size: 13px;
}
.widget.size-2-1 .hour {
  padding: 3px 2px 4px;
  font-size: 11.5px;
  line-height: 1.35;
}
.widget.size-2-1 .hour-icon {
  font-size: 15px;
  line-height: 1.2;
}
.widget.size-2-1 .prob-bar {
  display: none;
}
.widget.size-1-1 {
  flex-direction: column;
  gap: 6px;
}
.widget.size-1-1 .now-icon {
  font-size: 28px;
}
.widget.size-1-1 .now-temp {
  font-size: 30px;
}
.widget.size-1-1 .now-meta,
.widget.size-1-1 .hour-strip,
.widget.size-1-1 .no-hourly {
  display: none;
}
.widget.size-1-1 .alert {
  font-size: 12.5px;
  padding: 6px 9px;
}
.widget.size-1-1 .alert-summary {
  display: none;
}

@media (max-width: 720px) {
  .weather-panel.hero {
    flex-direction: column;
    gap: 10px;
  }
  .hero .now {
    flex-direction: row;
    align-items: center;
    min-width: 0;
  }
  .hero .now-icon {
    font-size: 38px;
  }
  .foot-src {
    display: none;
  }
}

@media (max-width: 760px) {
  /* ---- hero 常驻面板 ---- */
  .weather-panel.hero {
    gap: 8px;
  }
  .hero .now {
    flex-wrap: wrap;
    gap: 4px 10px;
    min-width: 0;
  }
  .hero .now-icon {
    font-size: 34px;
  }
  .now-main {
    flex-wrap: wrap;
    gap: 2px 8px;
    min-width: 0;
  }
  .now-temp {
    font-size: 36px;
  }
  .now-meta {
    flex-basis: 100%;
    overflow-wrap: anywhere;
  }
  .alert {
    padding: 7px 10px;
    font-size: 13px;
  }
  .alert-text,
  .alert-summary {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  /* 逐小时条是有意横滑：吸附 + 不把横滑传给页面，藏滚动条 */
  .hour-strip {
    scroll-snap-type: x proximity;
    overscroll-behavior-x: contain;
    scrollbar-width: none;
  }
  .hour-strip::-webkit-scrollbar {
    display: none;
  }
  .hour {
    flex-basis: 52px;
    scroll-snap-align: start;
  }
  .foot {
    gap: 4px 10px;
    font-size: 12px;
  }
  .foot-stats {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .placeholder {
    flex-wrap: wrap;
    text-align: center;
    min-height: 64px;
    padding: 6px 0;
  }
  .placeholder .btn {
    min-height: 40px;
    padding: 6px 16px;
  }

  /* ---- 小组件格内：手机上 2x 尺寸是全宽（约 332px），桌面横排
     （当前天气列 + 主区）会把主区挤到约 100-150px。统一改纵排，
     当前天气一行、提醒/逐小时占满整宽 ---- */
  .weather-panel.widget {
    flex-direction: column;
    gap: 6px;
    min-height: 0;
    overflow: hidden;
  }
  .widget .now {
    flex-direction: row;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .widget .now-icon {
    font-size: 30px;
  }
  .widget .now-temp {
    font-size: 32px;
  }
  .widget .now-cond {
    font-size: 15px;
  }
  /* 城市已在小组件标题（天气 · 城市）里，格内再显示只会挤爆一行 */
  .widget .now-city {
    display: none;
  }
  .widget .main {
    min-height: 0;
    justify-content: flex-start;
  }
  /* 2x1 手机上已升为全宽双高（WidgetGrid），体感/湿度一行放得下 */
  .widget.size-2-1 .now-meta {
    display: block;
    flex-basis: auto;
    font-size: 12px;
  }
  .widget.size-2-1 .alert,
  .widget.size-2-2 .alert {
    padding: 6px 10px;
    font-size: 13px;
  }
  .widget.size-2-1 .hour {
    padding: 5px 2px 6px;
    font-size: 12px;
  }
  .widget.size-2-1 .hour-icon {
    font-size: 16px;
  }
  .widget.size-2-1 .prob-bar {
    display: block;
  }
  /* 2x2：曲线压矮、藏 12 小时统计行，给逐日 chip 留位防裁切 */
  .widget.size-2-2 .curve {
    height: 32px;
  }
  .widget.size-2-2 .foot-stats {
    display: none;
  }
  .widget.size-2-2 .now-meta {
    display: none;
  }
  .widget.size-2-1 .main {
    justify-content: center;
  }
  /* 1x1（约 159x152）：图标+温度+状况一行，提醒在下 */
  .widget.size-1-1 .now {
    gap: 6px;
  }
  .widget.size-1-1 .now-icon {
    font-size: 26px;
  }
  .widget.size-1-1 .now-temp {
    font-size: 28px;
  }
  .widget.size-1-1 .now-cond {
    font-size: 14px;
  }
  .widget.size-1-1 .alert {
    font-size: 12.5px;
    padding: 6px 8px;
    line-height: 1.45;
  }
}

</style>
