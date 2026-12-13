<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { errorText, toast } from '../composables/useToast'
import type { CardIcon, CardIconStyle, IconifyIcon } from '../types'
import { isImeComposing } from '../utils'
import PanelIcon from './PanelIcon.vue'

/**
 * 图标选择器（分组图标 / 站点 Logo 共用，复用卡片图标系统）：
 * 文字（emoji）/ 图片（URL、图库、本地上传）/ Iconify 在线搜索。
 * icon 为空 = 无图标（调用方回落默认样式）。
 */
const props = withDefaults(
  defineProps<{
    icon: string
    iconStyle: CardIconStyle
    /** 无图标时的提示，如「不设置则不显示图标」 */
    emptyHint?: string
  }>(),
  { emptyHint: '留空 = 不设置图标' },
)
const emit = defineEmits<{
  'update:icon': [icon: string]
  'update:iconStyle': [style: CardIconStyle]
}>()

type IconTab = Exclude<CardIconStyle, ''>

function inferTab(icon: string, style: CardIconStyle): IconTab {
  if (style) return style
  const v = icon.trim()
  if (!v) return 'text'
  if (v.startsWith('/api/iconify/')) return 'online'
  if (v.startsWith('/') || /^https?:\/\//i.test(v)) return 'image'
  return 'text'
}

const tab = ref<IconTab>(inferTab(props.icon, props.iconStyle))
/** 三种风格各自记住填过的值，切 tab 不丢（同卡片编辑器） */
const stash = reactive<Record<IconTab, string>>({ text: '', image: '', online: '' })
stash[tab.value] = props.icon

function setIcon(value: string) {
  stash[tab.value] = value
  emit('update:icon', value)
  emit('update:iconStyle', value.trim() ? tab.value : '')
}

function switchTab(next: IconTab) {
  if (next === tab.value) return
  stash[tab.value] = props.icon
  tab.value = next
  emit('update:icon', stash[next])
  emit('update:iconStyle', stash[next].trim() ? next : '')
}

function clearIcon() {
  stash.text = stash.image = stash.online = ''
  emit('update:icon', '')
  emit('update:iconStyle', '')
}

// 外部值变化（如设置页加载完成）时同步 tab 与暂存
watch(
  () => [props.icon, props.iconStyle] as const,
  ([icon, style]) => {
    if (icon === stash[tab.value] && (style === tab.value || !icon.trim())) return
    tab.value = inferTab(icon, style)
    stash[tab.value] = icon
  },
)

const previewIcon = computed(() => props.icon.trim())

/* ---------- 图片：图库 + 上传（复用卡片图标接口） ---------- */
const galleryOpen = ref(false)
const galleryLoading = ref(false)
const galleryIcons = ref<CardIcon[]>([])
const galleryError = ref('')
const uploading = ref(false)
const fileInput = ref<HTMLInputElement | null>(null)

async function toggleGallery() {
  galleryOpen.value = !galleryOpen.value
  if (!galleryOpen.value || galleryIcons.value.length) return
  galleryLoading.value = true
  galleryError.value = ''
  try {
    const res = await api.listCardIcons()
    galleryIcons.value = res.icons ?? []
  } catch (e) {
    galleryError.value = errorText(e)
  } finally {
    galleryLoading.value = false
  }
}

async function onUploadFile(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  uploading.value = true
  try {
    const res = await api.uploadCardIcon(file)
    setIcon(res.iconUrl)
    if (!galleryIcons.value.some((i) => i.url === res.iconUrl))
      galleryIcons.value.unshift({ url: res.iconUrl, name: file.name })
    toast.success('图标已上传')
  } catch (err) {
    toast.error(`上传图标失败：${errorText(err)}`)
  } finally {
    uploading.value = false
  }
}

/* ---------- Iconify 在线搜索（后端代理 + 缓存） ---------- */
const iconifyQuery = ref('')
const iconifyLoading = ref(false)
const iconifyResults = ref<IconifyIcon[]>([])
const iconifyError = ref('')
const iconifySearched = ref(false)

async function searchIconify() {
  const q = iconifyQuery.value.trim()
  if (!q || iconifyLoading.value) return
  iconifyLoading.value = true
  iconifyError.value = ''
  try {
    const res = await api.iconifySearch(q)
    iconifyResults.value = res.icons ?? []
    iconifySearched.value = true
  } catch (e) {
    iconifyResults.value = []
    iconifySearched.value = true
    iconifyError.value = errorText(e)
  } finally {
    iconifyLoading.value = false
  }
}
</script>

<template>
  <div class="icon-picker" @keydown.enter="isImeComposing($event) && $event.preventDefault()">
    <div class="picker-head">
      <div class="segmented" role="group" aria-label="图标风格">
        <button type="button" :class="{ active: tab === 'text' }" @click="switchTab('text')">
          文字
        </button>
        <button type="button" :class="{ active: tab === 'image' }" @click="switchTab('image')">
          图片
        </button>
        <button type="button" :class="{ active: tab === 'online' }" @click="switchTab('online')">
          Iconify
        </button>
      </div>
      <span v-if="previewIcon" class="picker-preview" title="当前图标">
        <PanelIcon :icon="icon" :icon-style="iconStyle" :size="22" />
      </span>
      <button v-if="previewIcon" type="button" class="btn btn-sm btn-ghost" @click="clearIcon">
        清除
      </button>
    </div>

    <div v-if="tab === 'text'" class="picker-panel">
      <input
        :value="icon"
        maxlength="16"
        placeholder="输入 emoji 或短文字，如 🐳 / 家"
        @input="setIcon(($event.target as HTMLInputElement).value)"
      />
      <p class="field-hint">显示在图标位置，emoji 或 1–4 个字效果最好。{{ emptyHint }}。</p>
    </div>

    <div v-else-if="tab === 'image'" class="picker-panel">
      <div class="picker-row">
        <input
          :value="icon"
          placeholder="图像地址，如 https://… 或从图库选 / 本地上传"
          @input="setIcon(($event.target as HTMLInputElement).value)"
        />
        <button
          type="button"
          class="btn"
          :class="{ 'btn-primary': galleryOpen }"
          @click="toggleGallery"
        >
          图库
        </button>
        <button type="button" class="btn" :disabled="uploading" @click="fileInput?.click()">
          <span v-if="uploading" class="spinner" />
          本地上传
        </button>
        <input
          ref="fileInput"
          type="file"
          accept="image/*"
          class="hidden-file"
          @change="onUploadFile"
        />
      </div>
      <div v-if="galleryOpen" class="gallery">
        <p v-if="galleryLoading" class="gallery-empty"><span class="spinner" /> 加载图库…</p>
        <p v-else-if="galleryError" class="gallery-empty">图库加载失败：{{ galleryError }}</p>
        <p v-else-if="!galleryIcons.length" class="gallery-empty">
          图库还是空的，本地上传一张后会出现在这里
        </p>
        <div v-else class="gallery-grid">
          <button
            v-for="item in galleryIcons"
            :key="item.url"
            type="button"
            class="gallery-item"
            :class="{ active: icon === item.url }"
            :title="item.name"
            @click="setIcon(item.url)"
          >
            <img :src="item.url" :alt="item.name" loading="lazy" />
          </button>
        </div>
      </div>
      <p class="field-hint">{{ emptyHint }}。</p>
    </div>

    <div v-else class="picker-panel">
      <div class="picker-row">
        <input
          v-model="iconifyQuery"
          placeholder="搜 Iconify 在线图标，如 home / server / docker"
          @keydown.enter.prevent="!isImeComposing($event) && searchIconify()"
        />
        <button
          type="button"
          class="btn"
          :disabled="!iconifyQuery.trim() || iconifyLoading"
          @click="searchIconify"
        >
          <span v-if="iconifyLoading" class="spinner" />
          搜索图标
        </button>
      </div>
      <p v-if="iconifyError" class="field-hint picker-error">
        Iconify 搜索失败：{{ iconifyError }}（面板离线时不可用，已选图标不受影响）
      </p>
      <p v-else-if="iconifySearched && !iconifyResults.length && !iconifyLoading" class="field-hint">
        没搜到匹配图标，换个英文关键词试试。
      </p>
      <div v-else-if="iconifyResults.length" class="gallery">
        <div class="gallery-grid">
          <button
            v-for="item in iconifyResults"
            :key="item.name"
            type="button"
            class="gallery-item"
            :class="{ active: icon === item.url }"
            :title="item.name"
            @click="setIcon(item.url)"
          >
            <img :src="item.url" :alt="item.name" loading="lazy" />
          </button>
        </div>
      </div>
      <p class="field-hint">选中的图标会缓存在面板本地，离线也能显示。{{ emptyHint }}。</p>
    </div>
  </div>
</template>

<style scoped>
.picker-head {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 10px;
  flex-wrap: wrap;
}
.picker-preview {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 36px;
  height: 36px;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--chip-bg);
}
.picker-row {
  display: flex;
  gap: 8px;
}
.picker-row input {
  flex: 1;
  min-width: 0;
}
.hidden-file {
  display: none;
}
.gallery {
  margin-top: 10px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  padding: 10px;
  background: var(--chip-bg);
}
.gallery-empty {
  margin: 4px 2px;
  font-size: 13px;
  color: var(--text-3);
}
.gallery-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(52px, 1fr));
  gap: 8px;
  max-height: 220px;
  overflow-y: auto;
}
.gallery-item {
  aspect-ratio: 1;
  border: 2px solid transparent;
  border-radius: 10px;
  background: var(--surface-solid);
  padding: 6px;
  display: flex;
  align-items: center;
  justify-content: center;
}
.gallery-item:hover {
  border-color: var(--border-strong);
}
.gallery-item.active {
  border-color: var(--accent);
}
.gallery-item img {
  max-width: 100%;
  max-height: 100%;
  object-fit: contain;
}
.picker-error {
  color: var(--red);
}
@media (max-width: 720px) {
  .picker-row {
    flex-wrap: wrap;
  }
  .picker-row input {
    flex-basis: 100%;
    min-height: 42px;
  }
  .picker-row .btn {
    flex: 1;
    min-height: 40px;
  }
  .picker-head .segmented {
    flex: 1;
    display: flex;
  }
  .picker-head .segmented button {
    flex: 1;
    min-height: 38px;
  }
}
</style>
