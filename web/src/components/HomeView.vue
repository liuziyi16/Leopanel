<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { api, ApiError, peekSnapshot } from '../api'
import { useNetwork } from '../composables/useNetwork'
import { panelSettings, setPanelSettings, settingsToInput } from '../composables/useSettings'
import { errorText, toast } from '../composables/useToast'
import type {
  Card,
  CardHealth,
  CardIconStyle,
  CardInput,
  AutobindMatch,
  DefaultOpenMode,
  Group,
  GroupDisplayMode,
  SearchEngine,
} from '../types'
import { copyText, isImeComposing, normalizeUrl, sessionGet, sessionSet, storageGet, storageSet } from '../utils'
import { widgetApi, type ContainerInfo } from '../widget-api'
import AlertsBar from './AlertsBar.vue'
import BookmarkImportModal from './BookmarkImportModal.vue'
import CompactCardChip from './CompactCardChip.vue'
import DockerWizardModal from './DockerWizardModal.vue'
import CardEditor from './CardEditor.vue'
import CardWindowModal from './CardWindowModal.vue'
import ConfirmDialog from './ConfirmDialog.vue'
import GroupSection from './GroupSection.vue'
import ImportantDatesModal from './ImportantDatesModal.vue'
import IconPicker from './IconPicker.vue'
import Modal from './Modal.vue'
import NavCard from './NavCard.vue'
import QuickLauncher, { type LauncherAction } from './QuickLauncher.vue'
import WeatherCapsule from './WeatherCapsule.vue'
import WidgetGrid from './widgets/WidgetGrid.vue'
import TodoWidget from './TodoWidget.vue'
import ServiceCards from './ServiceCards.vue'
import HomeClock from './HomeClock.vue'

const emit = defineEmits<{
  navigateConsole: [tab: 'certs' | 'github' | 'deadlinks']
  openTodos: []
  navigateSettings: []
}>()

const { effective: networkMode, detected, isManual, setNetworkMode } = useNetwork()

const groups = ref<Group[]>([])
const cards = ref<Card[]>([])
const loading = ref(true)
// SWR 快照首绘：有上次数据先画出来，load() 的网络响应随后覆盖。
{
  const snapGroups = peekSnapshot<Group[]>('/api/groups')
  const snapCards = peekSnapshot<Card[]>('/api/cards')
  if (Array.isArray(snapGroups) && Array.isArray(snapCards)) {
    groups.value = [...snapGroups].sort((a, b) => a.sort - b.sort)
    cards.value = snapCards
    loading.value = false
  }
}
const loadError = ref('')
const search = ref('')
/* Teleport 兜底：顶栏槽位确认存在前先在首页内渲染，搜索栏永不消失；
   挂载后切到顶栏（槽位在 App 里先于 HomeView 渲染，正常一帧内完成） */
const topbarReady = ref(false)
onMounted(() => {
  topbarReady.value = !!document.getElementById('topbar-search')
})
const editMode = ref(false)
const searchInput = ref<HTMLInputElement | null>(null)

/* ---------- 搜索引擎（站内过滤为默认；选择持久化到设置 + localStorage） ---------- */
const SEARCH_ENGINE_KEY = 'leopanel-search-engine'
const searchEngines: { value: SearchEngine; label: string; template?: string }[] = [
  { value: 'site', label: '站内卡片' },
  { value: 'baidu', label: '百度', template: 'https://www.baidu.com/s?wd=%s' },
  { value: 'bing', label: 'Bing', template: 'https://www.bing.com/search?q=%s' },
  { value: 'google', label: 'Google', template: 'https://www.google.com/search?q=%s' },
  { value: 'duckduckgo', label: 'DuckDuckGo', template: 'https://duckduckgo.com/?q=%s' },
  { value: 'custom', label: '自定义' },
]
const searchEngine = ref<SearchEngine>(
  (storageGet(SEARCH_ENGINE_KEY) as SearchEngine) || 'site',
)
if (!searchEngines.some((e) => e.value === searchEngine.value)) searchEngine.value = 'site'
// 服务端设置加载后以服务端为准
let searchEngineSeq = 0
let searchEngineQueue: Promise<void> = Promise.resolve()
let searchEnginePending = 0
watch(
  () => panelSettings.value?.searchEngine,
  (engine) => {
    // 有即时保存排队/在途时以乐观值为准，旧响应不回写
    if (searchEnginePending > 0) return
    if (engine && searchEngines.some((e) => e.value === engine)) {
      searchEngine.value = engine
      storageSet(SEARCH_ENGINE_KEY, engine)
    }
  },
  { immediate: true },
)
function onSearchEngineChange(engine: SearchEngine) {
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
const searchPlaceholder = computed(() => {
  const engine = searchEngines.find((e) => e.value === searchEngine.value)
  if (!engine || engine.value === 'site') return '搜索卡片'
  if (engine.value === 'custom' && !panelSettings.value?.customSearchUrl)
    return '自定义引擎未配置'
  return `用${engine.label}搜索`
})

/** 站内模式才过滤卡片；网络引擎模式下卡片照常全部显示 */
const searching = computed(
  () => searchEngine.value === 'site' && search.value.trim().length > 0,
)

async function load(silent = false) {
  if (!silent) loading.value = true
  loadError.value = ''
  try {
    const [g, c] = await Promise.all([api.listGroups(), api.listCards()])
    groups.value = [...g].sort((a, b) => a.sort - b.sort)
    cards.value = c
  } catch (e) {
    loadError.value = errorText(e)
  } finally {
    loading.value = false
  }
}
onMounted(load)

const groupNameById = computed(() => new Map(groups.value.map((g) => [g.id, g.name])))

/** 站内匹配口径统一：卡片名 / 分组名 / 描述(note) / 内外网与自定义 URL。
 *  下拉结果与页面卡片过滤共用，避免两边结果不一致。返回命中权重，0=不匹配 */
function cardMatchScore(card: Card, q: string): number {
  const name = card.name.toLowerCase()
  if (name === q) return 100
  if (name.startsWith(q)) return 80
  if (name.includes(q)) return 60
  if ((groupNameById.value.get(card.groupId) ?? '').toLowerCase().includes(q)) return 40
  if (card.note.toLowerCase().includes(q)) return 30
  if (
    card.lanUrl.toLowerCase().includes(q) ||
    card.wanUrl.toLowerCase().includes(q) ||
    card.customUrl.toLowerCase().includes(q)
  )
    return 20
  return 0
}

const cardsByGroup = computed<Map<number, Card[]>>(() => {
  const q = searchEngine.value === 'site' ? search.value.trim().toLowerCase() : ''
  const map = new Map<number, Card[]>()
  for (const c of cards.value) {
    if (q && cardMatchScore(c, q) === 0) continue
    const list = map.get(c.groupId) ?? []
    list.push(c)
    map.set(c.groupId, list)
  }
  for (const list of map.values()) list.sort((a, b) => a.sort - b.sort)
  return map
})
function cardsOf(groupId: number): Card[] {
  return cardsByGroup.value.get(groupId) ?? []
}

const visibleGroups = computed(() =>
  searching.value
    ? groups.value.filter((g) => (cardsByGroup.value.get(g.id)?.length ?? 0) > 0)
    : groups.value,
)

/* ---------- 站内搜索下拉结果 ----------
 * 与页面过滤并存：输入即过滤下方卡片，同时下拉列出前 8 个匹配供直接打开；
 * Ctrl+K 启动器不变（动作+卡片全局入口）。仅站内引擎模式出现。 */
const SEARCH_RESULT_LIMIT = 8
interface SearchResult {
  card: Card
  groupName: string
  score: number
}
const searchResults = computed<SearchResult[]>(() => {
  if (!searching.value) return []
  const q = search.value.trim().toLowerCase()
  const groupOrder = new Map(groups.value.map((g, i) => [g.id, i]))
  return cards.value
    .map((card) => ({
      card,
      groupName: groupNameById.value.get(card.groupId) ?? '',
      score: cardMatchScore(card, q),
    }))
    .filter((r) => r.score > 0)
    .sort(
      (a, b) =>
        b.score - a.score ||
        (groupOrder.get(a.card.groupId) ?? 0) - (groupOrder.get(b.card.groupId) ?? 0) ||
        a.card.sort - b.card.sort,
    )
    .slice(0, SEARCH_RESULT_LIMIT)
})
const searchResultTotal = computed(() => {
  if (!searching.value) return 0
  const q = search.value.trim().toLowerCase()
  return cards.value.filter((c) => cardMatchScore(c, q) > 0).length
})
const searchFocused = ref(false)
const searchDropdownDismissed = ref(false)
const searchActiveIndex = ref(0)
const searchDropdownOpen = computed(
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
function pickSearchResult(result: SearchResult) {
  searchDropdownDismissed.value = true
  searchInput.value?.blur()
  openCard(result.card)
}
function onSearchKeydown(e: KeyboardEvent) {
  if (isImeComposing(e)) return
  if (e.key === 'Enter') {
    e.preventDefault()
    onSearchEnter(e)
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
    // 先只关下拉（保留查询与页面过滤），再按 Esc 走全局清空
    e.preventDefault()
    e.stopPropagation()
    searchDropdownDismissed.value = true
  }
}

function cardUrl(card: Card): string {
  const primary = networkMode.value === 'lan' ? card.lanUrl : card.wanUrl
  const fallback = networkMode.value === 'lan' ? card.wanUrl : card.lanUrl
  return normalizeUrl(primary || fallback || card.customUrl || '')
}

function openCard(card: Card) {
  if (editMode.value) {
    openCardEditor(card)
    return
  }
  openCardUrl(card, 'default')
}

/** 页内小窗口当前打开的卡片 */
const cardWindow = ref<{ name: string; url: string } | null>(null)

/** 卡片打开方式：卡片自己的设置优先，'' 跟随全局默认（默认新标签页） */
function resolveOpenMode(card: Card): DefaultOpenMode {
  return card.openMode || panelSettings.value?.defaultOpenMode || 'new'
}

function openUrlByMode(name: string, rawUrl: string, mode: DefaultOpenMode) {
  const url = normalizeUrl(rawUrl)
  if (!url) return
  if (mode === 'window') cardWindow.value = { name, url }
  else if (mode === 'current') window.location.href = url
  else window.open(url, '_blank', 'noopener')
}

/** 右键菜单打开（编辑模式下也真打开）；target 指定内/外/自定义地址 */
function openCardUrl(card: Card, target: 'default' | 'lan' | 'wan' | 'custom') {
  const raw =
    target === 'lan'
      ? card.lanUrl
      : target === 'wan'
        ? card.wanUrl
        : target === 'custom'
          ? card.customUrl
          : ''
  const url = target === 'default' ? cardUrl(card) : normalizeUrl(raw || '')
  if (!url) {
    toast.info(`「${card.name}」还没有填地址，开启编辑模式补一下`)
    return
  }
  openUrlByMode(card.name, url, resolveOpenMode(card))
}

/** 右键菜单「在小窗口打开」：无视卡片/全局设置，强制页内小窗口 */
function openCardInWindow(card: Card) {
  const url = cardUrl(card)
  if (!url) {
    toast.info(`「${card.name}」还没有填地址，开启编辑模式补一下`)
    return
  }
  cardWindow.value = { name: card.name, url }
}

/** 右键菜单「复制卡片」：同组原卡片之后插入副本 */
const duplicatingIds = new Set<number>()
async function duplicateCard(card: Card) {
  if (duplicatingIds.has(card.id)) return
  duplicatingIds.add(card.id)
  try {
    const created = await api.duplicateCard(card.id)
    cards.value = await api.listCards()
    toast.success(`已复制为「${created.name}」`)
    void fetchAutobind()
  } catch (e) {
    toast.error(`复制失败：${errorText(e)}`)
  } finally {
    duplicatingIds.delete(card.id)
  }
}

/** 右键菜单「复制链接」：复制当前网络模式下的地址 */
async function copyCardLink(card: Card) {
  const url = cardUrl(card)
  if (!url) {
    toast.info(`「${card.name}」还没有填地址`)
    return
  }
  if (await copyText(url)) toast.success('链接已复制')
  else toast.error('复制失败，请长按/右键手动复制地址')
}

/* ---------- 卡片健康状态点轮询（60s，与后端缓存对齐；页面隐藏暂停） ---------- */
const healthByCard = ref<Record<number, CardHealth>>({})
const healthEnabled = computed(() => panelSettings.value?.cardHealthCheck ?? true)
let healthTimer: ReturnType<typeof setInterval> | null = null
let healthFetching = false

async function fetchHealth() {
  if (healthFetching || document.hidden || !healthEnabled.value) return
  healthFetching = true
  try {
    const res = await api.cardsHealth()
    if (!res.enabled) {
      healthByCard.value = {}
      return
    }
    const map: Record<number, CardHealth> = {}
    for (const item of res.items ?? []) map[item.cardId] = item
    healthByCard.value = map
  } catch (e) {
    if (e instanceof ApiError && e.status === 401 && healthTimer) {
      clearInterval(healthTimer)
      healthTimer = null
    }
    // 拉不到保留上次结果，点位不闪烁
  } finally {
    healthFetching = false
  }
}
watch(
  healthEnabled,
  (enabled) => {
    if (enabled && !healthTimer) {
      void fetchHealth()
      healthTimer = setInterval(() => void fetchHealth(), 60_000)
    } else if (!enabled && healthTimer) {
      clearInterval(healthTimer)
      healthTimer = null
      healthByCard.value = {}
    }
  },
  { immediate: true },
)
onUnmounted(() => {
  if (healthTimer) clearInterval(healthTimer)
  healthTimer = null
})

/* ---------- 绑定容器的指标轮询（有绑定卡片才轮询，10s，页面隐藏暂停） ---------- */
const containers = ref<ContainerInfo[]>([])
const containersLoaded = ref(false)
const hasBoundCards = computed(() => cards.value.some((c) => c.containerName?.trim()))
let containerTimer: ReturnType<typeof setInterval> | null = null
let containerFetching = false

async function fetchContainers() {
  if (containerFetching || document.hidden) return
  containerFetching = true
  try {
    const res = await widgetApi.containers()
    containers.value = res.containers ?? []
  } catch (e) {
    if (e instanceof ApiError && e.status === 401 && containerTimer) {
      clearInterval(containerTimer)
      containerTimer = null
    }
    // 拉不到就保留上次数据；首次失败则卡片显示「未找到容器」
    if (!containersLoaded.value) containers.value = []
  } finally {
    containersLoaded.value = true
    containerFetching = false
  }
}
function onVisibilityChange() {
  if (document.hidden) return
  if (hasBoundCards.value) void fetchContainers()
  void fetchHealth()
}
watch(
  hasBoundCards,
  (bound) => {
    if (bound && !containerTimer) {
      void fetchContainers()
      containerTimer = setInterval(() => void fetchContainers(), 10_000)
    } else if (!bound && containerTimer) {
      clearInterval(containerTimer)
      containerTimer = null
    }
  },
  { immediate: true },
)
onMounted(() => document.addEventListener('visibilitychange', onVisibilityChange))
onUnmounted(() => {
  if (containerTimer) clearInterval(containerTimer)
  containerTimer = null
  document.removeEventListener('visibilitychange', onVisibilityChange)
})

function containerFor(card: Card): ContainerInfo | null {
  if (!card.containerName?.trim()) return null
  return containers.value.find((c) => c.name === card.containerName) ?? null
}
function containerMissingFor(card: Card): boolean {
  return (
    !!card.containerName?.trim() && containersLoaded.value && !containerFor(card)
  )
}

/* ---------- 分组折叠（乐观更新，失败回滚） ---------- */
async function toggleGroupCollapse(group: Group) {
  if (searching.value) return
  const prev = group.collapsed
  group.collapsed = !prev
  try {
    const updated = await api.updateGroup(group.id, { collapsed: group.collapsed })
    const idx = groups.value.findIndex((g) => g.id === updated.id)
    if (idx >= 0) groups.value[idx] = { ...updated, sort: groups.value[idx].sort }
  } catch (e) {
    group.collapsed = prev
    toast.error(`折叠状态保存失败：${errorText(e)}`)
  }
}

function onSearchEnter(e?: KeyboardEvent) {
  if (e && isImeComposing(e)) return
  const q = search.value.trim()
  if (!q) return
  if (searchEngine.value !== 'site') {
    const engine = searchEngines.find((e) => e.value === searchEngine.value)
    const template =
      engine?.value === 'custom' ? panelSettings.value?.customSearchUrl : engine?.template
    if (!template || !template.includes('%s')) {
      toast.info('自定义搜索引擎未配置，请到「设置 → 首页与搜索」填写带 %s 的地址模板')
      return
    }
    const url = normalizeUrl(template.replaceAll('%s', encodeURIComponent(q)))
    if (!url) {
      toast.info('搜索引擎地址模板协议不受支持（仅 http/https）')
      return
    }
    // 网络搜索按全局打开方式：当前页则本页跳转，新标签/小窗口都开新标签
    if (panelSettings.value?.defaultOpenMode === 'current') window.location.href = url
    else window.open(url, '_blank', 'noopener')
    return
  }
  const picked =
    searchResults.value[searchActiveIndex.value] ?? searchResults.value[0]
  if (picked) pickSearchResult(picked)
}

/* ---------- Ctrl/Cmd+K 快速启动器 ---------- */
const launcherOpen = ref(false)
const importantDatesOpen = ref(false)
const launcherActions = computed<LauncherAction[]>(() => [
  { key: 'new-card', label: '新建卡片', keywords: 'add card 添加' },
  { key: 'new-group', label: '新建分组', keywords: 'add group 添加' },
  {
    key: 'toggle-edit',
    label: editMode.value ? '完成编辑' : '进入编辑模式',
    keywords: 'edit 编辑 排序',
  },
  {
    key: 'toggle-network',
    label: networkMode.value === 'lan' ? '切换到外网地址' : '切换到内网地址',
    keywords: 'lan wan 内网 外网 网络',
  },
  { key: 'todos', label: '打开待办', keywords: 'todo 待办 任务' },
  {
    key: 'important-dates',
    label: '重要日期提醒',
    keywords: 'birthday anniversary 生日 纪念日 忌日 农历 倒数日 提醒',
  },
  { key: 'console-certs', label: '控制台 · 证书监控', keywords: 'cert ssl 证书' },
  { key: 'console-github', label: '控制台 · GitHub 发布', keywords: 'github release' },
  { key: 'settings', label: '打开设置', keywords: 'settings 设置 外观 主题' },
  { key: 'docker-wizard', label: 'Docker 一键建卡', keywords: 'docker container 容器 建卡 向导' },
  { key: 'bookmark-import', label: '导入浏览器书签', keywords: 'bookmark import 书签 导入 html' },
  { key: 'console-deadlinks', label: '控制台 · 死链检测', keywords: 'dead link 死链 检测 健康' },
])
function onLauncherAction(key: string) {
  switch (key) {
    case 'new-card':
      openCardEditor(null, groups.value[0]?.id ?? null)
      break
    case 'new-group':
      openGroupEditor(null)
      break
    case 'toggle-edit':
      editMode.value = !editMode.value
      break
    case 'toggle-network':
      setNetworkMode(networkMode.value === 'lan' ? 'wan' : 'lan')
      break
    case 'todos':
      emit('openTodos')
      break
    case 'important-dates':
      importantDatesOpen.value = true
      break
    case 'console-certs':
      emit('navigateConsole', 'certs')
      break
    case 'console-github':
      emit('navigateConsole', 'github')
      break
    case 'settings':
      emit('navigateSettings')
      break
    case 'docker-wizard':
      dockerWizardOpen.value = true
      break
    case 'bookmark-import':
      bookmarkImportOpen.value = true
      break
    case 'console-deadlinks':
      emit('navigateConsole', 'deadlinks')
      break
  }
}
async function gotoGroup(group: Group) {
  if (group.collapsed) await toggleGroupCollapse(group)
  document
    .getElementById(`leo-group-${group.id}`)
    ?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}
function gotoWidgets() {
  document
    .getElementById('leo-widgets')
    ?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

/* ---------- 键盘快捷键：/ 聚焦搜索，Esc 清空搜索（菜单/弹窗的 Esc 各自处理） ---------- */
function isTypingTarget(e: KeyboardEvent): boolean {
  const el = e.target as HTMLElement | null
  if (!el) return false
  return (
    el.tagName === 'INPUT' ||
    el.tagName === 'TEXTAREA' ||
    el.tagName === 'SELECT' ||
    el.isContentEditable
  )
}
function modalOpen(): boolean {
  // 弹窗/小窗口/右键菜单打开时，快捷键让位给它们自己的 Esc 处理
  return !!document.querySelector(
    '.modal-backdrop, .card-window-backdrop, .card-context-menu, .quick-launcher-backdrop',
  )
}
function onGlobalKeydown(e: KeyboardEvent) {
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
    if (launcherOpen.value) return
    if (modalOpen()) return // 编辑弹窗等打开时不叠启动器
    e.preventDefault()
    launcherOpen.value = true
  } else if (e.key === '/' && !e.metaKey && !e.ctrlKey && !e.altKey) {
    if (isTypingTarget(e) || modalOpen()) return
    e.preventDefault()
    searchInput.value?.focus()
    searchInput.value?.select()
  } else if (e.key === 'Escape') {
    if (modalOpen()) return // 弹窗/小窗口自己关
    if (search.value) {
      search.value = ''
      searchInput.value?.blur()
    }
  }
}
onMounted(() => window.addEventListener('keydown', onGlobalKeydown))
onUnmounted(() => window.removeEventListener('keydown', onGlobalKeydown))

/* ---------- 卡片 / 分组 CRUD ---------- */
const cardEditor = ref<{ card: Card | null; groupId: number | null } | null>(null)
const groupEditor = ref<{
  group: Group | null
  name: string
  icon: string
  iconStyle: CardIconStyle
  hideTitle: boolean
  displayMode: GroupDisplayMode
} | null>(null)

const dockerWizardOpen = ref(false)
const bookmarkImportOpen = ref(false)

/* ---------- 同名卡片一键绑定容器 ----------
 * 旧卡片（绑定功能上线前建的/导入的）containerName 为空，只显示
 * 健康点不显示 CPU/RAM。卡片名与容器名完全一致时，横幅提示一键
 * 绑定（预览+确认，不静默改数据）。 */
const autobindMatches = ref<AutobindMatch[]>([])
/** 忽略按匹配集合指纹记：新卡片加入匹配集合后横幅会重新出现 */
const autobindFingerprint = computed(() =>
  autobindMatches.value
    .map((m) => `${m.cardId}:${m.containerName}`)
    .sort()
    .join('|'),
)
const autobindDismissedFingerprint = ref(
  sessionGet('leopanel-autobind-dismissed') ?? '',
)
const autobindDismissed = computed(
  () =>
    !!autobindFingerprint.value &&
    autobindDismissedFingerprint.value === autobindFingerprint.value,
)
const autobindConfirmOpen = ref(false)
const autobindBusy = ref(false)
let autobindSeq = 0
async function fetchAutobind() {
  const seq = ++autobindSeq
  try {
    const res = await api.dockerAutobindPreview()
    if (seq !== autobindSeq) return
    autobindMatches.value = res.available ? (res.matches ?? []) : []
  } catch {
    if (seq === autobindSeq) autobindMatches.value = []
  }
}
onMounted(fetchAutobind)
function dismissAutobind() {
  autobindDismissedFingerprint.value = autobindFingerprint.value
  sessionSet('leopanel-autobind-dismissed', autobindFingerprint.value)
}
/** wizard 建卡 / 书签导入后：刷新卡片 + 重新探测一键绑定 */
function onExternalCardsChanged() {
  void load(true)
  void fetchAutobind()
}
async function applyAutobind() {
  autobindBusy.value = true
  try {
    const res = await api.dockerAutobindApply(autobindMatches.value.map((m) => m.cardId))
    for (const bound of res.bound ?? []) {
      const idx = cards.value.findIndex((c) => c.id === bound.id)
      if (idx >= 0) cards.value[idx] = bound
    }
    autobindConfirmOpen.value = false
    toast.success(`已绑定 ${res.count} 张卡片，CPU/内存占用开始显示`)
    await fetchAutobind()
    void fetchContainers()
  } catch (e) {
    toast.error(`绑定失败：${errorText(e)}`)
  } finally {
    autobindBusy.value = false
  }
}

function openGroupEditor(group: Group | null) {
  groupEditor.value = {
    group,
    name: group?.name ?? '',
    icon: group?.icon ?? '',
    iconStyle: group?.iconStyle ?? '',
    hideTitle: group?.hideTitle ?? false,
    displayMode: group?.displayMode ?? 'card',
  }
}

/** 分组头部一键切换卡片/紧凑书签（乐观更新，失败回滚） */
async function toggleGroupDisplayMode(group: Group) {
  const prev = group.displayMode ?? 'card'
  const next: GroupDisplayMode = prev === 'compact' ? 'card' : 'compact'
  group.displayMode = next
  try {
    const updated = await api.updateGroup(group.id, { displayMode: next })
    const idx = groups.value.findIndex((g) => g.id === updated.id)
    if (idx >= 0) groups.value[idx] = { ...updated, sort: groups.value[idx].sort }
    toast.success(next === 'compact' ? '已切换为紧凑书签' : '已切换为普通卡片')
  } catch (e) {
    group.displayMode = prev
    toast.error(`切换失败：${errorText(e)}`)
  }
}
const pendingDelete = ref<
  { type: 'card'; card: Card } | { type: 'group'; group: Group } | null
>(null)
const deleting = ref(false)

function openCardEditor(card: Card | null, groupId: number | null = null) {
  cardEditor.value = { card, groupId }
}

const savingCard = ref(false)
async function saveCard(input: CardInput, id: number | null) {
  if (savingCard.value) return
  savingCard.value = true
  try {
    if (id === null) {
      const created = await api.createCard(input)
      cards.value.push(created)
      toast.success('卡片已添加')
    } else {
      const updated = await api.updateCard(id, input)
      const idx = cards.value.findIndex((c) => c.id === id)
      if (idx >= 0) cards.value[idx] = updated
      toast.success('已保存')
    }
    cardEditor.value = null
    void fetchAutobind()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    savingCard.value = false
  }
}

const savingGroup = ref(false)
async function saveGroup() {
  const ed = groupEditor.value
  if (!ed || !ed.name.trim() || savingGroup.value) return
  savingGroup.value = true
  try {
    const icon = ed.icon.trim()
    const payload = {
      name: ed.name.trim(),
      icon,
      iconStyle: (icon ? ed.iconStyle : '') as CardIconStyle,
      hideTitle: ed.hideTitle,
      displayMode: ed.displayMode,
    }
    if (ed.group) {
      const updated = await api.updateGroup(ed.group.id, payload)
      const idx = groups.value.findIndex((g) => g.id === updated.id)
      if (idx >= 0) groups.value[idx] = updated
    } else {
      const created = await api.createGroup(payload)
      groups.value.push(created)
    }
    groupEditor.value = null
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    savingGroup.value = false
  }
}

async function confirmDelete() {
  const target = pendingDelete.value
  if (!target || deleting.value) return
  deleting.value = true
  try {
    if (target.type === 'card') {
      await api.deleteCard(target.card.id)
      cards.value = cards.value.filter((c) => c.id !== target.card.id)
    } else {
      await api.deleteGroup(target.group.id)
      groups.value = groups.value.filter((g) => g.id !== target.group.id)
      cards.value = cards.value.filter((c) => c.groupId !== target.group.id)
    }
    pendingDelete.value = null
    toast.success('已删除')
    void fetchAutobind()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    deleting.value = false
  }
}

/* ---------- 拖拽排序（原生 HTML5 DnD，桌面优先） ---------- */
const dragCardId = ref<number | null>(null)
const dropCard = ref<{ id: number; pos: 'before' | 'after' } | null>(null)
const dropAppendGroupId = ref<number | null>(null)
const dragGroupId = ref<number | null>(null)
const dropGroup = ref<{ id: number; pos: 'before' | 'after' } | null>(null)

const canDrag = computed(() => editMode.value && !searching.value)

function clearDrag() {
  dragCardId.value = null
  dropCard.value = null
  dropAppendGroupId.value = null
  dragGroupId.value = null
  dropGroup.value = null
}

function onCardDragStart(card: Card, e: DragEvent) {
  dragCardId.value = card.id
  e.dataTransfer?.setData('text/plain', `card:${card.id}`)
  if (e.dataTransfer) e.dataTransfer.effectAllowed = 'move'
}

function onCardDragOver(card: Card, e: DragEvent) {
  if (dragCardId.value === null || dragCardId.value === card.id) return
  e.preventDefault()
  e.stopPropagation()
  const rect = (e.currentTarget as HTMLElement).getBoundingClientRect()
  const pos = e.clientX < rect.left + rect.width / 2 ? 'before' : 'after'
  dropCard.value = { id: card.id, pos }
  dropAppendGroupId.value = null
  if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'
}

async function onCardDrop(card: Card, e: DragEvent) {
  e.preventDefault()
  e.stopPropagation()
  const draggedId = dragCardId.value
  const pos = dropCard.value?.id === card.id ? dropCard.value.pos : 'before'
  clearDrag()
  if (draggedId === null || draggedId === card.id) return
  await moveCard(draggedId, card.groupId, card.id, pos)
}

function onGroupDragStart(group: Group, e: DragEvent) {
  dragGroupId.value = group.id
  e.dataTransfer?.setData('text/plain', `group:${group.id}`)
  if (e.dataTransfer) e.dataTransfer.effectAllowed = 'move'
}

function onSectionDragOver(group: Group, e: DragEvent) {
  if (dragCardId.value !== null) {
    // 拖卡片到分组空白区 = 落到组尾
    e.preventDefault()
    dropAppendGroupId.value = group.id
    dropCard.value = null
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'
  } else if (dragGroupId.value !== null && dragGroupId.value !== group.id) {
    e.preventDefault()
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect()
    const pos = e.clientY < rect.top + rect.height / 2 ? 'before' : 'after'
    dropGroup.value = { id: group.id, pos }
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'
  }
}

async function onSectionDrop(group: Group, e: DragEvent) {
  e.preventDefault()
  if (dragCardId.value !== null) {
    const draggedId = dragCardId.value
    clearDrag()
    await moveCard(draggedId, group.id, null, 'after')
  } else if (dragGroupId.value !== null) {
    const draggedId = dragGroupId.value
    const pos = dropGroup.value?.id === group.id ? dropGroup.value.pos : 'before'
    clearDrag()
    if (draggedId !== group.id) await moveGroup(draggedId, group.id, pos)
  }
}

/** 把卡片移到目标分组的锚点卡片前/后（anchorId=null 表示组尾），乐观更新后持久化 */
async function moveCard(
  draggedId: number,
  targetGroupId: number,
  anchorId: number | null,
  pos: 'before' | 'after',
) {
  const dragged = cards.value.find((c) => c.id === draggedId)
  if (!dragged) return
  const sourceGroupId = dragged.groupId
  const targetList = cards.value
    .filter((c) => c.groupId === targetGroupId && c.id !== draggedId)
    .sort((a, b) => a.sort - b.sort)
  let insertAt = targetList.length
  if (anchorId !== null) {
    const idx = targetList.findIndex((c) => c.id === anchorId)
    if (idx >= 0) insertAt = pos === 'before' ? idx : idx + 1
  }
  targetList.splice(insertAt, 0, dragged)
  dragged.groupId = targetGroupId
  targetList.forEach((c, i) => (c.sort = i))
  if (sourceGroupId !== targetGroupId) {
    cards.value
      .filter((c) => c.groupId === sourceGroupId)
      .sort((a, b) => a.sort - b.sort)
      .forEach((c, i) => (c.sort = i))
  }
  try {
    await api.reorderCards(
      targetGroupId,
      targetList.map((c) => c.id),
    )
  } catch (e) {
    toast.error(`排序保存失败：${errorText(e)}`)
    load()
  }
}

/** 触屏降级：编辑模式上下移按钮（复用拖拽的 moveCard/moveGroup 持久化逻辑） */
async function moveCardBy(card: Card, dir: -1 | 1) {
  if (searching.value) return
  const list = cardsOf(card.groupId)
  const idx = list.findIndex((c) => c.id === card.id)
  const neighbor = list[idx + dir]
  if (idx < 0 || !neighbor) return
  await moveCard(card.id, card.groupId, neighbor.id, dir < 0 ? 'before' : 'after')
}

async function moveGroupBy(group: Group, dir: -1 | 1) {
  const idx = groups.value.findIndex((g) => g.id === group.id)
  const neighbor = groups.value[idx + dir]
  if (idx < 0 || !neighbor) return
  await moveGroup(group.id, neighbor.id, dir < 0 ? 'before' : 'after')
}

async function moveGroup(draggedId: number, anchorId: number, pos: 'before' | 'after') {
  const list = [...groups.value]
  const from = list.findIndex((g) => g.id === draggedId)
  if (from < 0) return
  const [moved] = list.splice(from, 1)
  let insertAt = list.findIndex((g) => g.id === anchorId)
  if (insertAt < 0) insertAt = list.length
  else if (pos === 'after') insertAt += 1
  list.splice(insertAt, 0, moved)
  list.forEach((g, i) => (g.sort = i))
  groups.value = list
  try {
    await api.reorderGroups(list.map((g) => g.id))
  } catch (e) {
    toast.error(`排序保存失败：${errorText(e)}`)
    load()
  }
}
</script>

<template>
  <div class="home">
    <div class="hero">
      <HomeClock />
      <WeatherCapsule />
    </div>

    <AlertsBar @navigate="emit('navigateConsole', $event)" />

    <!-- 搜索/内外网/编辑 Teleport 到 App 顶栏（页签在顶栏右侧）；槽位未就绪时内联兜底 -->
    <Teleport to="#topbar-search" :disabled="!topbarReady">
      <div class="search-box">
        <select
          class="search-engine"
          aria-label="搜索引擎"
          title="搜索引擎（站内卡片为默认）"
          :value="searchEngine"
          @change="onSearchEngineChange(($event.target as HTMLSelectElement).value as SearchEngine)"
        >
          <option v-for="e in searchEngines" :key="e.value" :value="e.value">
            {{ e.label }}
          </option>
        </select>
        <div class="search-input-wrap">
          <input
            ref="searchInput"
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
            :placeholder="searchPlaceholder"
            title="快捷键：/ 聚焦搜索，Ctrl/⌘+K 快速打开，Esc 关闭下拉/清空"
            @keydown="onSearchKeydown"
            @focus="searchFocused = true"
            @blur="searchFocused = false"
          />
          <button
            v-if="search"
            class="icon-btn search-clear"
            aria-label="清空搜索"
            title="清空搜索"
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
                :key="r.card.id"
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
                    <template v-for="(part, pi) in highlightParts(r.card.name)" :key="pi">
                      <mark v-if="part.hit">{{ part.text }}</mark>
                      <template v-else>{{ part.text }}</template>
                    </template>
                  </span>
                  <span v-if="r.groupName" class="chip search-result-group">
                    <template v-for="(part, pi) in highlightParts(r.groupName)" :key="pi">
                      <mark v-if="part.hit">{{ part.text }}</mark>
                      <template v-else>{{ part.text }}</template>
                    </template>
                  </span>
                </span>
                <span
                  v-if="r.card.note || cardUrl(r.card)"
                  class="search-result-sub faint small"
                >
                  <template
                    v-for="(part, pi) in highlightParts(r.card.note || cardUrl(r.card))"
                    :key="pi"
                  >
                    <mark v-if="part.hit">{{ part.text }}</mark>
                    <template v-else>{{ part.text }}</template>
                  </template>
                </span>
              </button>
              <p v-if="searchResultTotal > searchResults.length" class="search-more faint small">
                共 {{ searchResultTotal }} 张匹配，下方卡片已过滤显示全部
              </p>
            </template>
          </div>
        </div>
      </div>
        <div class="segmented network-segmented" role="group" aria-label="网络模式">
          <button
            :class="{ active: networkMode === 'lan' }"
            title="内网地址"
            aria-label="内网地址"
            @click="setNetworkMode('lan')"
          >
            内
          </button>
          <button
            :class="{ active: networkMode === 'wan' }"
            title="外网地址"
            aria-label="外网地址"
            @click="setNetworkMode('wan')"
          >
            外
          </button>
        </div>
        <button
          v-if="isManual"
          class="btn btn-ghost btn-sm topbar-single-btn"
          :title="`跟随自动（当前手动选择，自动检测为${detected === 'wan' ? '外网' : '内网'}）`"
          aria-label="跟随自动检测网络"
          @click="setNetworkMode(null)"
        >
          自
        </button>
    </Teleport>
    <Teleport to="#topbar-actions" :disabled="!topbarReady">
      <div class="toolbar-right">
        <button
          class="btn topbar-single-btn"
          title="快速打开（Ctrl/⌘+K）"
          aria-label="快速打开"
          @click="launcherOpen = true"
        >
          快
        </button>
        <button
          class="btn topbar-single-btn"
          :class="{ 'btn-primary': editMode }"
          :title="editMode ? '完成编辑' : '编辑模式'"
          :aria-label="editMode ? '完成编辑' : '编辑模式'"
          @click="editMode = !editMode"
        >
          {{ editMode ? '完' : '编' }}
        </button>
      </div>
    </Teleport>
    <p v-if="editMode" class="edit-hint faint small">
      编辑模式：拖拽卡片排序（可跨组），拖分组标题旁的 ⠿ 排分组；触屏可用卡片/分组上的 ↑↓ 按钮排序；点击卡片编辑；分组标题旁 ☰/▦ 切换紧凑书签/普通卡片，页面底部可 Docker 一键建卡 / 导入浏览器书签。
    </p>

    <div
      v-if="autobindMatches.length && !autobindDismissed"
      class="autobind-banner glass"
      role="status"
    >
      <span>
        🐳 发现 {{ autobindMatches.length }} 张卡片与 Docker 容器同名
        （{{ autobindMatches.slice(0, 4).map((m) => m.cardName).join('、')
        }}{{ autobindMatches.length > 4 ? ' 等' : '' }}），
        绑定后卡片上直接显示 CPU/内存占用。
      </span>
      <button class="btn btn-sm btn-primary" @click="autobindConfirmOpen = true">
        一键绑定
      </button>
      <button class="btn btn-sm btn-ghost" title="本次会话不再提示" @click="dismissAutobind">
        忽略
      </button>
    </div>

    <ServiceCards />
    <div id="leo-widgets">
      <WidgetGrid :edit-mode="editMode" />
    </div>
    <TodoWidget @open="emit('openTodos')" />

    <div v-if="loading" class="empty-state"><span class="spinner" /> 加载中…</div>
    <div v-else-if="loadError" class="empty-state">
      加载失败：{{ loadError }}
      <div style="margin-top: 12px"><button class="btn" @click="load()">重试</button></div>
    </div>
    <template v-else>
      <div v-if="searching && visibleGroups.length === 0" class="empty-state">
        没有匹配「{{ search }}」的卡片
      </div>

      <GroupSection
        v-for="group in visibleGroups"
        :id="`leo-group-${group.id}`"
        :key="group.id"
        :group="group"
        :edit-mode="editMode"
        :drop-append="dropAppendGroupId === group.id && dragCardId !== null"
        :group-drop="dropGroup?.id === group.id ? dropGroup.pos : null"
        :group-dragging="dragGroupId === group.id"
        :collapsed="!!group.collapsed && !searching"
        @add-card="openCardEditor(null, $event.id)"
        @toggle-collapse="toggleGroupCollapse"
        @move-group="moveGroupBy"
        @rename="openGroupEditor($event)"
        @toggle-display-mode="toggleGroupDisplayMode"
        @remove="pendingDelete = { type: 'group', group: $event }"
        @group-dragstart="onGroupDragStart"
        @section-dragover="onSectionDragOver"
        @section-drop="onSectionDrop"
        @group-dragend="clearDrag"
      >
        <div
          v-if="(cardsByGroup.get(group.id)?.length ?? 0) && group.displayMode === 'compact'"
          class="compact-grid"
        >
          <CompactCardChip
            v-for="card in cardsByGroup.get(group.id) ?? []"
            :key="card.id"
            :card="card"
            :edit-mode="editMode"
            :draggable="canDrag"
            :dragging="dragCardId === card.id"
            :drop-before="dropCard?.id === card.id && dropCard.pos === 'before'"
            :drop-after="dropCard?.id === card.id && dropCard.pos === 'after'"
            :health="healthEnabled ? (healthByCard[card.id] ?? null) : null"
            @click="openCard"
            @open-url="openCardUrl"
            @open-window="openCardInWindow"
            @duplicate="duplicateCard"
            @copy-link="copyCardLink"
            @move="moveCardBy"
            @edit="openCardEditor($event)"
            @remove="pendingDelete = { type: 'card', card: $event }"
            @dragstart="onCardDragStart"
            @dragover="onCardDragOver"
            @drop="onCardDrop"
            @dragend="clearDrag"
          />
        </div>
        <div v-else-if="cardsByGroup.get(group.id)?.length" class="card-grid">
          <NavCard
            v-for="card in cardsByGroup.get(group.id) ?? []"
            :key="card.id"
            :card="card"
            :edit-mode="editMode"
            :draggable="canDrag"
            :dragging="dragCardId === card.id"
            :drop-before="dropCard?.id === card.id && dropCard.pos === 'before'"
            :drop-after="dropCard?.id === card.id && dropCard.pos === 'after'"
            :container="containerFor(card)"
            :container-missing="containerMissingFor(card)"
            :health="healthEnabled ? (healthByCard[card.id] ?? null) : null"
            @click="openCard"
            @open-url="openCardUrl"
            @open-window="openCardInWindow"
            @duplicate="duplicateCard"
            @copy-link="copyCardLink"
            @move="moveCardBy"
            @edit="openCardEditor($event)"
            @remove="pendingDelete = { type: 'card', card: $event }"
            @dragstart="onCardDragStart"
            @dragover="onCardDragOver"
            @drop="onCardDrop"
            @dragend="clearDrag"
          />
        </div>
        <div v-else class="group-empty faint small">
          <template v-if="editMode">
            这个分组还没有卡片，
            <a href="#" @click.prevent="openCardEditor(null, group.id)">添加一张</a>
          </template>
          <template v-else>
            这个分组还没有卡片，
            <a href="#" @click.prevent="openCardEditor(null, group.id)">添加一张</a>
          </template>
        </div>
      </GroupSection>

      <div v-if="editMode" class="add-group-row">
        <button class="btn" @click="openGroupEditor(null)">＋ 新建分组</button>
        <button
          v-if="groups.length"
          class="btn"
          @click="openCardEditor(null, groups[0].id)"
        >
          ＋ 新建卡片
        </button>
        <button class="btn" @click="dockerWizardOpen = true">🐳 Docker 一键建卡</button>
        <button class="btn" @click="bookmarkImportOpen = true">🔖 导入浏览器书签</button>
      </div>
      <div v-if="!groups.length && !editMode" class="empty-state">
        还没有分组，点右上角「编辑」开始添加，或
        <a href="#" @click.prevent="dockerWizardOpen = true">从 Docker 容器一键建卡</a>
        /
        <a href="#" @click.prevent="bookmarkImportOpen = true">导入浏览器书签</a>
      </div>
    </template>

    <CardEditor
      v-if="cardEditor"
      :card="cardEditor.card"
      :groups="groups"
      :default-group-id="cardEditor.groupId"
      :saving="savingCard"
      @save="saveCard"
      @close="cardEditor = null"
      @remove="
        cardEditor = null;
        pendingDelete = { type: 'card', card: $event }
      "
    />

    <Modal
      v-if="groupEditor"
      :title="groupEditor.group ? '编辑分组' : '新建分组'"
      @close="groupEditor = null"
    >
      <form @submit.prevent="saveGroup">
        <label class="field">
          <span>分组名称</span>
          <input v-model="groupEditor.name" placeholder="如：常用服务" autofocus />
        </label>
        <div class="field">
          <span>分组图标</span>
          <IconPicker
            :icon="groupEditor.icon"
            :icon-style="groupEditor.iconStyle"
            empty-hint="留空则分组标题前不显示图标"
            @update:icon="groupEditor.icon = $event"
            @update:icon-style="groupEditor.iconStyle = $event"
          />
        </div>
        <div class="field">
          <span>展示方式</span>
          <div class="segmented">
            <button
              type="button"
              :class="{ active: groupEditor.displayMode === 'card' }"
              @click="groupEditor.displayMode = 'card'"
            >
              普通卡片
            </button>
            <button
              type="button"
              :class="{ active: groupEditor.displayMode === 'compact' }"
              @click="groupEditor.displayMode = 'compact'"
            >
              紧凑书签
            </button>
          </div>
          <p class="field-hint">紧凑书签以小图标 + 标题的密集 chips 排布，适合链接多的分组（如导入的书签）。</p>
        </div>
        <div class="field group-hide-title">
          <label class="hide-title-toggle">
            <button
              type="button"
              class="switch"
              :class="{ on: groupEditor.hideTitle }"
              :disabled="!groupEditor.icon.trim()"
              aria-label="隐藏分组标题"
              @click="groupEditor.hideTitle = !groupEditor.hideTitle"
            />
            隐藏标题，只显示图标
          </label>
          <p class="field-hint">
            {{
              groupEditor.icon.trim()
                ? '分组标题文字将隐藏，悬停图标可看到分组名；折叠/展开照常可用。'
                : '先设置分组图标，才能隐藏标题。'
            }}
          </p>
        </div>
        <div class="modal-foot">
          <button type="button" class="btn" @click="groupEditor = null">取消</button>
          <button
            type="submit"
            class="btn btn-primary"
            :disabled="!groupEditor.name.trim() || savingGroup"
          >
            <span v-if="savingGroup" class="spinner" />
            保存
          </button>
        </div>
      </form>
    </Modal>

    <DockerWizardModal
      v-if="dockerWizardOpen"
      :groups="groups"
      @close="dockerWizardOpen = false"
      @created="onExternalCardsChanged"
    />
    <BookmarkImportModal
      v-if="bookmarkImportOpen"
      @close="bookmarkImportOpen = false"
      @imported="onExternalCardsChanged"
    />

    <ConfirmDialog
      v-if="pendingDelete"
      :title="pendingDelete.type === 'card' ? '删除卡片' : '删除分组'"
      :message="
        pendingDelete.type === 'card'
          ? `确定删除卡片「${pendingDelete.card.name}」？`
          : `确定删除分组「${pendingDelete.group.name}」？分组内的卡片会一并删除。`
      "
      :busy="deleting"
      @confirm="confirmDelete"
      @cancel="pendingDelete = null"
    />

    <ConfirmDialog
      v-if="autobindConfirmOpen"
      title="一键绑定同名容器"
      :message="`将把 ${autobindMatches.length} 张卡片绑定到同名容器（${autobindMatches.map((m) => m.cardName).join('、')}），绑定后卡片显示 CPU/内存占用与运行状态点，不再显示健康点。地址、图标等其他设置不变，可随时在卡片编辑器里解除绑定。`"
      confirm-text="绑定"
      :busy="autobindBusy"
      @confirm="applyAutobind"
      @cancel="autobindConfirmOpen = false"
    />

    <CardWindowModal
      v-if="cardWindow"
      :name="cardWindow.name"
      :url="cardWindow.url"
      @close="cardWindow = null"
    />

    <ImportantDatesModal
      v-if="importantDatesOpen"
      @close="importantDatesOpen = false"
    />

    <QuickLauncher
      v-if="launcherOpen"
      :cards="cards"
      :groups="groups"
      :actions="launcherActions"
      @close="launcherOpen = false"
      @open-card="openCardUrl($event, 'default')"
      @goto-group="gotoGroup"
      @goto-widgets="gotoWidgets"
      @action="onLauncherAction"
    />

    <p class="shortcut-hint faint small" title="键盘快捷键">
      快捷键：<kbd>/</kbd> 聚焦搜索 · <kbd>Ctrl/⌘+K</kbd> 快速打开 ·
      <kbd>Esc</kbd> 清空搜索 / 关闭菜单与弹窗
    </p>
  </div>
</template>

<style scoped>
/* 顶部区：左时钟日期，右常驻宽版天气面板，充分利用宽屏 */
.hero {
  display: grid;
  grid-template-columns: minmax(290px, 380px) minmax(0, 1fr);
  align-items: stretch;
  gap: var(--density-widget-gap);
  margin-top: 6px;
}
/* 顶栏控件（Teleport 到 App 顶栏）：搜索缩短，内外网/快速打开/编辑单字按钮 */
.search-box {
  flex: 0 1 340px;
  min-width: 0;
  width: 100%;
  max-width: 340px; margin-right: 8px;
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
.search-dropdown {
  position: absolute;
  top: calc(100% + 8px);
  left: 0;
  right: 0;
  min-width: min(320px, 86vw);
  max-height: min(420px, 62vh);
  overflow-y: auto;
  overscroll-behavior: contain;
  z-index: 80;
  padding: 6px;
  border-radius: 16px;
  border: 1px solid var(--border);
  background: var(--surface);
  backdrop-filter: blur(18px) saturate(1.4);
  -webkit-backdrop-filter: blur(18px) saturate(1.4);
  box-shadow: var(--shadow);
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
.toolbar-right {
  display: flex;
  align-items: center;
  gap: 8px;
}
.network-segmented button {
  width: 36px;
  height: 32px;
  padding: 0;
  font-size: 13.5px;
}
.topbar-single-btn {
  width: 38px;
  height: 36px;
  padding: 0;
  font-size: 14px;
  flex: none;
}
.hide-title-toggle {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
  cursor: pointer;
}
.hide-title-toggle .switch:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}
.shortcut-hint {
  margin: 36px 2px 0;
  text-align: center;
}
.shortcut-hint kbd {
  font-family: inherit;
  font-size: 11.5px;
  padding: 1px 6px;
  border: 1px solid var(--border-strong);
  border-bottom-width: 2px;
  border-radius: 5px;
  background: var(--chip-bg);
}
.autobind-banner {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
  padding: 11px 16px;
  margin: 14px 0 4px;
  border-radius: var(--radius);
  font-size: 13.5px;
}
.autobind-banner span {
  flex: 1;
  min-width: 220px;
}
.edit-hint {
  margin: 10px 2px 0;
}
.widget-slot {
  /* MVP+ 服务集成四格卡 / 二期小组件区预留位 */
  display: none;
}
/* 单元网格：1 列 ≈ 半张 1x2 卡；1x1 占 1x1、1x2 占 2x1、2x2 占 2x2，dense 填空 */
.card-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(var(--density-card-min, 118px), 1fr));
  grid-auto-rows: minmax(72px, auto);
  grid-auto-flow: dense;
  gap: var(--density-card-gap);
}
.compact-grid {
  display: flex;
  flex-wrap: wrap;
  gap: var(--density-chip-gap);
}
.group-empty {
  border: 1px dashed var(--border-strong);
  border-radius: var(--radius);
  padding: 20px;
  text-align: center;
}
.add-group-row {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  margin-top: 34px;
}
@media (max-width: 1100px) {
  /* 中屏：时钟收窄，天气面板仍占满剩余宽度 */
  .hero {
    grid-template-columns: minmax(250px, 320px) minmax(0, 1fr);
  }
}
@media (max-width: 720px) {
  .hero {
    grid-template-columns: minmax(0, 1fr);
    gap: min(var(--density-widget-gap), 12px);
    margin-top: 2px;
  }
  .hero > * {
    min-width: 0;
  }
  /* 天气逐小时横滚条：横滑不带动整页（组件本体不在本次范围，用 :deep 约束） */
  .hero :deep(.hour-strip) {
    overscroll-behavior-x: contain;
  }
  /* 顶栏次行整行搜索；首行单字按钮触控 ≥40px */
  .search-box {
    flex: 1 1 auto;
    max-width: none;
  }
  .search-box input {
    height: 44px;
    font-size: 16px; /* 防 iOS 聚焦自动缩放 */
    padding-right: 50px;
  }
  .search-engine {
    height: 44px;
    width: 92px;
    max-width: 92px;
    padding: 0 4px;
    margin-right: 6px;
    font-size: 16px;
  }
  .search-clear {
    width: 40px;
    height: 40px;
  }
  .search-dropdown {
    min-width: 0;
    max-height: 56vh;
  }
  .search-result {
    min-height: 48px;
  }
  .toolbar-right {
    gap: 6px;
  }
  .network-segmented button {
    width: 40px;
    height: 40px;
    font-size: 14.5px;
  }
  .topbar-single-btn {
    width: 40px;
    height: 44px;
    font-size: 14.5px;
  }
  .autobind-banner span {
    flex-basis: 100%;
    min-width: 0;
  }
  .autobind-banner .btn {
    flex: 1;
    min-height: 44px;
  }
  /* 触屏无键盘，快捷键提示只占行高 */
  .shortcut-hint {
    display: none;
  }
  /* 移动端 2 单元列：1x1 两张一行，1x2/2x2 占满整行（NavCard 内 span 2） */
  .card-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    /* 82px 行高（原 86）：2x2 两行+gap 约 174px，仍容纳名称+备注+指标+状态行 */
    grid-auto-rows: minmax(82px, auto);
    gap: min(var(--density-card-gap), 12px);
  }
  .group-empty {
    padding: 16px 12px;
  }
  .add-group-row {
    margin-top: 26px;
  }
  .add-group-row .btn {
    flex: 1 1 140px;
    min-height: 46px;
  }
}
</style>
