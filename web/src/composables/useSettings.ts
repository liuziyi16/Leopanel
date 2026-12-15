import { ref } from 'vue'
import { api } from '../api'
import type { CardIconStyle, LayoutDensity, Settings, SettingsInput } from '../types'
import { storageGet, storageRemove, storageSet } from '../utils'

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
  applyAccentColor(settings.accentColor ?? '')
  applyLayoutDensity(settings.layoutDensity ?? 'standard')
  setSiteBranding(settings.siteTitle, settings.siteLogo, settings.siteLogoStyle)
}

/* ---------- 强调色 ----------
 * '' = 内置默认橙（移除内联变量，完全回到 style.css 的浅/深双套值）；
 * 自定义色同时派生 --accent-soft。localStorage 缓存一份，模块加载时
 * 先行应用，避免刷新时先闪默认橙再变色。 */
const ACCENT_STORAGE_KEY = 'leopanel-accent'
export const DEFAULT_ACCENT = '#ea580c'

export function applyAccentColor(color: string) {
  const v = (color ?? '').trim().toLowerCase()
  const root = document.documentElement
  if (!/^#[0-9a-f]{6}$/.test(v)) {
    root.style.removeProperty('--accent')
    root.style.removeProperty('--accent-soft')
    storageRemove(ACCENT_STORAGE_KEY)
    return
  }
  const r = parseInt(v.slice(1, 3), 16)
  const g = parseInt(v.slice(3, 5), 16)
  const b = parseInt(v.slice(5, 7), 16)
  root.style.setProperty('--accent', v)
  root.style.setProperty('--accent-soft', `rgba(${r}, ${g}, ${b}, 0.14)`)
  storageSet(ACCENT_STORAGE_KEY, v)
}

const cachedAccent = storageGet(ACCENT_STORAGE_KEY)
if (cachedAccent) applyAccentColor(cachedAccent)

/* ---------- 站点品牌（标题/Logo） ----------
 * 登录前由 /api/auth/status 下发，登录后由 settings 同步；
 * 页眉、登录页、浏览器标签标题与 favicon 共用这一份状态。 */
export interface SiteBranding {
  title: string
  logo: string
  logoStyle: CardIconStyle
}

export const DEFAULT_SITE_TITLE = 'Leopanel'
/* 品牌本地缓存：模块加载即恢复，加载页（auth/status 返回前）与
 * 登录页直接显示自定义 Logo，不再先闪内置豹爪再切换。 */
const BRANDING_STORAGE_KEY = 'leopanel-branding'
function cachedBranding(): SiteBranding {
  try {
    const raw = storageGet(BRANDING_STORAGE_KEY)
    if (raw) {
      const v = JSON.parse(raw) as Partial<SiteBranding>
      return {
        title: (v.title ?? '').trim() || DEFAULT_SITE_TITLE,
        logo: (v.logo ?? '').trim(),
        logoStyle: v.logoStyle ?? '',
      }
    }
  } catch { /* 坏缓存走默认 */ }
  return { title: DEFAULT_SITE_TITLE, logo: '', logoStyle: '' }
}
export const siteBranding = ref<SiteBranding>(cachedBranding())

/** index.html 里的内置图标链接（svg/png/ico/apple），首次应用品牌时
 * 按原始属性快照，清除自定义 Logo 时逐条恢复，避免只剩一条被改坏的链接 */
interface DefaultIconLink { rel: string; href: string; type: string; sizes: string }
let defaultIconLinks: DefaultIconLink[] | null = null
let faviconProbeToken = 0

export function setSiteBranding(
  title?: string,
  logo?: string,
  logoStyle?: CardIconStyle,
) {
  siteBranding.value = {
    title: (title ?? '').trim() || DEFAULT_SITE_TITLE,
    logo: (logo ?? '').trim(),
    logoStyle: logoStyle ?? '',
  }
  storageSet(BRANDING_STORAGE_KEY, JSON.stringify(siteBranding.value))
  applySiteIdentity(siteBranding.value)
}

/** Logo 是否按图片渲染（与后端 logoIsImage 一致） */
export function logoIsImage(logo: string, style: CardIconStyle): boolean {
  const v = logo.trim()
  if (!v || style === 'text') return false
  return v.startsWith('/') || /^https?:\/\//i.test(v)
}

/** 图片 Logo 的可访问地址：站内引用走公开 branding 接口（登录前也能显示） */
export function logoImageSrc(logo: string): string {
  const v = logo.trim()
  return v.startsWith('/') ? `/api/branding/logo?v=${encodeURIComponent(v)}` : v
}

function applySiteIdentity(branding: SiteBranding) {
  document.title = branding.title
  const appleTitle = document.querySelector('meta[name="apple-mobile-web-app-title"]')
  if (appleTitle) appleTitle.setAttribute('content', branding.title)

  const iconLinks = () =>
    Array.from(
      document.querySelectorAll<HTMLLinkElement>(
        'link[rel="icon"], link[rel="shortcut icon"], link[rel="apple-touch-icon"]',
      ),
    )
  if (!defaultIconLinks) {
    defaultIconLinks = iconLinks().map((l) => ({
      rel: l.rel,
      href: l.getAttribute('href') || '/favicon.svg',
      type: l.getAttribute('type') || '',
      sizes: l.getAttribute('sizes') || '',
    }))
    if (!defaultIconLinks.length) {
      defaultIconLinks = [
        { rel: 'icon', href: '/favicon.svg', type: 'image/svg+xml', sizes: '' },
        { rel: 'icon', href: '/favicon.png', type: 'image/png', sizes: '192x192' },
        { rel: 'shortcut icon', href: '/favicon.ico', type: 'image/x-icon', sizes: '' },
        { rel: 'apple-touch-icon', href: '/apple-touch-icon.png', type: '', sizes: '180x180' },
      ]
    }
  }
  const restoreDefaultIcons = () => {
    iconLinks().forEach((l) => l.remove())
    for (const d of defaultIconLinks!) {
      const l = document.createElement('link')
      l.rel = d.rel
      l.href = d.href
      if (d.type) l.type = d.type
      if (d.sizes) l.setAttribute('sizes', d.sizes)
      document.head.appendChild(l)
    }
  }
  const setCustomIcon = (href: string, type = '') => {
    // 移除全部内置链接（svg/png/ico 并存时浏览器可能挑 ico/png，
    // 只改一条会与自定义 Logo 不一致），只留一条自定义图标
    iconLinks().forEach((l) => l.remove())
    const l = document.createElement('link')
    l.rel = 'icon'
    if (type) l.type = type
    l.href = href
    document.head.appendChild(l)
    const apple = document.createElement('link')
    apple.rel = 'apple-touch-icon'
    apple.setAttribute('sizes', '180x180')
    // iOS 不认 SVG apple-touch-icon：统一指向服务端动态 PNG 端点
    // （浏览器渲染上传的自定义 Logo PNG，未上传前回落豹爪），
    // 带 Logo 版本参数绕开 iOS 对旧图标的强缓存
    apple.href = `/apple-touch-icon.png?v=${encodeURIComponent(branding.logo)}`
    document.head.appendChild(apple)
  }
  const token = ++faviconProbeToken
  if (branding.logo) void uploadBrandingIconPng(branding)
  if (logoIsImage(branding.logo, branding.logoStyle)) {
    const src = logoImageSrc(branding.logo)
    // 先探活再替换：自定义 Logo 地址失效时保留内置图标，不留地球占位
    const probe = new Image()
    probe.onload = () => { if (token === faviconProbeToken) setCustomIcon(src) }
    probe.onerror = () => { if (token === faviconProbeToken) restoreDefaultIcons() }
    probe.src = src
  } else if (branding.logo) {
    // emoji/文字 Logo：服务端 /favicon.svg 按当前 Logo 动态生成，
    // 带版本参数绕开浏览器对旧图标的强缓存，与自定义设置保持一致
    setCustomIcon(
      `/favicon.svg?v=${encodeURIComponent(branding.logo)}`,
      'image/svg+xml',
    )
  } else {
    restoreDefaultIcons()
  }
}

/* 模块加载即按缓存品牌定标题与图标（加载页/登录页不等接口） */
applySiteIdentity(siteBranding.value)

/* ---------- 自定义 Logo PNG 渲染上传 ----------
 * 服务端没有 emoji 字体，apple-touch-icon / manifest PNG / ico
 * 需要的位图由浏览器 canvas 渲染当前 Logo（emoji 或图片）后
 * 上传，服务端公开端点再分发给 iOS 收藏与 PWA。同一 Logo 只
 * 上传一次（localStorage 记标记）；未登录时上传会 401，清标记
 * 等登录后 settings 同步时重试。 */
const ICON_UPLOADED_KEY = 'leopanel-branding-icon-uploaded'
let iconUploadInFlight = ''
async function uploadBrandingIconPng(branding: SiteBranding) {
  const mark = `${branding.logoStyle}\n${branding.logo}`
  if (storageGet(ICON_UPLOADED_KEY) === mark || iconUploadInFlight === mark) return
  iconUploadInFlight = mark
  try {
    const blob = await renderBrandingIconPng(branding)
    if (!blob) return
    const q = new URLSearchParams({ logo: branding.logo, style: branding.logoStyle })
    const res = await fetch(`/api/branding/icon-png?${q}`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'image/png' },
      body: blob,
    })
    if (res.ok) storageSet(ICON_UPLOADED_KEY, mark)
  } catch { /* 上传失败保留服务端回落图标，下次同步再试 */ }
  finally { if (iconUploadInFlight === mark) iconUploadInFlight = '' }
}

async function renderBrandingIconPng(branding: SiteBranding): Promise<Blob | null> {
  const size = 512
  const canvas = document.createElement('canvas')
  canvas.width = size
  canvas.height = size
  const ctx = canvas.getContext('2d')
  if (!ctx) return null
  // 不透明暖纸底（iOS 图标不许透明；maskable 安全区内放主体）
  const grad = ctx.createLinearGradient(0, 0, size, size)
  grad.addColorStop(0, '#fff7ed')
  grad.addColorStop(1, '#ffedd5')
  ctx.fillStyle = grad
  ctx.fillRect(0, 0, size, size)
  if (logoIsImage(branding.logo, branding.logoStyle)) {
    const img = await loadImage(logoImageSrc(branding.logo))
    if (!img) return null
    const box = size * 0.78
    const scale = Math.min(box / img.naturalWidth, box / img.naturalHeight)
    const w = img.naturalWidth * scale
    const h = img.naturalHeight * scale
    ctx.drawImage(img, (size - w) / 2, (size - h) / 2, w, h)
  } else {
    ctx.font = `${Math.round(size * 0.62)}px "Apple Color Emoji","Segoe UI Emoji","Noto Color Emoji",sans-serif`
    ctx.textAlign = 'center'
    ctx.textBaseline = 'middle'
    ctx.fillText([...branding.logo].slice(0, 4).join(''), size / 2, size / 2 + size * 0.03, size * 0.8)
  }
  return new Promise((resolve) => canvas.toBlob(resolve, 'image/png'))
}

function loadImage(src: string): Promise<HTMLImageElement | null> {
  return new Promise((resolve) => {
    const img = new Image()
    img.onload = () => resolve(img)
    img.onerror = () => resolve(null)
    img.src = src
  })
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
    siteTitle: s.siteTitle ?? '',
    siteLogo: s.siteLogo ?? '',
    siteLogoStyle: s.siteLogoStyle ?? '',
    accentColor: s.accentColor ?? '',
    cardHealthCheck: s.cardHealthCheck ?? true,
    layoutDensity: s.layoutDensity ?? 'standard',
    calendarWeekStart: s.calendarWeekStart ?? 'monday',
  }
}

/* ---------- 布局密度 ----------
 * 给 <html> 打 data-density，style.css 里的 --density-* 变量随之切换
 * （卡片网格间距/内边距、分组间距、小组件间距、基准字号）。
 * localStorage 缓存一份，模块加载时先行应用，避免刷新闪烁。 */
const DENSITY_STORAGE_KEY = 'leopanel-density'
const DENSITIES: LayoutDensity[] = ['loose', 'standard', 'compact']

export function applyLayoutDensity(density: LayoutDensity) {
  const v: LayoutDensity = DENSITIES.includes(density) ? density : 'standard'
  document.documentElement.dataset.density = v
  storageSet(DENSITY_STORAGE_KEY, v)
}

const cachedDensity = storageGet(DENSITY_STORAGE_KEY) as LayoutDensity | null
if (cachedDensity && DENSITIES.includes(cachedDensity)) applyLayoutDensity(cachedDensity)
