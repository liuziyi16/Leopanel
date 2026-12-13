<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import Modal from './Modal.vue'
import type { Card, CardInput, Group } from '../types'

const props = defineProps<{
  card: Card | null
  groups: Group[]
  defaultGroupId: number | null
}>()
const emit = defineEmits<{
  save: [input: CardInput, id: number | null]
  close: []
}>()

const form = reactive<CardInput>({
  groupId: 0,
  name: '',
  icon: '',
  lanUrl: '',
  wanUrl: '',
  note: '',
})
const error = ref('')

watch(
  () => props.card,
  (card) => {
    error.value = ''
    if (card) {
      Object.assign(form, {
        groupId: card.groupId,
        name: card.name,
        icon: card.icon,
        lanUrl: card.lanUrl,
        wanUrl: card.wanUrl,
        note: card.note,
      })
    } else {
      Object.assign(form, {
        groupId: props.defaultGroupId ?? props.groups[0]?.id ?? 0,
        name: '',
        icon: '',
        lanUrl: '',
        wanUrl: '',
        note: '',
      })
    }
  },
  { immediate: true },
)

function submit() {
  if (!form.name.trim()) {
    error.value = '请填写名称'
    return
  }
  if (!form.groupId) {
    error.value = '请选择所属分组'
    return
  }
  emit(
    'save',
    {
      groupId: form.groupId,
      name: form.name.trim(),
      icon: form.icon.trim(),
      lanUrl: form.lanUrl.trim(),
      wanUrl: form.wanUrl.trim(),
      note: form.note.trim(),
    },
    props.card?.id ?? null,
  )
}
</script>

<template>
  <Modal :title="card ? '编辑卡片' : '添加卡片'" @close="emit('close')">
    <form @submit.prevent="submit">
      <div class="form-row">
        <label class="field">
          <span>名称</span>
          <input v-model="form.name" placeholder="如：群晖 DSM" autofocus />
        </label>
        <label class="field">
          <span>图标（emoji，可空）</span>
          <input v-model="form.icon" placeholder="留空显示首字母" maxlength="8" />
        </label>
      </div>
      <label class="field">
        <span>内网地址</span>
        <input v-model="form.lanUrl" placeholder="http://192.168.1.10:5000" />
      </label>
      <label class="field">
        <span>外网 / Tailscale 地址</span>
        <input v-model="form.wanUrl" placeholder="http://ds923plus:5000（留空则两边共用内网地址）" />
      </label>
      <div class="form-row">
        <label class="field">
          <span>所属分组</span>
          <select v-model.number="form.groupId">
            <option v-for="g in groups" :key="g.id" :value="g.id">{{ g.name }}</option>
          </select>
        </label>
        <label class="field">
          <span>备注</span>
          <input v-model="form.note" placeholder="卡片下方小字，可空" />
        </label>
      </div>
      <p v-if="error" class="form-error">{{ error }}</p>
      <div class="modal-foot">
        <button type="button" class="btn" @click="emit('close')">取消</button>
        <button type="submit" class="btn btn-primary">保存</button>
      </div>
    </form>
  </Modal>
</template>
