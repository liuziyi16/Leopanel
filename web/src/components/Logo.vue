<script setup lang="ts">
withDefaults(defineProps<{ size?: number }>(), { size: 32 })
</script>

<template>
  <svg :width="size" :height="size" viewBox="0 0 64 64" aria-hidden="true">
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
