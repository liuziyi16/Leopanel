<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'

/**
 * 全局悬浮提示：卡片/Docker/日历等悬停信息统一渲染到 body 顶层
 * （fixed 定位），不再局限在卡片内——卡片 overflow:hidden、
 * 小组件滚动容器、相邻卡片层叠都裁不掉它，信息完整展示。
 *
 * 触发约定（事件委托，无需各组件接线）：
 * - `.dyn-status-host` 悬停/聚焦：取内部 `.dyn-status[data-status]`
 *   的状态文案，锚点为状态点（导航卡健康/容器点、紧凑书签、
 *   Docker 容器、HA/Emby 在线点）；host 带 .editing 时抑制
 *   （编辑操作条盖住状态点，与旧 pill 行为一致）。
 * - `[data-float-tip]` 悬停/聚焦：取属性文案，锚点为元素本身
 *   （日历日期格、Docker 容器卡的名称·镜像·状态）。
 * 仅桌面悬停设备（hover:hover 且 >720px）生效，触屏/手机不弹。
 * 位置：优先锚点上方居中，上方不够翻到下方；水平钳制在视口内，
 * 边缘卡片自动向内对齐。滚动/缩放/点击即隐藏，避免漂移。
 */
const text = ref('')
const tipEl = ref<HTMLElement | null>(null)
const style = ref<Record<string, string>>({ visibility: 'hidden' })

let anchor: HTMLElement | null = null
let host: HTMLElement | null = null

function enabled(): boolean {
  return window.matchMedia('(hover: hover) and (min-width: 721px)').matches
}

function resolve(target: EventTarget | null): { host: HTMLElement; anchor: HTMLElement; text: string } | null {
  if (!(target instanceof Element)) return null
  const floatHost = target.closest<HTMLElement>('[data-float-tip]')
  if (floatHost?.dataset.floatTip && !floatHost.classList.contains('editing')) {
    return { host: floatHost, anchor: floatHost, text: floatHost.dataset.floatTip }
  }
  const statusHost = target.closest<HTMLElement>('.dyn-status-host')
  if (!statusHost || statusHost.classList.contains('editing')) return null
  const dot = statusHost.querySelector<HTMLElement>('.dyn-status[data-status]')
  const status = dot?.dataset.status
  if (!dot || !status) return null
  return { host: statusHost, anchor: dot, text: status }
}

async function place() {
  await nextTick()
  const el = tipEl.value
  if (!el || !anchor || !text.value) return
  const a = anchor.getBoundingClientRect()
  const w = el.offsetWidth
  const h = el.offsetHeight
  const margin = 8
  const gap = 8
  // 水平：锚点居中，钳制进视口（边缘卡向内对齐）
  let left = a.left + a.width / 2 - w / 2
  left = Math.max(margin, Math.min(left, window.innerWidth - w - margin))
  // 垂直：优先上方，放不下翻下方
  let top = a.top - h - gap
  if (top < margin) top = a.bottom + gap
  top = Math.max(margin, Math.min(top, window.innerHeight - h - margin))
  style.value = { left: `${left}px`, top: `${top}px`, visibility: 'visible' }
}

function show(found: { host: HTMLElement; anchor: HTMLElement; text: string }) {
  host = found.host
  anchor = found.anchor
  if (text.value !== found.text) {
    text.value = found.text
    style.value = { visibility: 'hidden' }
  }
  void place()
}

function hide() {
  host = null
  anchor = null
  text.value = ''
  style.value = { visibility: 'hidden' }
}

function onOver(e: MouseEvent) {
  if (!enabled()) return
  const found = resolve(e.target)
  if (found) {
    if (found.host !== host || found.text !== text.value) show(found)
  } else if (host && !host.contains(e.target as Node)) {
    hide()
  }
}

function onOut(e: MouseEvent) {
  if (!host) return
  const next = e.relatedTarget
  if (next instanceof Node && host.contains(next)) return
  hide()
}

function onFocusIn(e: FocusEvent) {
  if (!enabled()) return
  const found = resolve(e.target)
  if (found) show(found)
}

function onFocusOut(e: FocusEvent) {
  if (!host) return
  const next = e.relatedTarget
  if (next instanceof Node && host.contains(next)) return
  hide()
}

onMounted(() => {
  document.addEventListener('mouseover', onOver)
  document.addEventListener('mouseout', onOut)
  document.addEventListener('focusin', onFocusIn)
  document.addEventListener('focusout', onFocusOut)
  document.addEventListener('scroll', hide, true)
  window.addEventListener('resize', hide)
  document.addEventListener('pointerdown', hide, true)
})
onBeforeUnmount(() => {
  document.removeEventListener('mouseover', onOver)
  document.removeEventListener('mouseout', onOut)
  document.removeEventListener('focusin', onFocusIn)
  document.removeEventListener('focusout', onFocusOut)
  document.removeEventListener('scroll', hide, true)
  window.removeEventListener('resize', hide)
  document.removeEventListener('pointerdown', hide, true)
})
</script>

<template>
  <Teleport to="body">
    <div v-if="text" ref="tipEl" class="floating-tip" :style="style" aria-hidden="true">
      {{ text }}
    </div>
  </Teleport>
</template>

<style scoped>
.floating-tip {
  position: fixed;
  z-index: 95; /* 高于顶栏(60)与相邻卡片，低于弹窗(100) */
  max-width: min(320px, 90vw);
  max-height: 60dvh;
  overflow: auto;
  padding: 5px 10px;
  border: 1px solid var(--border-strong);
  border-radius: 10px;
  background: var(--surface-solid);
  box-shadow: var(--shadow);
  color: var(--text);
  font-size: 12px;
  font-weight: 550;
  line-height: 1.45;
  overflow-wrap: anywhere;
  pointer-events: none;
}
@media (prefers-reduced-motion: no-preference) {
  .floating-tip {
    animation: floating-tip-in 0.14s ease;
  }
  @keyframes floating-tip-in {
    from {
      opacity: 0;
    }
    to {
      opacity: 1;
    }
  }
}
</style>
