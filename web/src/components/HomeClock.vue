<script setup lang="ts">
// 首页问候/时钟隔离组件：秒级 tick 只重渲染这一小块，不带动整个 HomeView。
// 左上角时间日期放大加粗：大时钟 + 星期日期 + 农历小字。
import { computed } from 'vue'
import { useClock } from '../composables/useClock'
import { toLunar } from '../lunar'

const { now, greeting, greetingSpecial } = useClock()

const pad = (n: number) => String(n).padStart(2, '0')
const WEEKDAYS = ['星期日', '星期一', '星期二', '星期三', '星期四', '星期五', '星期六']

const timeMain = computed(() => `${pad(now.value.getHours())}:${pad(now.value.getMinutes())}`)
const timeSec = computed(() => pad(now.value.getSeconds()))
const dateText = computed(
  () =>
    `${now.value.getFullYear()}年${now.value.getMonth() + 1}月${now.value.getDate()}日 ${WEEKDAYS[now.value.getDay()]}`,
)
const lunarText = computed(() => {
  const lunar = toLunar(now.value)
  return lunar ? `农历${lunar.full}` : ''
})
</script>

<template>
  <div class="hero-text">
    <div class="clock-row">
      <h1 class="clock" aria-label="当前时间">
        {{ timeMain }}<span class="clock-sec">:{{ timeSec }}</span>
      </h1>
      <p class="greeting" :class="{ special: greetingSpecial }">{{ greeting }}</p>
    </div>
    <p class="date-line">
      <span class="date-main">{{ dateText }}</span>
      <span v-if="lunarText" class="date-lunar">{{ lunarText }}</span>
    </p>
  </div>
</template>

<style scoped>
.hero-text {
  display: flex;
  flex-direction: column;
  justify-content: center;
  min-width: 0;
}
.clock-row {
  display: flex;
  align-items: baseline;
  gap: 2px 14px;
  flex-wrap: wrap;
  min-width: 0;
}
.greeting {
  margin: 0;
  font-size: 15px;
  font-weight: 600;
  /* 暖灰陶土：accent 少量掺入次级文字色，保留一点暖意但不扎眼；
     --text-2 随浅/深主题切换，壁纸下靠下方柔和阴影保可读 */
  color: var(--text-2);
  color: color-mix(in srgb, var(--accent) 26%, var(--text-2));
  letter-spacing: 0.08em;
  white-space: nowrap;
}
/* 节气/节日长问候：桌面时钟列窄（290–380px），独占一行不挤时钟；
   移动端整行宽够，同行放下、放不下自动换行 */
.greeting.special {
  flex-basis: 100%;
}
:global(:root[data-wallpaper='on']) .greeting {
  text-shadow: 0 1px 10px rgba(0, 0, 0, 0.22);
}
:global(:root[data-wallpaper='on'][data-theme='dark']) .greeting {
  text-shadow: 0 1px 12px rgba(0, 0, 0, 0.6);
}
.clock {
  margin: 0;
  font-size: clamp(48px, 4.6vw, 64px);
  font-weight: 800;
  line-height: 1.05;
  letter-spacing: 0.01em;
  font-variant-numeric: tabular-nums;
}
.clock-sec {
  font-size: 0.42em;
  font-weight: 650;
  color: var(--text-3);
}
.date-line {
  margin: 8px 0 0;
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 4px 12px;
}
.date-main {
  font-size: 18px;
  font-weight: 700;
  letter-spacing: 0.01em;
}
.date-lunar {
  font-size: 13px;
  color: var(--text-2);
}
@media (max-width: 1100px) {
  /* 中屏 hero 时钟列收窄（250–320px），时钟略缩保证问候语同行不溢出 */
  .clock {
    font-size: clamp(44px, 4.6vw, 56px);
  }
  .clock-row {
    gap: 10px;
  }
  .greeting {
    font-size: 14px;
  }
}
@media (max-width: 720px) {
  .clock-row {
    gap: 2px 12px;
  }
  .greeting.special {
    flex-basis: auto;
    min-width: 0;
    white-space: normal;
  }
  .greeting {
    font-size: 14px;
  }
  .clock {
    /* 360px 下 46px 固定字号 + 秒数易贴边，随视口缩放且不换行 */
    font-size: clamp(40px, 11.5vw, 46px);
    white-space: nowrap;
  }
  .date-line {
    margin-top: 6px;
    gap: 2px 10px;
  }
  .date-main {
    font-size: 15.5px;
  }
  .date-lunar {
    font-size: 12.5px;
  }
}
</style>
