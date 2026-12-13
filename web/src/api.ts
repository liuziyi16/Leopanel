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
  AuthStatus,
  CreatedToken,
  Card,
  CardHealth,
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

export async function request<T>(path: string, init?: RequestInit): Promise<T> {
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
      notifyUnauthorized()
    }
    const msg =
      data && typeof data === 'object' && 'error' in data
        ? String((data as { error: unknown }).error)
        : `请求失败（${res.status}）`
    throw new ApiError(res.status, msg)
  }
  return data as T
}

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
  listGroups: () => request<Group[]>('/api/groups'),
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

  listCards: () => request<Card[]>('/api/cards'),
  createCard: (input: CardInput) => post<Card>('/api/cards', input),
  updateCard: (id: number, input: CardInput) => put<Card>(`/api/cards/${id}`, input),
  deleteCard: (id: number) => del<{ ok: boolean }>(`/api/cards/${id}`),
  duplicateCard: (id: number) => post<Card>(`/api/cards/${id}/duplicate`),
  /** 非容器卡片健康状态批量结果（后端缓存约 60s） */
  cardsHealth: () =>
    request<{ enabled: boolean; items: CardHealth[] }>('/api/cards/health'),
  /** 抓页面标题/描述，用于添加卡片自动填充 */
  siteMeta: (url: string) =>
    post<{ title: string; description: string; finalUrl: string; statusCode: number }>(
      '/api/site-meta',
      { url },
    ),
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
  listCardIcons: () => request<{ icons: CardIcon[] }>('/api/card-icons'),
  /** Iconify 在线图标搜索（后端代理 + 缓存，离线时报错） */
  iconifySearch: (q: string) =>
    request<{ icons: IconifyIcon[]; total: number }>(
      `/api/iconify/search?q=${encodeURIComponent(q)}`,
    ),

  // Docker 一键建卡向导
  dockerWizard: () => request<DockerWizardData>('/api/docker/wizard'),
  dockerWizardCreate: (input: DockerWizardCreateInput) =>
    post<DockerWizardCreateResult>('/api/docker/wizard/create', input),
  /** 同名未绑定卡片预览（卡片名与容器名完全一致） */
  dockerAutobindPreview: () => request<AutobindPreview>('/api/docker/autobind'),
  dockerAutobindApply: (cardIds?: number[]) =>
    post<{ bound: Card[]; count: number }>('/api/docker/autobind', { cardIds }),

  // 死链检测（手动检测不受全局健康开关影响）
  checkDeadLinks: (input: { cardIds?: number[]; kinds?: DeadLinkKind[] }) =>
    post<DeadLinkCheckResponse>('/api/cards/deadlinks/check', input),

  // 浏览器书签 HTML 导入（仅 session）
  previewBookmarks: (file: File) => {
    const body = new FormData()
    body.append('file', file)
    return request<BookmarkPreview>('/api/bookmarks/preview', { method: 'POST', body })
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
  weather: () => request<WeatherResponse>('/api/weather'),
  /** 强制抓取站点 favicon 并缓存，返回可存进卡片 icon 字段的地址 */
  fetchSiteIcon: (url: string) =>
    post<{ iconUrl: string; sourceUrl: string; contentType: string; stale: boolean }>(
      '/api/site-icon/fetch',
      { url },
    ),
  alerts: () => request<Alerts>('/api/alerts'),

  // certs
  listCerts: () => request<Cert[]>('/api/certs'),
  createCert: (domain: string, label: string, port?: number) =>
    post<Cert>('/api/certs', { domain, label, port }),
  deleteCert: (id: number) => del<{ ok: boolean }>(`/api/certs/${id}`),
  checkCert: (id: number) => post<Cert>(`/api/certs/${id}/check`),

  // github
  listRepos: () => request<GithubRepo[]>('/api/github/repos'),
  createRepo: (fullName: string) => post<GithubRepo>('/api/github/repos', { fullName }),
  deleteRepo: (id: number) => del<{ ok: boolean }>(`/api/github/repos/${id}`),
  setRepoEnabled: (id: number, enabled: boolean) =>
    put<GithubRepo>(`/api/github/repos/${id}`, { enabled }),
  refreshGithub: () => post<{ ok: boolean }>('/api/github/refresh'),
  seenGithub: () => post<{ ok: boolean }>('/api/github/seen'),
  trending: () => request<TrendingRepo[]>('/api/github/trending'),

  // ports
  ports: () => request<PortsData>('/api/ports'),
  createManualPort: (input: ManualPortInput) => post<ManualPort>('/api/ports/manual', input),
  updateManualPort: (id: number, input: ManualPortInput) =>
    put<ManualPort>(`/api/ports/manual/${id}`, input),
  deleteManualPort: (id: number) => del<{ ok: boolean }>(`/api/ports/manual/${id}`),
  blockPortContainer: (name: string) =>
    post<{ ok: boolean; blocked: string }>('/api/ports/block', { name }),
  unblockPortContainer: (name: string) =>
    del<{ ok: boolean; unblocked: string }>(`/api/ports/block/${encodeURIComponent(name)}`),
  blockPortContainers: (names: string[]) =>
    post<{ ok: boolean; blocked: string[]; count: number }>('/api/ports/block/batch', { names }),
  unblockPortContainers: (names: string[]) =>
    post<{ ok: boolean; unblocked: string[]; count: number }>('/api/ports/unblock/batch', {
      names,
    }),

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
  listTokens: () => request<ApiToken[]>('/api/tokens'),
  createToken: (name: string, scope: TokenScope, expiresIn: number) =>
    post<CreatedToken>('/api/tokens', { name, scope, expiresIn }),
  deleteToken: (id: number) => del<{ ok: boolean }>(`/api/tokens/${id}`),
}
