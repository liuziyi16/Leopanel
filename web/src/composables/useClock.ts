import { computed, onMounted, onUnmounted, ref } from 'vue'

const WEEKDAYS = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']

function greetingOf(hour: number): string {
  if (hour < 5) return '夜深了'
  if (hour < 9) return '早上好'
  if (hour < 12) return '上午好'
  if (hour < 14) return '中午好'
  if (hour < 18) return '下午好'
  if (hour < 23) return '晚上好'
  return '夜深了'
}

/** 秒级时钟 + 问候语/日期文案 */
export function useClock() {
  const now = ref(new Date())
  let timer: number | undefined

  onMounted(() => {
    timer = window.setInterval(() => {
      now.value = new Date()
    }, 1000)
  })
  onUnmounted(() => {
    if (timer) window.clearInterval(timer)
  })

  const pad = (n: number) => String(n).padStart(2, '0')

  return {
    now,
    greeting: computed(() => greetingOf(now.value.getHours())),
    dateText: computed(
      () =>
        `${now.value.getMonth() + 1} 月 ${now.value.getDate()} 日 ${WEEKDAYS[now.value.getDay()]}`,
    ),
    timeText: computed(
      () =>
        `${pad(now.value.getHours())}:${pad(now.value.getMinutes())}:${pad(now.value.getSeconds())}`,
    ),
  }
}
