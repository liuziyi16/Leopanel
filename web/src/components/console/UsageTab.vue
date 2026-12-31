<script setup lang="ts">
// 控制台「用量查询」：magpie 用量汇总（今日 / 7 日）+ 各订阅配额卡 + 配置表单。
// quotas 字段以 magpie 实测返回为准、并不固定，这里防御性解析常见字段名，
// 解析不到的原样 JSON 折叠展示，保证信息不丢。
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { ApiError } from '../../api'
import { errorText, toast } from '../../composables/useToast'
import {
  serviceApi,
  type MagpieConfig,
  type MagpieUsage,
  type MagpieUsageSummary,
} from '../../service-api'
import { formatDateTime } from '../../utils'
import {
  extractTokenTotals,
  formatTokensCn,
  MAGPIE_WINDOWS,
  type TokenTotals,
} from '../../magpie-tokens'
import EmbyHistory from '../EmbyHistory.vue'

const config = ref<MagpieConfig | null>(null)
const usage = ref<MagpieUsage | null>(null)
const loading = ref(true)
const refreshing = ref(false)
const loadError = ref('')
/* A4：magpie 配置加载失败单独报错，不让空表单冒充「未配置」 */
const configError = ref('')

const form = reactive({ url: '', key: '' })
const saving = ref(false)
let timer: number | undefined
let disposed = false
let usageInFlight = false
let configInFlight = false
function stopPolling() {
  disposed = true
  if (timer) window.clearInterval(timer)
  timer = undefined
}

async function loadConfig() {
  if (disposed || configInFlight) return
  configInFlight = true
  try {
    const c = await serviceApi.getMagpieConfig()
    if (disposed) return
    config.value = c
    form.url = c.url || ''
    form.key = ''
    configError.value = ''
  } catch (e) {
    if (disposed) return
    if (e instanceof ApiError && e.status === 401) stopPolling()
    else configError.value = errorText(e)
  } finally {
    configInFlight = false
  }
}

async function loadUsage() {
  if (disposed || usageInFlight) return
  usageInFlight = true
  try {
    const next = await serviceApi.magpieUsage()
    if (disposed) return
    usage.value = next
    loadError.value = ''
  } catch (e) {
    if (disposed) return
    if (e instanceof ApiError && e.status === 401) stopPolling()
    loadError.value = errorText(e) // 保留旧 usage 数据
  } finally {
    usageInFlight = false
  }
}

async function load() {
  loading.value = true
  await Promise.all([loadConfig(), loadUsage()])
  loading.value = false
}

async function refresh() {
  if (refreshing.value) return
  refreshing.value = true
  await loadUsage()
  refreshing.value = false
}

onMounted(() => {
  load()
  timer = window.setInterval(() => {
    if (!document.hidden) loadUsage()
  }, 60 * 1000)
})
onUnmounted(stopPolling)

async function saveConfig() {
  saving.value = true
  try {
    config.value = await serviceApi.putMagpieConfig(form.url.trim(), form.key.trim())
    form.key = ''
    toast.success('magpie 配置已保存')
    await loadUsage()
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

/* ---------- 用量汇总（today / 7d）防御性渲染 ---------- */

const SUMMARY_LABELS: Record<string, string> = {
  requests: '请求数',
  requestcount: '请求数',
  request_count: '请求数',
  sessions: '会话数',
  sessioncount: '会话数',
  session_count: '会话数',
  tokens: 'Token',
  totaltokens: '总 Token',
  total_tokens: '总 Token',
  inputtokens: '输入 Token',
  input_tokens: '输入 Token',
  prompttokens: '输入 Token',
  outputtokens: '输出 Token',
  output_tokens: '输出 Token',
  completiontokens: '输出 Token',
  cachedtokens: '缓存 Token',
  cachetokens: '缓存 Token',
  cost: '费用',
  costusd: '费用 (USD)',
  cost_usd: '费用 (USD)',
  totalcost: '总费用',
  amount: '金额',
  errors: '错误数',
  errorcount: '错误数',
}

interface SummaryStat {
  label: string
  value: string
}

function formatNumber(n: number): string {
  if (!Number.isFinite(n)) return String(n)
  if (Math.abs(n) >= 1000) return Math.round(n).toLocaleString('zh-CN')
  if (Number.isInteger(n)) return String(n)
  return n.toFixed(Math.abs(n) < 1 ? 4 : 2).replace(/\.?0+$/, '')
}

/**
 * 汇总格子：官方 Summary 形状（input/output/cache_read/…）只挑
 * 有意义的几项，避免 series/agents/models 数组条数与 token 明细
 * 重复刷屏；形状不符时回落到通用拍平，保证信息不丢。
 */
function summaryStats(summary: MagpieUsageSummary | null | undefined): SummaryStat[] {
  if (!summary || typeof summary !== 'object') return []
  const obj = summary as Record<string, unknown>
  if (typeof obj.input === 'number' && typeof obj.output === 'number') {
    const out: SummaryStat[] = []
    const num = (k: string) =>
      typeof obj[k] === 'number' ? (obj[k] as number) : null
    const calls = num('calls')
    if (calls !== null) out.push({ label: '请求数', value: formatNumber(calls) })
    const errors = num('errors')
    if (errors !== null) out.push({ label: '错误数', value: formatNumber(errors) })
    const reasoning = num('reasoning')
    if (reasoning) {
      out.push({ label: '推理 Token（含在输出内）', value: formatTokensCn(reasoning) })
    }
    const cost = num('cost')
    if (cost !== null) {
      out.push({ label: '估算费用 (USD)', value: formatNumber(cost) })
    }
    const unpriced = num('unpriced')
    if (unpriced) out.push({ label: '未计价调用', value: formatNumber(unpriced) })
    const sessions = num('sessionCount')
    if (sessions !== null) {
      out.push({ label: '会话数', value: formatNumber(sessions) })
    }
    return out
  }
  const out: SummaryStat[] = []
  const push = (key: string, value: unknown, prefix = '') => {
    const norm = key.toLowerCase()
    const label = prefix + (SUMMARY_LABELS[norm] ?? key)
    if (typeof value === 'number') {
      const isToken = norm.includes('token')
      out.push({ label, value: isToken ? formatTokensCn(value) : formatNumber(value) })
    } else if (typeof value === 'string' && value.trim()) {
      out.push({ label, value })
    } else if (typeof value === 'boolean') {
      out.push({ label, value: value ? '是' : '否' })
    } else if (Array.isArray(value)) {
      out.push({ label, value: `${value.length} 条` })
    }
  }
  for (const [key, value] of Object.entries(summary)) {
    if (value && typeof value === 'object' && !Array.isArray(value)) {
      for (const [k2, v2] of Object.entries(value as Record<string, unknown>)) {
        push(k2, v2, `${SUMMARY_LABELS[key.toLowerCase()] ?? key} · `)
      }
    } else {
      push(key, value)
    }
  }
  return out.slice(0, 12)
}

interface UsageWindow {
  key: string
  label: string
  tokens: TokenTotals | null
  stats: SummaryStat[]
}

const windows = computed<UsageWindow[]>(() =>
  MAGPIE_WINDOWS.map((w) => {
    const summary = usage.value?.usage?.[w.key]
    return {
      key: w.key,
      label: w.label,
      tokens: extractTokenTotals(summary),
      stats: summaryStats(summary),
    }
  }).filter((w) => w.tokens !== null || w.stats.length > 0),
)
const hasWindows = computed(() => windows.value.length > 0)

function tokenDetail(t: TokenTotals): string {
  // Σ = 输入 + 输出 + 缓存读 + 缓存写（四项互斥，input 不含缓存）
  return [
    `输入 ${formatTokensCn(t.input)}`,
    `输出 ${formatTokensCn(t.output)}`,
    `缓存读 ${formatTokensCn(t.cacheRead)}`,
    `缓存写 ${formatTokensCn(t.cacheWrite)}`,
  ].join(' · ')
}

/* ---------- 配额卡防御性解析 ---------- */

interface QuotaWindow {
  label: string
  pct: number | null
  text: string
}

interface QuotaView {
  title: string
  subtitle: string
  /** 已用百分比（能确定口径时）；确定不了为 null */
  usedPct: number | null
  /** 口径不明的百分比（原样展示，不标已用/剩余） */
  rawPct: number | null
  detailText: string
  resetText: string
  windows: QuotaWindow[]
  raw: string
  recognized: boolean
}

type Flat = Map<string, unknown>

/** 递归拍平（深度 ≤3），key 归一化为小写去下划线/连字符；同名取先到者 */
function flatten(obj: Record<string, unknown>, into: Flat, depth = 0) {
  for (const [key, value] of Object.entries(obj)) {
    const norm = key.toLowerCase().replace(/[_\-\s]/g, '')
    if (value && typeof value === 'object' && !Array.isArray(value)) {
      if (depth < 3) flatten(value as Record<string, unknown>, into, depth + 1)
    } else if (!into.has(norm)) {
      into.set(norm, value)
    }
  }
}

function pick(flat: Flat, names: string[]): unknown {
  for (const n of names) {
    if (flat.has(n)) return flat.get(n)
  }
  return undefined
}

function asNumber(v: unknown): number | null {
  if (typeof v === 'number' && Number.isFinite(v)) return v
  if (typeof v === 'string' && v.trim() && Number.isFinite(Number(v))) return Number(v)
  return null
}

function asText(v: unknown): string {
  if (typeof v === 'string') return v.trim()
  if (typeof v === 'number') return String(v)
  return ''
}

/** 百分比可能是 0–1 小数或 0–100，归一化到 0–100 */
function normPct(n: number): number {
  const pct = n > 0 && n <= 1 ? n * 100 : n
  return Math.min(100, Math.max(0, pct))
}

function formatReset(v: unknown): string {
  if (v === undefined || v === null || v === '') return ''
  const n = asNumber(v)
  if (n !== null && n > 1e9) {
    // epoch 秒或毫秒
    const ms = n > 1e12 ? n : n * 1000
    return formatDateTime(new Date(ms).toISOString())
  }
  const s = asText(v)
  if (!s) return ''
  const d = new Date(s)
  return Number.isNaN(d.getTime()) ? s : formatDateTime(d.toISOString())
}

function parseQuota(rawQuota: unknown, index: number): QuotaView {
  const raw = JSON.stringify(rawQuota, null, 2) ?? String(rawQuota)
  if (!rawQuota || typeof rawQuota !== 'object' || Array.isArray(rawQuota)) {
    return {
      title: `配额 ${index + 1}`,
      subtitle: '',
      usedPct: null,
      rawPct: null,
      detailText: asText(rawQuota),
      resetText: '',
      windows: [],
      raw,
      recognized: false,
    }
  }
  const obj = rawQuota as Record<string, unknown>
  const flat: Flat = new Map()
  flatten(obj, flat)

  const title =
    asText(pick(flat, ['name', 'label', 'plan', 'title', 'provider', 'account', 'email', 'id'])) ||
    `配额 ${index + 1}`
  const subtitleParts = [
    asText(pick(flat, ['provider', 'type', 'kind', 'status', 'state'])),
    asText(pick(flat, ['email', 'account'])),
  ].filter((s, i, arr) => s && s !== title && arr.indexOf(s) === i)
  const subtitle = subtitleParts.join(' · ')

  const used = asNumber(pick(flat, ['used', 'usage', 'consumed', 'usedamount', 'current']))
  const limit = asNumber(pick(flat, ['limit', 'total', 'quota', 'cap', 'max', 'allowance']))
  const remaining = asNumber(
    pick(flat, ['remaining', 'left', 'available', 'remain', 'balance', 'remainingamount']),
  )
  const usedPctField = asNumber(
    pick(flat, ['usedpercent', 'percentused', 'usagepercent', 'utilization', 'usedratio', 'ratio']),
  )
  const remainingPctField = asNumber(
    pick(flat, ['remainingpercent', 'percentremaining', 'leftpercent', 'remainingratio']),
  )
  const rawPctField = asNumber(pick(flat, ['percent', 'percentage', 'pct']))

  let usedPct: number | null = null
  if (used !== null && limit !== null && limit > 0) usedPct = normPct((used / limit) * 100)
  else if (remaining !== null && limit !== null && limit > 0)
    usedPct = normPct(((limit - remaining) / limit) * 100)
  else if (usedPctField !== null) usedPct = normPct(usedPctField)
  else if (remainingPctField !== null) usedPct = normPct(100 - normPct(remainingPctField))

  const details: string[] = []
  if (used !== null && limit !== null) details.push(`已用 ${formatNumber(used)} / ${formatNumber(limit)}`)
  else if (used !== null) details.push(`已用 ${formatNumber(used)}`)
  if (remaining !== null) details.push(`剩余 ${formatNumber(remaining)}`)
  else if (limit !== null && used === null) details.push(`额度 ${formatNumber(limit)}`)

  const resetText = formatReset(
    pick(flat, ['resetat', 'resetsat', 'reset', 'resettime', 'expiresat', 'expiry', 'renewat']),
  )

  // 嵌套窗口数组（如 5 小时 / 每周窗口）：逐项找百分比渲染小条
  const windows: QuotaWindow[] = []
  for (const value of Object.values(obj)) {
    if (!Array.isArray(value)) continue
    for (const item of value) {
      if (!item || typeof item !== 'object' || Array.isArray(item)) continue
      const f: Flat = new Map()
      flatten(item as Record<string, unknown>, f)
      const wUsed = asNumber(pick(f, ['used', 'usage', 'consumed', 'current']))
      const wLimit = asNumber(pick(f, ['limit', 'total', 'quota', 'cap', 'max']))
      const wPctField = asNumber(
        pick(f, ['usedpercent', 'percentused', 'usagepercent', 'percent', 'percentage', 'utilization']),
      )
      let pct: number | null = null
      if (wUsed !== null && wLimit !== null && wLimit > 0) pct = normPct((wUsed / wLimit) * 100)
      else if (wPctField !== null) pct = normPct(wPctField)
      if (pct === null) continue
      const label =
        asText(pick(f, ['name', 'label', 'window', 'period', 'title', 'type'])) || '窗口'
      const text =
        wUsed !== null && wLimit !== null
          ? `${formatNumber(wUsed)} / ${formatNumber(wLimit)}`
          : `${Math.round(pct)}%`
      windows.push({ label, pct, text })
    }
  }

  const recognized =
    usedPct !== null || rawPctField !== null || details.length > 0 || windows.length > 0
  return {
    title,
    subtitle,
    usedPct,
    rawPct: usedPct === null && rawPctField !== null ? normPct(rawPctField) : null,
    detailText: details.join(' · '),
    resetText,
    windows: windows.slice(0, 6),
    raw,
    recognized,
  }
}

const quotas = computed<QuotaView[]>(() =>
  (usage.value?.quotas ?? []).map((q, i) => parseQuota(q, i)),
)

/** 进度条颜色：已用越接近满越红；口径不明时用主题色 */
function barColor(pct: number | null, knownUsed: boolean): string {
  if (pct === null || !knownUsed) return 'var(--accent)'
  if (pct >= 90) return 'var(--red)'
  if (pct >= 70) return 'var(--amber)'
  return 'var(--green)'
}
</script>

<template>
  <div>
    <div class="usage-head text-panel">
      <p class="faint small" style="margin: 0">
        <template v-if="usage?.fetchedAt">
          magpie 用量 · 更新于 {{ formatDateTime(usage.fetchedAt) }}
        </template>
        <template v-else>magpie 用量与订阅配额</template>
      </p>
      <button class="btn btn-sm" :disabled="refreshing || loading" @click="refresh">
        <span v-if="refreshing" class="spinner" />
        刷新
      </button>
    </div>

    <div v-if="loading" class="empty-state"><span class="spinner" /> 加载中…</div>

    <template v-else>
      <p v-if="loadError" class="stale-banner">
        <span>用量加载失败：{{ loadError }}{{ usage ? '，下方为上次数据，可能已过期' : '' }}。</span>
        <button class="btn btn-sm" :disabled="refreshing" @click="refresh">重试</button>
      </p>
      <p v-else-if="usage && !usage.ok" class="error-box">
        magpie 返回异常{{ usage.error ? `：${usage.error}` : '' }}。请检查下方地址与 Gateway Key
        配置（跨容器访问需要完整权限或只读 Key）。
      </p>

      <!-- 用量汇总：每个时间窗总计 token（中文计量）+ 明细 -->
      <div v-if="hasWindows" class="summary-grid">
        <section v-for="w in windows" :key="w.key" class="glass panel">
          <h2>{{ w.label }}用量</h2>
          <div v-if="w.tokens" class="token-total">
            <span
              class="token-total-value"
              :data-float-tip="`共 ${w.tokens.total.toLocaleString('zh-CN')} token`"
            >
              {{ formatTokensCn(w.tokens.total) }}
            </span>
            <span class="token-total-label">Σ 总计 token（含缓存）</span>
            <span v-if="tokenDetail(w.tokens)" class="token-total-detail muted small">
              {{ tokenDetail(w.tokens) }}
            </span>
          </div>
          <div v-if="w.stats.length" class="stats">
            <div v-for="(s, i) in w.stats" :key="i" class="stat">
              <span class="stat-value" :data-float-tip="s.value">{{ s.value }}</span>
              <span class="stat-label" :data-float-tip="s.label">{{ s.label }}</span>
            </div>
          </div>
        </section>
      </div>

      <!-- 配额卡 -->
      <template v-if="quotas.length">
        <h2 class="section-title">订阅配额</h2>
        <div class="quota-grid">
          <article v-for="(q, i) in quotas" :key="i" class="glass quota-card">
            <div class="quota-head">
              <div class="quota-title">
                <span class="quota-name" :data-float-tip="q.title">{{ q.title }}</span>
                <span v-if="q.subtitle" class="faint small">{{ q.subtitle }}</span>
              </div>
              <span
                v-if="q.usedPct !== null"
                class="quota-pct"
                :style="{ color: barColor(q.usedPct, true) }"
              >
                已用 {{ Math.round(q.usedPct) }}%
              </span>
              <span v-else-if="q.rawPct !== null" class="quota-pct">
                {{ Math.round(q.rawPct) }}%
              </span>
            </div>

            <div v-if="q.usedPct !== null || q.rawPct !== null" class="progress quota-bar">
              <div
                :style="{
                  width: `${q.usedPct ?? q.rawPct ?? 0}%`,
                  background: barColor(q.usedPct ?? q.rawPct, q.usedPct !== null),
                }"
              />
            </div>

            <div v-if="q.windows.length" class="windows">
              <div v-for="(w, wi) in q.windows" :key="wi" class="window-row">
                <span class="window-label">{{ w.label }}</span>
                <span class="progress window-bar">
                  <span
                    class="window-fill"
                    :style="{ width: `${w.pct ?? 0}%`, background: barColor(w.pct, true) }"
                  />
                </span>
                <span class="window-text muted">{{ w.text }}</span>
              </div>
            </div>

            <p v-if="q.detailText || q.resetText" class="quota-meta muted small">
              <span v-if="q.detailText">{{ q.detailText }}</span>
              <span v-if="q.resetText"> · 重置 {{ q.resetText }}</span>
            </p>
            <p v-if="!q.recognized" class="faint small" style="margin: 8px 0 0">
              未识别到常见配额字段，原始数据见下方。
            </p>

            <details class="raw-json">
              <summary>原始数据</summary>
              <pre class="mono">{{ q.raw }}</pre>
            </details>
          </article>
        </div>
      </template>
      <p
        v-else-if="usage?.ok && !hasWindows"
        class="faint small"
        style="margin: 0 0 18px"
      >
        magpie 已连通，但暂时没有用量/配额数据返回。
      </p>

      <!-- 配置 -->
      <section class="glass panel config-panel">
        <h2>magpie 配置</h2>
        <p v-if="configError" class="stale-banner">
          <span>配置加载失败（{{ configError }}），下方表单可能不是当前保存值，请重试后再修改。</span>
          <button class="btn btn-sm" type="button" @click="loadConfig">重试</button>
        </p>
        <form @submit.prevent="saveConfig">
          <label class="field">
            <span>magpie 地址</span>
            <input
              v-model="form.url"
              class="mono"
              placeholder="如 http://192.168.1.10:3425"
              autocomplete="off"
            />
            <div class="field-hint">yetone/magpie 网关地址（默认端口 3425），后端代发请求拉用量。</div>
          </label>
          <label class="field">
            <span>Gateway Key</span>
            <input
              v-model="form.key"
              type="password"
              autocomplete="off"
              :placeholder="config?.hasKey ? '已设置，留空沿用' : '跨容器访问必填，本机访问可空'"
            />
            <div class="field-hint">加密存库、不回显；受限 Key 会被 magpie 拒绝，请用完整权限或只读 Key。</div>
          </label>
          <div class="save-row">
            <button type="submit" class="btn btn-primary" :disabled="saving">
              <span v-if="saving" class="spinner" />
              保存并刷新
            </button>
          </div>
        </form>
      </section>

      <EmbyHistory />
    </template>
  </div>
</template>

<style scoped>
.usage-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  margin-bottom: 16px;
}
.usage-head .btn {
  min-height: 36px;
}
.error-box {
  color: var(--red);
  font-size: 13.5px;
  background: rgba(220, 38, 38, 0.08);
  border: 1px solid rgba(220, 38, 38, 0.25);
  border-radius: var(--radius-sm);
  padding: 11px 14px;
  margin: 0 0 18px;
  word-break: break-all;
}
.summary-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(300px, 1fr));
  gap: 14px;
  margin-bottom: 22px;
}
.panel {
  padding: 18px 20px;
}
.panel h2 {
  margin: 0 0 14px;
  font-size: 15.5px;
  font-weight: 650;
}
.token-total {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 6px 10px;
  margin-bottom: 14px;
}
.token-total-value {
  font-size: 30px;
  font-weight: 750;
  line-height: 1.1;
  font-variant-numeric: tabular-nums;
}
.token-total-label {
  font-size: 13px;
  color: var(--text-2);
}
.token-total-detail {
  flex-basis: 100%;
}
.stats {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(104px, 1fr));
  gap: 14px 10px;
}
.stat {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.stat-value {
  font-size: 19px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.stat-label {
  font-size: 12px;
  color: var(--text-3);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.section-title {
  margin: 0 0 14px;
  font-size: 16px;
  font-weight: 650;
}
.quota-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
  gap: 14px;
  margin-bottom: 22px;
}
.quota-card {
  padding: 16px 18px;
}
.quota-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}
.quota-title {
  min-width: 0;
  display: flex;
  flex-direction: column;
  line-height: 1.35;
}
.quota-name {
  font-weight: 650;
  font-size: 15px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.quota-pct {
  flex: none;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}
.quota-bar {
  margin-top: 12px;
  height: 8px;
}
.windows {
  margin-top: 12px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.window-row {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 12.5px;
}
.window-label {
  flex: none;
  color: var(--text-2);
  max-width: 110px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.window-bar {
  flex: 1;
  display: block;
}
.window-fill {
  display: block;
  height: 100%;
  border-radius: 999px;
  transition: width 0.4s ease;
}
.window-text {
  flex: none;
  font-variant-numeric: tabular-nums;
}
.quota-meta {
  margin: 10px 0 0;
}
.raw-json {
  margin-top: 12px;
  font-size: 12.5px;
}
.raw-json summary {
  cursor: pointer;
  color: var(--text-3);
  min-height: 28px;
  display: flex;
  align-items: center;
}
.raw-json pre {
  margin: 8px 0 0;
  padding: 10px 12px;
  background: var(--chip-bg);
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  overflow-x: auto;
  max-height: 260px;
  overflow-y: auto;
  font-size: 12px;
  line-height: 1.5;
}
.config-panel {
  max-width: 680px;
}
.save-row {
  display: flex;
  justify-content: flex-end;
}
.save-row .btn {
  min-height: 40px;
}
@media (max-width: 720px) {
  .summary-grid,
  .quota-grid {
    grid-template-columns: 1fr;
  }
  .panel,
  .quota-card {
    padding: 16px;
  }
  .usage-head .btn,
  .save-row .btn {
    min-height: 44px;
  }
  .raw-json summary {
    min-height: 40px;
  }
  input {
    font-size: 16px;
    min-height: 44px;
  }
}
</style>
