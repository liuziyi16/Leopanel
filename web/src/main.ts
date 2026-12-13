import { createApp } from 'vue'
import App from './App.vue'
import { initTheme } from './composables/useTheme'
import './style.css'

initTheme()
createApp(App).mount('#app')

// PWA：仅生产构建注册 service worker（离线壳，API 不缓存，见 public/sw.js）
if (import.meta.env.PROD && 'serviceWorker' in navigator) {
  window.addEventListener('load', () => {
    navigator.serviceWorker.register('/sw.js').catch(() => {
      // 注册失败不影响正常使用
    })
  })
}
