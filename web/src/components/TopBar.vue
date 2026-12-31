<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  SEARCH_ENGINES,
  editMode,
  launcherOpen,
  onSearchEngineChange,
  pickSearchResult,
  registerSearchInput,
  search,
  searchActiveIndex,
  searchDropdownDismissed,
  searchDropdownOpen,
  searchEngine,
  searchFocused,
  searchPlaceholder,
  searchResultTotal,
  searchResults,
  searching,
  submitSearch,
} from '../composables/useHomeControls'
import { useNetwork } from '../composables/useNetwork'
import { siteBranding } from '../composables/useSettings'
import type { SearchEngine } from '../types'
import type { ViewName } from '../router'
import { isImeComposing } from '../utils'
import Logo from './Logo.vue'

/**
 * 顶栏（App 直接渲染，单组件拥有全部控件，不再 Teleport）：
 * 品牌 | 搜索（引擎+输入+下拉） | 内/外（自）快/编 | 首/待/控/设
 * 搜索/网络/快/编仅首页显示，品牌与页签常驻。
 * 与 HomeView 的共享状态走 useHomeControls 单例；
 * 下拉结果由 HomeView 发布，点选/回车回调 HomeView 处理。
 */
export type TopBarView = ViewName

const props = defineProps<{ view: TopBarView }>()
const emit = defineEmits<{ navigate: [view: TopBarView] }>()

const { effective: networkMode, detected, isManual, isTailscaleClient, setNetworkMode } = useNetwork()

/* 自动按钮展开时直接标出判定结果（自动内/自动外/自动TS），
   不必悬停 tooltip 或去设置页才知道当前按哪类地址走 */
const autoLabel = computed(() => {
  if (isManual.value || !detected.value) return '自动'
  if (isTailscaleClient.value) return '自动TS'
  return detected.value === 'wan' ? '自动外' : '自动内'
})

/* 页签：折叠时只露全称首字，悬停按钮区展开全称（见样式 .expand-label） */
const navItems: { value: TopBarView; label: string; short: string }[] = [
  { value: 'home', label: '首页', short: '首' },
  { value: 'todo', label: '待办', short: '待' },
  { value: 'console', label: '控制台', short: '控' },
  { value: 'settings', label: '设置', short: '设' },
]

/* A2：搜索占位符带「/」快捷键提示；窄屏/手机省略提示防挤爆输入框 */
const viewportWidth = ref(typeof window !== 'undefined' ? window.innerWidth : 1280)
function onViewportResize() {
  viewportWidth.value = window.innerWidth
}
onMounted(() => window.addEventListener('resize', onViewportResize))
onBeforeUnmount(() => window.removeEventListener('resize', onViewportResize))
const searchPlaceholderText = computed(() =>
  viewportWidth.value <= 860
    ? searchPlaceholder.value
    : `${searchPlaceholder.value}（按 / 聚焦）`,
)

let searchInputEl: HTMLInputElement | null = null
function setSearchInput(el: unknown) {
  searchInputEl = el instanceof HTMLInputElement ? el : null
  registerSearchInput(searchInputEl)
}

/**
 * 候选框折叠/展开：有站内查询时输入框右侧出现 chevron 按钮。
 * 展开 = 取消 dismissed 并聚焦输入框（下拉的 open 条件含 focused）；
 * 收起 = dismissed（保留查询词与页面过滤，与 Esc 第一下一致）。
 * 点输入框本身也展开——收起后输入框仍聚焦、不会再触发 focus 事件。
 */
function toggleSearchDropdown() {
  if (searchDropdownOpen.value) {
    searchDropdownDismissed.value = true
  } else {
    searchDropdownDismissed.value = false
    searchInputEl?.focus()
  }
}
function expandSearchDropdown() {
  if (searching.value) searchDropdownDismissed.value = false
}

/* 点搜索区外关闭候选框（失焦本就会关，这里兜住焦点不在输入框等情形） */
const searchBoxEl = ref<HTMLElement | null>(null)
function onDocumentPointerDown(e: PointerEvent) {
  if (!searchDropdownOpen.value) return
  if (searchBoxEl.value && !searchBoxEl.value.contains(e.target as Node)) {
    searchDropdownDismissed.value = true
  }
}
onMounted(() => document.addEventListener('pointerdown', onDocumentPointerDown))
onBeforeUnmount(() => document.removeEventListener('pointerdown', onDocumentPointerDown))

/* 把顶栏实际高度发布为 --topbar-height：页面内吸顶工具条
   （如端口清单批量操作栏）据此贴在顶栏正下方，桌面/手机
   两行/安全区高度变化都自动跟随，不写死像素。 */
const topbarEl = ref<HTMLElement | null>(null)
let topbarObserver: ResizeObserver | null = null
onMounted(() => {
  if (!topbarEl.value || typeof ResizeObserver === 'undefined') return
  const publish = () => {
    if (topbarEl.value) {
      document.documentElement.style.setProperty(
        '--topbar-height',
        `${topbarEl.value.offsetHeight}px`,
      )
    }
  }
  publish()
  topbarObserver = new ResizeObserver(publish)
  topbarObserver.observe(topbarEl.value)
})
onBeforeUnmount(() => topbarObserver?.disconnect())

/** 高亮片段：按查询词切分，模板里 <mark> 渲染（不用 v-html） */
function highlightParts(text: string): { text: string; hit: boolean }[] {
  const q = search.value.trim()
  if (!q || !text) return [{ text, hit: false }]
  const lower = text.toLowerCase()
  const needle = q.toLowerCase()
  const parts: { text: string; hit: boolean }[] = []
  let i = 0
  for (;;) {
    const idx = lower.indexOf(needle, i)
    if (idx < 0) break
    if (idx > i) parts.push({ text: text.slice(i, idx), hit: false })
    parts.push({ text: text.slice(idx, idx + needle.length), hit: true })
    i = idx + needle.length
  }
  if (i < text.length) parts.push({ text: text.slice(i), hit: false })
  return parts.length ? parts : [{ text, hit: false }]
}

function onSearchKeydown(e: KeyboardEvent) {
  if (isImeComposing(e)) return
  if (e.key === 'Enter') {
    e.preventDefault()
    submitSearch(e)
    return
  }
  if (!searchDropdownOpen.value) return
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault()
    const n = searchResults.value.length
    if (!n) return
    const delta = e.key === 'ArrowDown' ? 1 : -1
    searchActiveIndex.value = (searchActiveIndex.value + delta + n) % n
    document
      .getElementById(`leo-search-opt-${searchActiveIndex.value}`)
      ?.scrollIntoView({ block: 'nearest' })
  } else if (e.key === 'Escape') {
    // 先只关下拉（保留查询与页面过滤），再按 Esc 走 HomeView 全局清空
    e.preventDefault()
    e.stopPropagation()
    searchDropdownDismissed.value = true
  }
}
</script>

<template>
  <header ref="topbarEl" class="topbar">
    <div class="topbar-inner">
      <button
        class="brand tip tip-left"
        :data-tip="siteBranding.title"
        :aria-label="siteBranding.title"
        @click="emit('navigate', 'home')"
      >
        <Logo :size="28" />
        <span class="brand-name">{{ siteBranding.title }}</span>
      </button>

      <template v-if="props.view === 'home'">
        <div ref="searchBoxEl" class="search-box">
          <select
            class="search-engine"
            aria-label="搜索引擎"
            title="搜索引擎（站内卡片为默认）"
            :value="searchEngine"
            @change="
              onSearchEngineChange(
                ($event.target as HTMLSelectElement).value as SearchEngine,
              )
            "
          >
            <option v-for="e in SEARCH_ENGINES" :key="e.value" :value="e.value">
              {{ e.label }}
            </option>
          </select>
          <div class="search-input-wrap" :class="{ 'has-query': searching }">
            <input
              :ref="setSearchInput"
              v-model="search"
              role="combobox"
              aria-autocomplete="list"
              :aria-expanded="searchDropdownOpen"
              aria-controls="leo-search-results"
              :aria-activedescendant="
                searchDropdownOpen && searchResults.length
                  ? `leo-search-opt-${searchActiveIndex}`
                  : undefined
              "
              :placeholder="searchPlaceholderText"
              title="快捷键：/ 聚焦搜索，Ctrl/⌘+K 快速打开，Esc 关闭下拉/清空"
              @keydown="onSearchKeydown"
              @focus="searchFocused = true"
              @blur="searchFocused = false"
              @click="expandSearchDropdown"
            />
            <button
              v-if="searching"
              class="icon-btn search-toggle tip tip-right"
              :data-tip="searchDropdownOpen ? '收起候选框' : '展开候选框'"
              :aria-label="searchDropdownOpen ? '收起候选框' : '展开候选框'"
              :aria-expanded="searchDropdownOpen"
              aria-controls="leo-search-results"
              @mousedown.prevent
              @click="toggleSearchDropdown"
            >
              <span
                class="search-chevron"
                :class="{ open: searchDropdownOpen }"
                aria-hidden="true"
              >▾</span>
            </button>
            <button
              v-if="search"
              class="icon-btn search-clear tip tip-right"
              data-tip="清空搜索"
              aria-label="清空搜索"
              @mousedown.prevent
              @click="search = ''"
            >
              ✕
            </button>
            <div
              v-if="searchDropdownOpen"
              id="leo-search-results"
              class="search-dropdown glass"
              role="listbox"
              aria-label="卡片搜索结果"
            >
              <p v-if="!searchResults.length" class="search-empty faint">
                没有匹配「{{ search.trim() }}」的卡片
              </p>
              <template v-else>
                <button
                  v-for="(r, i) in searchResults"
                  :id="`leo-search-opt-${i}`"
                  :key="r.cardId"
                  class="search-result"
                  :class="{ active: i === searchActiveIndex }"
                  role="option"
                  :aria-selected="i === searchActiveIndex"
                  @mousedown.prevent
                  @mouseenter="searchActiveIndex = i"
                  @click="pickSearchResult(r)"
                >
                  <span class="search-result-main">
                    <span class="search-result-name">
                      <template v-for="(part, pi) in highlightParts(r.name)" :key="pi">
                        <mark v-if="part.hit">{{ part.text }}</mark>
                        <template v-else>{{ part.text }}</template>
                      </template>
                    </span>
                    <span v-if="r.groupName" class="chip search-result-group">
                      <template
                        v-for="(part, pi) in highlightParts(r.groupName)"
                        :key="pi"
                      >
                        <mark v-if="part.hit">{{ part.text }}</mark>
                        <template v-else>{{ part.text }}</template>
                      </template>
                    </span>
                  </span>
                  <span v-if="r.sub" class="search-result-sub faint small">
                    <template v-for="(part, pi) in highlightParts(r.sub)" :key="pi">
                      <mark v-if="part.hit">{{ part.text }}</mark>
                      <template v-else>{{ part.text }}</template>
                    </template>
                  </span>
                </button>
                <p
                  v-if="searchResultTotal > searchResults.length"
                  class="search-more faint small"
                >
                  共 {{ searchResultTotal }} 张匹配，下方卡片已过滤显示全部
                </p>
              </template>
            </div>
          </div>
        </div>

      </template>

      <div class="topbar-right">
        <div v-if="props.view === 'home'" class="home-actions">
          <div class="network-group">
            <!-- 内/外/自动三选一，常显：选中项高亮。
                 自动选中时按后端检测走（tooltip 注明当前检测结果）；
                 内/外选中表示手动覆盖。 -->
            <div class="segmented network-segmented" role="group" aria-label="网络模式">
              <button
                class="tip"
                data-tip="全部走内网地址（手动）"
                :class="{ active: isManual && networkMode === 'lan' }"
                aria-label="全部走内网地址"
                :aria-pressed="isManual && networkMode === 'lan'"
                @click="setNetworkMode('lan')"
              >
                <span class="expand-label lbl-2">内网</span>
              </button>
              <button
                class="tip"
                data-tip="全部走外网地址（手动）"
                :class="{ active: isManual && networkMode === 'wan' }"
                aria-label="全部走外网地址"
                :aria-pressed="isManual && networkMode === 'wan'"
                @click="setNetworkMode('wan')"
              >
                <span class="expand-label lbl-2">外网</span>
              </button>
              <button
                class="tip"
                :data-tip="isTailscaleClient ? '自动判断（Tailscale，优先卡片的 Tailscale 地址）' : `自动判断（当前检测为${detected === 'wan' ? '外网' : '内网'}）`"
                :class="{ active: !isManual }"
                aria-label="自动判断网络"
                :aria-pressed="!isManual"
                @click="setNetworkMode(null)"
              >
                <span class="expand-label" :class="autoLabel.length >= 3 ? 'lbl-3' : 'lbl-2'">{{ autoLabel }}</span>
              </button>
            </div>
          </div>
          <div class="quick-group">
            <button
              class="btn topbar-single-btn tip"
              data-tip="快速打开（Ctrl/⌘+K）"
              aria-label="快速打开"
              @click="launcherOpen = true"
            >
              <span class="expand-label lbl-4">快速打开</span>
            </button>
            <button
              class="btn topbar-single-btn tip"
              :class="{ 'btn-primary': editMode }"
              :data-tip="editMode ? '完成编辑' : '编辑模式'"
              :aria-label="editMode ? '完成编辑' : '编辑模式'"
              :aria-pressed="editMode"
              @click="editMode = !editMode"
            >
              <span class="expand-label lbl-4">{{ editMode ? '完成编辑' : '编辑模式' }}</span>
            </button>
          </div>
        </div>

        <nav class="main-nav" aria-label="主导航">
        <button
          v-for="item in navItems"
          :key="item.value"
          class="tip"
          :class="{ active: props.view === item.value, 'tip-right': item.value === 'settings' }"
          :data-tip="item.label"
          :aria-label="item.label"
          :aria-current="props.view === item.value ? 'page' : undefined"
          @click="emit('navigate', item.value)"
        >
          <span class="expand-label" :class="item.label.length >= 3 ? 'lbl-3' : 'lbl-2'">{{ item.label }}</span>
        </button>
        </nav>
      </div>
    </div>
  </header>
</template>

<style scoped>
.topbar {
  position: sticky;
  top: 0;
  z-index: 60;
  /* 下拉与 tooltip 要溢出顶栏显示，任何一层都不能裁剪 */
  overflow: visible;
  background: var(--surface);
  backdrop-filter: blur(16px) saturate(1.4);
  -webkit-backdrop-filter: blur(16px) saturate(1.4);
  border-bottom: 1px solid var(--border);
}
.topbar-inner {
  /* 与正文同宽（style.css 的 --page-max 宽版布局），不再写死 1180 */
  max-width: var(--page-max, 1600px);
  margin: 0 auto;
  padding: 8px var(--page-pad-x, 24px);
  /* Grid 三列：品牌（内容宽）| 搜索（剩余空间）| 右侧按钮（内容宽）。
     搜索在中间列居中，左右间距天然相等——此前品牌/右侧等宽弹性
     夹住搜索居中，但品牌内容比按钮组窄，搜索左边空白远大于右边。
     列间不设 gap，等距间距由搜索居中产生（最小 12px，见 .search-box）。 */
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: center;
  overflow: visible;
}
.brand {
  min-width: 0;
  justify-content: flex-start;
  display: inline-flex;
  align-items: center;
  gap: 9px;
  border: none;
  background: transparent;
  color: var(--text);
  font-size: 16.5px;
  font-weight: 700;
  padding: 2px;
}
.brand-name {
  max-width: 180px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
/* 中屏先藏站点名（Logo + tooltip 兜底），保顶栏一行不挤控件 */
@media (max-width: 1080px) {
  .brand-name {
    display: none;
  }
}

/* ---------- 自定义快速 tooltip ----------
   原生 title 延迟约 1s 且不可控，单字按钮全称改走 data-tip：
   悬停/键盘聚焦近乎即时出现；顶栏各层 overflow visible 不裁剪；
   不与原生 title 并用，避免双 tooltip。 */
.tip {
  position: relative;
}
.tip::after {
  content: attr(data-tip);
  position: absolute;
  top: calc(100% + 8px);
  left: 50%;
  transform: translate(-50%, -2px);
  z-index: 96;
  padding: 4px 9px;
  border-radius: 8px;
  border: 1px solid var(--border);
  background: var(--text);
  color: var(--bg);
  font-size: 12.5px;
  font-weight: 500;
  line-height: 1.45;
  white-space: nowrap;
  pointer-events: none;
  opacity: 0;
  visibility: hidden;
  transition: opacity 0.12s ease, transform 0.12s ease, visibility 0s linear 0.12s;
}
.tip:hover::after,
.tip:focus-visible::after {
  opacity: 1;
  visibility: visible;
  transform: translate(-50%, 0);
  transition: opacity 0.12s ease 0.06s, transform 0.12s ease 0.06s, visibility 0s;
}
/* 贴边按钮的 tooltip 向内对齐，避免被视口边缘裁掉 */
.tip-left::after {
  left: 0;
  transform: translate(0, -2px);
}
.tip-left:hover::after,
.tip-left:focus-visible::after {
  transform: translate(0, 0);
}
.tip-right::after {
  left: auto;
  right: 0;
  transform: translate(0, -2px);
}
.tip-right:hover::after,
.tip-right:focus-visible::after {
  transform: translate(0, 0);
}
/* 纯触屏无悬停：不让 tap 触发的 hover 把 tooltip 粘在屏幕上 */
@media (hover: none) {
  .tip::after {
    display: none;
  }
}
.topbar button:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 1px;
}

/* ---------- 搜索（桌面 680px，移动端整行） ----------
   680 = 原 340 的二倍；中间列不够宽时按列宽减左右各 12px
   最小间距收缩。justify-self:center 使左右间距始终相等，
   按钮展开全称、搜索缩短后同理（见下方动态展开）。 */
.search-box {
  justify-self: center;
  width: min(680px, calc(100% - 24px));
  min-width: 0;
  /* 按钮区展开全称时搜索栏同步收缩让位（见下方动态展开）；
     150ms 延迟只作用于收起方向（展开规则里清零），指针短暂
     滑出边缘再回来不闪（B-lite 收起迟滞） */
  transition: width 0.28s ease 0.15s;
  position: relative;
  display: flex;
  align-items: center;
}
.search-engine {
  flex: none;
  height: 36px;
  width: 92px;
  max-width: 92px;
  border-radius: 999px;
  border: 1px solid var(--border);
  background: var(--surface);
  backdrop-filter: blur(12px);
  color: var(--text-2);
  font-size: 12.5px;
  padding: 0 6px;
  margin-right: 6px;
  transition: width 0.28s ease 0.15s;
}
.search-input-wrap {
  position: relative;
  flex: 1;
  min-width: 0;
}
.search-box input {
  width: 100%;
  min-width: 0;
  padding-left: 14px;
  padding-right: 30px;
  border-radius: 999px;
  background: var(--surface);
  backdrop-filter: blur(12px);
  height: 36px;
}
.search-clear {
  position: absolute;
  right: 4px;
  top: 50%;
  transform: translateY(-50%);
}
/* 候选框折叠按钮：紧挨清空按钮左侧；仅站内有查询时出现（模板 v-if） */
.search-toggle {
  position: absolute;
  right: 34px;
  top: 50%;
  transform: translateY(-50%);
}
.search-chevron {
  display: inline-block;
  font-size: 13px;
  line-height: 1;
  transition: transform 0.18s ease;
}
.search-chevron.open {
  transform: rotate(180deg);
}
/* 有候选框按钮时给输入文字让出右侧两个按钮的宽度 */
.search-input-wrap.has-query input {
  padding-right: 64px;
}
@media (prefers-reduced-motion: reduce) {
  .search-chevron {
    transition: none;
  }
}
/* 清空按钮的 tooltip 在按钮下方（.tip 通用规则），但按钮本身
   translateY(-50%) 居中，::after 的 top 以按钮盒为准，不受影响 */
.search-dropdown {
  position: absolute;
  top: calc(100% + 8px);
  left: 0;
  right: 0;
  min-width: min(320px, 86vw);
  max-height: min(420px, 62vh);
  overflow-y: auto;
  overscroll-behavior: contain;
  z-index: 90;
  padding: 6px;
  border-radius: 16px;
  border: 1px solid var(--border-strong);
  background: var(--popover-bg);
  backdrop-filter: blur(18px) saturate(1.4);
  -webkit-backdrop-filter: blur(18px) saturate(1.4);
  box-shadow: var(--shadow-lg);
}
.search-result {
  display: flex;
  flex-direction: column;
  align-items: stretch;
  gap: 1px;
  width: 100%;
  min-height: 44px;
  padding: 7px 10px;
  border: none;
  border-radius: 11px;
  background: transparent;
  color: var(--text);
  text-align: left;
  cursor: pointer;
}
.search-result.active {
  background: var(--chip-bg);
}
.search-result-main {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.search-result-name {
  font-size: 14px;
  font-weight: 600;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.search-result-group {
  flex: none;
  max-width: 45%;
  overflow: hidden;
  text-overflow: ellipsis;
}
.search-result-sub {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.search-dropdown mark {
  background: rgba(245, 158, 11, 0.38);
  color: inherit;
  border-radius: 3px;
  padding: 0 1px;
}
.search-empty,
.search-more {
  margin: 0;
  padding: 10px;
}

/* ---------- 右侧统一悬停区：内/外/快/编 + 页签 ----------
   桌面占 Grid 右列（内容宽，按钮靠右成簇）；home-actions 与
   页签之间的 12px 间隙成为容器内部，鼠标停在「编/首」之间
   也算悬停——此前两区不相连，展开时按钮左移、鼠标落入间隙
   触发收起、按钮移回再展开，来回闪动。
   手机端 display:contents（见 ≤720px），两行 Grid 区域不变。 */
.topbar-right {
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 12px;
}
.topbar-right .main-nav {
  margin-left: auto;
}

/* ---------- 内/外（自）+ 快/编 ---------- */
.home-actions {
  /* 内容宽：内/外/自/快/编 与页签同在右侧成簇；展开全称时
     右列变宽、中间列变窄，搜索同步缩短让位（见动态展开） */
  min-width: 0;
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
}
.network-group,
.quick-group {
  display: flex;
  align-items: center;
  gap: 6px;
}
.network-segmented button {
  min-width: 36px;
  height: 32px;
  padding: 0 8px;
  font-size: 13.5px;
}
.topbar-single-btn {
  min-width: 38px;
  height: 36px;
  padding: 0 10px;
  font-size: 14px;
  flex: none;
}

/* ---------- 页签（右侧） ---------- */
.main-nav {
  flex: none;
  display: flex;
  gap: 2px;
  background: var(--chip-bg);
  border-radius: 999px;
  padding: 3px;
  overflow: visible;
}
.main-nav button {
  border: none;
  background: transparent;
  color: var(--text-2);
  border-radius: 999px;
  min-width: 38px;
  height: 34px;
  padding: 0 10px;
  font-size: 14.5px;
  transition: background 0.15s ease, color 0.15s ease;
}
.main-nav button.active {
  background: var(--surface-solid);
  color: var(--text);
  font-weight: 600;
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.12);
}

/* ---------- 动态利用顶栏空间：按钮区展开全称 ----------
   折叠时标签只露 1em（全称首字即单字：内/外/自/快/编/首/待/控/设）；
   鼠标进入右侧统一悬停区（.topbar-right，含内/外/快/编、页签及两者间隙）或键盘聚焦其中时，标签宽度
   平滑展开到全称，搜索栏 flex-basis 同步收缩让位，品牌不动；
   鼠标离开后延迟 150ms 收回（迟滞防边缘闪动）。仅桌面（hover 设备且 >720px），触屏/手机保持单字。
   展开后全称已可见，按钮区 tooltip 关闭防重复（aria-label 保留）。 */
.expand-label {
  display: inline-block;
  width: 1em;
  overflow: hidden;
  white-space: nowrap;
  text-align: left;
  vertical-align: middle;
  /* 收起延迟 150ms（展开时清零，见下方），与搜索栏同步迟滞 */
  transition: width 0.28s ease 0.15s;
}
@media (hover: hover) and (min-width: 721px) {
  .topbar-inner:has(.topbar-right:hover, .topbar-right:focus-within)
    .expand-label.lbl-2 {
    width: 2em;
  }
  .topbar-inner:has(.topbar-right:hover, .topbar-right:focus-within)
    .expand-label.lbl-3 {
    width: 3em;
  }
  .topbar-inner:has(.topbar-right:hover, .topbar-right:focus-within)
    .expand-label.lbl-4 {
    width: 4em;
  }
  /* 搜索按原规则缩短：原 340→200 缩 140px，现 680→540 同量收缩；
     中间列更窄时由 calc(100%-24px) 继续压，居中保证左右等距 */
  .topbar-inner:has(.topbar-right:hover, .topbar-right:focus-within)
    .search-box {
    width: min(540px, calc(100% - 24px));
  }
  .topbar-inner:has(.topbar-right:hover, .topbar-right:focus-within)
    :is(.home-actions, .main-nav)
    .tip::after {
    display: none;
  }
  /* 展开立即生效：清掉基础规则的 150ms 收起迟滞 */
  .topbar-inner:has(.topbar-right:hover, .topbar-right:focus-within)
    :is(.expand-label, .search-box, .search-engine) {
    transition-delay: 0s;
  }
}
/* 中宽桌面：品牌名已先隐藏（≤1080px），展开时再压按钮内边距与
   引擎框宽，搜索由中间列宽自动压，保证 721px 起展开不溢出 */
@media (hover: hover) and (min-width: 721px) and (max-width: 920px) {
  :is(.topbar-single-btn, .main-nav button) {
    transition:
      background 0.15s ease,
      color 0.15s ease,
      padding-left 0.28s ease 0.15s,
      padding-right 0.28s ease 0.15s;
  }
  .topbar-inner:has(.topbar-right:hover, .topbar-right:focus-within)
    :is(.topbar-single-btn, .main-nav button) {
    padding-left: 6px;
    padding-right: 6px;
    transition-delay: 0s, 0s, 0s, 0s;
  }
  /* 引擎选择框同步收窄，把宽度留给输入框 */
  .topbar-inner:has(.topbar-right:hover, .topbar-right:focus-within)
    .search-engine {
    width: 72px;
  }
}
@media (prefers-reduced-motion: reduce) {
  .expand-label,
  .search-box {
    transition: none;
  }
}

@media (max-width: 720px) {
  .tip::after { display: none; }
  /* 手机顶栏两行（Jackie 2026-12-14 截图反馈）：
     第一行 品牌 | 快/编 | 首待控设（右）；第二行 搜索引擎+搜索框
     + 内/外（自）。用 Grid 区域定死两行——此前 flex-wrap 下
     搜索框 flex-basis:0 挤在第一行只被压缩、溢出右边缘不换行。
     home-actions 用 display:contents 拆开两组分别入格。
     360px 验算（内容宽 332）：行1 40+8+86+8+172=314≤332；
     行2 搜索 188（引擎 82+间距 6+输入 100）+8+网络三段 134
     （3×40+gap/padding/border）=330≤332，完整显示不溢出；
     430px 更宽裕。触控目标保持 ≥40px 高。 */
  .topbar-inner {
    padding: calc(8px + env(safe-area-inset-top)) 14px 8px;
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    grid-template-areas:
      'brand quick nav'
      'search search network';
    gap: 8px;
    align-items: center;
  }
  .brand {
    grid-area: brand;
    flex: none;
    min-width: 40px;
    min-height: 44px;
    justify-content: center;
  }
  /* 统一悬停容器在手机端拆开：home-actions 与页签仍按原
     Grid 区域入格（quick/network/nav），两行布局零变化；
     触屏无悬停，展开/迟滞规则本就只在 hover 设备生效 */
  .topbar-right,
  .home-actions {
    display: contents;
  }
  .topbar-right .main-nav {
    margin-left: 0;
  }
  .quick-group {
    grid-area: quick;
    justify-self: end;
  }
  .main-nav {
    grid-area: nav;
    justify-self: end;
  }
  .main-nav button {
    min-width: 40px;
    height: 40px;
    font-size: 15px;
  }
  .search-box {
    grid-area: search;
    /* 覆盖桌面 680px 居中规则：第二行整格拉伸，布局零变化 */
    justify-self: stretch;
    width: auto;
    max-width: none;
    min-width: 0;
  }
  .network-group {
    grid-area: network;
    flex: none;
    justify-self: end;
  }
  .search-box input {
    height: 44px;
    font-size: 16px; /* 防 iOS 聚焦自动缩放 */
    padding-right: 44px;
  }
  .search-engine {
    height: 44px;
    /* 82px：13px 字号下「站内卡片」四字 + 原生下拉箭头完整显示 */
    width: 82px;
    max-width: 82px;
    padding: 0 2px 0 8px;
    margin-right: 6px;
    font-size: 13px;
  }
  .search-clear {
    width: 36px;
    height: 40px;
  }
  .search-toggle {
    width: 36px;
    height: 40px;
    right: 40px;
  }
  .search-input-wrap.has-query input {
    padding-right: 80px;
  }
  .search-dropdown {
    min-width: 0;
    max-height: 56vh;
  }
  .search-result {
    min-height: 48px;
  }
  .network-segmented button {
    min-width: 40px;
    height: 40px;
    font-size: 14.5px;
  }
  .topbar-single-btn {
    min-width: 40px;
    height: 44px;
    font-size: 14.5px;
  }
}
/* 非首页无搜索/快编/网络：品牌 + 页签一行，页签靠右，不留空第二行 */
@media (max-width: 720px) {
  .topbar-inner:not(:has(.search-box)) {
    grid-template-areas: 'brand . nav';
  }
}
/* 目录钮停靠顶栏（GroupDirectory Teleport 进来）：第一行加 dir 格，
   按钮略压缩让位。360px 验算（内容宽 332）：品牌 40 + 目录 40 +
   快/编 76（2×38）+ 页签 158（4×38+padding/gap）+ 间距 3×6=18，
   合计 332，完整显示不溢出；430px 更宽裕。 */
@media (max-width: 720px) {
  .topbar-inner:has(> .group-directory.docked) {
    grid-template-columns: auto auto minmax(0, 1fr) auto;
    grid-template-areas:
      'brand dir quick nav'
      'search search search network';
    gap: 8px 6px;
  }
  .topbar-inner:has(> .group-directory.docked) .main-nav button {
    min-width: 38px;
    padding: 0 2px;
  }
  .topbar-inner:has(> .group-directory.docked) .quick-group .topbar-single-btn {
    min-width: 38px;
    padding: 0 4px;
  }
  .topbar-inner:has(> .group-directory.docked):not(:has(.search-box)) {
    grid-template-areas: 'brand dir . nav';
  }
}
</style>
