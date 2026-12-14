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

  // 稳定 URL 命中浏览器缓存（后端 max-age+swr）；仅 force（保存设置）时破缓存。
  const src = force ? `/api/wallpaper?v=${Date.now()}` : '/api/wallpaper'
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
