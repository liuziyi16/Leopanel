<script setup lang="ts">
import { addressKindLabel, MAX_OTHER_URLS } from '../utils'

/** 其他地址列表编辑器：任意增减行（最多 MAX_OTHER_URLS），每行实时
 * 分类标签。卡片/服务/简报 widget 共用。空行保存时由调用方清理。 */
const props = withDefaults(
  defineProps<{
    modelValue: string[]
    label?: string
    placeholder?: string
    fetchable?: boolean
    fetchingIndex?: number
  }>(),
  { label: '其他地址', placeholder: '域名 https://… 或 Tailscale http://100.…', fetchable: false, fetchingIndex: -1 },
)
const emit = defineEmits<{
  'update:modelValue': [value: string[]]
  blur: []
  fetch: [url: string, index: number]
}>()

function setRow(i: number, value: string) {
  const next = [...props.modelValue]
  next[i] = value
  emit('update:modelValue', next)
}
function addRow() {
  if (props.modelValue.length >= MAX_OTHER_URLS) return
  emit('update:modelValue', [...props.modelValue, ''])
}
function removeRow(i: number) {
  const next = props.modelValue.filter((_, j) => j !== i)
  emit('update:modelValue', next.length ? next : [''])
}
</script>

<template>
  <div class="field other-urls">
    <div v-for="(url, i) in modelValue" :key="i" class="other-row-wrap">
      <span class="other-label">
        {{ label }}{{ modelValue.length > 1 ? ` ${i + 1}` : '' }}
        <span v-if="addressKindLabel(url)" class="chip addr-kind">{{ addressKindLabel(url) }}</span>
      </span>
      <div class="address-row">
        <input
          :value="url"
          :placeholder="placeholder"
          inputmode="url"
          @input="setRow(i, ($event.target as HTMLInputElement).value)"
          @blur="emit('blur')"
        />
        <button
          v-if="fetchable"
          type="button"
          class="btn address-fetch"
          :disabled="!url.trim() || fetchingIndex >= 0"
          @click="emit('fetch', url, i)"
        >
          <span v-if="fetchingIndex === i" class="spinner" />获取图标
        </button>
        <button
          type="button"
          class="btn other-remove"
          :aria-label="`删除${label} ${i + 1}`"
          title="删除这一行"
          @click="removeRow(i)"
        >
          ×
        </button>
      </div>
    </div>
    <button
      v-if="modelValue.length < MAX_OTHER_URLS"
      type="button"
      class="link-btn other-add"
      @click="addRow"
    >
      ＋ 再加一个其他地址（如域名、Tailscale、备用域名都要）
    </button>
    <p v-else class="field-hint">其他地址最多 {{ MAX_OTHER_URLS }} 个</p>
  </div>
</template>

<style scoped>
.other-urls {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.other-row-wrap {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}
.other-label {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}
.address-row {
  display: flex;
  gap: 8px;
  min-width: 0;
}
.address-row input {
  flex: 1;
  min-width: 0;
}
.other-remove {
  flex: none;
  width: 38px;
  padding: 0;
  font-size: 16px;
}
.other-add {
  align-self: flex-start;
}
@media (max-width: 760px) {
  .address-fetch {
    padding: 0 10px;
  }
}
</style>
