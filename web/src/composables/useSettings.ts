import { ref } from 'vue'
import { api } from '../api'
import type { Settings, SettingsInput } from '../types'

/**
 * 全局设置单例：App 登录后加载一次，首页（打开方式/搜索引擎）与
 * 设置页共用；设置页保存后回写这里，自定义 CSS 立即生效。
 */
export const panelSettings = ref<Settings | null>(null)

const CUSTOM_CSS_ID = 'leopanel-custom-css'

/** 与后端 sanitizeCustomCSS 一致的客户端兜底清理 */
export function sanitizeCustomCss(css: string): string {
  return css
    .replace(/<\/?\s*style\b[^>]*>/gi, '')
    .replace(/javascript\s*:/gi, '')
    .replace(/expression\s*\(/gi, '')
}

/** 把自定义 CSS 注入 <style>（全站生效，含首页；空则移除） */
export function applyCustomCss(css: string) {
  const clean = sanitizeCustomCss(css ?? '')
  let el = document.getElementById(CUSTOM_CSS_ID) as HTMLStyleElement | null
  if (!clean.trim()) {
    el?.remove()
    return
  }
  if (!el) {
    el = document.createElement('style')
    el.id = CUSTOM_CSS_ID
    document.head.appendChild(el)
  }
  el.textContent = clean
}

export function setPanelSettings(settings: Settings) {
  panelSettings.value = settings
  applyCustomCss(settings.customCss ?? '')
}

export async function loadPanelSettings(): Promise<Settings> {
  const settings = await api.getSettings()
  setPanelSettings(settings)
  return settings
}

/** 用已加载的设置快照组装 PUT 体（局部改动时不丢其他字段；Key 留空沿用） */
export function settingsToInput(s: Settings): SettingsInput {
  return {
    weatherCity: s.weatherCity,
    weatherProvider: s.weatherProvider,
    gaodeKey: '',
    qweatherKey: '',
    qweatherHost: s.qweatherHost,
    theme: s.theme,
    lanCidrs: s.lanCidrs,
    wallpaperSource: s.wallpaperSource,
    wallpaperRefresh: s.wallpaperRefresh,
    wallpaperUrl: s.wallpaperUrl,
    wallpaperBlur: s.wallpaperBlur,
    wallpaperDim: s.wallpaperDim,
    defaultOpenMode: s.defaultOpenMode ?? 'new',
    searchEngine: s.searchEngine ?? 'site',
    customSearchUrl: s.customSearchUrl ?? '',
    customCss: s.customCss ?? '',
  }
}
