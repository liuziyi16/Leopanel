<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { CardIconStyle } from '../types'

/**
 * 分组图标 / 站点 Logo 的统一渲染（与卡片图标同一套语义）：
 * text = emoji/短文字；image/online 或地址型内容 = 图片；
 * 无图标或图片加载失败时不渲染（调用方决定回落，如内置 Logo）。
 */
const props = withDefaults(
  defineProps<{
    icon: string
    iconStyle?: CardIconStyle
    /** 图片边长 / 文字字号基准（px） */
    size?: number
  }>(),
  { iconStyle: '', size: 20 },
)

const failed = ref(false)
watch(
  () => [props.icon, props.iconStyle],
  () => (failed.value = false),
)

const value = computed(() => props.icon.trim())
const isUrl = computed(
  () => value.value.startsWith('/') || /^https?:\/\//i.test(value.value),
)
const showImage = computed(
  () => !!value.value && props.iconStyle !== 'text' && isUrl.value && !failed.value,
)
const showText = computed(
  () => !!value.value && !showImage.value && !isUrl.value,
)
</script>

<template>
  <img
    v-if="showImage"
    class="panel-icon-img"
    :src="value"
    alt=""
    :width="size"
    :height="size"
    loading="lazy"
    @error="failed = true"
  />
  <span
    v-else-if="showText"
    class="panel-icon-text"
    :style="{ fontSize: `${size}px`, lineHeight: 1 }"
    aria-hidden="true"
  >
    {{ value }}
  </span>
</template>

<style scoped>
.panel-icon-img {
  flex: none;
  object-fit: contain;
  border-radius: 22%;
}
.panel-icon-text {
  flex: none;
  display: inline-flex;
  align-items: center;
}
</style>
