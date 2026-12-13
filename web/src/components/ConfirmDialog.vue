<script setup lang="ts">
import Modal from './Modal.vue'

withDefaults(
  defineProps<{ title: string; message: string; confirmText?: string; busy?: boolean }>(),
  { confirmText: '删除', busy: false },
)
const emit = defineEmits<{ confirm: []; cancel: [] }>()
</script>

<template>
  <Modal :title="title" @close="emit('cancel')">
    <p class="muted" style="margin: 0">{{ message }}</p>
    <template #footer>
      <button class="btn" :disabled="busy" @click="emit('cancel')">取消</button>
      <button class="btn btn-danger" :disabled="busy" @click="emit('confirm')">
        <span v-if="busy" class="spinner" />
        {{ confirmText }}
      </button>
    </template>
  </Modal>
</template>
