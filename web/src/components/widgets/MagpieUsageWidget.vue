<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { relativeTime } from '../../utils'
import type { MagpieUsageData, WidgetInstance } from '../../widget-api'
import {
  extractTokenTotals,
  formatTokensCn,
  MAGPIE_WINDOWS,
} from '../../magpie-tokens'
import WidgetShell from './WidgetShell.vue'

const props = defineProps<{
  instance: WidgetInstance
  data: MagpieUsageData | null
  loading: boolean
  error: string
}>()
const emit = defineEmits<{ refresh: [] }>()

/**
 * magpie_cache 的 'usage' 条目是控制台用量接口的整包快照
 * {usage:{today:{...},'7d':{...},'30d':{...},all:{...}}}。
 * 四个时间窗做成横向可滑的迷你卡片（今日/7d/30d/全部，均从本地
 * 午夜起算、非滚动窗口），每卡：头部窗标签、右侧 Σ 汇总用量
 * （中文计量，含缓存读/写，与 magpie AllTokens 口径一致），
 * 下方明细拆输入/输出/缓存读/缓存写。
 * 形状对不上时回落到通用渲染。
 */
const WINDOW_BADGES: Record<string, string> = {
  today: '今日',
  '7d': '7d',
  '30d': '30d',
  all: '全部',
}

interface TokenCard {
  key: string
  badge: string
  label: string
  total: string
  exact: string
  input: string
  output: string
  cacheRead: string
  cacheWrite: string
  hasData: boolean
}

const tokenCards = computed<TokenCard[]>(() => {
  const entries = props.data?.entries ?? {}
  const snapshot = (entries['usage']?.value ?? null) as
    | { usage?: Record<string, unknown> }
    | null
  const usage = snapshot?.usage
  if (!usage || typeof usage !== 'object') return []
  return MAGPIE_WINDOWS.map((w) => {
    const t = extractTokenTotals(usage[w.key])
    return {
      key: w.key,
      badge: WINDOW_BADGES[w.key] ?? w.label,
      label: w.label,
      total: t ? formatTokensCn(t.total) : '—',
      exact: t
        ? `Σ ${Math.round(t.total).toLocaleString('zh-CN')} token（输入 ${t.input.toLocaleString('zh-CN')} + 输出 ${t.output.toLocaleString('zh-CN')} + 缓存读 ${t.cacheRead.toLocaleString('zh-CN')} + 缓存写 ${t.cacheWrite.toLocaleString('zh-CN')}）`
        : '',
      input: t ? formatTokensCn(t.input) : '—',
      output: t ? formatTokensCn(t.output) : '—',
      cacheRead: t && t.cacheRead > 0 ? formatTokensCn(t.cacheRead) : '',
      cacheWrite: t && t.cacheWrite > 0 ? formatTokensCn(t.cacheWrite) : '',
      hasData: !!t,
    }
  })
})

const lines = computed(() => {
  const entries = props.data?.entries ?? {}
  return Object.entries(entries)
    .slice(0, 4)
    .map(([key, entry]) => ({ key, text: summarize(entry.value) }))
})

function summarize(value: unknown): string {
  if (value === null || value === undefined) return '—'
  if (typeof value === 'number' || typeof value === 'string' || typeof value === 'boolean') {
    return String(value)
  }
  if (Array.isArray(value)) return `${value.length} 项`
  if (typeof value === 'object') {
    const parts = Object.entries(value as Record<string, unknown>)
      .filter(([, v]) => ['number', 'string', 'boolean'].includes(typeof v))
      .slice(0, 3)
      .map(([k, v]) => `${k} ${v}`)
    return parts.length ? parts.join(' · ') : '详情见控制台'
  }
  return '—'
}

/* ---------- 横向卡带：scroll-snap + 拖拽 + 滚轮 + 圆点 ---------- */
const strip = ref<HTMLElement | null>(null)
const activeIdx = ref(0)

function cardStep(): number {
  const el = strip.value
  if (!el || !el.firstElementChild) return 0
  const card = el.firstElementChild as HTMLElement
  const gap = parseFloat(getComputedStyle(el).columnGap || '0') || 0
  return card.offsetWidth + gap
}

/** 同屏可见卡数：1x1 一张，2x 尺寸两张；圆点按可达的起始位（页）计 */
const visibleCount = computed(() => (props.instance.size === '1x1' ? 1 : 2))
const pageCount = computed(() =>
  Math.max(0, tokenCards.value.length - visibleCount.value + 1),
)
function clampIdx(idx: number): number {
  return Math.max(0, Math.min(Math.max(0, pageCount.value - 1), idx))
}

function onScroll() {
  const el = strip.value
  const step = cardStep()
  if (!el || !step) return
  activeIdx.value = clampIdx(Math.round(el.scrollLeft / step))
}

function goTo(idx: number) {
  const el = strip.value
  const step = cardStep()
  if (!el || !step) return
  el.scrollTo({ left: clampIdx(idx) * step, behavior: 'smooth' })
}

/* 鼠标拖拽滑动（触摸走原生滚动） */
let dragStartX = 0
let dragStartLeft = 0
let dragging = false

function onPointerDown(e: PointerEvent) {
  if (e.pointerType !== 'mouse' || e.button !== 0) return
  const el = strip.value
  if (!el) return
  dragging = true
  dragStartX = e.clientX
  dragStartLeft = el.scrollLeft
  el.setPointerCapture(e.pointerId)
  el.classList.add('dragging')
}
function onPointerMove(e: PointerEvent) {
  if (!dragging || !strip.value) return
  strip.value.scrollLeft = dragStartLeft - (e.clientX - dragStartX)
}
function endDrag() {
  if (!dragging) return
  dragging = false
  const el = strip.value
  if (!el) return
  el.classList.remove('dragging')
  // 松手吸附到最近一张
  goTo(activeIdx.value)
}

/* 滚轮：纵向滚轮转横向（仅当卡带还能横滚时拦截，不劫持页面滚动到头） */
function onWheel(e: WheelEvent) {
  const el = strip.value
  if (!el) return
  const delta = Math.abs(e.deltaX) > Math.abs(e.deltaY) ? e.deltaX : e.deltaY
  if (!delta) return
  const max = el.scrollWidth - el.clientWidth
  const next = el.scrollLeft + delta
  if ((delta > 0 && el.scrollLeft < max - 1) || (delta < 0 && el.scrollLeft > 1)) {
    e.preventDefault()
    el.scrollLeft = Math.max(0, Math.min(max, next))
  }
}

// 轮询刷新（数值变化、key 集不变）不重置位置；仅 key 集变化时钳制到可达范围
watch(
  () => tokenCards.value.map((c) => c.key).join(','),
  (keys, prevKeys) => {
    if (keys === prevKeys) return
    activeIdx.value = clampIdx(activeIdx.value)
    const step = cardStep()
    if (strip.value && step) strip.value.scrollLeft = activeIdx.value * step
  },
)
onBeforeUnmount(endDrag)
</script>

<template>
  <WidgetShell
    title="magpie 用量"
    :loading="loading"
    :error="error"
    @refresh="emit('refresh')"
  >
    <template v-if="data">
      <div v-if="!data.configured" class="empty">
        <span class="faint">—</span>
        <span class="small muted">
          用量缓存未配置。{{ data.note }}，配置后这里显示概览。
        </span>
      </div>
      <template v-else>
        <template v-if="tokenCards.length">
          <div
            ref="strip"
            class="strip"
            :class="`size-${instance.size}`"
            @scroll.passive="onScroll"
            @pointerdown="onPointerDown"
            @pointermove="onPointerMove"
            @pointerup="endDrag"
            @pointercancel="endDrag"
            @wheel="onWheel"
          >
            <article
              v-for="card in tokenCards"
              :key="card.key"
              class="mini"
              :data-float-tip="card.exact || undefined"
            >
              <header class="mini-head">
                <!-- 只留左侧彩色徽标（今日/7d/30d/全部），不再重复窗标签 -->
                <span class="badge">{{ card.badge }}</span>
                <span class="mini-total" :class="{ faint: !card.hasData }">
                  <span v-if="card.hasData" class="sigma" aria-hidden="true">Σ</span>{{ card.total }}<span v-if="card.hasData" class="unit">token</span>
                </span>
              </header>
              <dl class="mini-io">
                <div>
                  <dt>输入</dt>
                  <dd>{{ card.input }}</dd>
                </div>
                <div>
                  <dt>输出</dt>
                  <dd>{{ card.output }}</dd>
                </div>
                <div v-if="card.cacheRead">
                  <dt>缓存读</dt>
                  <dd>{{ card.cacheRead }}</dd>
                </div>
                <div v-if="card.cacheWrite">
                  <dt>缓存写</dt>
                  <dd>{{ card.cacheWrite }}</dd>
                </div>
              </dl>
            </article>
          </div>
          <div class="strip-nav">
            <div class="dots" role="tablist" aria-label="用量时间窗">
              <button
                v-for="i in pageCount"
                :key="tokenCards[i - 1]?.key ?? i"
                type="button"
                class="dot-btn"
                :class="{ active: i - 1 === activeIdx }"
                :aria-label="tokenCards[i - 1]?.label"
                @click="goTo(i - 1)"
              />
            </div>
            <span v-if="data.stale || data.fetchedAt" class="foot faint small">
              <span v-if="data.stale">数据可能已过期</span>
              <span v-if="data.fetchedAt">{{ data.stale ? ' · ' : '' }}更新于 {{ relativeTime(data.fetchedAt) }}</span>
            </span>
          </div>
        </template>
        <template v-else>
          <div class="list">
            <div v-for="line in lines" :key="line.key" class="row">
              <span class="key muted small">{{ line.key }}</span>
              <span class="value">{{ line.text }}</span>
            </div>
          </div>
          <div class="foot faint small">
            {{ data.note }}
            <span v-if="data.fetchedAt">· 更新于 {{ relativeTime(data.fetchedAt) }}</span>
          </div>
        </template>
      </template>
    </template>
    <div v-else class="faint small">加载中…</div>
  </WidgetShell>
</template>

<style scoped>
/* ---------- 横向卡带 ---------- */
.strip {
  flex: 1;
  min-height: 0;
  display: flex;
  gap: 10px;
  overflow-x: auto;
  overflow-y: hidden;
  scroll-snap-type: x mandatory;
  scrollbar-width: none;
  cursor: grab;
  /* 两侧留白让首尾卡片也能吸附居中感，下一张露边提示可滑 */
  padding: 2px 1px 4px;
  -webkit-overflow-scrolling: touch;
}
.strip::-webkit-scrollbar {
  display: none;
}
.strip.dragging {
  cursor: grabbing;
  scroll-snap-type: none;
  user-select: none;
}
.mini {
  flex: none;
  scroll-snap-align: start;
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 5px;
  padding: 10px 12px;
  border-radius: 14px;
  background: var(--surface);
  border: 1px solid var(--border);
  backdrop-filter: blur(10px) saturate(1.3);
  -webkit-backdrop-filter: blur(10px) saturate(1.3);
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.14);
  overflow: hidden;
}
/* 尺寸适配：下一张露边（peek）提示横滑 */
.strip.size-1x1 .mini {
  flex-basis: 84%;
}
.strip.size-2x1 .mini {
  flex-basis: calc(50% - 14px);
}
.strip.size-2x2 .mini {
  flex-basis: calc(50% - 14px);
  padding: 14px 16px;
  gap: 8px;
}
.mini-head {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}
.badge {
  font-size: 10.5px;
  font-weight: 750;
  letter-spacing: 0.04em;
  color: var(--accent);
  background: var(--accent-soft);
  border-radius: 999px;
  padding: 1.5px 8px;
  line-height: 1.5;
}
/* Σ 汇总：头部右侧，卡内最醒目的数字 */
.mini-total {
  margin-left: auto;
  flex: none;
  font-size: 16.5px;
  font-weight: 800;
  line-height: 1.12;
  letter-spacing: -0.01em;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.mini-total .sigma {
  font-size: 11px;
  font-weight: 700;
  color: var(--accent);
  margin-right: 3px;
}
.strip.size-1x1 .mini-total {
  font-size: 15px;
}
.strip.size-2x2 .mini-total {
  font-size: 20px;
}
.mini-total .unit {
  font-size: 10px;
  font-weight: 600;
  color: var(--text-3);
  margin-left: 5px;
  letter-spacing: 0.03em;
}
.mini-io {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 3px 14px;
  margin: 0;
  padding-top: 6px;
  border-top: 1px solid var(--border);
  font-variant-numeric: tabular-nums;
}
.mini-io > div {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 5px;
  min-width: 0;
}
.mini-io dt {
  font-size: 10.5px;
  color: var(--text-3);
  flex: none;
}
.mini-io dd {
  margin: 0;
  font-size: 11.5px;
  font-weight: 650;
  color: var(--text-2);
  white-space: nowrap;
}
.strip.size-2x2 .mini-io dd {
  font-size: 12.5px;
}

/* ---------- 圆点 + 页脚 ---------- */
.strip-nav {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-top: 5px;
  min-height: 16px;
}
.dots {
  display: flex;
  gap: 5px;
  flex: none;
}
.dot-btn {
  width: 6px;
  height: 6px;
  padding: 0;
  border: none;
  border-radius: 999px;
  background: var(--border-strong);
  cursor: pointer;
  transition: width 0.2s ease, background 0.2s ease;
}
.dot-btn.active {
  width: 16px;
  background: var(--accent);
}
.foot {
  flex: 1;
  text-align: right;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

/* ---------- 回落列表（形状对不上时） ---------- */
.list {
  flex: 1;
  min-height: 0;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  justify-content: center;
}
.row {
  display: flex;
  align-items: baseline;
  gap: 10px;
  padding: 2.5px 0;
  font-size: 13.5px;
}
.row .key {
  flex: none;
  max-width: 40%;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.row .value {
  flex: 1;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  font-variant-numeric: tabular-nums;
}
.empty {
  display: flex;
  flex-direction: column;
  gap: 3px;
  justify-content: center;
  flex: 1;
}

@media (max-width: 760px) {
  .strip {
    overscroll-behavior-x: contain;
    scroll-padding-left: 1px;
  }
  .mini {
    padding: 9px 11px;
    gap: 4px;
  }
  .strip.size-1x1 .mini {
    flex-basis: 88%;
  }
  .strip.size-2x1 .mini,
  .strip.size-2x2 .mini {
    flex-basis: calc(50% - 12px);
  }
  .mini-total {
    font-size: 15.5px;
  }
  .strip.size-1x1 .mini-total {
    font-size: 14.5px;
  }
  /* 1x1 迷你卡内宽约 90px：藏单位，留徽标 + Σ 汇总 */
  .strip.size-1x1 .mini-total .unit {
    display: none;
  }
  .strip.size-2x2 .mini-total {
    font-size: 18px;
  }
  /* 明细两列网格：标签左、数值右，手机上也不溢出 */
  .mini-io {
    gap: 2px 10px;
    padding-top: 5px;
  }
  .mini-io dd {
    font-size: 11px;
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .strip-nav {
    margin-top: 2px;
    min-height: 24px;
  }
  /* 圆点视觉不变，命中区扩到 28x40（负边距不撑高导航行） */
  .dot-btn {
    position: relative;
    width: 28px;
    height: 40px;
    margin: -8px 0;
    background: transparent;
  }
  .dot-btn::after {
    content: '';
    position: absolute;
    left: 50%;
    top: 50%;
    width: 6px;
    height: 6px;
    border-radius: 999px;
    background: var(--border-strong);
    transform: translate(-50%, -50%);
    transition: width 0.2s ease, background 0.2s ease;
  }
  .dot-btn.active {
    width: 36px;
    background: transparent;
  }
  .dot-btn.active::after {
    width: 16px;
    background: var(--accent);
  }
  .dots {
    gap: 0;
  }
  .foot {
    font-size: 12px;
  }
  /* 手机网格行高自然：卡带按迷你卡内容定高，不再被双高格拉出空底 */
  .strip { flex: none; }
  .mini { justify-content: flex-start; line-height: 1.25; }
  .badge { flex: none; white-space: nowrap; }
  .mini-total .unit { display: none; }
  .mini-io { grid-template-columns: repeat(2, minmax(0, 1fr)); line-height: 1.25; }
  /* 2x 迷你卡内宽约 140px、每列约 65px：标签与数值同行必截断
     （截图「输入 349....」）。改标签上、数值下，数值独占列宽
     完整显示（9999.9万 约 50px）；1x1 单列保持同行。 */
  .strip.size-2x1 .mini-io > div,
  .strip.size-2x2 .mini-io > div {
    flex-direction: column;
    align-items: flex-start;
    gap: 0;
  }
  .strip.size-2x1 .mini-io dd,
  .strip.size-2x2 .mini-io dd {
    overflow: visible;
    text-overflow: clip;
  }
  .strip.size-2x2 .mini { padding: 10px 12px; gap: 5px; }
  /* 1x1 只留徽标+Σ+输入/输出：藏缓存行与页脚，数值完整不切 */
  .strip.size-1x1 .mini-io > div:nth-child(n+3) { display: none; }
  .strip.size-1x1 .mini-io { grid-template-columns: minmax(0, 1fr); }
  .strip.size-1x1 ~ .strip-nav .foot { display: none; }
  .row {
    font-size: 13px;
    min-width: 0;
  }
}
</style>
