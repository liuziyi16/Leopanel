<script setup lang="ts">
import { ref } from 'vue'
import { useModalOverlay } from '../composables/useOverlay'

// head 形态：
// - 'close'（默认）：无标题条，只留右上角玻璃圆钮 ×。表单/列表类
//   弹窗从明确入口打开，标题只是复述动作（Jackie 反馈顶部悬浮
//   标题条丑且信息没用）；title 仍作 aria-label。headLabel 只在
//   内容本身不表明身份时用（如小组件编辑显示小组件名）。
// - 'plain'：纯文本标题、无 ×（确认框：标题是问题本身，底部
//   已有取消按钮，× 是重复入口）。
// foot 形态：默认 'plain'——普通小弹窗按钮直接排在内容下方，
// 不要玻璃背景条（Jackie 反馈小弹窗背景条蠢且丑）；只有长/
// 滚动型弹窗（内容滚、按钮需常驻）显式 foot="glass" 用悬浮
// 玻璃条。按弹窗类型显式标注而非按溢出自动判定：自动判定在
// 缩放/动态内容增减时背景条会长出来又消失、布局跳动。
withDefaults(
  defineProps<{
    title: string
    wide?: boolean
    head?: 'close' | 'plain'
    headLabel?: string
    foot?: 'plain' | 'glass'
  }>(),
  { wide: false, head: 'close', headLabel: '', foot: 'plain' },
)
const emit = defineEmits<{ close: [] }>()

const backdropEl = ref<HTMLElement | null>(null)
const overlay = useModalOverlay(() => emit('close'), backdropEl)
</script>

<template>
  <div
    ref="backdropEl"
    class="modal-backdrop"
    @mousedown="overlay.onBackdropMouseDown"
    @mouseup="overlay.onBackdropMouseUp"
  >
    <div class="modal-card" :class="{ wide }" role="dialog" aria-modal="true" :aria-label="title">
      <div v-if="head === 'close'" class="modal-close-row">
        <span v-if="headLabel" class="modal-head-label">{{ headLabel }}</span>
        <button class="modal-close-btn" aria-label="关闭" @click="emit('close')">✕</button>
      </div>
      <h3 v-else class="modal-plain-title">{{ title }}</h3>
      <slot />
      <div v-if="$slots.footer" class="modal-foot" :class="{ plain: foot === 'plain' }">
        <slot name="footer" />
      </div>
    </div>
  </div>
</template>
