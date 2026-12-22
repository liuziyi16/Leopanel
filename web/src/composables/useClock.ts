import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { greetingForMarks, type AlmanacMark } from '../almanac'
import { loadAlmanac } from '../almanac-api'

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

function dateKey(d: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

/**
 * 秒级时钟 + 问候语/日期文案。
 * 问候语：节气/节假日当天换成 almanac 文案表里的专属问候（后端算日期），
 * 普通日子（或标记拉取失败）回落时段问候。greetingSpecial 供布局区分
 * 长文案（桌面端独占一行，避免挤时钟列）。
 */
export function useClock() {
  const now = ref(new Date())
  let timer: number | undefined

  const marks = ref<AlmanacMark[]>([])
  const loadedYear = ref(0)
  async function loadMarks(year: number) {
    const list = await loadAlmanac(year)
    // 跨年瞬间旧请求后到不覆盖新年份
    if (now.value.getFullYear() === year) {
      marks.value = list
      loadedYear.value = year
    }
  }
  watch(
    () => now.value.getFullYear(),
    (year) => {
      if (year !== loadedYear.value) void loadMarks(year)
    },
    { immediate: true },
  )

  onMounted(() => {
    timer = window.setInterval(() => {
      now.value = new Date()
    }, 1000)
  })
  onUnmounted(() => {
    if (timer) window.clearInterval(timer)
  })

  const pad = (n: number) => String(n).padStart(2, '0')

  const special = computed(() => {
    const key = dateKey(now.value)
    return greetingForMarks(marks.value.filter((m) => m.date === key))
  })

  return {
    now,
    greeting: computed(() => special.value?.text ?? greetingOf(now.value.getHours())),
    greetingSpecial: computed(() => special.value !== null),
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
