import { computed, ref } from 'vue'
import type { ThemeMode } from '../types'
import { storageGet, storageSet } from '../utils'

const STORAGE_KEY = 'leopanel-theme'

const mode = ref<ThemeMode>('system')
const systemDark = ref(false)
let listenerBound = false

function resolve(m: ThemeMode): 'light' | 'dark' {
  if (m === 'system') return systemDark.value ? 'dark' : 'light'
  return m
}

function apply() {
  const resolved = resolve(mode.value)
  document.documentElement.dataset.theme = resolved
  document.documentElement.style.colorScheme = resolved
}

/** 应用启动时调用：读本地缓存（防闪烁，index.html 内联脚本已先行设置） */
export function initTheme() {
  const saved = storageGet(STORAGE_KEY)
  if (saved === 'light' || saved === 'dark' || saved === 'system') {
    mode.value = saved
  }
  const mq = window.matchMedia('(prefers-color-scheme: dark)')
  systemDark.value = mq.matches
  if (!listenerBound) {
    listenerBound = true
    mq.addEventListener('change', (e) => {
      systemDark.value = e.matches
      if (mode.value === 'system') apply()
    })
  }
  apply()
}

/** 设置主题：即时生效 + 本地缓存；后端持久化由调用方走 settings 接口 */
export function setTheme(m: ThemeMode) {
  mode.value = m
  storageSet(STORAGE_KEY, m)
  apply()
}

export function useTheme() {
  return {
    mode,
    resolved: computed(() => resolve(mode.value)),
    setTheme,
  }
}
