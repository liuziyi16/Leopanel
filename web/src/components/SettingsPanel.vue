<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { api, ApiError, request } from '../api'
import BookmarkImportModal from './BookmarkImportModal.vue'
import ConfirmDialog from './ConfirmDialog.vue'
import IconPicker from './IconPicker.vue'
import PanelIcon from './PanelIcon.vue'
import Modal from './Modal.vue'
import OtherUrlsEditor from './OtherUrlsEditor.vue'
import {
  SERVICE_TYPE_LABELS,
  serviceApi,
  type HaEntity,
  type ServiceInput,
  type ServiceIntegration,
  type ServiceTestResult,
  type ServiceType,
} from '../service-api'
import {
  applyAccentColor,
  applyLayoutDensity,
  DEFAULT_ACCENT,
  setPanelSettings,
  settingsToInput,
} from '../composables/useSettings'
import { useNetwork } from '../composables/useNetwork'
import { setTheme } from '../composables/useTheme'
import { applyWallpaper } from '../composables/useWallpaper'
import { errorText, toast } from '../composables/useToast'
import { moviepilotApi, type MoviePilotConfig } from '../moviepilot-api'
import type {
  ApiToken,
  CalendarWeekStart,
  CardIconStyle,
  BackupFile,
  DefaultOpenMode,
  IpLabel,
  LayoutDensity,
  SearchEngine,
  Settings,
  SettingsInput,
  ThemeMode,
  TokenScope,
  WallpaperRefresh,
  WallpaperSource,
  WeatherProvider,
} from '../types'
import { addressKindLabel, formatDateTime, relativeTime, cleanOtherUrls, splitLanOther } from '../utils'
import { registerLeaveGuard } from '../router'
import {
  backupPreviewCounts,
  backupResultCounts,
  normalizeNeedsRefill,
  type BackupCategoryCount,
} from '../backup'

const emit = defineEmits<{ logout: [] }>()

const loaded = ref<Settings | null>(null)
const loading = ref(true)
const saving = ref(false)
/* A4：设置首载失败显示错误+重试，不再只剩标题空白页 */
const loadError = ref('')

/* 网络判定现状（后端按来源 IP 检测，见「网络」区说明） */
const {
  detected: netDetected,
  clientIp: netClientIp,
  manual: netManual,
  effective: netEffective,
} = useNetwork()

const form = reactive({
  weatherCity: '北京',
  weatherProvider: 'openmeteo' as WeatherProvider,
  gaodeKey: '',
  qweatherKey: '',
  qweatherHost: '',
  theme: 'system' as ThemeMode,
  lanCidrs: '',
  wallpaperSource: 'bing' as WallpaperSource,
  wallpaperRefresh: 'daily' as WallpaperRefresh,
  wallpaperUrl: '',
  wallpaperBlur: 0,
  wallpaperDim: 22,
  defaultOpenMode: 'new' as DefaultOpenMode,
  searchEngine: 'site' as SearchEngine,
  customSearchUrl: '',
  customCss: '',
  siteTitle: '',
  siteLogo: '',
  siteLogoStyle: '' as CardIconStyle,
  accentColor: '',
  cardHealthCheck: true,
  layoutDensity: 'standard' as LayoutDensity,
  calendarWeekStart: 'monday' as CalendarWeekStart,
})

const bookmarkImportOpen = ref(false)

/* 未保存改动追踪（浮动保存按钮）：主表单快照不含即时保存项
 * （主题/强调色/密度/周起始/健康开关点击即存）与 Key 输入（非空即脏）。 */
const mainBaseline = ref('')
function mainSnapshot() {
  const { theme, accentColor, layoutDensity, calendarWeekStart, cardHealthCheck, gaodeKey, qweatherKey, ...rest } = form
  void theme; void accentColor; void layoutDensity; void calendarWeekStart; void cardHealthCheck; void gaodeKey; void qweatherKey
  return JSON.stringify(rest)
}
const mainDirty = computed(
  () =>
    !!loaded.value &&
    (mainSnapshot() !== mainBaseline.value || !!form.gaodeKey.trim() || !!form.qweatherKey.trim()),
)

const pwd = reactive({ old: '', next: '', confirm: '' })
const pwdBusy = ref(false)
const pwdError = ref('')

function applyLoadedSettings(s: Settings) {
    loaded.value = s
    form.weatherCity = s.weatherCity
    form.weatherProvider = s.weatherProvider
    form.gaodeKey = ''
    form.qweatherKey = ''
    form.qweatherHost = s.qweatherHost
    form.theme = s.theme
    form.lanCidrs = s.lanCidrs
    form.wallpaperSource = s.wallpaperSource
    form.wallpaperRefresh = s.wallpaperRefresh
    form.wallpaperUrl = s.wallpaperUrl
    form.wallpaperBlur = s.wallpaperBlur
    form.wallpaperDim = s.wallpaperDim
    form.defaultOpenMode = s.defaultOpenMode ?? 'new'
    form.searchEngine = s.searchEngine ?? 'site'
    form.customSearchUrl = s.customSearchUrl ?? ''
    form.customCss = s.customCss ?? ''
    form.siteTitle = s.siteTitle ?? ''
    form.siteLogo = s.siteLogo ?? ''
    form.siteLogoStyle = s.siteLogoStyle ?? ''
    form.accentColor = s.accentColor ?? ''
    form.cardHealthCheck = s.cardHealthCheck ?? true
    form.layoutDensity = s.layoutDensity ?? 'standard'
    form.calendarWeekStart = s.calendarWeekStart ?? 'monday'
    setPanelSettings(s)
    setTheme(s.theme)
    applyWallpaper(s)
    mainBaseline.value = mainSnapshot()
}

async function load() {
  loading.value = true
  try {
    applyLoadedSettings(await api.getSettings())
    loadError.value = ''
  } catch (e) {
    loadError.value = errorText(e)
  } finally {
    loading.value = false
  }
}
/* ---------- IP 标签（点击即生效，独立于设置保存） ---------- */
const ipLabels = ref<IpLabel[]>([])
const ipLabelDraft = reactive({ name: '', host: '' })
const ipLabelBusy = ref(false)
const ipLabelDeleteTarget = ref<IpLabel | null>(null)
/* A4：加载失败区内报错+重试，不冒充「还没有标签」 */
const ipLabelsError = ref('')
/* 行内 name/host 编辑需点该行「保存」才生效：与基线比对算 dirty */
const ipLabelsBaseline = ref('')
function syncIpLabelsBaseline() {
  ipLabelsBaseline.value = JSON.stringify(ipLabels.value.map((l) => [l.id, l.name, l.host]))
}
const ipLabelsDirty = computed(
  () =>
    ipLabelsBaseline.value !== '' &&
    JSON.stringify(ipLabels.value.map((l) => [l.id, l.name, l.host])) !==
      ipLabelsBaseline.value,
)
async function loadIpLabels() {
  try {
    ipLabels.value = await api.listIpLabels()
    ipLabelsError.value = ''
    syncIpLabelsBaseline()
  } catch (e) {
    ipLabelsError.value = errorText(e)
  }
}
async function addIpLabel() {
  if (ipLabelBusy.value) return
  ipLabelBusy.value = true
  try {
    const created = await api.createIpLabel({ name: ipLabelDraft.name.trim(), host: ipLabelDraft.host.trim() })
    ipLabels.value = [...ipLabels.value, created]
    syncIpLabelsBaseline()
    ipLabelDraft.name = ''
    ipLabelDraft.host = ''
    toast.success(`IP 标签「${created.name}」已添加`)
  } catch (e) { toast.error(errorText(e)) } finally { ipLabelBusy.value = false }
}
async function saveIpLabel(l: IpLabel) {
  try {
    const updated = await api.updateIpLabel(l.id, { name: l.name.trim(), host: l.host.trim() })
    ipLabels.value = ipLabels.value.map((x) => (x.id === l.id ? updated : x))
    syncIpLabelsBaseline()
    toast.success('IP 标签已更新，引用它的卡片地址已跟随')
  } catch (e) { toast.error(errorText(e)); loadIpLabels() }
}
async function deleteIpLabel() {
  const t = ipLabelDeleteTarget.value
  if (!t) return
  ipLabelBusy.value = true
  try {
    await api.deleteIpLabel(t.id)
    ipLabels.value = ipLabels.value.filter((x) => x.id !== t.id)
    syncIpLabelsBaseline()
    ipLabelDeleteTarget.value = null
    toast.success(`IP 标签「${t.name}」已删除`)
  } catch (e) { toast.error(errorText(e)) } finally { ipLabelBusy.value = false }
}
async function moveIpLabel(index: number, delta: number) {
  const next = [...ipLabels.value]
  const j = index + delta
  if (j < 0 || j >= next.length) return
  ;[next[index], next[j]] = [next[j], next[index]]
  ipLabels.value = next
  try {
    ipLabels.value = await api.reorderIpLabels(next.map((x) => x.id))
    syncIpLabelsBaseline()
  }
  catch (e) { toast.error(errorText(e)); loadIpLabels() }
}

onMounted(() => {
  loadIpLabels()
  load()
  loadTokens()
  loadServices()
  loadTmdb()
  loadMoviePilot()
  loadOutbound()
})

/* ---------- 即时保存串行队列 ----------
 * 主题/强调色/健康开关/密度/周起始点击即存：串行排队防并发覆盖，
 * 响应仅在仍是最新一次时回写 form+全局应用（旧响应只更新 confirmed 基线，
 * 供下一次排队保存作底）；失败且仍是最新时回滚 form+已应用+localStorage。 */
let instantSeq = 0
let instantQueue: Promise<void> = Promise.resolve()

function syncInstantForm(s: Settings) {
  form.theme = s.theme
  form.accentColor = s.accentColor ?? ''
  form.cardHealthCheck = s.cardHealthCheck ?? true
  form.layoutDensity = s.layoutDensity ?? 'standard'
  form.calendarWeekStart = s.calendarWeekStart ?? 'monday'
}
function applyInstantApplied(s: Settings) {
  setTheme(s.theme) // 含 localStorage
  applyAccentColor(s.accentColor ?? '') // 含 localStorage
  applyLayoutDensity(s.layoutDensity ?? 'standard') // 含 localStorage
  setPanelSettings(s)
}

function enqueueInstantSave(patch: Partial<SettingsInput>, label: string): Promise<void> {
  const seq = ++instantSeq
  const run = async () => {
    const base = loaded.value
    if (!base) return
    try {
      const updated = await api.putSettings({ ...settingsToInput(base), ...patch })
      loaded.value = updated
      if (seq === instantSeq) {
        syncInstantForm(updated)
        applyInstantApplied(updated)
      }
    } catch (e) {
      if (seq === instantSeq && loaded.value) {
        syncInstantForm(loaded.value)
        applyInstantApplied(loaded.value)
      }
      toast.error(`${label}保存失败：${errorText(e)}`)
    }
  }
  instantQueue = instantQueue.then(run, run)
  return instantQueue
}

const accentPresets: { value: string; label: string }[] = [
  { value: '', label: '默认橙' },
  { value: '#dc2626', label: '红' },
  { value: '#db2777', label: '粉' },
  { value: '#7c3aed', label: '紫' },
  { value: '#2563eb', label: '蓝' },
  { value: '#0891b2', label: '青' },
  { value: '#16a34a', label: '绿' },
  { value: '#65a30d', label: '草绿' },
]

const densities: { value: LayoutDensity; label: string }[] = [
  { value: 'loose', label: '宽松' },
  { value: 'standard', label: '标准' },
  { value: 'compact', label: '紧凑' },
]

const weekStarts: { value: CalendarWeekStart; label: string }[] = [
  { value: 'monday', label: '周一' },
  { value: 'sunday', label: '周日' },
]

/** 主题即时生效，并立即存后端（串行队列，见上） */
function onThemeChange(theme: ThemeMode) {
  form.theme = theme
  setTheme(theme)
  void enqueueInstantSave({ theme }, '主题')
}

/** 强调色即时生效并立即存后端 */
function onAccentChange(color: string) {
  form.accentColor = color
  applyAccentColor(color)
  void enqueueInstantSave({ accentColor: color }, '强调色')
}

/** 健康状态点全局开关：即时存后端 */
function onCardHealthCheckChange(enabled: boolean) {
  form.cardHealthCheck = enabled
  void enqueueInstantSave({ cardHealthCheck: enabled }, '')
}

/** 布局密度：即时生效并立即存后端 */
function onDensityChange(density: LayoutDensity) {
  form.layoutDensity = density
  applyLayoutDensity(density)
  void enqueueInstantSave({ layoutDensity: density }, '布局密度')
}

/** 日历一周起始：立即存后端，日历小组件下次刷新生效 */
function onWeekStartChange(weekStart: CalendarWeekStart) {
  form.calendarWeekStart = weekStart
  void enqueueInstantSave({ calendarWeekStart: weekStart }, '')
}

async function save() {
  if (saving.value) return
  saving.value = true
  // 与即时保存同一串行队列，避免整表保存与即时保存互相覆盖
  const seq = ++instantSeq
  const run = async () => {
  try {
    const updated = await api.putSettings({
      weatherCity: form.weatherCity.trim() || '北京',
      weatherProvider: form.weatherProvider,
      gaodeKey: form.gaodeKey.trim(),
      qweatherKey: form.qweatherKey.trim(),
      qweatherHost: form.qweatherHost.trim(),
      theme: form.theme,
      lanCidrs: form.lanCidrs.trim(),
      wallpaperSource: form.wallpaperSource,
      wallpaperRefresh: form.wallpaperRefresh,
      wallpaperUrl: form.wallpaperUrl.trim(),
      wallpaperBlur: form.wallpaperBlur,
      wallpaperDim: form.wallpaperDim,
      defaultOpenMode: form.defaultOpenMode,
      searchEngine: form.searchEngine,
      customSearchUrl: form.customSearchUrl.trim(),
      customCss: form.customCss,
      siteTitle: form.siteTitle.trim(),
      siteLogo: form.siteLogo.trim(),
      siteLogoStyle: form.siteLogo.trim() ? form.siteLogoStyle : '',
      accentColor: form.accentColor,
      cardHealthCheck: form.cardHealthCheck,
      layoutDensity: form.layoutDensity,
      calendarWeekStart: form.calendarWeekStart,
    })
    loaded.value = updated
    if (seq !== instantSeq) return // 已有更新的即时保存排队，以其结果为准
    form.customCss = updated.customCss ?? ''
    form.siteTitle = updated.siteTitle ?? ''
    form.siteLogo = updated.siteLogo ?? ''
    form.siteLogoStyle = updated.siteLogoStyle ?? ''
    form.accentColor = updated.accentColor ?? ''
    form.cardHealthCheck = updated.cardHealthCheck ?? true
    form.layoutDensity = updated.layoutDensity ?? 'standard'
    form.calendarWeekStart = updated.calendarWeekStart ?? 'monday'
    setPanelSettings(updated)
    form.gaodeKey = ''
    form.qweatherKey = ''
    setTheme(updated.theme)
    applyWallpaper(updated, true)
    mainBaseline.value = mainSnapshot()
    toast.success('设置已保存')
  } catch (e) {
    if (e instanceof ApiError && e.message === 'master_key_not_set') {
      toast.error('未设置 LEOPANEL_MASTER_KEY 环境变量，无法保存 Key')
    } else {
      toast.error(errorText(e))
    }
  } finally {
    saving.value = false
  }
  }
  instantQueue = instantQueue.then(run, run)
  await instantQueue
}

async function changePassword() {
  pwdError.value = ''
  if (!pwd.old || !pwd.next) {
    pwdError.value = '请填写旧密码和新密码'
    return
  }
  if (pwd.next !== pwd.confirm) {
    pwdError.value = '两次输入的新密码不一致'
    return
  }
  pwdBusy.value = true
  try {
    await api.changePassword(pwd.old, pwd.next)
    pwd.old = pwd.next = pwd.confirm = ''
    toast.success('密码已修改')
  } catch (e) {
    pwdError.value = errorText(e)
  } finally {
    pwdBusy.value = false
  }
}

// --- API Token / MCP ---
const tokens = ref<ApiToken[]>([])
const tokensLoading = ref(true)
const tokensError = ref('')
const tokenForm = reactive({ name: '', scope: 'write' as TokenScope, expiresIn: 0 })
const tokenBusy = ref(false)
const createdToken = ref('')
const revokeTarget = ref<ApiToken | null>(null)
const revokeBusy = ref(false)

const mcpEndpoint = computed(() => `${window.location.origin}/mcp`)
const mcpConfigExample = computed(() =>
  JSON.stringify(
    {
      mcpServers: {
        leopanel: {
          type: 'http',
          url: mcpEndpoint.value,
          headers: { Authorization: 'Bearer <你的 API Token>' },
        },
      },
    },
    null,
    2,
  ),
)
const curlExample = computed(
  () =>
    `curl -X POST ${mcpEndpoint.value} \\\n` +
    `  -H "Authorization: Bearer <你的 API Token>" \\\n` +
    `  -H "Content-Type: application/json" \\\n` +
    `  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'`,
)

async function loadTokens() {
  tokensLoading.value = true
  try {
    tokens.value = await api.listTokens()
    tokensError.value = ''
  } catch (e) {
    tokensError.value = errorText(e)
  } finally {
    tokensLoading.value = false
  }
}

async function createToken() {
  if (!tokenForm.name.trim()) {
    toast.error('请填写 Token 名称')
    return
  }
  tokenBusy.value = true
  try {
    const created = await api.createToken(tokenForm.name.trim(), tokenForm.scope, tokenForm.expiresIn)
    createdToken.value = created.token
    tokenForm.name = ''
    tokenForm.scope = 'write'
    tokenForm.expiresIn = 0
    await loadTokens()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    tokenBusy.value = false
  }
}

async function revokeToken() {
  if (!revokeTarget.value) return
  revokeBusy.value = true
  try {
    await api.deleteToken(revokeTarget.value.id)
    revokeTarget.value = null
    toast.success('Token 已吊销')
    await loadTokens()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    revokeBusy.value = false
  }
}

async function copyText(text: string, label: string) {
  try {
    await navigator.clipboard.writeText(text)
    toast.success(`${label}已复制`)
  } catch {
    toast.error('复制失败，请手动选中复制')
  }
}

function tokenExpired(t: ApiToken): boolean {
  return !!t.expiresAt && new Date(t.expiresAt).getTime() < Date.now()
}

const expiryOptions = [
  { value: 0, label: '永不过期' },
  { value: 30, label: '30 天' },
  { value: 90, label: '90 天' },
  { value: 365, label: '1 年' },
]


// --- 服务集成（HA / qBittorrent / Transmission / Emby）---
const MAX_SERVICES = 8
const integrations = ref<ServiceIntegration[]>([])
const servicesLoading = ref(true)
const servicesError = ref('')
const serviceBusyId = ref<number | null>(null)
const serviceDeleteTarget = ref<ServiceIntegration | null>(null)
const serviceDeleting = ref(false)

interface ServiceForm {
  id: number | null
  type: ServiceType
  name: string
  url: string
  openUrl: string
  openOtherUrls: string[]
  enabled: boolean
  hasAuth: boolean
  // 凭据（只写不读，留空沿用）
  token: string
  qbAuthMode: 'password' | 'apiKey'
  username: string
  password: string
  apiKey: string
  // config
  entities: HaEntity[]
  powerEntityId: string
  energyEntityId: string
  skipTlsVerify: boolean
  showNowPlaying: boolean
  showLatest: boolean
}

/** 服务 config 扩展字段（service-api 类型未含，本地扩展） */
interface ServiceConfigExt {
  entities?: HaEntity[]
  powerEntityId?: string
  energyEntityId?: string
  skipTlsVerify?: boolean
  showNowPlaying?: boolean
  showLatest?: boolean
}

const serviceEditor = ref<ServiceForm | null>(null)
/* 打开编辑器时的快照：与当前表单比对算 dirty（含凭据输入） */
const serviceEditorSnapshot = ref('')
const serviceEditorDirty = computed(
  () =>
    !!serviceEditor.value &&
    JSON.stringify(serviceEditor.value) !== serviceEditorSnapshot.value,
)
const serviceSaving = ref(false)
const serviceTesting = ref(false)
const serviceTestResult = ref<ServiceTestResult | null>(null)
const serviceFormError = ref('')

async function loadServices() {
  servicesLoading.value = true
  try {
    const list = await serviceApi.listServices()
    integrations.value = [...list].sort((a, b) => a.sort - b.sort)
    servicesError.value = ''
  } catch (e) {
    servicesError.value = errorText(e)
  } finally {
    servicesLoading.value = false
  }
}

function serviceHealth(item: ServiceIntegration): { label: string; cls: string } {
  if (!item.enabled) return { label: '已停用', cls: '' }
  if (item.lastError) return { label: '异常', cls: 'red' }
  if (item.lastOkAt) return { label: '在线', cls: 'green' }
  return { label: '未连接', cls: 'amber' }
}

function openServiceEditor(item: ServiceIntegration | null) {
  serviceTestResult.value = null
  serviceFormError.value = ''
  if (!item) {
    serviceEditor.value = {
      id: null,
      type: 'ha',
      name: '',
      url: '',
      openUrl: '',
      openOtherUrls: [''],
      enabled: true,
      hasAuth: false,
      token: '',
      qbAuthMode: 'password',
      username: '',
      password: '',
      apiKey: '',
      entities: [{ entityId: '', label: '', unit: '' }],
      powerEntityId: '',
      energyEntityId: '',
      skipTlsVerify: false,
      showNowPlaying: true,
      showLatest: true,
    }
    serviceEditorSnapshot.value = JSON.stringify(serviceEditor.value)
    return
  }
  const cfg = (item.config ?? {}) as ServiceConfigExt
  serviceEditor.value = {
    id: item.id,
    type: item.type,
    name: item.name,
    url: item.url,
    openUrl: item.openUrl,
    openOtherUrls: splitLanOther({ lan: item.openUrl, wan: item.openUrlWan, custom: item.openUrlCustom, others: item.openOtherUrls }).others.length ? splitLanOther({ lan: item.openUrl, wan: item.openUrlWan, custom: item.openUrlCustom, others: item.openOtherUrls }).others : [''],
    enabled: item.enabled,
    hasAuth: item.hasAuth,
    token: '',
    qbAuthMode: 'password',
    username: '',
    password: '',
    apiKey: '',
    entities: cfg.entities?.length
      ? cfg.entities.map((e) => ({ entityId: e.entityId, label: e.label ?? '', unit: e.unit ?? '' }))
      : [{ entityId: '', label: '', unit: '' }],
    powerEntityId: cfg.powerEntityId ?? '',
    energyEntityId: cfg.energyEntityId ?? '',
    skipTlsVerify: !!cfg.skipTlsVerify,
    showNowPlaying: cfg.showNowPlaying !== false,
    showLatest: cfg.showLatest !== false,
  }
  serviceEditorSnapshot.value = JSON.stringify(serviceEditor.value)
}

function setServiceType(type: ServiceType) {
  if (!serviceEditor.value || serviceEditor.value.id !== null) return
  serviceEditor.value.type = type
  serviceTestResult.value = null
}

/** 组装提交体：凭据只带非空字段，全部留空则省略 auth（后端沿用已存值） */
function buildServiceInput(form: ServiceForm): ServiceInput {
  const auth: ServiceInput['auth'] = {}
  if (form.type === 'ha' && form.token.trim()) auth.token = form.token.trim()
  if (form.type === 'qb') {
    if (form.qbAuthMode === 'apiKey') {
      if (form.apiKey.trim()) auth.apiKey = form.apiKey.trim()
    } else {
      if (form.username.trim()) auth.username = form.username.trim()
      if (form.password) auth.password = form.password
    }
  }
  if (form.type === 'transmission') {
    // 无认证可留空；填了则带用户名/密码（编辑时都留空 = 沿用已存值）
    if (form.username.trim()) auth.username = form.username.trim()
    if (form.password) auth.password = form.password
  }
  if (form.type === 'emby' && form.apiKey.trim()) auth.apiKey = form.apiKey.trim()

  const configExt: ServiceConfigExt =
    form.type === 'ha'
      ? {
          entities: form.entities
            .filter((e) => e.entityId.trim())
            .map((e) => ({
              entityId: e.entityId.trim(),
              label: e.label.trim(),
              unit: e.unit.trim(),
            })),
          ...(form.powerEntityId.trim()
            ? { powerEntityId: form.powerEntityId.trim() }
            : {}),
          ...(form.energyEntityId.trim()
            ? { energyEntityId: form.energyEntityId.trim() }
            : {}),
        }
      : form.type === 'qb' || form.type === 'transmission'
        ? { skipTlsVerify: form.skipTlsVerify }
        : { showNowPlaying: form.showNowPlaying, showLatest: form.showLatest }
  const config = configExt as ServiceInput['config']

  return {
    type: form.type,
    name: form.name.trim(),
    url: form.url.trim(),
    ...(() => {
      const split = splitLanOther({ lan: form.openUrl.trim(), others: form.openOtherUrls })
      return {
        openUrl: split.lan,
        openUrlWan: split.others[0] ?? '',
        openUrlCustom: split.others[1] ?? '',
        openOtherUrls: split.others,
      }
    })(),
    enabled: form.enabled,
    ...(Object.keys(auth).length ? { auth } : {}),
    config,
  }
}

function validateServiceForm(form: ServiceForm): string {
  if (!form.name.trim()) return '请填写名称'
  if (!form.url.trim()) return '请填写服务地址'
  if (
    form.type === 'ha' &&
    !form.entities.some((e) => e.entityId.trim()) &&
    !form.powerEntityId.trim() &&
    !form.energyEntityId.trim()
  )
    return '请至少填写一个 HA 实体 ID（或功率/电量实体）'
  return ''
}

async function testService() {
  const form = serviceEditor.value
  if (!form) return
  serviceFormError.value = validateServiceForm(form)
  if (serviceFormError.value) return
  serviceTesting.value = true
  serviceTestResult.value = null
  try {
    serviceTestResult.value = await serviceApi.testService({
      ...buildServiceInput(form),
      ...(form.id !== null ? { id: form.id } : {}),
    })
  } catch (e) {
    serviceTestResult.value = { ok: false, error: errorText(e) }
  } finally {
    serviceTesting.value = false
  }
}

async function saveService() {
  const form = serviceEditor.value
  if (!form) return
  serviceFormError.value = validateServiceForm(form)
  if (serviceFormError.value) return
  serviceSaving.value = true
  try {
    const input = buildServiceInput(form)
    if (form.id === null) {
      await serviceApi.createService(input)
      toast.success('服务集成已添加')
    } else {
      await serviceApi.updateService(form.id, input)
      toast.success('已保存')
    }
    serviceEditor.value = null
    await loadServices()
  } catch (e) {
    if (e instanceof ApiError && e.message === 'master_key_not_set') {
      serviceFormError.value = '未设置 LEOPANEL_MASTER_KEY 环境变量，无法保存凭据'
    } else {
      serviceFormError.value = errorText(e)
    }
  } finally {
    serviceSaving.value = false
  }
}

async function toggleService(item: ServiceIntegration) {
  serviceBusyId.value = item.id
  try {
    const updated = await serviceApi.updateService(item.id, {
      type: item.type,
      name: item.name,
      url: item.url,
      openUrl: item.openUrl,
      openUrlWan: item.openUrlWan ?? '',
      openUrlCustom: item.openUrlCustom ?? '',
      openOtherUrls: item.openOtherUrls ?? [],
      enabled: !item.enabled,
      config: item.config ?? {},
    })
    const idx = integrations.value.findIndex((i) => i.id === item.id)
    if (idx >= 0) integrations.value[idx] = updated
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    serviceBusyId.value = null
  }
}

async function moveService(item: ServiceIntegration, dir: -1 | 1) {
  const list = [...integrations.value]
  const idx = list.findIndex((i) => i.id === item.id)
  const target = idx + dir
  if (idx < 0 || target < 0 || target >= list.length) return
  ;[list[idx], list[target]] = [list[target], list[idx]]
  list.forEach((i, n) => (i.sort = n))
  integrations.value = list
  try {
    await serviceApi.reorderServices(list.map((i) => i.id))
  } catch (e) {
    toast.error(`排序保存失败：${errorText(e)}`)
    loadServices()
  }
}

async function deleteService() {
  if (!serviceDeleteTarget.value) return
  serviceDeleting.value = true
  try {
    await serviceApi.deleteService(serviceDeleteTarget.value.id)
    serviceDeleteTarget.value = null
    toast.success('服务集成已删除')
    await loadServices()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    serviceDeleting.value = false
  }
}

function addEntity() {
  const form = serviceEditor.value
  if (!form || form.entities.length >= 16) return
  form.entities.push({ entityId: '', label: '', unit: '' })
}

const serviceTypes: ServiceType[] = ['ha', 'qb', 'transmission', 'emby']

// --- 影视推荐 TMDB（Key/代理加密存储不回显，留空沿用；API 地址可自定义）---
interface TmdbConfigView {
  hasKey: boolean
  apiBaseUrl: string
  defaultBaseUrl: string
  imageBaseUrl: string
  defaultImageBaseUrl: string
  hasProxy: boolean
  proxyDisplay: string
}
const tmdbHasKey = ref(false)
const tmdbKeyInput = ref('')
const tmdbApiBaseUrl = ref('')
const tmdbDefaultBaseUrl = ref('https://api.themoviedb.org/3')
const tmdbImageBaseUrl = ref('')
const tmdbDefaultImageBaseUrl = ref('https://image.tmdb.org/t/p')
const tmdbHasProxy = ref(false)
const tmdbProxyDisplay = ref('')
const tmdbProxyInput = ref('')
const tmdbBusy = ref(false)
const tmdbTestResult = ref('')
const tmdbBaseline = ref(JSON.stringify(['', '']))
/* A4：配置未成功加载前不许保存（空表单会覆盖服务端配置），区内报错+重试 */
const tmdbLoaded = ref(false)
const tmdbLoadError = ref('')
const tmdbDirty = computed(
  () =>
    JSON.stringify([tmdbApiBaseUrl.value, tmdbImageBaseUrl.value]) !== tmdbBaseline.value ||
    !!tmdbKeyInput.value.trim() ||
    !!tmdbProxyInput.value.trim(),
)
function applyTmdbConfig(r: TmdbConfigView) {
  tmdbHasKey.value = r.hasKey
  tmdbApiBaseUrl.value = r.apiBaseUrl || ''
  tmdbDefaultBaseUrl.value = r.defaultBaseUrl || tmdbDefaultBaseUrl.value
  tmdbImageBaseUrl.value = r.imageBaseUrl || ''
  tmdbDefaultImageBaseUrl.value = r.defaultImageBaseUrl || tmdbDefaultImageBaseUrl.value
  tmdbHasProxy.value = r.hasProxy
  tmdbProxyDisplay.value = r.proxyDisplay || ''
  tmdbBaseline.value = JSON.stringify([tmdbApiBaseUrl.value, tmdbImageBaseUrl.value])
}
async function loadTmdb() {
  try {
    applyTmdbConfig(await request<TmdbConfigView>('/api/media/tmdb/config'))
    tmdbLoaded.value = true
    tmdbLoadError.value = ''
  } catch (e) {
    tmdbLoadError.value = errorText(e)
  }
}
function tmdbPayload() {
  return {
    key: tmdbKeyInput.value.trim(),
    apiBaseUrl: tmdbApiBaseUrl.value.trim(),
    imageBaseUrl: tmdbImageBaseUrl.value.trim(),
    proxyUrl: tmdbProxyInput.value.trim(),
  }
}
async function saveTmdb() {
  tmdbBusy.value = true
  try {
    const r = await request<TmdbConfigView>('/api/media/tmdb/config', {
      method: 'PUT',
      body: JSON.stringify(tmdbPayload()),
    })
    applyTmdbConfig(r)
    tmdbKeyInput.value = ''
    tmdbProxyInput.value = ''
    tmdbTestResult.value = ''
    toast.success('影视推荐（TMDB）配置已保存')
  } catch (e) {
    toast.error(
      e instanceof ApiError && e.message === 'master_key_not_set'
        ? '未设置 LEOPANEL_MASTER_KEY 环境变量，无法保存凭据'
        : errorText(e),
    )
  } finally {
    tmdbBusy.value = false
  }
}
async function clearTmdb() {
  tmdbBusy.value = true
  try {
    const r = await request<TmdbConfigView>('/api/media/tmdb/config', {
      method: 'PUT',
      body: JSON.stringify({ clear: true }),
    })
    applyTmdbConfig(r)
    tmdbKeyInput.value = ''
    toast.success('TMDB API Key 已清除')
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    tmdbBusy.value = false
  }
}
async function clearTmdbProxy() {
  tmdbBusy.value = true
  try {
    const r = await request<TmdbConfigView>('/api/media/tmdb/config', {
      method: 'PUT',
      body: JSON.stringify({ clearProxy: true }),
    })
    applyTmdbConfig(r)
    tmdbProxyInput.value = ''
    toast.success('TMDB 代理已清除，将直连')
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    tmdbBusy.value = false
  }
}
async function testTmdb() {
  tmdbBusy.value = true
  tmdbTestResult.value = '测试中…'
  try {
    const r = await request<{ ok: boolean; message: string; latencyMs?: number }>(
      '/api/media/tmdb/test',
      { method: 'POST', body: JSON.stringify(tmdbPayload()) },
    )
    tmdbTestResult.value =
      (r.ok ? '✓ ' : '✗ ') + r.message + (r.latencyMs != null ? `（${r.latencyMs} ms）` : '')
  } catch (e) {
    tmdbTestResult.value = '✗ ' + errorText(e)
  } finally {
    tmdbBusy.value = false
  }
}

// --- MoviePilot（影视订阅：详情弹窗一键订阅 + 订阅小组件；Key 加密不回显）---
const mpUrl = ref('')
const mpHasKey = ref(false)
const mpKeyInput = ref('')
const mpBusy = ref(false)
const mpTestResult = ref('')
const mpBaseline = ref('')
const mpLoaded = ref(false)
const mpLoadError = ref('')
const mpDirty = computed(
  () => mpUrl.value !== mpBaseline.value || !!mpKeyInput.value.trim(),
)
function applyMoviePilotConfig(r: MoviePilotConfig) {
  mpUrl.value = r.url || ''
  mpHasKey.value = r.hasKey
  mpBaseline.value = mpUrl.value
}
async function loadMoviePilot() {
  try {
    applyMoviePilotConfig(await moviepilotApi.getConfig())
    mpLoaded.value = true
    mpLoadError.value = ''
  } catch (e) {
    mpLoadError.value = errorText(e)
  }
}
async function saveMoviePilot() {
  mpBusy.value = true
  try {
    const key = mpKeyInput.value.trim()
    const r = await moviepilotApi.putConfig({
      url: mpUrl.value.trim(),
      ...(key ? { key } : {}),
    })
    applyMoviePilotConfig(r)
    mpKeyInput.value = ''
    mpTestResult.value = ''
    toast.success('MoviePilot 配置已保存')
  } catch (e) {
    toast.error(
      e instanceof ApiError && e.message === 'master_key_not_set'
        ? '未设置 LEOPANEL_MASTER_KEY 环境变量，无法保存凭据'
        : errorText(e),
    )
  } finally {
    mpBusy.value = false
  }
}
async function clearMoviePilotKey() {
  mpBusy.value = true
  try {
    // 用已保存地址清除 Key，不顺带保存未确认的地址改动
    const r = await moviepilotApi.putConfig({ url: mpBaseline.value, clearKey: true })
    mpHasKey.value = r.hasKey
    mpKeyInput.value = ''
    toast.success('MoviePilot API Key 已清除')
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    mpBusy.value = false
  }
}
async function testMoviePilot() {
  mpBusy.value = true
  mpTestResult.value = '测试中…'
  try {
    const url = mpUrl.value.trim()
    const key = mpKeyInput.value.trim()
    const r = await moviepilotApi.test({
      ...(url ? { url } : {}),
      ...(key ? { key } : {}),
    })
    mpTestResult.value =
      (r.ok ? '✓ ' : '✗ ') +
      r.message +
      (r.latencyMs != null ? `（${r.latencyMs} ms` : '') +
      (r.ok && r.subscriptionCount != null ? ` · 共 ${r.subscriptionCount} 个订阅` : '') +
      (r.latencyMs != null ? '）' : '')
  } catch (e) {
    mpTestResult.value = '✗ ' + errorText(e)
  } finally {
    mpBusy.value = false
  }
}

// --- 外部地址与代理（服务器发起的外部请求清单 + 按类别走代理）---
interface OutboundItem {
  key: string
  name: string
  purpose: string
  address: string
  note?: string
  editable?: string
  editValue?: string
  proxyable: boolean
  proxy: boolean
}
interface OutboundView {
  hasProxy: boolean
  proxyDisplay: string
  routes: Record<string, boolean>
  items: OutboundItem[]
}
const outboundItems = ref<OutboundItem[]>([])
const outboundRoutes = reactive<Record<string, boolean>>({})
const outboundHasProxy = ref(false)
const outboundProxyDisplay = ref('')
const outboundProxyInput = ref('')
const outboundBusy = ref(false)
const outboundEdits = reactive<Record<string, string>>({})
const outboundBaseline = ref('')
const outboundLoaded = ref(false)
const outboundLoadError = ref('')
function outboundSnapshot() {
  return JSON.stringify([outboundRoutes, outboundEdits])
}
const outboundDirty = computed(
  () =>
    outboundItems.value.length > 0 &&
    (outboundSnapshot() !== outboundBaseline.value || !!outboundProxyInput.value.trim()),
)
function applyOutbound(r: OutboundView) {
  // null 数组归一化：items 为 null 时 .length/for-of 会崩（见 api.ts asArray）
  const items = r.items ?? []
  outboundItems.value = items
  outboundHasProxy.value = r.hasProxy
  outboundProxyDisplay.value = r.proxyDisplay || ''
  for (const k of Object.keys(outboundRoutes)) delete outboundRoutes[k]
  Object.assign(outboundRoutes, r.routes)
  for (const k of Object.keys(outboundEdits)) delete outboundEdits[k]
  for (const item of items) {
    if (item.editable) outboundEdits[item.editable] = item.editValue ?? ''
  }
  outboundBaseline.value = outboundSnapshot()
}
interface OutboundStatus {
  status: 'ok' | 'error' | 'unconfigured' | 'unknown'
  latencyMs?: number
  message?: string
  checkedAt: string
  viaProxy: boolean
}
const outboundStatuses = ref<Record<string, OutboundStatus>>({})
const outboundChecking = ref(false)
const outboundCheckedSnapshot = ref('')
const outboundStatusStale = computed(
  () =>
    Object.keys(outboundStatuses.value).length > 0 &&
    (outboundSnapshot() !== outboundCheckedSnapshot.value || !!outboundProxyInput.value.trim()),
)
async function checkOutbound() {
  if (outboundChecking.value) return
  outboundChecking.value = true
  try {
    const r = await request<{ statuses: Record<string, OutboundStatus> }>('/api/outbound/check', {
      method: 'POST',
      body: JSON.stringify({
        proxyUrl: outboundProxyInput.value.trim(),
        routes: { ...outboundRoutes },
        addresses: { ...outboundEdits },
      }),
    })
    outboundStatuses.value = r.statuses ?? {}
    outboundCheckedSnapshot.value = outboundSnapshot()
  } catch (e) {
    toast.error(`连接检测失败：${errorText(e)}`)
  } finally {
    outboundChecking.value = false
  }
}
function statusChip(item: OutboundItem): { cls: string; label: string } {
  const st = outboundStatuses.value[item.key]
  if (outboundChecking.value && !st) return { cls: '', label: '检测中…' }
  if (!st) return { cls: '', label: '未检测' }
  const via = item.proxyable ? (st.viaProxy ? '经代理' : '直连') : ''
  const latency = st.latencyMs != null ? ` ${st.latencyMs}ms` : ''
  switch (st.status) {
    case 'ok':
      return { cls: 'green', label: `正常${latency}${via ? ' · ' + via : ''}` }
    case 'error':
      return { cls: 'red', label: `异常${via ? ' · ' + via : ''}` }
    case 'unconfigured':
      return { cls: '', label: '未配置' }
    default:
      return { cls: '', label: '不检测' }
  }
}
async function loadOutbound() {
  try {
    applyOutbound(await request<OutboundView>('/api/outbound'))
    outboundLoaded.value = true
    outboundLoadError.value = ''
    void checkOutbound() // 打开设置自动检测一遍
  } catch (e) {
    outboundLoadError.value = errorText(e)
  }
}
async function saveOutbound() {
  outboundBusy.value = true
  try {
    const r = await request<OutboundView>('/api/outbound', {
      method: 'PUT',
      body: JSON.stringify({
        proxyUrl: outboundProxyInput.value.trim(),
        routes: { ...outboundRoutes },
        addresses: { ...outboundEdits },
      }),
    })
    applyOutbound(r)
    outboundLoaded.value = true
    outboundLoadError.value = ''
    outboundProxyInput.value = ''
    // TMDB 地址可能在此被改，同步 TMDB 区显示
    void loadTmdb()
    toast.success('外部地址与代理已保存')
  } catch (e) {
    toast.error(
      e instanceof ApiError && e.message === 'master_key_not_set'
        ? '未设置 LEOPANEL_MASTER_KEY 环境变量，无法保存代理凭据'
        : errorText(e),
    )
  } finally {
    outboundBusy.value = false
  }
}
async function clearOutboundProxy() {
  outboundBusy.value = true
  try {
    const r = await request<OutboundView>('/api/outbound', {
      method: 'PUT',
      body: JSON.stringify({ clearProxy: true }),
    })
    applyOutbound(r)
    outboundProxyInput.value = ''
    void loadTmdb()
    toast.success('代理已清除，全部直连')
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    outboundBusy.value = false
  }
}

/* 浮动保存：任一区块有未保存改动时出现，点击保存全部脏区块 */
const anyDirty = computed(
  () => mainDirty.value || tmdbDirty.value || mpDirty.value || outboundDirty.value,
)
const saveAllBusy = ref(false)
async function saveAll() {
  if (saveAllBusy.value) return
  // 配置区未成功加载时不保存该区（空表单会覆盖服务端配置），先重试加载
  if (
    (outboundDirty.value && !outboundLoaded.value) ||
    (tmdbDirty.value && !tmdbLoaded.value) ||
    (mpDirty.value && !mpLoaded.value)
  ) {
    toast.error('有配置区尚未加载成功，请先点该区「重试」加载后再保存')
    return
  }
  saveAllBusy.value = true
  try {
    if (mainDirty.value) await save()
    if (outboundDirty.value) await saveOutbound()
    if (tmdbDirty.value) await saveTmdb()
    if (mpDirty.value) await saveMoviePilot()
  } finally {
    saveAllBusy.value = false
  }
}

// --- 数据备份（导出 / 导入）---
const backupBusy = ref(false)
const importFile = ref<HTMLInputElement | null>(null)
const importPreview = ref<{
  fileName: string
  data: BackupFile
  counts: BackupCategoryCount[]
  hasSettings: boolean
  exportedAt: string
} | null>(null)
/* 导入结果展示（各分类计数 + needsRefill 需重填凭据清单） */
const importResult = ref<{
  counts: BackupCategoryCount[]
  skippedWidgets: number
  needsRefill: string[]
} | null>(null)
const importMode = ref<'merge' | 'replace'>('merge')
const importConfirmReplace = ref(false)
const importError = ref('')

async function exportBackup() {
  backupBusy.value = true
  try {
    const { blob, filename } = await api.exportBackup()
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = filename
    a.click()
    URL.revokeObjectURL(url)
    toast.success('备份已导出（不含任何密钥/Token/密码）')
  } catch (e) {
    toast.error(`导出失败：${errorText(e)}`)
  } finally {
    backupBusy.value = false
  }
}

async function onImportFile(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  importError.value = ''
  importPreview.value = null
  try {
    const data = JSON.parse(await file.text()) as BackupFile
    if (
      data.app !== 'leopanel' ||
      (data.version !== 1 && data.version !== 2) ||
      (data.groups !== undefined && !Array.isArray(data.groups)) ||
      (data.cards !== undefined && !Array.isArray(data.cards))
    ) {
      throw new Error('不是 Leopanel 备份文件（或版本不受支持）')
    }
    importResult.value = null
    importPreview.value = {
      fileName: file.name,
      data,
      // 按文件实际字段动态计数，缺字段不显示该行（兼容 v1）
      counts: backupPreviewCounts(data as Record<string, unknown>),
      hasSettings: !!data.settings && typeof data.settings === 'object',
      exportedAt: data.exportedAt ?? '',
    }
  } catch (err) {
    importError.value = err instanceof Error ? err.message : '备份文件解析失败'
  }
}

async function doImport() {
  const preview = importPreview.value
  if (!preview) return
  backupBusy.value = true
  try {
    const result = await api.importBackup(importMode.value, preview.data)
    importPreview.value = null
    importConfirmReplace.value = false
    importResult.value = {
      counts: backupResultCounts(result as Record<string, unknown>),
      skippedWidgets: result.skippedWidgets ?? 0,
      needsRefill: normalizeNeedsRefill(result.needsRefill),
    }
    toast.success('导入完成，明细见数据备份区')
    await load()
    // 扩围分类导入后同步刷新本页各区
    void loadServices()
    void loadIpLabels()
  } catch (e) {
    importError.value = errorText(e)
  } finally {
    backupBusy.value = false
  }
}

/* ---------- C：设置未保存确认（明确不能自动保存） ----------
 * dirty 覆盖全部可编辑区：主表单（外观站点标题/Logo、背景、天气含
 * Key 输入、首页与搜索、网络 lanCidrs）、外部地址与代理（含代理
 * 输入）、服务集成编辑器（含凭据）、TMDB/MoviePilot（含 Key/代理
 * 输入）、IP 标签行内编辑与新标签草稿、API Token 创建表单与刚创建
 * 未关闭的明文、数据备份待确认导入预览/书签导入、账号改密表单。
 * 不算 dirty（点选即存、失败自动回滚）：主题/强调色/布局密度/周
 * 起始/健康状态点、服务启用开关与排序、IP 标签增删排序、Token
 * 创建/吊销、清除 Key/代理按钮。 */
const settingsDirty = computed(
  () =>
    anyDirty.value ||
    !!pwd.old ||
    !!pwd.next ||
    !!pwd.confirm ||
    !!tokenForm.name.trim() ||
    tokenForm.scope !== 'write' ||
    tokenForm.expiresIn !== 0 ||
    !!createdToken.value ||
    !!ipLabelDraft.name.trim() ||
    !!ipLabelDraft.host.trim() ||
    ipLabelsDirty.value ||
    serviceEditorDirty.value ||
    !!importPreview.value ||
    bookmarkImportOpen.value,
)

/** 放弃修改：全部字段恢复原值，凭据输入清空 */
function discardAll() {
  if (loaded.value) {
    applyLoadedSettings(loaded.value)
    applyAccentColor(loaded.value.accentColor ?? '')
    applyLayoutDensity(loaded.value.layoutDensity ?? 'standard')
  }
  try {
    const [apiBase, imageBase] = JSON.parse(tmdbBaseline.value) as [string, string]
    tmdbApiBaseUrl.value = apiBase
    tmdbImageBaseUrl.value = imageBase
  } catch { /* 基线损坏时保留现状 */ }
  tmdbKeyInput.value = ''
  tmdbProxyInput.value = ''
  tmdbTestResult.value = ''
  mpUrl.value = mpBaseline.value
  mpKeyInput.value = ''
  mpTestResult.value = ''
  if (outboundBaseline.value) {
    try {
      const [routes, edits] = JSON.parse(outboundBaseline.value) as [
        Record<string, boolean>,
        Record<string, string>,
      ]
      for (const k of Object.keys(outboundRoutes)) delete outboundRoutes[k]
      Object.assign(outboundRoutes, routes)
      for (const k of Object.keys(outboundEdits)) delete outboundEdits[k]
      Object.assign(outboundEdits, edits)
    } catch { /* 基线损坏时保留现状 */ }
  }
  outboundProxyInput.value = ''
  pwd.old = pwd.next = pwd.confirm = ''
  pwdError.value = ''
  tokenForm.name = ''
  tokenForm.scope = 'write'
  tokenForm.expiresIn = 0
  createdToken.value = ''
  ipLabelDraft.name = ''
  ipLabelDraft.host = ''
  if (ipLabelsBaseline.value) {
    try {
      const base = new Map(
        (JSON.parse(ipLabelsBaseline.value) as [number, string, string][]).map(
          ([id, name, host]) => [id, { name, host }],
        ),
      )
      ipLabels.value = ipLabels.value.map((l) => {
        const b = base.get(l.id)
        return b ? { ...l, name: b.name, host: b.host } : l
      })
    } catch { /* 基线损坏时保留现状 */ }
  }
  serviceEditor.value = null
  serviceTestResult.value = null
  serviceFormError.value = ''
  importPreview.value = null
  importConfirmReplace.value = false
  importError.value = ''
  bookmarkImportOpen.value = false
  serviceDeleteTarget.value = null
  ipLabelDeleteTarget.value = null
  revokeTarget.value = null
}

const leaveConfirmOpen = ref(false)
let leaveResolver: ((ok: boolean) => void) | null = null
let leavePromise: Promise<boolean> | null = null

/** 弹窗确认离开：继续编辑=false；放弃修改=true（字段已恢复原值） */
function confirmLeave(): Promise<boolean> {
  if (!settingsDirty.value) return Promise.resolve(true)
  if (leavePromise) return leavePromise
  leaveConfirmOpen.value = true
  leavePromise = new Promise<boolean>((resolve) => {
    leaveResolver = resolve
  })
  return leavePromise
}
function settleLeave(ok: boolean) {
  if (ok) discardAll()
  leaveConfirmOpen.value = false
  const resolve = leaveResolver
  leaveResolver = null
  leavePromise = null
  resolve?.(ok)
}

async function requestLogout() {
  if (await confirmLeave()) emit('logout')
}

function onBeforeUnload(e: BeforeUnloadEvent) {
  if (!settingsDirty.value) return
  e.preventDefault()
  e.returnValue = ''
}

let unregisterGuard: (() => void) | null = null
onMounted(() => {
  unregisterGuard = registerLeaveGuard({
    isDirty: () => settingsDirty.value,
    confirmLeave,
  })
  window.addEventListener('beforeunload', onBeforeUnload)
})
onBeforeUnmount(() => {
  unregisterGuard?.()
  window.removeEventListener('beforeunload', onBeforeUnload)
  // 卸载时若弹窗还挂着，按继续编辑结算，避免 App 侧 Promise 悬挂
  if (leaveResolver) settleLeave(false)
})

const openModes: { value: DefaultOpenMode; label: string }[] = [
  { value: 'new', label: '新标签页' },
  { value: 'current', label: '当前页' },
  { value: 'window', label: '页内小窗口' },
]
const searchEngineOptions: { value: SearchEngine; label: string }[] = [
  { value: 'site', label: '站内卡片' },
  { value: 'baidu', label: '百度' },
  { value: 'bing', label: 'Bing' },
  { value: 'google', label: 'Google' },
  { value: 'duckduckgo', label: 'DuckDuckGo' },
  { value: 'custom', label: '自定义' },
]

const providers: { value: WeatherProvider; label: string }[] = [
  { value: 'openmeteo', label: 'Open-Meteo' },
  { value: 'gaode', label: '高德' },
  { value: 'qweather', label: '和风' },
]
const wallpaperSources: { value: WallpaperSource; label: string }[] = [
  { value: 'off', label: '关闭' },
  { value: 'bing', label: '必应每日' },
  { value: 'random', label: '随机图片' },
  { value: 'custom', label: '自定义 URL' },
]
const wallpaperRefreshes: { value: WallpaperRefresh; label: string }[] = [
  { value: 'open', label: '每次打开' },
  { value: 'hourly', label: '每小时' },
  { value: 'daily', label: '每天' },
]
const themes: { value: ThemeMode; label: string }[] = [
  { value: 'light', label: '浅色' },
  { value: 'dark', label: '深色' },
  { value: 'system', label: '跟随系统' },
]
</script>

<template>
  <div class="settings">
    <h1 class="page-title text-panel">设置</h1>
    <div v-if="loading" class="empty-state"><span class="spinner" /> 加载中…</div>
    <div v-else-if="loadError && !loaded" class="empty-state load-failed">
      设置加载失败：{{ loadError }}
      <div style="margin-top: 12px"><button class="btn" @click="load">重试</button></div>
    </div>

    <template v-else-if="loaded">
      <section class="glass panel">
        <h2>外观</h2>
        <div class="row" style="margin-bottom: 14px">
          <span class="row-label">主题</span>
          <div class="segmented">
            <button
              v-for="t in themes"
              :key="t.value"
              :class="{ active: form.theme === t.value }"
              @click="onThemeChange(t.value)"
            >
              {{ t.label }}
            </button>
          </div>
        </div>
        <div class="row" style="margin-bottom: 14px">
          <span class="row-label">强调色</span>
          <div class="accent-swatches">
            <button
              v-for="p in accentPresets"
              :key="p.label"
              type="button"
              class="accent-swatch"
              :class="{ active: form.accentColor === p.value }"
              :style="{ background: p.value || DEFAULT_ACCENT }"
              :title="p.label"
              :aria-label="`强调色：${p.label}`"
              @click="onAccentChange(p.value)"
            />
            <label class="accent-custom" title="自定义颜色">
              <input
                type="color"
                :value="form.accentColor || DEFAULT_ACCENT"
                aria-label="自定义强调色"
                @input="applyAccentColor(($event.target as HTMLInputElement).value)"
                @change="onAccentChange(($event.target as HTMLInputElement).value)"
              />
              <span>自定义</span>
            </label>
          </div>
        </div>
        <p class="faint small" style="margin: 0 0 14px">
          按钮、链接、选中态等强调元素随之变色，立即生效；玻璃拟态与壁纸不受影响。自定义色太浅时白字按钮可能看不清。
        </p>
        <div class="row" style="margin-bottom: 14px">
          <span class="row-label">布局密度</span>
          <div class="segmented">
            <button
              v-for="d in densities"
              :key="d.value"
              :class="{ active: form.layoutDensity === d.value }"
              @click="onDensityChange(d.value)"
            >
              {{ d.label }}
            </button>
          </div>
        </div>
        <p class="faint small" style="margin: 0 0 14px">
          影响卡片网格间距与内边距、分组间距、小组件间距和基准字号，立即生效；移动端紧凑档仍保留可点尺寸。
        </p>
        <div class="row" style="margin-bottom: 14px">
          <span class="row-label">日历一周起始</span>
          <div class="segmented">
            <button
              v-for="w in weekStarts"
              :key="w.value"
              :class="{ active: form.calendarWeekStart === w.value }"
              @click="onWeekStartChange(w.value)"
            >
              {{ w.label }}
            </button>
          </div>
        </div>
        <p class="faint small" style="margin: 0 0 14px">
          首页日历小组件的星期排列方式，保存后下次刷新小组件生效。
        </p>
        <label class="field">
          <span>站点标题</span>
          <input
            v-model="form.siteTitle"
            maxlength="60"
            placeholder="Leopanel（留空恢复默认）"
            autocomplete="off"
          />
          <div class="field-hint">
            显示在浏览器标签、面板页眉与登录页；保存后立即生效。已安装的 PWA 名称可能需重新安装才更新。
          </div>
        </label>
        <div class="field" style="margin-bottom: 0">
          <span>
            站点 Logo
            <span v-if="form.siteLogo.trim()" class="logo-preview">
              <PanelIcon :icon="form.siteLogo" :icon-style="form.siteLogoStyle" :size="20" />
            </span>
          </span>
          <IconPicker
            :icon="form.siteLogo"
            :icon-style="form.siteLogoStyle"
            empty-hint="留空使用内置豹爪 Logo"
            @update:icon="form.siteLogo = $event"
            @update:icon-style="form.siteLogoStyle = $event"
          />
          <div class="field-hint">
            显示在面板页眉、登录页与浏览器标签图标；保存后立即生效。
          </div>
        </div>
      </section>

      <section class="glass panel">
        <h2>背景</h2>
        <div class="row" style="margin-bottom: 14px">
          <span class="row-label">壁纸来源</span>
          <div class="segmented">
            <button
              v-for="w in wallpaperSources"
              :key="w.value"
              :class="{ active: form.wallpaperSource === w.value }"
              @click="form.wallpaperSource = w.value"
            >
              {{ w.label }}
            </button>
          </div>
        </div>
        <template v-if="form.wallpaperSource !== 'off'">
          <div class="row" style="margin-bottom: 14px">
            <span class="row-label">刷新频率</span>
            <div class="segmented">
              <button
                v-for="w in wallpaperRefreshes"
                :key="w.value"
                :class="{ active: form.wallpaperRefresh === w.value }"
                @click="form.wallpaperRefresh = w.value"
              >
                {{ w.label }}
              </button>
            </div>
          </div>
          <label v-if="form.wallpaperSource === 'custom'" class="field">
            <span>图片 URL</span>
            <input
              v-model="form.wallpaperUrl"
              class="mono"
              placeholder="https://example.com/wallpaper.jpg"
              autocomplete="off"
            />
          </label>
          <label class="field">
            <span>模糊度 {{ form.wallpaperBlur }}px</span>
            <input v-model.number="form.wallpaperBlur" type="range" min="0" max="30" step="1" />
          </label>
          <label class="field">
            <span>遮罩强度 {{ form.wallpaperDim }}%</span>
            <input v-model.number="form.wallpaperDim" type="range" min="0" max="80" step="1" />
          </label>
          <p class="faint small" style="margin: 0">
            必应每日一图来自 cn.bing.com，随机图片来自 Picsum；后端代理抓取并缓存到数据目录，
            获取失败自动沿用上一张，不会白屏。保存后立即生效。
          </p>
        </template>
        <p v-else class="faint small" style="margin: 0">关闭后恢复纯色主题背景。</p>
      </section>

      <section class="glass panel">
        <h2>天气</h2>
        <label class="field">
          <span>城市</span>
          <input v-model="form.weatherCity" placeholder="北京" />
        </label>
        <div class="row" style="margin-bottom: 14px">
          <span class="row-label">服务商</span>
          <div class="segmented">
            <button
              v-for="p in providers"
              :key="p.value"
              :class="{ active: form.weatherProvider === p.value }"
              @click="form.weatherProvider = p.value"
            >
              {{ p.label }}
            </button>
          </div>
        </div>
        <p v-if="!loaded.masterKeySet" class="warn-box">
          未设置 <span class="mono">LEOPANEL_MASTER_KEY</span>
          环境变量，Key 保存功能已禁用（Open-Meteo 免 Key 可正常使用）。
        </p>
        <label v-if="form.weatherProvider === 'gaode'" class="field">
          <span>高德 Web 服务 Key</span>
          <input
            v-model="form.gaodeKey"
            type="password"
            autocomplete="off"
            :disabled="!loaded.masterKeySet"
            :placeholder="loaded.hasGaodeKey ? '已设置，留空沿用' : '在 lbs.amap.com 创建应用后获取'"
          />
        </label>
        <template v-if="form.weatherProvider === 'qweather'">
          <label class="field">
            <span>和风 API Key</span>
            <input
              v-model="form.qweatherKey"
              type="password"
              autocomplete="off"
              :disabled="!loaded.masterKeySet"
              :placeholder="loaded.hasQweatherKey ? '已设置，留空沿用' : '和风天气控制台获取'"
            />
          </label>
          <label class="field">
            <span>和风 API Host</span>
            <input
              v-model="form.qweatherHost"
              placeholder="如 abc123xyz.re.qweatherapi.com"
            />
            <div class="field-hint">账户专属 Host，在和风控制台「设置」里查看。</div>
          </label>
        </template>
        <p class="faint small" style="margin: 0">
          Key 加密存库、不回显；未配 Key 或请求失败时自动回落 Open-Meteo。
        </p>
      </section>

      <section class="glass panel">
        <h2>首页与搜索</h2>
        <div class="row" style="margin-bottom: 14px">
          <span class="row-label">默认打开方式</span>
          <div class="segmented">
            <button
              v-for="m in openModes"
              :key="m.value"
              :class="{ active: form.defaultOpenMode === m.value }"
              @click="form.defaultOpenMode = m.value"
            >
              {{ m.label }}
            </button>
          </div>
        </div>
        <p class="faint small" style="margin: 0 0 14px">
          卡片可在编辑器里单独设置打开方式，未设置的跟随这里。页内小窗口在面板内嵌打开，部分站点禁止嵌入时可转新标签页。
        </p>
        <div class="row" style="margin-bottom: 14px">
          <span class="row-label">卡片健康状态点</span>
          <button
            type="button"
            class="switch"
            :class="{ on: form.cardHealthCheck }"
            aria-label="卡片健康状态点"
            @click="onCardHealthCheckChange(!form.cardHealthCheck)"
          />
        </div>
        <p class="faint small" style="margin: 0 0 14px">
          后端约每分钟探测非容器卡片的地址（优先内网），卡片右上角绿点=在线、红点=无法访问，悬停看响应时间；绑定容器的卡显示容器状态点。每张卡可在编辑器里单独关闭。
        </p>
        <div class="row" style="margin-bottom: 14px">
          <span class="row-label">默认搜索引擎</span>
          <div class="segmented">
            <button
              v-for="e in searchEngineOptions"
              :key="e.value"
              :class="{ active: form.searchEngine === e.value }"
              @click="form.searchEngine = e.value"
            >
              {{ e.label }}
            </button>
          </div>
        </div>
        <label class="field">
          <span>自定义搜索引擎地址</span>
          <input
            v-model="form.customSearchUrl"
            class="mono"
            placeholder="如 https://example.com/search?q=%s（%s 为搜索词）"
            autocomplete="off"
          />
          <div class="field-hint">首页搜索框切到「自定义」后，回车用这个模板打开（%s 会替换为搜索词）。</div>
        </label>
        <label class="field" style="margin-bottom: 0">
          <span>自定义 CSS</span>
          <textarea
            v-model="form.customCss"
            class="mono css-input"
            rows="6"
            maxlength="20000"
            placeholder="如 .nav-card { border-radius: 20px; }"
            spellcheck="false"
          />
          <div class="field-hint">
            保存后立即全站生效（最多 20000 字节）。只支持 CSS，不支持自定义 JS；&lt;/style&gt;、javascript:、expression( 会被自动移除。
          </div>
        </label>
        <p class="faint small" style="margin: 14px 0 0">
          键盘快捷键：首页按 <kbd>/</kbd> 聚焦搜索，<kbd>Ctrl/⌘+K</kbd> 快速打开（模糊搜索卡片/分组/小组件/动作），<kbd>Esc</kbd> 清空搜索 / 关闭菜单与弹窗。
        </p>
      </section>

      <section class="glass panel">
        <h2>网络</h2>
        <p class="faint small" style="margin: 0 0 12px">
          当前判定：
          <span class="chip" :class="netEffective === 'lan' ? 'green' : 'amber'">
            {{ netEffective === 'lan' ? '内网' : '外网' }}
          </span>
          <template v-if="netManual">
            （手动选择，自动检测为{{ netDetected === 'wan' ? '外网' : '内网' }}；顶栏点「自」恢复自动）
          </template>
          <template v-else-if="netDetected">（自动检测）</template>
          <template v-else>（尚未检测到，暂按内网）</template>
          <template v-if="netClientIp">
            · 你的来源 IP <span class="mono">{{ netClientIp }}</span>
          </template>
        </p>
        <label class="field" style="margin-bottom: 0">
          <span>自定义内网网段（lanCidrs）</span>
          <input
            v-model="form.lanCidrs"
            class="mono"
            placeholder="如 192.168.1.0/24,10.0.0.0/8（逗号分隔，可空）"
          />
          <div class="field-hint">
            内/外网按访问面板的来源 IP 自动判定（决定卡片用内网还是外网地址），规则依次为：
            ① 顶栏手动切换优先；② 命中上方自定义网段算内网（想让 Tailscale
            也走内网地址，就把 100.64.0.0/10 填进来）；③ Tailscale 段
            100.64.0.0/10 算外网，但自动模式下若卡片任一地址本身是 Tailscale 地址
            （100.64.0.0/10 或 *.ts.net，填在内网/外网/自定义任一栏均可），优先用它；④ 私有/本地网段（10.0.0.0/8、172.16.0.0/12、192.168.0.0/16、127.0.0.0/8
            及 IPv6 本地地址）算内网；⑤ 其余算外网。保存后刷新页面重新判定。若面板前面有反向代理，来源
            IP 是代理的地址，判定会以它为准。
          </div>
        </label>
      </section>

      <div class="save-row">
        <button class="btn btn-primary" :disabled="saving" @click="save">
          <span v-if="saving" class="spinner" />
          保存设置
        </button>
      </div>

      <section class="glass panel">
        <h2>IP 标签</h2>
        <p class="faint small" style="margin: 0 0 12px">
          给常用设备 IP 起个名字（如 LAN=192.168.110.33、Tailscale=100.68.2.33）。
          容器卡片编辑时勾选标签 + 填端口即可生成地址，不必每张手写 IP；
          这里改 IP，引用它的卡片地址自动跟随。增删改点击即生效。
        </p>
        <p v-if="ipLabelsError" class="stale-banner">
          <span>IP 标签加载失败（{{ ipLabelsError }}），下方可能不是完整列表。</span>
          <button class="btn btn-sm" type="button" @click="loadIpLabels">重试</button>
        </p>
        <div v-for="(l, i) in ipLabels" :key="l.id" class="ip-label-row">
          <input v-model="l.name" placeholder="名称，如 LAN" aria-label="标签名称" />
          <input v-model="l.host" class="mono" placeholder="IP/主机，如 192.168.110.33" aria-label="标签 IP" />
          <span v-if="addressKindLabel(l.host)" class="chip">{{ addressKindLabel(l.host) }}</span>
          <button type="button" class="btn btn-sm" :disabled="i === 0" @click="moveIpLabel(i, -1)">↑</button>
          <button type="button" class="btn btn-sm" :disabled="i === ipLabels.length - 1" @click="moveIpLabel(i, 1)">↓</button>
          <button type="button" class="btn btn-sm" @click="saveIpLabel(l)">保存</button>
          <button type="button" class="btn btn-sm btn-danger" @click="ipLabelDeleteTarget = l">删除</button>
        </div>
        <div class="ip-label-row">
          <input v-model="ipLabelDraft.name" placeholder="新标签名称，如 Tailscale" aria-label="新标签名称" />
          <input v-model="ipLabelDraft.host" class="mono" placeholder="IP/主机，如 100.68.2.33" aria-label="新标签 IP" @keydown.enter="addIpLabel" />
          <button type="button" class="btn btn-primary btn-sm" :disabled="ipLabelBusy || !ipLabelDraft.name.trim() || !ipLabelDraft.host.trim()" @click="addIpLabel">添加标签</button>
        </div>
      </section>

      <section class="glass panel">
        <h2>外部地址与代理</h2>
        <p class="faint small" style="margin: 0 0 12px">
          下面是服务器会主动访问的全部外部地址。填一个代理服务器后，可逐项勾选哪些走代理、哪些直连；
          TMDB 的 API 与图片默认走代理（沿用此前 TMDB 代理的设置），内网类（卡片、服务集成、探活）一般保持直连。
        </p>
        <div class="integ-field">
          <label class="small muted">代理服务器（全局）</label>
          <input
            v-model="outboundProxyInput"
            type="password"
            autocomplete="off"
            spellcheck="false"
            :placeholder="
              outboundHasProxy
                ? `已设置（${outboundProxyDisplay}），留空沿用；填新值覆盖`
                : '如 http://127.0.0.1:7890 或 socks5://127.0.0.1:1080'
            "
          />
          <span class="faint small">
            支持 http / https / socks5 / socks5h，可带账号密码（加密存储、不回显）。
            与下方 TMDB 区的代理是同一个，任一处修改都会同步。
          </span>
        </div>
        <div v-if="outboundItems.length" class="outbound-list">
          <div v-for="item in outboundItems" :key="item.key" class="outbound-row">
            <div class="outbound-main">
              <div class="outbound-name-line">
                <span class="outbound-name">{{ item.name }}</span>
                <span v-if="!item.proxyable" class="chip">不经服务器</span>
                <span v-else-if="outboundRoutes[item.key]" class="chip green">走代理</span>
                <span v-else class="chip">直连</span>
                <span class="chip" :class="statusChip(item).cls">{{ statusChip(item).label }}</span>
              </div>
              <div class="faint small">{{ item.purpose }}</div>
              <div class="mono faint small dyn-wrap">{{ item.address }}</div>
              <input
                v-if="item.editable"
                v-model="outboundEdits[item.editable]"
                class="outbound-edit mono"
                type="text"
                autocomplete="off"
                spellcheck="false"
                :placeholder="item.address"
              />
              <div v-if="outboundStatuses[item.key]?.message" class="faint small">
                {{ outboundStatuses[item.key].message }}
                <template v-if="outboundStatuses[item.key].checkedAt">
                  · 检测于 {{ formatDateTime(outboundStatuses[item.key].checkedAt) }}
                </template>
              </div>
              <div v-if="item.note" class="faint small">{{ item.note }}</div>
            </div>
            <button
              v-if="item.proxyable"
              class="switch"
              :class="{ on: outboundRoutes[item.key] }"
              :title="outboundRoutes[item.key] ? '走代理（点击改直连）' : '直连（点击改走代理）'"
              :aria-label="`${item.name}是否走代理`"
              @click="outboundRoutes[item.key] = !outboundRoutes[item.key]"
            />
          </div>
        </div>
        <p v-else-if="outboundLoadError" class="stale-banner">
          <span>外部地址清单加载失败（{{ outboundLoadError }}）。</span>
          <button class="btn btn-sm" type="button" @click="loadOutbound">重试</button>
        </p>
        <p v-else class="faint small">外部地址清单加载中…</p>
        <div class="integ-row">
          <button
            class="btn btn-primary"
            :disabled="outboundBusy || !outboundLoaded"
            @click="saveOutbound"
          >
            保存外部地址与代理
          </button>
          <button v-if="outboundHasProxy" class="btn" :disabled="outboundBusy" @click="clearOutboundProxy">
            清除代理
          </button>
          <button class="btn" :disabled="outboundChecking" @click="checkOutbound">
            <span v-if="outboundChecking" class="spinner" />
            重新检测连接
          </button>
          <span v-if="outboundStatusStale" class="small muted">
            勾选/地址已改动，点「重新检测连接」按新设置对比直连与代理
          </span>
        </div>
      </section>

      <section class="glass panel">
        <h2>服务集成</h2>
        <p class="faint small" style="margin: 0 0 14px">
          Home Assistant / qBittorrent / Transmission / Emby
          状态卡显示在首页「服务」区（下载器卡点击查看详情），后端代理轮询、凭据加密存库不回显。最多
          {{ MAX_SERVICES }} 个。下方 TMDB / MoviePilot 为影视推荐与订阅的独立配置。
        </p>
        <p v-if="loaded && !loaded.masterKeySet" class="warn-box">
          未设置 <span class="mono">LEOPANEL_MASTER_KEY</span>
          环境变量，凭据保存功能已禁用，服务集成暂时无法添加。
        </p>

        <div v-if="servicesLoading" class="empty-state"><span class="spinner" /> 加载中…</div>
        <div v-else-if="servicesError && !integrations.length" class="empty-state load-failed">
          服务集成加载失败：{{ servicesError }}
          <div style="margin-top: 12px">
            <button class="btn" type="button" @click="loadServices">重试</button>
          </div>
        </div>
        <template v-else>
        <p v-if="servicesError" class="stale-banner">
          <span>服务集成刷新失败（{{ servicesError }}），下方为上次数据，可能已过期。</span>
          <button class="btn btn-sm" type="button" @click="loadServices">重试</button>
        </p>
        <div v-if="integrations.length" class="service-list">
          <div v-for="(item, idx) in integrations" :key="item.id" class="service-row dyn-host">
            <div class="service-main">
              <div class="service-name-line">
                <span class="service-name">{{ item.name }}</span>
                <span class="chip">{{ SERVICE_TYPE_LABELS[item.type] }}</span>
                <span class="chip" :class="serviceHealth(item).cls">
                  {{ serviceHealth(item).label }}
                </span>
                <span class="faint small">{{ item.hasAuth ? '凭据已设置' : '未设置凭据' }}</span>
              </div>
              <div class="service-url mono faint small dyn-wrap">{{ item.url }}</div>
              <div v-if="item.lastError" class="service-error dyn-wrap">
                {{ item.lastError }}
              </div>
              <div v-else-if="item.lastOkAt" class="faint small">
                上次成功 {{ relativeTime(item.lastOkAt) }}
              </div>
            </div>
            <div class="service-actions">
              <button
                class="icon-btn dyn-btn"
                style="--dyn-w: 2.2em"
                aria-label="上移"
                :disabled="idx === 0"
                @click="moveService(item, -1)"
              >
                <span aria-hidden="true">↑</span><span class="dyn-label" aria-hidden="true">上移</span>
              </button>
              <button
                class="icon-btn dyn-btn"
                style="--dyn-w: 2.2em"
                aria-label="下移"
                :disabled="idx === integrations.length - 1"
                @click="moveService(item, 1)"
              >
                <span aria-hidden="true">↓</span><span class="dyn-label" aria-hidden="true">下移</span>
              </button>
              <button
                class="switch"
                :class="{ on: item.enabled }"
                :disabled="serviceBusyId === item.id"
                :title="item.enabled ? '停用' : '启用'"
                :aria-label="item.enabled ? '停用' : '启用'"
                @click="toggleService(item)"
              />
              <button class="btn btn-sm" @click="openServiceEditor(item)">编辑</button>
              <button class="btn btn-sm btn-danger" @click="serviceDeleteTarget = item">
                删除
              </button>
            </div>
          </div>
        </div>
        <p v-else class="faint small" style="margin: 0 0 14px">
          还没有服务集成，添加后首页会出现状态四格卡。
        </p>
        </template>

        <div class="save-row" style="margin-bottom: 0">
          <button
            class="btn btn-primary"
            :disabled="integrations.length >= MAX_SERVICES"
            @click="openServiceEditor(null)"
          >
            ＋ 添加服务
          </button>
        </div>
        <p v-if="integrations.length >= MAX_SERVICES" class="faint small" style="margin: 8px 0 0">
          已达 {{ MAX_SERVICES }} 个上限，删除一个后可再添加。
        </p>

        <div class="integ-block">
          <h3>影视推荐（TMDB，可选）</h3>
          <p class="faint small" style="margin: 0 0 10px">
            首页「影视推荐」小组件已内置国内多源（腾讯/B站/爱奇艺/芒果/咪咕/CCTV/Bangumi），
            免配置即可用；TMDB 是可选的额外来源。填 Key 后多一个 TMDB 来源：
            在 themoviedb.org 设置 → API 免费申请 API Key（v3 Key 或 v4 Read Access
            Token 均可），加密存储、不回显。
            {{ tmdbHasKey ? '当前已设置 Key。' : '当前未设置 Key（不影响国内源）。' }}
          </p>
          <p v-if="tmdbLoadError" class="stale-banner">
            <span>TMDB 配置加载失败（{{ tmdbLoadError }}），下方表单可能不是当前保存值，加载成功前不能保存。</span>
            <button class="btn btn-sm" type="button" @click="loadTmdb">重试</button>
          </p>
          <div class="integ-field">
            <label class="small muted">API Key</label>
            <input
              v-model="tmdbKeyInput"
              type="password"
              autocomplete="off"
              :placeholder="tmdbHasKey ? '已设置，留空沿用；填新值覆盖' : 'TMDB API Key / Read Access Token'"
            />
          </div>
          <div class="integ-field">
            <label class="small muted">API 地址（留空用默认）</label>
            <input
              v-model="tmdbApiBaseUrl"
              type="text"
              autocomplete="off"
              spellcheck="false"
              :placeholder="tmdbDefaultBaseUrl"
            />
            <span class="faint small">
              默认 {{ tmdbDefaultBaseUrl }}。默认域名连不通时可填
              https://api.tmdb.org（会自动补 /3），也可填自建反代地址（带路径则原样使用）。
            </span>
          </div>
          <div class="integ-field">
            <label class="small muted">图片地址（留空用默认）</label>
            <input
              v-model="tmdbImageBaseUrl"
              type="text"
              autocomplete="off"
              spellcheck="false"
              :placeholder="tmdbDefaultImageBaseUrl"
            />
            <span class="faint small">
              默认 {{ tmdbDefaultImageBaseUrl }}。海报经服务器（及上方代理）拉取；
              图片域名连不通时可填镜像/反代地址（裸域名会自动补 /t/p）。
            </span>
          </div>
          <div class="integ-field">
            <label class="small muted">代理服务器（全局，与上方「外部地址与代理」同一个）</label>
            <input
              v-model="tmdbProxyInput"
              type="password"
              autocomplete="off"
              spellcheck="false"
              :placeholder="
                tmdbHasProxy
                  ? `已设置（${tmdbProxyDisplay}），留空沿用；填新值覆盖`
                  : '如 http://127.0.0.1:7890 或 socks5://127.0.0.1:1080'
              "
            />
            <span class="faint small">
              支持 http / https / socks5 / socks5h，可带账号密码（加密存储、不回显）。
              海报由服务器经同一代理拉取后同源加载，不再浏览器直连图片域名。
            </span>
          </div>
          <div class="integ-row">
            <button class="btn btn-primary" :disabled="tmdbBusy || !tmdbLoaded" @click="saveTmdb">保存</button>
            <button class="btn" :disabled="tmdbBusy" @click="testTmdb">测试连接</button>
            <button v-if="tmdbHasKey" class="btn" :disabled="tmdbBusy" @click="clearTmdb">
              清除 Key
            </button>
            <button v-if="tmdbHasProxy" class="btn" :disabled="tmdbBusy" @click="clearTmdbProxy">
              清除代理
            </button>
            <span v-if="tmdbTestResult" class="small muted">{{ tmdbTestResult }}</span>
          </div>
        </div>

        <div class="integ-block">
          <h3>MoviePilot（影视订阅）</h3>
          <p class="faint small" style="margin: 0 0 10px">
            配置后，首页「影视推荐」详情弹窗可一键订阅到 MoviePilot，
            并可添加「MoviePilot 订阅」小组件看订阅进度。API Key 即
            MoviePilot 里的 API 密钥：在 MoviePilot「设置 → 基础设置 → 安全 →
            API密钥」查看，填到下方（加密存储、不回显）。
            {{ mpHasKey ? '当前已设置 Key。' : '当前未设置 Key。' }}
          </p>
          <p v-if="mpLoadError" class="stale-banner">
            <span>MoviePilot 配置加载失败（{{ mpLoadError }}），下方表单可能不是当前保存值，加载成功前不能保存。</span>
            <button class="btn btn-sm" type="button" @click="loadMoviePilot">重试</button>
          </p>
          <div class="integ-field">
            <label class="small muted">MoviePilot 地址</label>
            <input
              v-model="mpUrl"
              type="text"
              autocomplete="off"
              spellcheck="false"
              placeholder="如 http://192.168.110.33:3003"
            />
            <span class="faint small">
              填服务器能直连的地址（同机/局域网地址即可，如
              http://192.168.110.33:3003，MP 的 API 端口），不要带路径后缀；
              不要填 127.0.0.1（那是 Leopanel 容器自身）。
            </span>
          </div>
          <div class="integ-field">
            <label class="small muted">API Key（API_TOKEN）</label>
            <input
              v-model="mpKeyInput"
              type="password"
              autocomplete="off"
              :placeholder="mpHasKey ? '已设置，留空沿用；填新值覆盖' : 'MoviePilot 的 API_TOKEN'"
            />
          </div>
          <div class="integ-row">
            <button class="btn btn-primary" :disabled="mpBusy || !mpLoaded" @click="saveMoviePilot">
              保存
            </button>
            <button class="btn" :disabled="mpBusy" @click="testMoviePilot">测试连接</button>
            <button v-if="mpHasKey" class="btn" :disabled="mpBusy" @click="clearMoviePilotKey">
              清除 Key
            </button>
            <span v-if="mpTestResult" class="small muted">{{ mpTestResult }}</span>
          </div>
        </div>
      </section>

      <section class="glass panel">
        <h2>API Token 与 MCP</h2>
        <p class="faint small" style="margin: 0 0 14px">
          给智能体/脚本用的长期凭据：可通过 REST API 或内置 MCP 服务端管理卡片、分组、证书、GitHub
          监控与端口。只读 Token 只能查询，读写 Token 可增删改。明文只在创建时显示一次，库里只存哈希。
        </p>

        <div v-if="createdToken" class="token-created">
          <div class="small" style="margin-bottom: 6px">
            新 Token 已创建，<strong>只显示这一次</strong>，请立即保存：
          </div>
          <div class="token-plain mono">{{ createdToken }}</div>
          <div class="token-created-actions">
            <button class="btn btn-sm" @click="copyText(createdToken, 'Token')">复制 Token</button>
            <button class="btn btn-sm btn-ghost" @click="createdToken = ''">我已保存，关闭</button>
          </div>
        </div>

        <div v-if="tokensLoading" class="empty-state"><span class="spinner" /> 加载中…</div>
        <div v-else-if="tokensError && !tokens.length" class="empty-state load-failed">
          Token 列表加载失败：{{ tokensError }}
          <div style="margin-top: 12px">
            <button class="btn" type="button" @click="loadTokens">重试</button>
          </div>
        </div>
        <template v-else>
        <p v-if="tokensError" class="stale-banner">
          <span>Token 列表刷新失败（{{ tokensError }}），下方为上次数据，可能已过期。</span>
          <button class="btn btn-sm" type="button" @click="loadTokens">重试</button>
        </p>
        <div v-if="tokens.length" class="table-wrap" style="margin-bottom: 16px">
          <table class="data">
            <thead>
              <tr>
                <th>名称</th>
                <th>前缀</th>
                <th>权限</th>
                <th>创建 / 过期</th>
                <th>最后使用</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="t in tokens" :key="t.id">
                <td>{{ t.name }}</td>
                <td class="mono small">{{ t.prefix }}…</td>
                <td>
                  <span class="chip" :class="t.scope === 'write' ? 'amber' : 'green'">
                    {{ t.scope === 'write' ? '读写' : t.scope === 'notify' ? '仅通知' : '只读' }}
                  </span>
                </td>
                <td class="small muted">
                  {{ formatDateTime(t.createdAt) }}
                  <span v-if="t.expiresAt">
                    / {{ tokenExpired(t) ? '已过期' : formatDateTime(t.expiresAt) + ' 过期' }}
                  </span>
                </td>
                <td class="small muted">
                  {{ t.lastUsedAt ? relativeTime(t.lastUsedAt) : '从未使用' }}
                </td>
                <td style="text-align: right">
                  <button class="btn btn-sm btn-danger" @click="revokeTarget = t">吊销</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-else class="faint small" style="margin: 0 0 16px">还没有 Token，在下面创建一个。</p>
        </template>

        <div class="form-row">
          <label class="field">
            <span>名称</span>
            <input v-model="tokenForm.name" placeholder="如 Hermes / Muse" />
          </label>
          <label class="field">
            <span>过期时间</span>
            <select v-model.number="tokenForm.expiresIn" class="select-input">
              <option v-for="o in expiryOptions" :key="o.value" :value="o.value">
                {{ o.label }}
              </option>
            </select>
          </label>
        </div>
        <div class="row" style="margin-bottom: 14px">
          <span class="row-label">权限范围</span>
          <div class="segmented">
            <button :class="{ active: tokenForm.scope === 'read' }" @click="tokenForm.scope = 'read'">
              只读
            </button>
            <button
              :class="{ active: tokenForm.scope === 'write' }"
              @click="tokenForm.scope = 'write'"
            >
              读写
            </button>
            <button
              :class="{ active: tokenForm.scope === 'notify' }"
              title="最小权限：只能向通知中心发消息，适合给局域网其他服务"
              @click="tokenForm.scope = 'notify'"
            >
              仅通知
            </button>
          </div>
        </div>
        <div class="save-row" style="margin-bottom: 20px">
          <button class="btn btn-primary" :disabled="tokenBusy" @click="createToken">
            <span v-if="tokenBusy" class="spinner" />
            创建 Token
          </button>
        </div>

        <h3 class="sub-title">MCP 接入</h3>
        <p class="faint small" style="margin: 0 0 10px">
          端点 <span class="mono">{{ mcpEndpoint }}</span
          >（Streamable HTTP，JSON-RPC 2.0），用上面的 Token 做 Bearer 认证。Claude Code / Hermes
          等 MCP 客户端配置示例：
        </p>
        <pre class="code-block mono">{{ mcpConfigExample }}</pre>
        <div class="save-row" style="margin-bottom: 14px">
          <button class="btn btn-sm" @click="copyText(mcpConfigExample, 'MCP 配置')">复制配置</button>
        </div>
        <p class="faint small" style="margin: 0 0 10px">curl 验证（列出全部工具）：</p>
        <pre class="code-block mono">{{ curlExample }}</pre>
        <div class="save-row" style="margin-bottom: 0">
          <button class="btn btn-sm" @click="copyText(curlExample, 'curl 示例')">复制 curl</button>
        </div>
      </section>

      <section class="glass panel">
        <h2>数据备份</h2>
        <p class="faint small" style="margin: 0 0 14px">
          导出分组、卡片（含全部字段）、小组件、待办、服务集成、证书监控、GitHub
          监控、通知、IP 标签等与非敏感设置为 JSON 文件；<strong>备份不含任何密钥</strong>（天气/服务/TMDB/MoviePilot
          密钥、代理凭据、API Token 与密码都不导出），导入后需重新填写。导入时可合并追加（新
          id，不动现有数据）或覆盖现有数据，导入的设置会一并生效。
        </p>
        <div class="backup-actions">
          <button class="btn" :disabled="backupBusy" @click="exportBackup">
            <span v-if="backupBusy" class="spinner" />
            导出配置
          </button>
          <button class="btn" :disabled="backupBusy" @click="importFile?.click()">
            导入配置…
          </button>
          <input
            ref="importFile"
            type="file"
            accept="application/json,.json"
            class="hidden-file"
            @change="onImportFile"
          />
        </div>
        <div class="bookmark-import-row">
          <div>
            <div class="bookmark-import-title">浏览器书签导入</div>
            <p class="faint small" style="margin: 2px 0 0">
              把 Chrome / Edge / Firefox 导出的书签 HTML 导入为分组与卡片，可选紧凑书签展示与去重。
            </p>
          </div>
          <button class="btn" @click="bookmarkImportOpen = true">导入书签…</button>
        </div>
        <p v-if="importError" class="form-error" style="margin-top: 12px">{{ importError }}</p>
        <div v-if="importPreview" class="import-preview">
          <p style="margin: 0 0 10px">
            <strong>{{ importPreview.fileName }}</strong>
            <span v-if="importPreview.exportedAt" class="faint small">
              （导出于 {{ formatDateTime(importPreview.exportedAt) }}）</span
            ><br />
            含<template v-for="(c, i) in importPreview.counts" :key="c.key">
              {{ i ? '、' : '' }}{{ c.count }} 个{{ c.label }}</template
            ><template v-if="importPreview.hasSettings">及面板设置</template>。备份不含密钥，导入后服务凭据等需重新填写。
          </p>
          <div class="row" style="margin-bottom: 12px">
            <span class="row-label">导入方式</span>
            <div class="segmented">
              <button
                :class="{ active: importMode === 'merge' }"
                @click="importMode = 'merge'"
              >
                合并追加
              </button>
              <button
                :class="{ active: importMode === 'replace' }"
                @click="importMode = 'replace'"
              >
                覆盖现有
              </button>
            </div>
          </div>
          <p v-if="importMode === 'replace'" class="warn-box" style="margin-bottom: 12px">
            覆盖会删除现有数据（分组、卡片、小组件及备份所含的其他分类），再写入备份内容。此操作不可撤销，建议先导出一份当前配置。
          </p>
          <div class="backup-actions">
            <button class="btn" :disabled="backupBusy" @click="importPreview = null">取消</button>
            <button
              class="btn btn-primary"
              :disabled="backupBusy"
              @click="importMode === 'replace' ? (importConfirmReplace = true) : doImport()"
            >
              <span v-if="backupBusy" class="spinner" />
              确认导入
            </button>
          </div>
        </div>
        <div v-if="importResult" class="import-preview">
          <p style="margin: 0 0 8px">
            <strong>导入完成</strong>：<template
              v-for="(c, i) in importResult.counts"
              :key="c.key"
            >
              {{ i ? '、' : '' }}{{ c.count }} 个{{ c.label }}</template
            ><template v-if="importResult.skippedWidgets">
              （跳过 {{ importResult.skippedWidgets }} 个未知小组件）</template
            >。
          </p>
          <p v-if="importResult.needsRefill.length" class="warn-box" style="margin: 0 0 10px">
            备份不含密钥，下列需重新填写：{{ importResult.needsRefill.join('、') }}。请到对应设置区补填后保存。
          </p>
          <p v-else class="faint small" style="margin: 0 0 10px">
            提醒：备份不含密钥，如导入了服务集成/TMDB/MoviePilot 等配置，请到对应设置区重新填写凭据。
          </p>
          <button class="btn btn-sm" type="button" @click="importResult = null">知道了</button>
        </div>
      </section>

      <section class="glass panel">
        <h2>账号</h2>
        <form @submit.prevent="changePassword">
          <div class="form-row">
            <label class="field">
              <span>旧密码</span>
              <input v-model="pwd.old" type="password" autocomplete="current-password" />
            </label>
            <label class="field">
              <span>新密码</span>
              <input v-model="pwd.next" type="password" autocomplete="new-password" />
            </label>
          </div>
          <label class="field">
            <span>确认新密码</span>
            <input v-model="pwd.confirm" type="password" autocomplete="new-password" />
          </label>
          <p v-if="pwdError" class="form-error">{{ pwdError }}</p>
          <div class="account-actions">
            <button type="submit" class="btn" :disabled="pwdBusy">
              <span v-if="pwdBusy" class="spinner" />
              修改密码
            </button>
            <button type="button" class="btn btn-danger" @click="requestLogout">
              退出登录
            </button>
          </div>
        </form>
      </section>
    </template>

    <BookmarkImportModal
      v-if="bookmarkImportOpen"
      @close="bookmarkImportOpen = false"
    />

    <Modal
      v-if="serviceEditor"
      :title="serviceEditor.id === null ? '添加服务集成' : '编辑服务集成'"
      @close="serviceEditor = null"
    >
      <form @submit.prevent="saveService">
        <div class="row" style="margin-bottom: 14px">
          <span class="row-label">类型</span>
          <div v-if="serviceEditor.id === null" class="segmented">
            <button
              v-for="t in serviceTypes"
              :key="t"
              type="button"
              :class="{ active: serviceEditor.type === t }"
              @click="setServiceType(t)"
            >
              {{ SERVICE_TYPE_LABELS[t] }}
            </button>
          </div>
          <span v-else class="chip">{{ SERVICE_TYPE_LABELS[serviceEditor.type] }}</span>
        </div>

        <label class="field">
          <span>名称</span>
          <input
            v-model="serviceEditor.name"
            :placeholder="SERVICE_TYPE_LABELS[serviceEditor.type]"
          />
        </label>
        <label class="field">
          <span>服务地址</span>
          <input
            v-model="serviceEditor.url"
            class="mono"
            :placeholder="
              serviceEditor.type === 'transmission'
                ? '如 http://192.168.1.10:9091'
                : serviceEditor.type === 'qb'
                  ? '如 http://192.168.1.10:8080'
                  : '如 http://192.168.1.10:8123'
            "
            autocomplete="off"
          />
          <div class="field-hint">后端从 NAS 侧访问这个地址拉状态，填局域网地址即可。</div>
        </label>
        <label class="field">
          <span>打开地址 · 局域网（可空） <span v-if="addressKindLabel(serviceEditor.openUrl)" class="chip">{{ addressKindLabel(serviceEditor.openUrl) }}</span></span>
          <input
            v-model="serviceEditor.openUrl"
            class="mono"
            placeholder="打开 WebUI 的局域网地址，留空回落服务地址"
            autocomplete="off"
          />
          <div class="field-hint">
            地址只分局域网和其他（域名或 Tailscale，自动判断打标签）；点击服务卡片时按
            顶栏内/外/自动选择，与导航卡片同规则；其他地址留空时，若有同地址的导航
            卡片会自动借用它的其他地址。
          </div>
        </label>
        <OtherUrlsEditor
          v-model="serviceEditor.openOtherUrls"
          label="打开地址 · 其他（可空）"
          placeholder="域名如 https://qb.example.com，或 Tailscale 如 http://100.68.2.33:8080"
        />
        <div class="row" style="margin-bottom: 14px">
          <span class="row-label">启用</span>
          <button
            type="button"
            class="switch"
            :class="{ on: serviceEditor.enabled }"
            aria-label="启用"
            @click="serviceEditor.enabled = !serviceEditor.enabled"
          />
        </div>

        <!-- HA -->
        <template v-if="serviceEditor.type === 'ha'">
          <label class="field">
            <span>长效访问令牌</span>
            <input
              v-model="serviceEditor.token"
              type="password"
              autocomplete="off"
              :placeholder="serviceEditor.hasAuth ? '已设置，留空沿用' : 'HA 个人资料页底部创建'"
            />
          </label>
          <div class="field">
            <span class="entities-label">实体（最多 16 个，每 4 个自动分一张卡）</span>
            <div
              v-for="(entity, i) in serviceEditor.entities"
              :key="i"
              class="entity-row"
            >
              <input
                v-model="entity.entityId"
                class="mono entity-id"
                placeholder="entity_id，如 sensor.temperature"
                autocomplete="off"
              />
              <input v-model="entity.label" placeholder="标签（可空）" />
              <input v-model="entity.unit" class="entity-unit" placeholder="单位" />
              <button
                type="button"
                class="icon-btn danger"
                title="移除实体"
                :disabled="serviceEditor.entities.length <= 1"
                @click="serviceEditor.entities.splice(i, 1)"
              >
                ✕
              </button>
            </div>
            <button
              type="button"
              class="btn btn-sm"
              :disabled="serviceEditor.entities.length >= 16"
              @click="addEntity"
            >
              ＋ 添加实体
            </button>
          </div>
          <div class="form-row">
            <label class="field">
              <span>功率实体（可选，用电趋势）</span>
              <input
                v-model="serviceEditor.powerEntityId"
                class="mono"
                placeholder="如 sensor.home_power（W/kW）"
                autocomplete="off"
              />
            </label>
            <label class="field">
              <span>电量实体（可选）</span>
              <input
                v-model="serviceEditor.energyEntityId"
                class="mono"
                placeholder="如 sensor.today_energy（kWh，当日累计或总累计均可）"
                autocomplete="off"
              />
            </label>
          </div>
          <p class="field-hint" style="margin: -6px 0 14px">
            有功率实体时 HA 卡显示当前功率与 24h/7d 趋势；没有功率传感器只填电量实体即可，
            卡片自动按日展示每日电量柱状图（7天/30天）。电量实体当日累计（每日清零）或
            总累计都可以，会自动识别；都读 HA history，需 recorder 记录该实体（默认保留
            10 天，30 天视图更早的日期可能无数据）。
          </p>
        </template>

        <!-- qBittorrent -->
        <template v-else-if="serviceEditor.type === 'qb'">
          <div class="row" style="margin-bottom: 14px">
            <span class="row-label">认证方式</span>
            <div class="segmented">
              <button
                type="button"
                :class="{ active: serviceEditor.qbAuthMode === 'password' }"
                @click="serviceEditor.qbAuthMode = 'password'"
              >
                账号密码
              </button>
              <button
                type="button"
                :class="{ active: serviceEditor.qbAuthMode === 'apiKey' }"
                @click="serviceEditor.qbAuthMode = 'apiKey'"
              >
                API Key
              </button>
            </div>
          </div>
          <template v-if="serviceEditor.qbAuthMode === 'password'">
            <div class="form-row">
              <label class="field">
                <span>用户名</span>
                <input
                  v-model="serviceEditor.username"
                  autocomplete="off"
                  :placeholder="serviceEditor.hasAuth ? '留空沿用' : 'WebUI 用户名'"
                />
              </label>
              <label class="field">
                <span>密码</span>
                <input
                  v-model="serviceEditor.password"
                  type="password"
                  autocomplete="off"
                  :placeholder="serviceEditor.hasAuth ? '已设置，留空沿用' : 'WebUI 密码'"
                />
              </label>
            </div>
            <p v-if="serviceEditor.hasAuth" class="field-hint" style="margin: -6px 0 14px">
              修改账号时请把用户名和密码一并填写；都留空则沿用已存凭据。
            </p>
          </template>
          <label v-else class="field">
            <span>API Key</span>
            <input
              v-model="serviceEditor.apiKey"
              type="password"
              autocomplete="off"
              :placeholder="serviceEditor.hasAuth ? '已设置，留空沿用' : 'qBittorrent ≥5.2 的 API Key'"
            />
          </label>
          <div class="row" style="margin-bottom: 14px">
            <span class="row-label">跳过 HTTPS 证书校验</span>
            <button
              type="button"
              class="switch"
              :class="{ on: serviceEditor.skipTlsVerify }"
              aria-label="跳过 HTTPS 证书校验"
              @click="serviceEditor.skipTlsVerify = !serviceEditor.skipTlsVerify"
            />
          </div>
        </template>

        <!-- Transmission -->
        <template v-else-if="serviceEditor.type === 'transmission'">
          <div class="form-row">
            <label class="field">
              <span>用户名（可空）</span>
              <input
                v-model="serviceEditor.username"
                autocomplete="off"
                :placeholder="serviceEditor.hasAuth ? '留空沿用' : '无认证可留空'"
              />
            </label>
            <label class="field">
              <span>密码（可空）</span>
              <input
                v-model="serviceEditor.password"
                type="password"
                autocomplete="off"
                :placeholder="serviceEditor.hasAuth ? '已设置，留空沿用' : '无认证可留空'"
              />
            </label>
          </div>
          <p class="field-hint" style="margin: -6px 0 14px">
            Transmission 未开启 RPC 认证时用户名/密码都留空即可；服务地址填 WebUI 地址（如
            http://192.168.1.10:9091）。<template v-if="serviceEditor.hasAuth">
              修改账号时请把用户名和密码一并填写；都留空则沿用已存凭据。</template
            >
          </p>
          <div class="row" style="margin-bottom: 14px">
            <span class="row-label">跳过 HTTPS 证书校验</span>
            <button
              type="button"
              class="switch"
              :class="{ on: serviceEditor.skipTlsVerify }"
              aria-label="跳过 HTTPS 证书校验"
              @click="serviceEditor.skipTlsVerify = !serviceEditor.skipTlsVerify"
            />
          </div>
        </template>

        <!-- Emby -->
        <template v-else>
          <label class="field">
            <span>API Key</span>
            <input
              v-model="serviceEditor.apiKey"
              type="password"
              autocomplete="off"
              :placeholder="serviceEditor.hasAuth ? '已设置，留空沿用' : 'Emby 设置 → API 密钥中创建'"
            />
          </label>
          <div class="row" style="margin-bottom: 14px">
            <span class="row-label">显示最近入库</span>
            <button
              type="button"
              class="switch"
              :class="{ on: serviceEditor.showLatest }"
              aria-label="显示最近入库"
              @click="serviceEditor.showLatest = !serviceEditor.showLatest"
            />
          </div>
          <div class="row" style="margin-bottom: 14px">
            <span class="row-label">显示正在播放</span>
            <button
              type="button"
              class="switch"
              :class="{ on: serviceEditor.showNowPlaying }"
              aria-label="显示正在播放"
              @click="serviceEditor.showNowPlaying = !serviceEditor.showNowPlaying"
            />
          </div>
        </template>

        <p v-if="serviceTestResult" class="test-result" :class="{ ok: serviceTestResult.ok }">
          <template v-if="serviceTestResult.ok">连接成功</template>
          <template v-else>连接失败：{{ serviceTestResult.error || '未知错误' }}</template>
        </p>
        <details v-if="serviceTestResult?.preview !== undefined" class="test-preview">
          <summary>测试返回预览</summary>
          <pre class="mono">{{ JSON.stringify(serviceTestResult.preview, null, 2) }}</pre>
        </details>
        <p v-if="serviceFormError" class="form-error">{{ serviceFormError }}</p>

        <div class="modal-foot service-foot">
          <button
            type="button"
            class="btn"
            :disabled="serviceTesting || serviceSaving"
            @click="testService"
          >
            <span v-if="serviceTesting" class="spinner" />
            测试连接
          </button>
          <span class="foot-spacer" />
          <button type="button" class="btn" @click="serviceEditor = null">取消</button>
          <button type="submit" class="btn btn-primary" :disabled="serviceSaving">
            <span v-if="serviceSaving" class="spinner" />
            保存
          </button>
        </div>
      </form>
    </Modal>

    <ConfirmDialog
      v-if="serviceDeleteTarget"
      title="删除服务集成"
      :message="`确定删除「${serviceDeleteTarget.name}」？首页对应的状态卡会一并消失。`"
      :busy="serviceDeleting"
      @confirm="deleteService"
      @cancel="serviceDeleteTarget = null"
    />

    <ConfirmDialog
      v-if="importConfirmReplace"
      title="覆盖导入"
      message="确定用备份覆盖现有数据（分组、卡片、小组件及备份所含的其他分类）吗？此操作不可撤销。"
      confirm-text="覆盖导入"
      :busy="backupBusy"
      @confirm="doImport"
      @cancel="importConfirmReplace = false"
    />

    <ConfirmDialog
      v-if="ipLabelDeleteTarget"
      title="删除 IP 标签"
      :message="`确定删除「${ipLabelDeleteTarget.name}」？卡片对它的引用会一并移除（手写地址不受影响）。`"
      confirm-text="删除"
      :busy="ipLabelBusy"
      @confirm="deleteIpLabel"
      @cancel="ipLabelDeleteTarget = null"
    />

    <ConfirmDialog
      v-if="revokeTarget"
      title="吊销 Token"
      :message="`确定吊销「${revokeTarget.name}」（${revokeTarget.prefix}…）吗？使用它的智能体/脚本将立即失效。`"
      confirm-text="吊销"
      :busy="revokeBusy"
      @confirm="revokeToken"
      @cancel="revokeTarget = null"
    />
    <ConfirmDialog
      v-if="leaveConfirmOpen"
      title="有未保存的修改"
      message="设置里有未保存的修改，离开将放弃这些修改（不会自动保存）。确定放弃并离开吗？"
      confirm-text="放弃修改离开"
      cancel-text="继续编辑"
      @confirm="settleLeave(true)"
      @cancel="settleLeave(false)"
    />
    <Transition name="float-save">
      <button
        v-if="anyDirty"
        class="float-save-btn"
        :disabled="saveAllBusy || saving || tmdbBusy || mpBusy || outboundBusy"
        @click="saveAll"
      >
        <span v-if="saveAllBusy" class="spinner" />
        <span class="float-save-dot" aria-hidden="true" />
        有未保存的改动 · 保存全部
      </button>
    </Transition>
  </div>
</template>

<style scoped>
.logo-preview {
  display: inline-flex;
  vertical-align: -5px;
  margin-left: 6px;
}
.settings {
  max-width: 680px;
  margin: 0 auto;
}
.page-title {
  font-size: 24px;
  margin: 10px 0 20px;
  width: fit-content;
  padding: 4px 14px;
}
.panel {
  padding: 20px 22px;
  margin-bottom: 16px;
}
.panel h2 {
  margin: 0 0 16px;
  font-size: 15.5px;
  font-weight: 650;
}
.row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}
.bookmark-import-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  flex-wrap: wrap;
  margin-top: 16px;
  padding-top: 16px;
  border-top: 1px solid var(--border);
}
.bookmark-import-title {
  font-weight: 650;
  font-size: 14.5px;
}
.row-label {
  color: var(--text-2);
  font-size: 14px;
}
.accent-swatches {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  justify-content: flex-end;
}
.accent-swatch {
  width: 26px;
  height: 26px;
  border-radius: 50%;
  border: 2px solid transparent;
  box-shadow: inset 0 0 0 1px rgba(0, 0, 0, 0.12);
  cursor: pointer;
  padding: 0;
}
.accent-swatch.active {
  border-color: var(--surface-solid);
  outline: 2px solid var(--text-2);
  outline-offset: 1px;
}
.accent-custom {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  color: var(--text-2);
  cursor: pointer;
}
.accent-custom input[type='color'] {
  width: 30px;
  height: 26px;
  padding: 0;
  border: 1px solid var(--border-strong);
  border-radius: 8px;
  background: transparent;
  cursor: pointer;
}
.warn-box {
  background: rgba(217, 119, 6, 0.1);
  border: 1px solid rgba(217, 119, 6, 0.35);
  color: var(--amber);
  border-radius: var(--radius-sm);
  padding: 10px 14px;
  font-size: 13px;
  margin: 0 0 14px;
}
.save-row {
  display: flex;
  justify-content: flex-end;
  margin-bottom: 16px;
}
.sub-title {
  margin: 0 0 10px;
  font-size: 14px;
  font-weight: 650;
}
.token-created {
  background: rgba(217, 119, 6, 0.1);
  border: 1px solid rgba(217, 119, 6, 0.35);
  border-radius: var(--radius-sm);
  padding: 12px 14px;
  margin-bottom: 16px;
}
.token-plain {
  word-break: break-all;
  font-size: 13px;
  padding: 8px 10px;
  background: var(--chip-bg);
  border-radius: var(--radius-sm);
  margin-bottom: 10px;
}
.token-created-actions {
  display: flex;
  gap: 8px;
}
.select-input {
  width: 100%;
  padding: 9px 12px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border);
  background: var(--chip-bg);
  color: inherit;
  font: inherit;
  font-size: 14px;
}
.code-block {
  font-size: 12.5px;
  line-height: 1.55;
  padding: 12px 14px;
  background: var(--chip-bg);
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  overflow-x: auto;
  margin: 0 0 10px;
  white-space: pre;
}
.css-input {
  width: 100%;
  resize: vertical;
  font-size: 13px;
  line-height: 1.55;
}
.backup-actions {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
}
.hidden-file {
  display: none;
}
.import-preview {
  margin-top: 14px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  padding: 14px;
  background: var(--chip-bg);
}
kbd {
  font-family: inherit;
  font-size: 11.5px;
  padding: 1px 6px;
  border: 1px solid var(--border-strong);
  border-bottom-width: 2px;
  border-radius: 5px;
  background: var(--chip-bg);
}
.account-actions {
  display: flex;
  gap: 10px;
  justify-content: space-between;
}

:deep(.modal-card) {
  max-width: 560px;
}
/* 服务类型有四项，窄屏允许换行不挤压 */
.segmented {
  flex-wrap: wrap;
}
.integ-block {
  margin-top: 18px;
  padding-top: 16px;
  border-top: 1px solid var(--border);
}
.integ-block h3 {
  margin: 0 0 6px;
  font-size: 14px;
  font-weight: 650;
}
.integ-row {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}
.integ-row {
  align-items: center;
  margin-top: 10px;
}
.integ-field {
  display: flex;
  flex-direction: column;
  gap: 4px;
  margin-bottom: 10px;
}
.integ-field input {
  width: 100%;
  box-sizing: border-box;
}

.outbound-list {
  display: flex;
  flex-direction: column;
  margin: 6px 0 4px;
}
.outbound-row {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 10px 2px;
  border-bottom: 1px solid var(--border);
}
.outbound-row:last-child {
  border-bottom: none;
}
.outbound-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.outbound-name-line {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.outbound-name {
  font-weight: 650;
  font-size: 14px;
}
.outbound-edit {
  margin-top: 4px;
  width: 100%;
  box-sizing: border-box;
  font-size: 13px;
}
.float-save-btn {
  position: fixed;
  left: 50%;
  bottom: calc(22px + env(safe-area-inset-bottom, 0px));
  transform: translateX(-50%);
  z-index: 90;
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 12px 22px;
  border: 1px solid rgba(255, 255, 255, 0.45);
  border-radius: 999px;
  background: var(--accent, #ea580c);
  color: #fff;
  font: inherit;
  font-size: 14.5px;
  font-weight: 650;
  cursor: pointer;
  box-shadow: 0 10px 30px rgba(0, 0, 0, 0.35);
  min-height: 48px;
  white-space: nowrap;
}
.float-save-btn:disabled {
  opacity: 0.65;
  cursor: default;
}
.float-save-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #fff;
  flex: none;
}
.float-save-enter-active,
.float-save-leave-active {
  transition: opacity 0.18s ease, transform 0.18s ease;
}
.float-save-enter-from,
.float-save-leave-to {
  opacity: 0;
  transform: translateX(-50%) translateY(12px);
}
@media (max-width: 720px) {
  .float-save-btn {
    bottom: calc(76px + env(safe-area-inset-bottom, 0px));
    max-width: calc(100vw - 32px);
  }
}
.service-list {
  display: flex;
  flex-direction: column;
  margin-bottom: 16px;
}
.service-row {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 12px 2px;
  border-bottom: 1px solid var(--border);
}
.service-row:last-child {
  border-bottom: none;
}
.service-main {
  flex: 1;
  min-width: 0;
}
.service-name-line {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.service-name {
  font-weight: 650;
}
.service-url {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  margin-top: 2px;
}
.service-error {
  color: var(--red);
  font-size: 12.5px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  margin-top: 2px;
}
.service-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: none;
}
.service-actions .icon-btn:disabled {
  opacity: 0.3;
  cursor: not-allowed;
}
/* 动态展开：标签借服务信息弹性空间；移动端下方规则定回 40px */
.service-actions .dyn-btn {
  width: auto;
  min-width: 28px;
  padding: 0 6px;
}
.entities-label {
  display: block;
  font-size: 13px;
  color: var(--text-2);
  margin-bottom: 6px;
}
.entity-row {
  display: flex;
  gap: 8px;
  margin-bottom: 8px;
  align-items: center;
}
.entity-row .entity-id {
  flex: 1.6;
  min-width: 0;
}
.entity-row input {
  flex: 1;
  min-width: 0;
}
.entity-row .entity-unit {
  flex: 0 0 68px;
}
.test-result {
  font-size: 13.5px;
  border-radius: var(--radius-sm);
  padding: 10px 14px;
  margin: 0 0 12px;
  color: var(--red);
  background: rgba(220, 38, 38, 0.08);
  border: 1px solid rgba(220, 38, 38, 0.25);
  word-break: break-all;
}
.test-result.ok {
  color: var(--green);
  background: rgba(22, 163, 74, 0.09);
  border-color: rgba(22, 163, 74, 0.3);
}
.test-preview {
  font-size: 12.5px;
  margin-bottom: 12px;
}
.test-preview summary {
  cursor: pointer;
  color: var(--text-3);
}
.test-preview pre {
  margin: 8px 0 0;
  padding: 10px 12px;
  background: var(--chip-bg);
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  overflow-x: auto;
  max-height: 220px;
  overflow-y: auto;
  font-size: 12px;
  line-height: 1.5;
}
.service-foot {
  justify-content: flex-start;
}
.foot-spacer {
  flex: 1;
}
@media (max-width: 720px) {
  .panel {
    padding: 16px;
  }
  .row {
    flex-wrap: wrap;
  }
  .segmented button {
    min-height: 40px;
    padding: 4px 12px;
  }
  .service-row {
    flex-wrap: wrap;
  }
  .service-actions {
    width: 100%;
    justify-content: flex-end;
  }
  .service-actions .icon-btn {
    width: 40px;
    height: 40px;
  }
  .service-actions .btn,
  .save-row .btn {
    min-height: 44px;
  }
  .entity-row {
    flex-wrap: wrap;
  }
  .entity-row .entity-id {
    flex: 1 1 100%;
  }
  .entity-row .icon-btn {
    width: 40px;
    height: 40px;
  }
  .service-foot .btn {
    min-height: 44px;
  }
  .backup-actions .btn {
    flex: 1;
    min-height: 44px;
  }
  .css-input {
    font-size: 16px;
  }
  input,
  select {
    font-size: 16px;
    min-height: 44px;
  }
}
.ip-label-row { display: flex; gap: 8px; align-items: center; margin-bottom: 8px; flex-wrap: wrap; }
.ip-label-row input { flex: 1; min-width: 120px; }
@media (max-width: 720px) { .ip-label-row input { min-width: 42%; } }
</style>
