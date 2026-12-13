<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { errorText, toast } from '../composables/useToast'
import { normalizeUrl } from '../utils'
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
const autoIcon = ref(true)
const fetchingIcon = ref(false)
const iconPreviewFailed = ref(false)
const iconIsUrl = computed(
  () => form.icon.startsWith('/') || /^https?:\/\//i.test(form.icon.trim()),
)

watch(
  () => props.card,
  (card) => {
    error.value = ''
    iconPreviewFailed.value = false
    autoIcon.value = !card?.icon || card.icon.startsWith('/api/site-icon')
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

async function fetchIcon(): Promise<boolean> {
  const target = normalizeUrl(form.lanUrl || form.wanUrl)
  if (!target) {
    error.value = '先填写内网或外网地址，再获取站点图标'
    return false
  }
  fetchingIcon.value = true
  try {
    const result = await api.fetchSiteIcon(target)
    form.icon = result.iconUrl
    iconPreviewFailed.value = false
    toast.success(result.stale ? '已沿用缓存的站点图标' : '站点图标已获取')
    return true
  } catch (e) {
    toast.error(`获取站点图标失败：${errorText(e)}`)
    return false
  } finally {
    fetchingIcon.value = false
  }
}

async function submit() {
  if (!form.name.trim()) {
    error.value = '请填写名称'
    return
  }
  if (!form.groupId) {
    error.value = '请选择所属分组'
    return
  }
  // 自动获取开启且没填 emoji 时，保存前抓一次站点图标；
  // 抓取失败不阻塞保存，卡片显示时还会自动重试并回落首字母。
  if (autoIcon.value && !form.icon.trim()) {
    await fetchIcon()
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
        <div class="field">
          <span>图标</span>
          <div class="icon-row">
            <span v-if="iconIsUrl && !iconPreviewFailed" class="icon-preview">
              <img :src="form.icon" alt="" @error="iconPreviewFailed = true" />
            </span>
            <input
              v-model="form.icon"
              placeholder="emoji / 图标地址，留空自动获取"
              @input="iconPreviewFailed = false"
            />
          </div>
          <div class="icon-actions">
            <label class="auto-icon">
              <button
                type="button"
                class="switch"
                :class="{ on: autoIcon }"
                aria-label="自动获取站点图标"
                @click="autoIcon = !autoIcon"
              />
              自动获取站点图标
            </label>
            <button
              type="button"
              class="btn btn-sm"
              :disabled="fetchingIcon"
              @click="fetchIcon"
            >
              <span v-if="fetchingIcon" class="spinner" />
              获取站点图标
            </button>
          </div>
        </div>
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

<style scoped>
.icon-row {
  display: flex;
  align-items: center;
  gap: 8px;
}
.icon-preview {
  flex: none;
  width: 38px;
  height: 38px;
  border-radius: 10px;
  background: var(--chip-bg);
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
}
.icon-preview img {
  width: 100%;
  height: 100%;
  object-fit: contain;
  padding: 4px;
}
.icon-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-top: 8px;
}
.auto-icon {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  color: var(--text-2);
}
</style>
