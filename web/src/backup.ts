/**
 * 备份扩围前端配合：预览/结果按文件（或后端返回）实际字段动态计数。
 * 已知分类给中文名，未知数组字段原样显示字段名（后端新增分类时
 * 前端不用改也能计数）；缺字段不显示该行，兼容 v1 备份。
 * 纯函数，可被 node 测试直接 import。
 */

export interface BackupCategoryCount {
  key: string
  label: string
  count: number
}

const CATEGORY_LABELS: Record<string, string> = {
  groups: '分组',
  cards: '卡片',
  widgets: '小组件',
  todoLists: '待办清单',
  todos: '待办',
  integrations: '服务集成',
  certs: '证书监控',
  githubRepos: 'GitHub 监控',
  notifications: '通知',
  notificationMutes: '通知免打扰',
  ipLabels: 'IP 标签',
  importantDates: '重要日期',
  manualPorts: '手动端口',
  blockedContainers: '已屏蔽容器',
}

/** 预览顺序：已知分类按此序，未知数组字段跟在后面 */
const CATEGORY_ORDER = Object.keys(CATEGORY_LABELS)

/** 非分类顶层字段（不计数） */
const NON_CATEGORY_KEYS = new Set(['app', 'version', 'exportedAt', 'settings', 'needsRefill'])

/** 从备份文件对象动态计数：值为数组的顶层字段即一个分类 */
export function backupPreviewCounts(data: Record<string, unknown>): BackupCategoryCount[] {
  const out: BackupCategoryCount[] = []
  const seen = new Set<string>()
  for (const key of CATEGORY_ORDER) {
    const v = data[key]
    if (Array.isArray(v)) {
      out.push({ key, label: CATEGORY_LABELS[key], count: v.length })
      seen.add(key)
    }
  }
  for (const [key, v] of Object.entries(data)) {
    if (seen.has(key) || NON_CATEGORY_KEYS.has(key)) continue
    if (Array.isArray(v)) out.push({ key, label: key, count: v.length })
  }
  return out
}

/** 从导入结果动态计数：值为数字的已知分类字段（skippedWidgets 单独提示） */
export function backupResultCounts(
  result: Record<string, unknown>,
): BackupCategoryCount[] {
  const out: BackupCategoryCount[] = []
  for (const key of CATEGORY_ORDER) {
    const v = result[key]
    if (typeof v === 'number') {
      out.push({ key, label: CATEGORY_LABELS[key], count: v })
    }
  }
  return out
}

/** needsRefill 归一化为名称清单（字符串或 {name/label/type/key} 对象） */
export function normalizeNeedsRefill(raw: unknown): string[] {
  if (!Array.isArray(raw)) return []
  const out: string[] = []
  for (const item of raw) {
    if (typeof item === 'string') {
      if (item.trim()) out.push(item.trim())
    } else if (item && typeof item === 'object') {
      const o = item as Record<string, unknown>
      const name = o.message ?? o.name ?? o.label ?? o.type ?? o.key ?? o.kind
      if (typeof name === 'string' && name.trim()) out.push(name.trim())
    }
  }
  return out
}
