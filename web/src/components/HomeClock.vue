<script setup lang="ts">
// 首页问候/时钟隔离组件：秒级 tick 只重渲染这一小块，不带动整个 HomeView
import { useClock } from '../composables/useClock'

const { greeting, dateText, timeText } = useClock()
</script>

<template>
  <div class="hero-text">
    <h1>{{ greeting }}</h1>
    <p class="muted">
      {{ dateText }} · <span class="clock">{{ timeText }}</span>
    </p>
  </div>
</template>

<style scoped>
.hero-text h1 {
  margin: 0;
  font-size: 30px;
  font-weight: 700;
  letter-spacing: 0.01em;
}
.hero-text p {
  margin: 4px 0 0;
  font-size: 14.5px;
}
.clock {
  font-variant-numeric: tabular-nums;
}
@media (max-width: 720px) {
  .hero-text h1 {
    font-size: 24px;
  }
}
</style>
