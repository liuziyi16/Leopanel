import { computed, ref, watch } from 'vue'
import { api } from '../api'
import type { SearchEngine } from '../types'
import { storageGet, storageSet } from '../utils'
import { panelSettings, setPanelSettings, settingsToInput } from './useSettings'
import { toast } from './useToast'

/**
 * 首页顶栏控件的共享单例状态。
 *
 * 顶栏（TopBar，由 App 直接渲染）与首页（HomeView）是兄弟组件，
 * 搜索词/搜索引擎/编辑模式/启动器开关放这里共用，不再用 Teleport
 * 把 HomeView 的 DOM 塞进 App 的槽位——Teleport 目标、禁用态切换、
 * 作用域样式与层叠上下文叠在一起，出问题时很难静态定位。
 *
 * HomeView 负责卡片数据：它把站内搜索结果发布到这里供顶栏下拉渲染，
 * 并注册 pick/enter 处理（打开卡片、网络引擎跳转都在 HomeView 里，
 * 因为要用它的 openCard 与设置）。HomeView 卸载时注销并复位，
 * 保持旧行为：切走再回来搜索/编辑模式不残留。
 */

/* ---------- 搜索词与搜索引擎（站内过滤为默认；选择持久化到设置 + localStorage） ---------- */
export const search = ref('')

const SEARCH_ENGINE_KEY = 'leopanel-search-engine'
export const SEARCH_ENGINES: { value: SearchEngine; label: string; template?: string }[] = [
  { value: 'site', label: '站内卡片' },
  { value: 'baidu', label: '百度', template: 'https://www.baidu.com/s?wd=%s' },
  { value: 'bing', label: 'Bing', template: 'https://www.bing.com/search?q=%s' },
  { value: 'google', label: 'Google', template: 'https://www.google.com/search?q=%s' },
  { value: 'duckduckgo', label: 'DuckDuckGo', template: 'https://duckduckgo.com/?q=%s' },
  { value: 'custom', label: '自定义' },
]

export const searchEngine = ref<SearchEngine>(
  (storageGet(SEARCH_ENGINE_KEY) as SearchEngine) || 'site',
)
if (!SEARCH_ENGINES.some((e) => e.value === searchEngine.value)) searchEngine.value = 'site'

// 服务端设置加载后以服务端为准（单例模块级 watch，只注册一次）
let searchEngineSeq = 0
let searchEngineQueue: Promise<void> = Promise.resolve()
let searchEnginePending = 0
watch(
  () => panelSettings.value?.searchEngine,
  (engine) => {
    // 有即时保存排队/在途时以乐观值为准，旧响应不回写
    if (searchEnginePending > 0) return
    if (engine && SEARCH_ENGINES.some((e) => e.value === engine)) {
      searchEngine.value = engine
      storageSet(SEARCH_ENGINE_KEY, engine)
    }
  },
  { immediate: true },
)

export function onSearchEngineChange(engine: SearchEngine) {
  searchEngine.value = engine
  storageSet(SEARCH_ENGINE_KEY, engine)
  if (!panelSettings.value) return
  if (panelSettings.value.searchEngine === engine && searchEnginePending === 0) return
  const seq = ++searchEngineSeq
  searchEnginePending++
  const run = async () => {
    try {
      const settings = panelSettings.value
      if (!settings) return
      const updated = await api.putSettings({
        ...settingsToInput(settings),
        searchEngine: engine,
      })
      if (seq === searchEngineSeq) setPanelSettings(updated)
      else {
        // 非最新：只更新 confirmed 基线里的搜索引擎，不触发 watch 回写乐观值
        panelSettings.value = { ...settings, searchEngine: updated.searchEngine }
      }
    } catch {
      if (seq === searchEngineSeq) {
        // 回滚到服务端 confirmed 值（form + localStorage）
        const confirmed = panelSettings.value?.searchEngine ?? 'site'
        searchEngine.value = confirmed
        storageSet(SEARCH_ENGINE_KEY, confirmed)
        toast.error('搜索引擎保存失败，已恢复')
      }
    } finally {
      searchEnginePending--
    }
  }
  searchEngineQueue = searchEngineQueue.then(run, run)
}

export const searchPlaceholder = computed(() => {
  const engine = SEARCH_ENGINES.find((e) => e.value === searchEngine.value)
  if (!engine || engine.value === 'site') return '搜索卡片'
  if (engine.value === 'custom' && !panelSettings.value?.customSearchUrl)
    return '自定义引擎未配置'
  return `用${engine.label}搜索`
})

/** 站内模式才过滤卡片；网络引擎模式下卡片照常全部显示 */
export const searching = computed(
  () => searchEngine.value === 'site' && search.value.trim().length > 0,
)

/* ---------- 编辑模式 / 快速启动器 ---------- */
export const editMode = ref(false)
export const launcherOpen = ref(false)

/* ---------- 站内搜索下拉状态（顶栏渲染，HomeView 发布结果） ---------- */
export interface HomeSearchResult {
  /** 卡片 id，HomeView 的 pick 处理据此找回卡片 */
  cardId: number
  name: string
  groupName: string
  /** 次行：备注或当前网络下的地址，由 HomeView 算好 */
  sub: string
}

export const searchResults = ref<HomeSearchResult[]>([])
export const searchResultTotal = ref(0)
export const searchFocused = ref(false)
export const searchDropdownDismissed = ref(false)
export const searchActiveIndex = ref(0)
export const searchDropdownOpen = computed(
  () => searching.value && searchFocused.value && !searchDropdownDismissed.value,
)

watch(search, () => {
  searchActiveIndex.value = 0
  searchDropdownDismissed.value = false
})
watch(searchEngine, () => {
  searchDropdownDismissed.value = false
  searchActiveIndex.value = 0
})

/** HomeView 发布当前站内匹配（前 N 条 + 总数）；卸载时发布空集 */
export function publishSearchResults(items: HomeSearchResult[], total: number) {
  searchResults.value = items
  searchResultTotal.value = total
  if (searchActiveIndex.value >= items.length) searchActiveIndex.value = 0
}

type PickHandler = (result: HomeSearchResult) => void
type EnterHandler = (e?: KeyboardEvent) => void
let pickHandler: PickHandler | null = null
let enterHandler: EnterHandler | null = null

/**
 * HomeView 注册下拉点选与回车处理（打开卡片/引擎跳转逻辑留在 HomeView）。
 * 返回注销函数，HomeView 卸载时调用，避免顶栏回调到已卸载的首页。
 */
export function registerSearchHandlers(handlers: {
  pick: PickHandler
  enter: EnterHandler
}): () => void {
  pickHandler = handlers.pick
  enterHandler = handlers.enter
  return () => {
    if (pickHandler === handlers.pick) pickHandler = null
    if (enterHandler === handlers.enter) enterHandler = null
  }
}

/**
 * 跳转成功后清空搜索词：下拉随 searching 变 false 关闭、站内过滤
 * 解除（卡片恢复全部显示）。只在真正跳走后调用——没跳成（引擎未
 * 配置/模板不支持/无匹配/弹窗被拦截）保留搜索词，免得重打。
 * 焦点由调用方决定：站内打开卡片已失焦，网络新标签跳转后失焦，
 * 回到本页搜索框是空的、不抢焦点。
 */
export function clearSearchAfterJump() {
  search.value = ''
  searchActiveIndex.value = 0
  searchDropdownDismissed.value = true
}

/** 点选下拉结果：清空搜索词、关下拉并失焦，再交给 HomeView 打开卡片 */
export function pickSearchResult(result: HomeSearchResult) {
  clearSearchAfterJump()
  blurSearchInput()
  pickHandler?.(result)
}

/** 搜索框回车：交给 HomeView（网络引擎跳转 / 打开高亮结果） */
export function submitSearch(e?: KeyboardEvent) {
  enterHandler?.(e)
}

/* ---------- 搜索输入框元素注册（HomeView 的 / 与 Esc 快捷键聚焦/失焦用） ---------- */
let searchInputEl: HTMLInputElement | null = null

export function registerSearchInput(el: HTMLInputElement | null) {
  searchInputEl = el
}

export function focusSearchInput() {
  searchInputEl?.focus()
  searchInputEl?.select()
}

export function blurSearchInput() {
  searchInputEl?.blur()
}

/** HomeView 卸载时复位：与旧版局部状态随卸载消失的行为一致 */
export function resetHomeControls() {
  search.value = ''
  editMode.value = false
  launcherOpen.value = false
  searchFocused.value = false
  searchDropdownDismissed.value = false
  searchActiveIndex.value = 0
  publishSearchResults([], 0)
}
