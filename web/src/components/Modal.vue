<script setup lang="ts">
import { ref } from 'vue'
import { useModalOverlay } from '../composables/useOverlay'

withDefaults(defineProps<{ title: string; wide?: boolean }>(), { wide: false })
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
      <div class="modal-head">
        <h3>{{ title }}</h3>
        <button class="icon-btn" aria-label="关闭" @click="emit('close')">✕</button>
      </div>
      <slot />
      <div v-if="$slots.footer" class="modal-foot">
        <slot name="footer" />
      </div>
    </div>
  </div>
</template>
