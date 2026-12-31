<script setup lang="ts">
import { computed, onActivated, onDeactivated, onMounted, onUnmounted, ref, watch } from 'vue'
defineOptions({ name: 'HomeView' })
import { api, ApiError, peekSnapshot, readLocalCache, writeLocalCache } from '../api'
import { useNetwork } from '../composables/useNetwork'
import {
  SEARCH_ENGINES,
  blurSearchInput,
  clearSearchAfterJump,
  editMode,
  focusSearchInput,
  launcherOpen,
  publishSearchResults,
  registerSearchHandlers,
  resetHomeControls,
  search,
  searchActiveIndex,
  searchDropdownDismissed,
  searchEngine,
  searching,
  type HomeSearchResult,
} from '../composables/useHomeControls'
import { panelSettings } from '../composables/useSettings'
import { errorText, toast } from '../composables/useToast'
import type {
  Card,
  CardHealth,
  CardUsage,
  CardIconStyle,
  CardInput,
  AutobindMatch,
  DefaultOpenMode,
  Group,
  GroupDisplayMode,
} from '../types'
import { copyText, isImeComposing, normalizeUrl, sessionGet, sessionSet } from '../utils'
import { widgetApi, type ContainerInfo } from '../widget-api'
import {
  STATUS_SNAPSHOT_MAX_AGE_MS,
  snapshotUsable,
  staleRetryDelay,
} from '../status-snapshot'
import NotificationEntry from './NotificationEntry.vue'
import BookmarkImportModal from './BookmarkImportModal.vue'
import CompactCardChip from './CompactCardChip.vue'
import DockerWizardModal from './DockerWizardModal.vue'
import CardEditor from './CardEditor.vue'
import CardWindowModal from './CardWindowModal.vue'
import ConfirmDialog from './ConfirmDialog.vue'
import FrequentBar, { type FrequentItem } from './FrequentBar.vue'
import GroupDirectory from './GroupDirectory.vue'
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

/* KeepAlive 保活：切走时暂停轮询（定时器保留但跳过取数），切回立即补一轮；
 * 搜索/编辑态在切走时复位，避免回来还停在过滤状态。 */
const homeActive = ref(true)
onDeactivated(() => { homeActive.value = false; resetHomeControls() })
onActivated(() => {
  homeActive.value = true
  if (hasBoundCards.value) void fetchContainers()
  void fetchHealth()
})

const emit = defineEmits<{
  navigateConsole: [tab: 'notifications' | 'certs' | 'github' | 'deadlinks']
  openTodos: []
  navigateSettings: []
}>()

const { effective: networkMode, isManual: netIsManual, isTailscaleClient, setNetworkMode, pickUrl } = useNetwork()

const groups = ref<Group[]>([])
const cards = ref<Card[]>([])
const loading = ref(true)
/* A4：已有快照/数据时刷新走 silent，失败保留快照 + stale 横幅，
 * 不整块切回 loading/错误页顶掉；无数据首载失败才显示错误+重试。 */
const hasData = ref(false)
// SWR 快照首绘：有上次数据先画出来，load() 的网络响应随后覆盖。
{
  const snapGroups = peekSnapshot<Group[]>('/api/groups')
  const snapCards = peekSnapshot<Card[]>('/api/cards')
  if (Array.isArray(snapGroups) && Array.isArray(snapCards)) {
    groups.value = [...snapGroups].sort((a, b) => a.sort - b.sort)
    cards.value = snapCards
    loading.value = false
    hasData.value = true
  }
}
const loadError = ref('')
/* 搜索词/搜索引擎/编辑模式/启动器开关是 useHomeControls 单例，
   顶栏（TopBar）与本页共用；本页只管卡片过滤与打开行为。 */

async function load(silent = false) {
  if (!silent && !hasData.value) loading.value = true
  try {
    const [g, c] = await Promise.all([api.listGroups(), api.listCards()])
    groups.value = [...g].sort((a, b) => a.sort - b.sort)
    cards.value = c
    hasData.value = true
    loadError.value = ''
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
    (card.otherUrls ?? []).some((u) => u.toLowerCase().includes(q)) ||
    (card.labelUrls ?? []).some((u) => u.toLowerCase().includes(q)) ||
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
/* 下拉 UI 在 TopBar：本页把匹配结果发布到共享状态，
   点选/回车经注册回调回本页（打开卡片/引擎跳转逻辑不变）。
   卸载时注销并复位共享状态，切走再回来不残留搜索/编辑模式。 */
watch(
  [searchResults, searchResultTotal, networkMode, netIsManual, isTailscaleClient],
  ([items, total]) => {
    publishSearchResults(
      items.map((r) => ({
        cardId: r.card.id,
        name: r.card.name,
        groupName: r.groupName,
        sub: r.card.note || cardUrl(r.card),
      })),
      total,
    )
  },
  { immediate: true },
)
function pickPublishedResult(item: HomeSearchResult) {
  const card = cards.value.find((c) => c.id === item.cardId)
  if (card) openCard(card)
}
const unregisterSearchHandlers = registerSearchHandlers({
  pick: pickPublishedResult,
  enter: onSearchEnter,
})
onUnmounted(() => {
  unregisterSearchHandlers()
  resetHomeControls()
})
function pickSearchResult(result: SearchResult) {
  // 站内回车打开卡片：清空搜索词解除过滤，失焦不抢回搜索框
  clearSearchAfterJump()
  blurSearchInput()
  openCard(result.card)
}

/* ---------- 最近常用（点击统计，服务端持久化） ----------
 * 打开卡片时 fire-and-forget 记录（openCardUrl/openCardInWindow 是
 * 所有打开路径的汇合点：卡片点击、右键地址、搜索下拉、Ctrl+K）。
 * 本地乐观更新，常用条即时出现/重排；失败静默，下次加载以服务端为准。 */
const cardUsage = ref<CardUsage[]>(peekSnapshot<CardUsage[]>('/api/cards/usage') ?? [])
async function fetchCardUsage() {
  try {
    cardUsage.value = await api.cardUsage()
  } catch {
    // 拉不到就不显示常用条，不打扰首页
  }
}
onMounted(fetchCardUsage)
const frequentItems = computed<FrequentItem[]>(() => {
  const byId = new Map(cards.value.map((c) => [c.id, c]))
  const items: FrequentItem[] = []
  for (const u of cardUsage.value) {
    const card = byId.get(u.cardId)
    if (card) items.push({ card, clickCount: u.clickCount })
    if (items.length >= 12) break
  }
  return items
})
function recordCardClick(card: Card) {
  const now = new Date().toISOString()
  const existing = cardUsage.value.find((u) => u.cardId === card.id)
  if (existing) {
    existing.clickCount += 1
    existing.lastUsedAt = now
  } else {
    cardUsage.value.push({ cardId: card.id, clickCount: 1, lastUsedAt: now })
  }
  cardUsage.value = [...cardUsage.value].sort(
    (a, b) => b.clickCount - a.clickCount || b.lastUsedAt.localeCompare(a.lastUsedAt),
  )
  void api.recordCardClick(card.id).catch(() => {})
}
async function removeFrequent(card: Card) {
  cardUsage.value = cardUsage.value.filter((u) => u.cardId !== card.id)
  try {
    await api.removeCardUsage(card.id)
    toast.success(`已把「${card.name}」移出常用`)
  } catch (e) {
    toast.error(`移出失败：${errorText(e)}`)
    void fetchCardUsage()
  }
}
const frequentResetOpen = ref(false)
async function resetFrequent() {
  try {
    await api.resetCardUsage()
    cardUsage.value = []
    frequentResetOpen.value = false
    toast.success('点击统计已清空')
  } catch (e) {
    toast.error(`清空失败：${errorText(e)}`)
  }
}

function cardUrl(card: Card): string {
  // 容器绑定卡与面板同在 NAS 上：只有局域网地址时，自动+Tailscale
  // 访问可用面板 host+原端口派生 Tailscale 地址，不回落局域网。
  return pickUrl(
    { lan: card.lanUrl, wan: card.wanUrl, custom: card.customUrl, others: card.otherUrls, labels: card.labelUrls },
    { deriveTailscaleFromLan: !!card.containerName?.trim() },
  )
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
function openCardUrl(card: Card, target: string) {
  const raw = target === 'default' ? '' : target
  const url = target === 'default' ? cardUrl(card) : normalizeUrl(raw || '')
  if (!url) {
    toast.info(`「${card.name}」还没有填地址，开启编辑模式补一下`)
    return
  }
  recordCardClick(card)
  openUrlByMode(card.name, url, resolveOpenMode(card))
}

/** 右键菜单「在小窗口打开」：无视卡片/全局设置，强制页内小窗口 */
function openCardInWindow(card: Card) {
  const url = cardUrl(card)
  if (!url) {
    toast.info(`「${card.name}」还没有填地址，开启编辑模式补一下`)
    return
  }
  recordCardClick(card)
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
async function copyCardLink(card: Card, raw: string) {
  const url = normalizeUrl(raw || '')
  if (!url) {
    toast.info(`「${card.name}」还没有填地址`)
    return
  }
  if (await copyText(url)) toast.success(`地址已复制：${url}`)
  else toast.error('复制失败，请长按/右键手动复制地址')
}

/* ---------- 卡片健康状态点轮询（60s，与后端缓存对齐；页面隐藏暂停） ---------- */
/* 重开页签快照首绘：上次成功结果（30 分钟内）先画点位并标 stale
 * （空心变淡 +「上次状态，更新中」），网络响应回来覆盖并去标识；
 * 登出随 clearSnapshots 清除。 */
interface HealthSnapshot {
  fetchedAt: string
  items: CardHealth[]
}
const healthSnap = readLocalCache<HealthSnapshot>(
  'cards-health',
  STATUS_SNAPSHOT_MAX_AGE_MS,
)
const healthByCard = ref<Record<number, CardHealth>>(
  healthSnap && snapshotUsable(healthSnap.fetchedAt, Date.now())
    ? Object.fromEntries((healthSnap.items ?? []).map((i) => [i.cardId, i]))
    : {},
)
const healthStale = ref(Object.keys(healthByCard.value).length > 0)
const healthEnabled = computed(() => panelSettings.value?.cardHealthCheck ?? true)
let healthTimer: ReturnType<typeof setInterval> | null = null
let healthFetching = false

async function fetchHealth() {
  if (healthFetching || document.hidden || !homeActive.value || !healthEnabled.value) return
  healthFetching = true
  try {
    const res = await api.cardsHealth()
    if (!res.enabled) {
      healthByCard.value = {}
      healthStale.value = false
      return
    }
    const map: Record<number, CardHealth> = {}
    for (const item of res.items ?? []) map[item.cardId] = item
    healthByCard.value = map
    healthStale.value = false
    writeLocalCache('cards-health', {
      fetchedAt: new Date().toISOString(),
      items: res.items ?? [],
    } satisfies HealthSnapshot)
  } catch (e) {
    if (e instanceof ApiError && e.status === 401 && healthTimer) {
      clearInterval(healthTimer)
      healthTimer = null
    }
    // 拉不到保留上次结果，点位不闪烁；但标 stale，
    // 不能让旧绿点冒充当前状态
    if (Object.keys(healthByCard.value).length > 0) healthStale.value = true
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
      healthStale.value = false
    }
  },
  { immediate: true },
)
onUnmounted(() => {
  if (healthTimer) clearInterval(healthTimer)
  healthTimer = null
})

/* ---------- 绑定容器的指标轮询（有绑定卡片才轮询，10s，页面隐藏暂停） ---------- */
/* 重开页签快照首绘：上次成功列表（按后端 fetchedAt 计龄，30 分钟
 * 内）同步画出状态点/CPU/RAM 并标 stale（变淡 +「更新中」），
 * 网络响应覆盖。containersLoaded 只认新鲜网络响应——快照/后端
 * stale 里没有的容器不报「未找到容器」，等新鲜列表定论。 */
interface ContainersSnapshot {
  fetchedAt: string
  containers: ContainerInfo[]
}
const containersSnap = readLocalCache<ContainersSnapshot>(
  'containers-status',
  STATUS_SNAPSHOT_MAX_AGE_MS,
)
const containersSnapUsable =
  !!containersSnap && snapshotUsable(containersSnap.fetchedAt, Date.now())
const containers = ref<ContainerInfo[]>(
  containersSnapUsable ? (containersSnap.containers ?? []) : [],
)
const containersStale = ref(containersSnapUsable && containers.value.length > 0)
const containersLoaded = ref(false)
const hasBoundCards = computed(() => cards.value.some((c) => c.containerName?.trim()))
let containerTimer: ReturnType<typeof setInterval> | null = null
let containerFetching = false
let staleRetryTimer: ReturnType<typeof setTimeout> | null = null
let staleRetryAttempt = 0

function scheduleStaleRetry() {
  const delay = staleRetryDelay(staleRetryAttempt)
  if (delay === null || staleRetryTimer) return
  staleRetryAttempt++
  staleRetryTimer = setTimeout(() => {
    staleRetryTimer = null
    void fetchContainers()
  }, delay)
}

async function fetchContainers() {
  if (containerFetching || document.hidden || !homeActive.value) return
  containerFetching = true
  try {
    const res = await widgetApi.containers()
    containers.value = res.containers ?? []
    if (res.available) {
      containersStale.value = !!res.stale
      if (res.fetchedAt) {
        writeLocalCache('containers-status', {
          fetchedAt: res.fetchedAt,
          containers: containers.value,
        } satisfies ContainersSnapshot)
      }
      if (res.stale) {
        // 后端供旧数据、后台刷新中：短间隔再拉拿新鲜的，
        // 不干等 10s 轮询；有界次数，之后回常规轮询。
        scheduleStaleRetry()
      } else {
        staleRetryAttempt = 0
        containersLoaded.value = true
      }
    } else {
      // docker 不可用是新鲜结论：卡片显示「未找到容器」
      containersStale.value = false
      staleRetryAttempt = 0
      containersLoaded.value = true
    }
  } catch (e) {
    if (e instanceof ApiError && e.status === 401 && containerTimer) {
      clearInterval(containerTimer)
      containerTimer = null
    }
    // 拉不到就保留上次数据并标 stale（旧状态不冒充当前）；
    // 无任何数据时才定论「未找到容器」
    if (containers.value.length > 0) containersStale.value = true
    if (!containersLoaded.value && containers.value.length === 0) {
      containersLoaded.value = true
    }
  } finally {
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
  if (staleRetryTimer) clearTimeout(staleRetryTimer)
  staleRetryTimer = null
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
    const engine = SEARCH_ENGINES.find((e) => e.value === searchEngine.value)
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
    // 网络搜索按全局打开方式：当前页则本页跳转，新标签/小窗口都开新标签。
    // 跳转成功后清空搜索词；新标签被浏览器拦截（open 返回 null）算
    // 没跳成，保留搜索词并提示，免得重打。
    if (panelSettings.value?.defaultOpenMode === 'current') {
      clearSearchAfterJump()
      window.location.href = url
    } else if (window.open(url, '_blank', 'noopener')) {
      clearSearchAfterJump()
      blurSearchInput()
    } else {
      toast.info('新标签被浏览器拦截，请允许本站弹窗后重试')
    }
    return
  }
  const picked =
    searchResults.value[searchActiveIndex.value] ?? searchResults.value[0]
  if (picked) pickSearchResult(picked)
}

/* ---------- Ctrl/Cmd+K 快速启动器 ---------- */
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
  { key: 'console-notifications', label: '控制台 · 通知中心', keywords: 'notification 通知 提醒 未读' },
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
    case 'console-notifications':
      emit('navigateConsole', 'notifications')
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
const hasServices = ref(false)
const directorySections = computed(() => [
  ...(hasServices.value ? [{ id: 'services' as const, name: '服务', icon: '服' }] : []),
  { id: 'widgets' as const, name: '小组件', icon: '组' },
])
function gotoSection(id: 'services' | 'widgets') {
  const el = document.getElementById(id === 'services' ? 'leo-services' : 'leo-widgets')
  // 折叠态跳转先展开（与分组 goto 同语义）：标题钮 aria-expanded=false 时点它
  const headBtn = el?.querySelector<HTMLButtonElement>(
    '.service-title, .section-title-btn',
  )
  if (headBtn?.getAttribute('aria-expanded') === 'false') headBtn.click()
  el?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}
function gotoWidgets() {
  document
    .getElementById('leo-widgets')
    ?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

/* ---------- 分组目录当前项（滚动侦测） ----------
 * 取「顶部已越过顶栏下方参考线」的最后一个分组为当前项；
 * rAF 节流的 scroll 监听即可，不必上 IntersectionObserver。 */
const activeGroupId = ref<number | string | null>(null)
let spyRaf = 0
function updateActiveGroup() {
  spyRaf = 0
  const line = window.innerWidth <= 720 ? 150 : 110
  let current: number | string | null = null
  for (const section of directorySections.value) {
    const el = document.getElementById(section.id === 'services' ? 'leo-services' : 'leo-widgets')
    if (el && el.getBoundingClientRect().top <= line) current = section.id
  }
  for (const group of visibleGroups.value) {
    const el = document.getElementById(`leo-group-${group.id}`)
    if (el && el.getBoundingClientRect().top <= line) current = group.id
  }
  activeGroupId.value = current ?? directorySections.value[0]?.id ?? visibleGroups.value[0]?.id ?? null
}
function onScrollSpy() {
  if (!spyRaf) spyRaf = requestAnimationFrame(updateActiveGroup)
}
onMounted(() => {
  window.addEventListener('scroll', onScrollSpy, { passive: true })
  updateActiveGroup()
})
onUnmounted(() => {
  window.removeEventListener('scroll', onScrollSpy)
  if (spyRaf) cancelAnimationFrame(spyRaf)
})
watch(visibleGroups, () => onScrollSpy())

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
  // KeepAlive 切走后监听仍在：非首页时快捷键不生效，
  // 防在设置/控制台按 Ctrl+K 回首页突然弹出启动器
  if (!homeActive.value) return
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
    if (launcherOpen.value) return
    if (modalOpen()) return // 编辑弹窗等打开时不叠启动器
    e.preventDefault()
    launcherOpen.value = true
  } else if (e.key === '/' && !e.metaKey && !e.ctrlKey && !e.altKey) {
    if (isTypingTarget(e) || modalOpen()) return
    e.preventDefault()
    focusSearchInput()
  } else if (e.key === 'Escape') {
    if (modalOpen()) return // 弹窗/小窗口自己关
    if (search.value) {
      search.value = ''
      blurSearchInput()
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

    <NotificationEntry @navigate="emit('navigateConsole', $event)" />

    <FrequentBar
      v-if="frequentItems.length && !searching"
      :items="frequentItems"
      :edit-mode="editMode"
      @open="openCard"
      @remove="removeFrequent"
      @reset="frequentResetOpen = true"
    />

    <!-- 编辑操作条吸顶：卡片列表很长时新建分组/卡片、Docker 建卡、
         导入书签不用滚到页面底部（底部按钮行保留，见 add-group-row） -->
    <div v-if="editMode" class="edit-bar sticky-bar">
      <span class="edit-bar-label">编辑模式</span>
      <button class="btn btn-sm" @click="openGroupEditor(null)">＋ 新建分组</button>
      <button
        v-if="groups.length"
        class="btn btn-sm"
        @click="openCardEditor(null, groups[0].id)"
      >
        ＋ 新建卡片
      </button>
      <button class="btn btn-sm" @click="dockerWizardOpen = true">🐳 Docker 一键建卡</button>
      <button class="btn btn-sm" @click="bookmarkImportOpen = true">🔖 导入浏览器书签</button>
    </div>
    <p v-if="editMode" class="edit-hint faint small">
      编辑模式：拖拽卡片排序（可跨组），拖分组标题旁的 ⠿ 排分组；触屏可用卡片/分组上的 ↑↓ 按钮排序；点击卡片编辑；分组标题旁 ☰/▦ 切换紧凑书签/普通卡片，上方操作条与页面底部均可 Docker 一键建卡 / 导入浏览器书签。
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

    <div id="leo-services">
      <ServiceCards :nav-cards="cards" @update:has-services="hasServices = $event" />
    </div>
    <div id="leo-widgets">
      <WidgetGrid :edit-mode="editMode" />
    </div>
    <TodoWidget @open="emit('openTodos')" />

    <div v-if="loading" class="empty-state"><span class="spinner" /> 加载中…</div>
    <div v-else-if="loadError && !hasData" class="empty-state load-failed">
      加载失败：{{ loadError }}
      <div style="margin-top: 12px"><button class="btn" @click="load()">重试</button></div>
    </div>
    <template v-else>
      <p v-if="loadError" class="stale-banner">
        <span>刷新失败（{{ loadError }}），下方为上次数据，可能已过期。</span>
        <button class="btn btn-sm" @click="load(true)">重试</button>
      </p>
      <div v-if="searching && visibleGroups.length === 0" class="empty-state">
        没有匹配「{{ search }}」的卡片
      </div>

      <GroupDirectory
        v-if="!searching"
        :groups="visibleGroups"
        :sections="directorySections"
        :active-id="activeGroupId"
        @goto="gotoGroup"
        @goto-section="gotoSection"
      />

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
            :health-stale="healthStale"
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
            :container-stale="containersStale"
            :health="healthEnabled ? (healthByCard[card.id] ?? null) : null"
            :health-stale="healthStale"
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
      v-if="frequentResetOpen"
      title="清空点击统计"
      message="将清空全部卡片的点击次数与最近使用记录，「常用」条会随之隐藏，之后重新按使用习惯积累。卡片本身不受影响。"
      confirm-text="清空"
      @confirm="resetFrequent"
      @cancel="frequentResetOpen = false"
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
.edit-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 12px;
  margin-top: 12px;
  /* 手机端一排横滚，不换行挤占纵向空间（按钮触控高见下方媒体查询） */
  overflow-x: auto;
  scrollbar-width: none;
  -webkit-overflow-scrolling: touch;
}
.edit-bar::-webkit-scrollbar {
  display: none;
}
.edit-bar .btn {
  flex: none;
}
.edit-bar-label {
  flex: none;
  font-size: 13px;
  font-weight: 650;
  color: var(--accent);
}
.edit-hint {
  margin: 10px 2px 0;
}
/* 目录跳转/启动器跳转时分组标题不被吸顶顶栏遮住 */
.home :deep(.group-section),
#leo-services,
#leo-widgets {
  scroll-margin-top: 72px;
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
  /* 手机顶栏两行更高，跳转偏移相应加大 */
  .home :deep(.group-section),
  #leo-services,
  #leo-widgets {
    scroll-margin-top: 124px;
  }
  /* 移动端 2 单元列：1x1/1x2 两张一行（含容器卡），2x2 占满整行（NavCard 内 span） */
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
  .edit-bar {
    padding: 7px 10px;
    gap: 6px;
  }
  .edit-bar .btn {
    min-height: 40px;
    padding: 6px 10px;
  }
}
</style>
