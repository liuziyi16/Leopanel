import type {
  Alerts,
  ApiToken,
  BackupFile,
  BookmarkImportResult,
  BookmarkPreview,
  DeadLinkCheckResponse,
  DeadLinkKind,
  DockerWizardCreateInput,
  DockerWizardCreateResult,
  DockerWizardData,
  AutobindPreview,
  IconifyIcon,
  IpLabel,
  AuthStatus,
  CreatedToken,
  Card,
  CardHealth,
  CardUsage,
  CardIcon,
  CardInput,
  Cert,
  GithubRepo,
  Group,
  ManualPort,
  ManualPortInput,
  NetworkInfo,
  PortsData,
  Settings,
  SettingsInput,
  TokenScope,
  TrendingRepo,
  WeatherResponse,
} from './types'

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

let unauthorizedHandler: (() => void) | null = null

/** App 注册：非 auth 接口返回 401 时跳回登录页 */
export function setUnauthorizedHandler(fn: () => void) {
  unauthorizedHandler = fn
}

/** 统一 401 处理：widget/service/todo 等子 API 共用同一入口跳登录页 */
export function notifyUnauthorized() {
  unauthorizedHandler?.()
}

/* ---------- 首屏快照（stale-while-revalidate） ----------
 * groups/cards/settings/widgets 的 GET 响应存一份 localStorage 快照：
 * 1) 页面组件可用 peekSnapshot() 同步首绘，再等网络响应覆盖（SWR）；
 * 2) 模块加载时若有快照（说明此前登录过），立即并行预取这几个接口，
 *    与 auth/status 的串行门闩重叠，HomeView 挂载后直接 join 在途请求，
 *    不再等「auth → settings/groups/cards」逐级往返。
 * 正确性：快照只作首绘/预取提示，网络响应永远覆盖；mutation 成功后
 * 同步更新或失效对应快照（见 applyMutationToSnapshots）；登出/401 清空；
 * 预取在途期间发生 mutation 时，旧响应不回写快照（generation 守卫）。
 * 快照不含凭据：settings 接口从不回显 Key（只有 has* 标记）。 */
export const SNAPSHOT_PATHS = [
  '/api/groups',
  '/api/cards',
  '/api/settings',
  '/api/widgets/instances',
  '/api/widgets/catalog',
  '/api/services/status',
  '/api/cards/usage',
  '/api/notifications/summary',
] as const
export type SnapshotPath = (typeof SNAPSHOT_PATHS)[number]

const SNAPSHOT_PREFIX = 'leopanel-swr-v1:'
const SNAPSHOT_MAX_AGE_MS = 7 * 24 * 3600 * 1000
const SNAPSHOT_MAX_BYTES = 512 * 1024

interface SnapshotEntry {
  t: number
  data: unknown
}

function isSnapshotPath(path: string): path is SnapshotPath {
  return (SNAPSHOT_PATHS as readonly string[]).includes(path)
}

function readSnapshot(path: SnapshotPath): SnapshotEntry | null {
  try {
    const raw = localStorage.getItem(SNAPSHOT_PREFIX + path)
    if (!raw) return null
    const entry = JSON.parse(raw) as SnapshotEntry
    if (!entry || typeof entry.t !== 'number' || !('data' in entry)) return null
    if (Date.now() - entry.t > SNAPSHOT_MAX_AGE_MS) return null
    return entry
  } catch {
    return null
  }
}

function writeSnapshot(path: SnapshotPath, data: unknown) {
  try {
    const raw = JSON.stringify({ t: Date.now(), data } satisfies SnapshotEntry)
    if (raw.length > SNAPSHOT_MAX_BYTES) return
    localStorage.setItem(SNAPSHOT_PREFIX + path, raw)
  } catch {
    // 配额满/隐私模式：快照只是加速，失败静默
  }
}

function removeSnapshot(path: SnapshotPath) {
  try {
    localStorage.removeItem(SNAPSHOT_PREFIX + path)
  } catch {
    /* ignore */
  }
}

/** 同步读快照供首绘；无快照或过期返回 null。调用方仍须发请求覆盖。 */
export function peekSnapshot<T>(path: SnapshotPath): T | null {
  const entry = readSnapshot(path)
  return entry ? (entry.data as T) : null
}

/* 任意键本地缓存（小组件 data 等动态键）：与快照同前缀/同上限，
 * 登出时随 clearSnapshots 一并清掉登记过的键。 */
// 已知键预登记：即使本会话还没读过（如直接登出），clearSnapshots
// 也能清掉上次会话留下的状态快照。
const localCacheKeys = new Set<string>([
  'widget-data',
  'containers-status',
  'cards-health',
])
export function readLocalCache<T>(key: string, maxAgeMs = SNAPSHOT_MAX_AGE_MS): T | null {
  localCacheKeys.add(key)
  try {
    const raw = localStorage.getItem(SNAPSHOT_PREFIX + key)
    if (!raw) return null
    const entry = JSON.parse(raw) as SnapshotEntry
    if (!entry || typeof entry.t !== 'number' || !('data' in entry)) return null
    if (Date.now() - entry.t > maxAgeMs) return null
    return entry.data as T
  } catch { return null }
}
export function writeLocalCache(key: string, data: unknown) {
  localCacheKeys.add(key)
  try {
    const raw = JSON.stringify({ t: Date.now(), data } satisfies SnapshotEntry)
    if (raw.length > SNAPSHOT_MAX_BYTES) return
    localStorage.setItem(SNAPSHOT_PREFIX + key, raw)
  } catch { /* 静默 */ }
}

export function clearSnapshots() {
  for (const k of localCacheKeys) {
    try { localStorage.removeItem(SNAPSHOT_PREFIX + k) } catch { /* ignore */ }
  }
  for (const path of SNAPSHOT_PATHS) removeSnapshot(path)
}

/** 每路径 generation：mutation 时递增，作废在途 GET 的快照回写与 join */
const snapshotGen = new Map<SnapshotPath, number>()
const inflightGets = new Map<SnapshotPath, Promise<unknown>>()

function bumpGen(path: SnapshotPath) {
  snapshotGen.set(path, (snapshotGen.get(path) ?? 0) + 1)
  inflightGets.delete(path)
}

type Row = { id?: unknown; sort?: unknown; groupId?: unknown }

function upsertRow(path: SnapshotPath, row: unknown) {
  const entry = readSnapshot(path)
  if (!entry || !Array.isArray(entry.data)) return
  const r = row as Row
  if (!r || typeof r !== 'object' || r.id === undefined) {
    removeSnapshot(path)
    return
  }
  const list = [...(entry.data as Row[])]
  const idx = list.findIndex((x) => x.id === r.id)
  if (idx >= 0) list[idx] = { ...list[idx], ...(row as object) }
  else list.push(row as Row)
  writeSnapshot(path, list)
}

function removeRow(path: SnapshotPath, id: number) {
  const entry = readSnapshot(path)
  if (!entry || !Array.isArray(entry.data)) return
  writeSnapshot(
    path,
    (entry.data as Row[]).filter((x) => x.id !== id),
  )
}

/** 按 ids 顺序重排并回写 sort 字段（首绘排序与服务端一致） */
function reorderRows(path: SnapshotPath, ids: number[]) {
  const entry = readSnapshot(path)
  if (!entry || !Array.isArray(entry.data)) return
  const order = new Map(ids.map((id, i) => [id, i]))
  const list = (entry.data as Row[]).map((x) =>
    typeof x.id === 'number' && order.has(x.id)
      ? { ...x, sort: order.get(x.id) }
      : x,
  )
  writeSnapshot(path, list)
}

function parseBody(init?: RequestInit): Record<string, unknown> | null {
  if (!init?.body || typeof init.body !== 'string') return null
  try {
    const v = JSON.parse(init.body) as unknown
    return v && typeof v === 'object' ? (v as Record<string, unknown>) : null
  } catch {
    return null
  }
}

/**
 * mutation 成功后同步快照：能精确应用的（增/改/删/排序/settings 整体）
 * 直接更新，其余相关变更失效对应快照，下次 GET 重新填充。
 */
function applyMutationToSnapshots(
  method: string,
  path: string,
  init: RequestInit | undefined,
  data: unknown,
) {
  const pathname = path.split('?')[0]
  if (pathname === '/api/auth/logout') {
    clearSnapshots()
    for (const p of SNAPSHOT_PATHS) bumpGen(p)
    return
  }
  const touch = (p: SnapshotPath, fn: () => void) => {
    bumpGen(p)
    fn()
  }
  const invalidate = (p: SnapshotPath) => touch(p, () => removeSnapshot(p))

  if (pathname === '/api/settings' && method === 'PUT') {
    touch('/api/settings', () => writeSnapshot('/api/settings', data))
    return
  }
  // 批量导入/向导建卡/自动绑定：影响面大，直接失效
  if (
    pathname === '/api/backup/import' ||
    pathname === '/api/bookmarks/import' ||
    pathname === '/api/docker/wizard/create' ||
    pathname === '/api/docker/autobind'
  ) {
    invalidate('/api/cards')
    if (pathname === '/api/backup/import') {
      invalidate('/api/groups')
      invalidate('/api/widgets/instances')
    }
    return
  }
  if (pathname.startsWith('/api/services') && pathname !== '/api/services/status') {
    invalidate('/api/services/status')
    return
  }
  // 点击统计与卡片本体无关：不失效 cards 快照（每次点卡都失效会让首绘反复重拉）
  if (/^\/api\/cards\/(\d+\/click|\d+\/usage|usage)$/.test(pathname)) return
  const collections: [string, SnapshotPath][] = [
    ['/api/groups', '/api/groups'],
    ['/api/cards', '/api/cards'],
    ['/api/widgets/instances', '/api/widgets/instances'],
  ]
  for (const [prefix, snap] of collections) {
    if (pathname !== prefix && !pathname.startsWith(prefix + '/')) continue
    const rest = pathname.slice(prefix.length)
    if (rest === '/reorder') {
      const ids = parseBody(init)?.ids
      if (Array.isArray(ids)) {
        touch(snap, () => reorderRows(snap, ids as number[]))
      } else invalidate(snap)
    } else if (method === 'DELETE' && /^\/\d+$/.test(rest)) {
      touch(snap, () => removeRow(snap, Number(rest.slice(1))))
    } else if (
      (method === 'POST' && (rest === '' || /^\/\d+\/duplicate$/.test(rest))) ||
      (method === 'PUT' && /^\/\d+$/.test(rest))
    ) {
      touch(snap, () => upsertRow(snap, data))
    } else {
      invalidate(snap)
    }
    return
  }
}

interface RequestOpts {
  /** 预取请求：401 时不跳登录页（auth/status 会给出正式结论） */
  suppressUnauthorized?: boolean
}

export function request<T>(
  path: string,
  init?: RequestInit,
  opts?: RequestOpts,
): Promise<T> {
  const method = (init?.method ?? 'GET').toUpperCase()
  const pathname = path.split('?')[0]
  // 同一快照接口的并发 GET 只发一次（预取与组件挂载 join 同一在途请求）
  if (method === 'GET' && isSnapshotPath(pathname)) {
    const existing = inflightGets.get(pathname)
    if (existing) return existing as Promise<T>
    const gen = snapshotGen.get(pathname) ?? 0
    const promise = doRequest<T>(path, init, opts).then((data) => {
      // 在途期间有 mutation 时不回写，避免旧数据覆盖新快照
      if ((snapshotGen.get(pathname) ?? 0) === gen) {
        writeSnapshot(pathname, data)
      }
      return data
    })
    inflightGets.set(pathname, promise as Promise<unknown>)
    const done = () => {
      if (inflightGets.get(pathname) === (promise as Promise<unknown>)) {
        inflightGets.delete(pathname)
      }
    }
    promise.then(done, done)
    return promise
  }
  return doRequest<T>(path, init, opts).then((data) => {
    if (method !== 'GET') applyMutationToSnapshots(method, path, init, data)
    return data
  })
}

async function doRequest<T>(
  path: string,
  init?: RequestInit,
  opts?: RequestOpts,
): Promise<T> {
  let res: Response
  try {
    res = await fetch(path, {
      credentials: 'same-origin',
      // FormData（图标上传）不能设 JSON 头，交给浏览器带 multipart boundary
      headers:
        init?.body && !(init.body instanceof FormData)
          ? { 'Content-Type': 'application/json' }
          : undefined,
      ...init,
    })
  } catch {
    throw new ApiError(0, '网络请求失败，请检查连接')
  }
  const text = await res.text()
  let data: unknown = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = null
    }
  }
  if (!res.ok) {
    if (res.status === 401 && !path.startsWith('/api/auth/')) {
      // 会话已失效：快照不再可信，清空避免下次首绘闪旧数据
      clearSnapshots()
      if (!opts?.suppressUnauthorized) notifyUnauthorized()
    }
    const msg =
      data && typeof data === 'object' && 'error' in data
        ? String((data as { error: unknown }).error)
        : `请求失败（${res.status}）`
    throw new ApiError(res.status, msg)
  }
  return data as T
}

/**
 * 首屏预取：有快照（此前登录过）才发，避免登录页无谓 401。
 * 与 auth/status 并行，组件挂载后 join 在途请求；失败静默，
 * 正式请求会再走一遍并给出错误。
 */
export function prefetchHomeData() {
  if (typeof window === 'undefined') return
  if (!SNAPSHOT_PATHS.some((p) => readSnapshot(p))) return
  for (const path of SNAPSHOT_PATHS) {
    void request(path, undefined, { suppressUnauthorized: true }).catch(
      () => {},
    )
  }
}

// 模块加载即预取：api.ts 被 App 引用，早于 onMounted 的 auth/status，
// 两者并行而非串行。无快照（首次/已登出）时不发任何请求。
prefetchHomeData()

function post<T>(path: string, body?: unknown): Promise<T> {
  return request<T>(path, {
    method: 'POST',
    body: body === undefined ? undefined : JSON.stringify(body),
  })
}

function put<T>(path: string, body: unknown): Promise<T> {
  return request<T>(path, { method: 'PUT', body: JSON.stringify(body) })
}

function del<T>(path: string): Promise<T> {
  return request<T>(path, { method: 'DELETE' })
}

/* ---------- null 数组归一化（摄入边界防御） ----------
 * Go nil 切片 JSON 序列化为 null（曾因 ports:null 整页白屏）。
 * 后端已在修，但前端在每个 API 摄入点把「应为数组」的字段统一
 * 归一化为 []，组件层 .length/.map/v-for 不再需要逐处防御。
 * 各子 API 模块（widget/service/todo/moviepilot）共用 asArray。 */
export function asArray<T>(v: T[] | null | undefined): T[] {
  return Array.isArray(v) ? v : []
}

function normCert(c: Cert): Cert {
  return { ...c, san: asArray(c?.san) }
}

function normRepo(r: GithubRepo): GithubRepo {
  return { ...r, releases: asArray(r?.releases) }
}

function normBookmarkTree(
  nodes: BookmarkPreview['tree'],
): BookmarkPreview['tree'] {
  return asArray(nodes).map((n) => ({
    ...n,
    children: normBookmarkTree(n?.children),
  }))
}

export const api = {
  // auth
  authStatus: () => request<AuthStatus>('/api/auth/status'),
  setup: (password: string) => post<{ ok: boolean }>('/api/auth/setup', { password }),
  login: (password: string) => post<{ ok: boolean }>('/api/auth/login', { password }),
  logout: () => post<{ ok: boolean }>('/api/auth/logout'),
  changePassword: (oldPassword: string, newPassword: string) =>
    post<{ ok: boolean }>('/api/auth/password', { oldPassword, newPassword }),

  network: () => request<NetworkInfo>('/api/network'),

  // groups / cards
  listGroups: () => request<Group[]>('/api/groups').then(asArray),
  createGroup: (input: {
    name: string
    icon: string
    iconStyle: Group['iconStyle']
    hideTitle: boolean
    displayMode: Group['displayMode']
  }) => post<Group>('/api/groups', input),
  updateGroup: (
    id: number,
    patch: {
      name?: string
      collapsed?: boolean
      icon?: string
      iconStyle?: Group['iconStyle']
      hideTitle?: boolean
      displayMode?: Group['displayMode']
    },
  ) => put<Group>(`/api/groups/${id}`, patch),
  deleteGroup: (id: number) => del<{ ok: boolean }>(`/api/groups/${id}`),
  reorderGroups: (ids: number[]) => post<{ ok: boolean }>('/api/groups/reorder', { ids }),

  listCards: () =>
    request<Card[]>('/api/cards').then((r) =>
      asArray(r).map((c) => ({
        ...c,
        otherUrls: asArray(c?.otherUrls),
        ipLabelIds: asArray(c?.ipLabelIds),
        labelUrls: asArray(c?.labelUrls),
      })),
    ),
  createCard: (input: CardInput) => post<Card>('/api/cards', input),
  updateCard: (id: number, input: CardInput) => put<Card>(`/api/cards/${id}`, input),
  deleteCard: (id: number) => del<{ ok: boolean }>(`/api/cards/${id}`),
  duplicateCard: (id: number) => post<Card>(`/api/cards/${id}/duplicate`),
  /** 最近常用统计（已排序）；记录点击 fire-and-forget，keepalive 保证
   *  「当前页打开」跳转时请求也能发出 */
  cardUsage: () => request<CardUsage[]>('/api/cards/usage').then(asArray),
  recordCardClick: (id: number) =>
    request<CardUsage>(`/api/cards/${id}/click`, { method: 'POST', keepalive: true }),
  resetCardUsage: () => del<{ ok: boolean }>('/api/cards/usage'),
  removeCardUsage: (id: number) => del<{ ok: boolean }>(`/api/cards/${id}/usage`),
  /** 非容器卡片健康状态批量结果（后端缓存约 60s） */
  cardsHealth: () =>
    request<{ enabled: boolean; items: CardHealth[] }>('/api/cards/health').then(
      (r) => ({ ...r, items: asArray(r?.items) }),
    ),
  /** 抓页面标题/描述，用于添加卡片自动填充 */
  siteMeta: (url: string) =>
    post<{ title: string; description: string; finalUrl: string; statusCode: number }>(
      '/api/site-meta',
      { url },
    ),
  listIpLabels: () => request<IpLabel[]>('/api/ip-labels').then(asArray),
  createIpLabel: (input: { name: string; host: string }) =>
    post<IpLabel>('/api/ip-labels', input),
  updateIpLabel: (id: number, input: { name: string; host: string }) =>
    put<IpLabel>(`/api/ip-labels/${id}`, input),
  deleteIpLabel: (id: number) => del<{ ok: boolean }>(`/api/ip-labels/${id}`),
  reorderIpLabels: (ids: number[]) =>
    post<IpLabel[]>('/api/ip-labels/reorder', { ids }).then(asArray),
  reorderCards: (groupId: number, ids: number[]) =>
    post<{ ok: boolean }>('/api/cards/reorder', { groupId, ids }),

  /** 本地上传卡片图标，返回可存进 icon 字段的地址 */
  uploadCardIcon: (file: File) => {
    const body = new FormData()
    body.append('file', file)
    return request<{ iconUrl: string }>('/api/card-icon/upload', {
      method: 'POST',
      body,
    })
  },
  /** 图库：已上传 / 已缓存的卡片图标列表 */
  listCardIcons: () =>
    request<{ icons: CardIcon[] }>('/api/card-icons').then((r) => ({
      ...r,
      icons: asArray(r?.icons),
    })),
  /** Iconify 在线图标搜索（后端代理 + 缓存，离线时报错） */
  iconifySearch: (q: string) =>
    request<{ icons: IconifyIcon[]; total: number }>(
      `/api/iconify/search?q=${encodeURIComponent(q)}`,
    ).then((r) => ({ ...r, icons: asArray(r?.icons) })),

  // Docker 一键建卡向导
  dockerWizard: () =>
    request<DockerWizardData>('/api/docker/wizard').then((r) => ({
      ...r,
      items: asArray(r?.items).map((i) => ({ ...i, ports: asArray(i?.ports) })),
    })),
  dockerWizardCreate: (input: DockerWizardCreateInput) =>
    post<DockerWizardCreateResult>('/api/docker/wizard/create', input).then(
      (r) => ({ ...r, created: asArray(r?.created), skipped: asArray(r?.skipped) }),
    ),
  /** 同名未绑定卡片预览（卡片名与容器名完全一致） */
  dockerAutobindPreview: () =>
    request<AutobindPreview>('/api/docker/autobind').then((r) => ({
      ...r,
      matches: asArray(r?.matches),
      skipped: asArray(r?.skipped),
    })),
  dockerAutobindApply: (cardIds?: number[]) =>
    post<{ bound: Card[]; count: number }>('/api/docker/autobind', { cardIds }).then(
      (r) => ({ ...r, bound: asArray(r?.bound) }),
    ),

  // 死链检测（手动检测不受全局健康开关影响）
  checkDeadLinks: (input: { cardIds?: number[]; kinds?: DeadLinkKind[] }) =>
    post<DeadLinkCheckResponse>('/api/cards/deadlinks/check', input).then(
      (r) => ({ ...r, results: asArray(r?.results) }),
    ),

  // 浏览器书签 HTML 导入（仅 session）
  previewBookmarks: (file: File) => {
    const body = new FormData()
    body.append('file', file)
    return request<BookmarkPreview>('/api/bookmarks/preview', {
      method: 'POST',
      body,
    }).then((r) => ({
      ...r,
      folders: asArray(r?.folders),
      tree: normBookmarkTree(r?.tree),
    }))
  },
  importBookmarks: (file: File, mode: 'compact' | 'card', dedupe: boolean) => {
    const body = new FormData()
    body.append('file', file)
    body.append('mode', mode)
    body.append('dedupe', dedupe ? 'true' : 'false')
    return request<BookmarkImportResult>('/api/bookmarks/import', { method: 'POST', body })
  },

  // settings / weather / alerts
  getSettings: () => request<Settings>('/api/settings'),
  putSettings: (input: SettingsInput) => put<Settings>('/api/settings', input),
  weather: () =>
    request<WeatherResponse>('/api/weather').then((r) =>
      r && 'daily' in r
        ? { ...r, daily: asArray(r.daily), hourly: asArray(r.hourly) }
        : r,
    ),
  /** 强制抓取站点 favicon 并缓存，返回可存进卡片 icon 字段的地址 */
  fetchSiteIcon: (url: string) =>
    post<{ iconUrl: string; sourceUrl: string; contentType: string; stale: boolean }>(
      '/api/site-icon/fetch',
      { url },
    ),
  alerts: () =>
    request<Alerts>('/api/alerts').then((r) => ({
      ...r,
      certExpiring: asArray(r?.certExpiring),
      githubNew: asArray(r?.githubNew),
      importantDates: asArray(r?.importantDates),
    })),

  // certs
  listCerts: () => request<Cert[]>('/api/certs').then((r) => asArray(r).map(normCert)),
  createCert: (domain: string, label: string, port?: number) =>
    post<Cert>('/api/certs', { domain, label, port }).then(normCert),
  deleteCert: (id: number) => del<{ ok: boolean }>(`/api/certs/${id}`),
  checkCert: (id: number) => post<Cert>(`/api/certs/${id}/check`).then(normCert),

  // github
  listRepos: () =>
    request<GithubRepo[]>('/api/github/repos').then((r) => asArray(r).map(normRepo)),
  createRepo: (fullName: string) =>
    post<GithubRepo>('/api/github/repos', { fullName }).then(normRepo),
  deleteRepo: (id: number) => del<{ ok: boolean }>(`/api/github/repos/${id}`),
  setRepoEnabled: (id: number, enabled: boolean) =>
    put<GithubRepo>(`/api/github/repos/${id}`, { enabled }).then(normRepo),
  updateRepoBinding: (id: number, containerName: string, versionOverride: string) =>
    put<GithubRepo>(`/api/github/repos/${id}`, { containerName, versionOverride }).then(
      normRepo,
    ),
  reorderRepos: (ids: number[]) => post<{ ok: boolean }>('/api/github/repos/reorder', { ids }),
  refreshGithub: () => post<{ ok: boolean; refreshed: boolean }>('/api/github/refresh'),
  seenGithub: () => post<{ ok: boolean }>('/api/github/seen'),
  trending: () => request<TrendingRepo[]>('/api/github/trending').then(asArray),

  // ports
  ports: () =>
    request<PortsData>('/api/ports').then((r) => ({
      ...r,
      containers: asArray(r?.containers).map((c) => ({
        ...c,
        ports: asArray(c?.ports),
      })),
      blocked: asArray(r?.blocked),
      manual: asArray(r?.manual),
      conflicts: asArray(r?.conflicts),
    })),
  createManualPort: (input: ManualPortInput) => post<ManualPort>('/api/ports/manual', input),
  updateManualPort: (id: number, input: ManualPortInput) =>
    put<ManualPort>(`/api/ports/manual/${id}`, input),
  deleteManualPort: (id: number) => del<{ ok: boolean }>(`/api/ports/manual/${id}`),
  blockPortContainer: (name: string) =>
    post<{ ok: boolean; blocked: string }>('/api/ports/block', { name }),
  unblockPortContainer: (name: string) =>
    del<{ ok: boolean; unblocked: string }>(`/api/ports/block/${encodeURIComponent(name)}`),
  blockPortContainers: (names: string[]) =>
    post<{ ok: boolean; blocked: string[]; count: number }>('/api/ports/block/batch', {
      names,
    }).then((r) => ({ ...r, blocked: asArray(r?.blocked) })),
  unblockPortContainers: (names: string[]) =>
    post<{ ok: boolean; unblocked: string[]; count: number }>('/api/ports/unblock/batch', {
      names,
    }).then((r) => ({ ...r, unblocked: asArray(r?.unblocked) })),

  // 数据备份（仅 session；导出不含密钥/Token/密码）
  exportBackup: async (): Promise<{ blob: Blob; filename: string }> => {
    const res = await fetch('/api/backup/export', { credentials: 'same-origin' })
    if (!res.ok) {
      if (res.status === 401) notifyUnauthorized()
      throw new ApiError(res.status, `导出失败（${res.status}）`)
    }
    const match = /filename="([^"]+)"/.exec(res.headers.get('Content-Disposition') ?? '')
    return { blob: await res.blob(), filename: match?.[1] ?? 'leopanel-backup.json' }
  },
  importBackup: (mode: 'merge' | 'replace', data: BackupFile) =>
    post<{ ok: boolean; groups: number; cards: number; widgets: number; skippedWidgets: number }>(
      '/api/backup/import',
      { mode, data },
    ),

  // API tokens（仅 session 可管理；明文只在创建时返回一次）
  listTokens: () => request<ApiToken[]>('/api/tokens').then(asArray),
  createToken: (name: string, scope: TokenScope, expiresIn: number) =>
    post<CreatedToken>('/api/tokens', { name, scope, expiresIn }),
  deleteToken: (id: number) => del<{ ok: boolean }>(`/api/tokens/${id}`),
}
