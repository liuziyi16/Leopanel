<script setup lang="ts">
import Modal from './Modal.vue'

withDefaults(
  defineProps<{
    title: string
    message: string
    confirmText?: string
    cancelText?: string
    busy?: boolean
  }>(),
  { confirmText: '删除', cancelText: '取消', busy: false },
)
const emit = defineEmits<{ confirm: []; cancel: [] }>()
</script>

<template>
  <Modal head="plain" :title="title" @close="emit('cancel')">
    <p class="muted" style="margin: 0">{{ message }}</p>
    <template #footer>
      <button class="btn" :disabled="busy" @click="emit('cancel')">{{ cancelText }}</button>
      <button class="btn btn-danger" :disabled="busy" @click="emit('confirm')">
        <span v-if="busy" class="spinner" />
        {{ confirmText }}
      </button>
    </template>
  </Modal>
</template>

<style scoped>
/* 短弹窗不滚动：脚条不需要长表单的滚动预留间距 */
:deep(.modal-foot) {
  margin-top: 20px;
}
</style>
