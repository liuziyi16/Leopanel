import type { Settings } from '../types'

/**
 * 自动背景（壁纸）：设置保存后把来源/模糊/遮罩写到 <html> 的
 * data 属性与 CSS 变量，style.css 据此渲染全屏背景层并把卡片切到
 * 玻璃拟态。图片先预加载成功才启用，失败保持纯色主题不白屏。
 */
let appliedKey = ''

export function applyWallpaper(settings: Settings, force = false) {
  const root = document.documentElement
  if (settings.wallpaperSource === 'off') {
    appliedKey = ''
    delete root.dataset.wallpaper
    root.style.removeProperty('--wallpaper-image')
    return
  }
  root.style.setProperty('--wallpaper-blur', `${settings.wallpaperBlur}px`)
  root.style.setProperty('--wallpaper-dim', String(settings.wallpaperDim / 100))

  const key = [
    settings.wallpaperSource,
    settings.wallpaperRefresh,
    settings.wallpaperUrl,
  ].join('|')
  if (!force && key === appliedKey && root.dataset.wallpaper === 'on') return
  appliedKey = key

  // 每次打开/保存设置都带版本参数；后端按刷新频率决定是否真的重抓，
  // 浏览器侧 no-cache 语义由响应头控制，这里只避免旧图黏住。
  const src = `/api/wallpaper?v=${Date.now()}`
  const img = new Image()
  img.onload = () => {
    if (appliedKey !== key) return
    root.style.setProperty('--wallpaper-image', `url("${src}")`)
    root.dataset.wallpaper = 'on'
  }
  img.onerror = () => {
    if (appliedKey !== key) return
    delete root.dataset.wallpaper
    root.style.removeProperty('--wallpaper-image')
  }
  img.src = src
}
