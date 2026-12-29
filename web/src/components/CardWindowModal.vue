<script setup lang="ts">
import { useModalOverlay } from '../composables/useOverlay'
import { computed, onUnmounted, reactive, ref } from 'vue'
import { normalizeUrl } from '../utils'

/**
 * 页内小窗口：iframe 打开卡片地址。标题栏可拖动、右下角可缩放；
 * 移动端基本全屏。部分站点用 X-Frame-Options / CSP 禁止嵌入，
 * 此时 iframe 会空白——底部提示 + 「新标签页打开」兜底。
 */
const props = defineProps<{ name: string; url: string }>()
const emit = defineEmits<{ close: [] }>()

/** 仅 http/https 可进 iframe / 新标签（协议白名单） */
const safeUrl = computed(() => normalizeUrl(props.url))
const sandbox = computed(() => {
  let sameOrigin = false
  try {
    sameOrigin = !!safeUrl.value && new URL(safeUrl.value).origin === window.location.origin
  } catch { /* ignore */ }
  // 与面板同源时去掉 allow-same-origin，防嵌入页脚本摘掉 sandbox/触达父页；
  // 自托管服务（不同端口=不同源）保留，登录态/存储照常
  return sameOrigin
    ? 'allow-scripts allow-forms allow-popups allow-downloads'
    : 'allow-scripts allow-same-origin allow-forms allow-popups allow-downloads'
})
const frameKey = ref(0)
const loaded = ref(false)

// 窗口几何：初始 ~90vw × 85vh 居中（移动端留小边距）
const box = reactive({ x: 0, y: 0, w: 0, h: 0 })
function resetBox() {
  const vw = window.innerWidth
  const vh = window.innerHeight
  box.w = Math.min(vw * 0.92, 1280)
  box.h = vh * 0.86
  box.x = (vw - box.w) / 2
  box.y = (vh - box.h) / 2
}
resetBox()

type DragMode = 'move' | 'resize' | null
let dragMode: DragMode = null
let dragStart = { px: 0, py: 0, x: 0, y: 0, w: 0, h: 0 }

function startDrag(mode: Exclude<DragMode, null>, e: PointerEvent) {
  if ((e.target as HTMLElement).closest('button')) return
  dragMode = mode
  dragStart = { px: e.clientX, py: e.clientY, x: box.x, y: box.y, w: box.w, h: box.h }
  window.addEventListener('pointermove', onDragMove)
  window.addEventListener('pointerup', endDrag, { once: true })
}
function onDragMove(e: PointerEvent) {
  if (!dragMode) return
  const dx = e.clientX - dragStart.px
  const dy = e.clientY - dragStart.py
  if (dragMode === 'move') {
    box.x = Math.min(Math.max(dragStart.x + dx, -box.w + 120), window.innerWidth - 80)
    box.y = Math.min(Math.max(dragStart.y + dy, 0), window.innerHeight - 48)
  } else {
    box.w = Math.min(Math.max(dragStart.w + dx, 320), window.innerWidth - box.x)
    box.h = Math.min(Math.max(dragStart.h + dy, 240), window.innerHeight - box.y)
  }
}
function endDrag() {
  dragMode = null
  window.removeEventListener('pointermove', onDragMove)
}

function refresh() {
  loaded.value = false
  frameKey.value += 1
}
function openInNewTab() {
  if (safeUrl.value) window.open(safeUrl.value, '_blank', 'noopener')
}
const backdropEl = ref<HTMLElement | null>(null)
const overlay = useModalOverlay(() => emit('close'), backdropEl)
onUnmounted(() => {
  endDrag()
})
</script>

<template>
  <Teleport to="body">
    <div ref="backdropEl" class="card-window-backdrop" @mousedown="overlay.onBackdropMouseDown" @mouseup="overlay.onBackdropMouseUp">
      <div
        class="card-window"
        role="dialog"
        aria-modal="true"
        :aria-label="name"
        :style="{ left: `${box.x}px`, top: `${box.y}px`, width: `${box.w}px`, height: `${box.h}px` }"
      >
        <div class="card-window-head" @pointerdown="startDrag('move', $event)">
          <span class="card-window-title" :title="url">{{ name }}</span>
          <span class="card-window-actions">
            <button class="icon-btn" title="刷新" aria-label="刷新" @click="refresh">↻</button>
            <button class="icon-btn" title="在新标签页打开" aria-label="在新标签页打开" @click="openInNewTab">
              ↗
            </button>
            <button class="icon-btn" title="关闭（Esc）" aria-label="关闭" @click="emit('close')">✕</button>
          </span>
        </div>
        <div class="card-window-body">
          <div v-if="!loaded" class="card-window-loading"><span class="spinner" /> 加载中…</div>
          <!-- sandbox 最小集：自托管服务需要脚本/同源存储/表单/弹窗/下载；
               不给 allow-top-navigation，防嵌入页劫持面板跳转 -->
          <iframe
            v-if="safeUrl"
            :key="frameKey"
            :src="safeUrl"
            :title="name"
            :sandbox="sandbox"
            referrerpolicy="no-referrer"
            @load="loaded = true"
          />
          <div v-else class="card-window-loading">地址协议不受支持（仅 http/https）</div>
        </div>
        <div class="card-window-foot">
          <span>若页面空白，该站点可能禁止页内嵌入。</span>
          <button class="btn btn-sm" @click="openInNewTab">在新标签页打开</button>
        </div>
        <div
          class="card-window-resize"
          aria-hidden="true"
          @pointerdown="startDrag('resize', $event)"
        />
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.card-window-backdrop {
  position: fixed;
  inset: 0;
  z-index: 400;
  background: rgba(0, 0, 0, 0.45);
  backdrop-filter: blur(3px);
}
.card-window {
  position: fixed;
  display: flex;
  flex-direction: column;
  border-radius: 14px;
  overflow: hidden;
  background: var(--surface-solid);
  border: 1px solid var(--border-strong);
  box-shadow: var(--shadow-lg);
}
.card-window-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 8px 10px 8px 16px;
  border-bottom: 1px solid var(--border);
  cursor: grab;
  user-select: none;
  touch-action: none;
  flex: none;
}
.card-window-head:active {
  cursor: grabbing;
}
.card-window-title {
  font-weight: 650;
  font-size: 14.5px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.card-window-actions {
  display: flex;
  gap: 2px;
  flex: none;
}
.card-window-actions .icon-btn {
  width: 34px;
  height: 34px;
  font-size: 15px;
}
.card-window-body {
  position: relative;
  flex: 1;
  min-height: 0;
  background: #fff;
}
.card-window-body iframe {
  width: 100%;
  height: 100%;
  border: none;
  display: block;
}
.card-window-loading {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  color: var(--text-3);
  font-size: 13.5px;
  pointer-events: none;
}
.card-window-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 8px 12px 8px 16px;
  border-top: 1px solid var(--border);
  color: var(--text-3);
  font-size: 12.5px;
  flex: none;
}
.card-window-resize {
  position: absolute;
  right: 0;
  bottom: 0;
  width: 22px;
  height: 22px;
  cursor: nwse-resize;
  touch-action: none;
}
.card-window-resize::after {
  content: '';
  position: absolute;
  right: 5px;
  bottom: 5px;
  width: 10px;
  height: 10px;
  border-right: 2px solid var(--text-3);
  border-bottom: 2px solid var(--text-3);
  border-bottom-right-radius: 4px;
  opacity: 0.7;
}
@media (max-width: 720px) {
  .card-window-foot {
    font-size: 12px;
  }
  .card-window-actions .icon-btn {
    width: 40px;
    height: 40px;
  }
}
</style>
