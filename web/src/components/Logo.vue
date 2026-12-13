<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { logoImageSrc, logoIsImage, siteBranding } from '../composables/useSettings'

/**
 * 站点 Logo：自定义图片/emoji（设置 → 外观）优先，
 * 未设置或图片加载失败时回落内置豹爪 Logo。
 */
const props = withDefaults(defineProps<{ size?: number }>(), { size: 32 })

const failed = ref(false)
watch(
  () => siteBranding.value.logo,
  () => (failed.value = false),
)
const showImage = computed(
  () =>
    !failed.value &&
    logoIsImage(siteBranding.value.logo, siteBranding.value.logoStyle),
)
const showText = computed(
  () => !showImage.value && !!siteBranding.value.logo.trim() &&
    !logoIsImage(siteBranding.value.logo, siteBranding.value.logoStyle),
)
</script>

<template>
  <img
    v-if="showImage"
    class="site-logo-img"
    :src="logoImageSrc(siteBranding.logo)"
    alt=""
    :width="props.size"
    :height="props.size"
    @error="failed = true"
  />
  <span
    v-else-if="showText"
    class="site-logo-text"
    :style="{ fontSize: `${props.size}px`, lineHeight: 1 }"
    aria-hidden="true"
  >
    {{ siteBranding.logo }}
  </span>
  <svg v-else :width="props.size" :height="props.size" viewBox="0 0 64 64" aria-hidden="true">
    <defs>
      <linearGradient id="leo-g" x1="0" y1="0" x2="1" y2="1">
        <stop offset="0" stop-color="#f59e0b" />
        <stop offset="1" stop-color="#ea580c" />
      </linearGradient>
    </defs>
    <rect width="64" height="64" rx="16" fill="url(#leo-g)" />
    <ellipse cx="32" cy="40" rx="11" ry="9" fill="#fff" />
    <circle cx="16" cy="28" r="5.5" fill="#fff" />
    <circle cx="27" cy="21" r="5.5" fill="#fff" />
    <circle cx="39" cy="21" r="5.5" fill="#fff" />
    <circle cx="49" cy="28" r="5.5" fill="#fff" />
  </svg>
</template>

<style scoped>
.site-logo-img {
  flex: none;
  object-fit: contain;
  border-radius: 22%;
}
.site-logo-text {
  flex: none;
  display: inline-flex;
  align-items: center;
}
</style>
