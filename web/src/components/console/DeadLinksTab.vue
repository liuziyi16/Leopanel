<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api } from '../../api'
import { errorText, toast } from '../../composables/useToast'
import type {
  Card,
  CardInput,
  DeadLinkKind,
  DeadLinkResult,
  Group,
} from '../../types'
import { formatDateTime } from '../../utils'
import CardEditor from '../CardEditor.vue'
import ConfirmDialog from '../ConfirmDialog.vue'

/**
 * 死链检测：手动批量探测全部卡片地址（按 6 张卡/批请求，带进度条）。
 * 手动检测不受全局健康状态点开关影响；结果可筛选、单条复检、直接编辑/删除卡片。
 */
const BATCH_SIZE = 6

const cards = ref<Card[]>([])
const groups = ref<Group[]>([])
const loadingCards = ref(true)
const loadError = ref('')

const kindOptions: { value: DeadLinkKind; label: string }[] = [
  { value: 'lan', label: '局域网地址' },
  { value: 'other', label: '其他地址（全部）' },
]
const selectedKinds = ref<DeadLinkKind[]>(['lan', 'other'])
/** 分组过滤：null = 全部组；否则只检测/只看这些组 */
const selectedGroupIds = ref<Set<number> | null>(null)
const groupCardCounts = computed(() => {
  const map = new Map<number, number>()
  for (const c of cards.value) map.set(c.groupId, (map.get(c.groupId) ?? 0) + 1)
  return map
})
const targetCards = computed(() =>
  selectedGroupIds.value === null
    ? cards.value
    : cards.value.filter((c) => selectedGroupIds.value!.has(c.groupId)),
)
function isGroupSelected(id: number): boolean {
  return selectedGroupIds.value === null || selectedGroupIds.value.has(id)
}
function toggleGroup(id: number) {
  // 从「全部」第一次点选某组 = 只选该组；再点其他组追加；全选齐 = 回到全部
  const next =
    selectedGroupIds.value === null
      ? new Set([id])
      : new Set(selectedGroupIds.value)
  if (selectedGroupIds.value !== null) {
    if (next.has(id)) next.delete(id)
    else next.add(id)
  }
  selectedGroupIds.value =
    next.size === 0 || next.size === groups.value.length ? null : next
}

const checking = ref(false)
const progressDone = ref(0)
const progressTotal = ref(0)
const results = ref<DeadLinkResult[]>([])
const hasRun = ref(false)
const lastCheckedAt = ref('')
const healthCheckEnabled = ref<boolean | null>(null)
const filter = ref<'all' | 'dead'>('all')
const recheckingKey = ref('')

async function loadCards() {
  loadingCards.value = true
  loadError.value = ''
  try {
    const [g, c] = await Promise.all([api.listGroups(), api.listCards()])
    groups.value = [...g].sort((a, b) => a.sort - b.sort)
    cards.value = c
  } catch (e) {
    loadError.value = errorText(e)
  } finally {
    loadingCards.value = false
  }
}
onMounted(loadCards)

function toggleKind(kind: DeadLinkKind) {
  const idx = selectedKinds.value.indexOf(kind)
  if (idx >= 0) selectedKinds.value.splice(idx, 1)
  else selectedKinds.value.push(kind)
}

/** 全选时不传 kinds（后端默认全查），子集时才传 */
function kindsPayload(): DeadLinkKind[] | undefined {
  return selectedKinds.value.length === kindOptions.length
    ? undefined
    : [...selectedKinds.value]
}

let disposed = false
let checkSeq = 0
onUnmounted(() => {
  disposed = true
  checkSeq++ // 取消在途检测的后续批次/合并/提示
})

/** 检测开始时各卡地址快照：合并时过滤已删/已改地址的卡片结果 */
let urlSnapshot = new Map<number, Record<string, string>>()
function snapshotUrls() {
  urlSnapshot = new Map(
    cards.value.map((c) => {
      const rec: Record<string, string> = { lan: c.lanUrl ?? '' }
      const others = c.otherUrls?.length ? c.otherUrls : [c.wanUrl, c.customUrl].filter(Boolean)
      others.forEach((u, i) => (rec[i === 0 ? 'other' : `other${i + 1}`] = u))
      ;(c.labelUrls ?? []).forEach((u, i) => (rec[`label${i + 1}`] = u))
      return [c.id, rec] as [number, Record<string, string>]
    }),
  )
}
function mergeResults(incoming: DeadLinkResult[]) {
  const map = new Map(results.value.map((r) => [`${r.cardId}:${r.kind}`, r]))
  for (const r of incoming) {
    const card = cards.value.find((c) => c.id === r.cardId)
    if (!card) continue // 已删除
    const snap = urlSnapshot.get(r.cardId)?.[r.kind]
    const others = card.otherUrls?.length
      ? card.otherUrls
      : [card.wanUrl, card.customUrl].filter(Boolean)
    const current =
      r.kind === 'lan'
        ? card.lanUrl
        : String(r.kind).startsWith('label')
          ? (card.labelUrls ?? [])[Number(String(r.kind).slice(5)) - 1] ?? ''
          : others[r.kind === 'other' ? 0 : Number(String(r.kind).slice(5)) - 1] ?? ''
    if (snap !== undefined && (current ?? '') !== snap) continue // 已编辑地址，旧结果作废
    map.set(`${r.cardId}:${r.kind}`, r)
  }
  results.value = [...map.values()]
}

async function checkAll() {
  if (checking.value || recheckingKey.value) return // 与单条复检互斥
  if (!selectedKinds.value.length) {
    toast.info('至少勾选一种地址类型')
    return
  }
  checking.value = true // 入口即置位，loadCards 期间防重入
  const seq = ++checkSeq
  try {
  await loadCards()
  if (disposed || seq !== checkSeq) return
  if (loadError.value) return
  const targets = targetCards.value
  if (!targets.length) {
    toast.info('所选分组里没有卡片')
    return
  }
  snapshotUrls()
  hasRun.value = true
  results.value = []
  progressDone.value = 0
  progressTotal.value = targets.length
  const kinds = kindsPayload()
    for (let i = 0; i < targets.length; i += BATCH_SIZE) {
      if (disposed || seq !== checkSeq) return
      const batch = targets.slice(i, i + BATCH_SIZE)
      const res = await api.checkDeadLinks({
        cardIds: batch.map((c) => c.id),
        ...(kinds ? { kinds } : {}),
      })
      if (disposed || seq !== checkSeq) return
      healthCheckEnabled.value = res.healthCheckEnabled
      lastCheckedAt.value = res.checkedAt
      mergeResults(res.results ?? [])
      progressDone.value += batch.length
    }
    if (disposed || seq !== checkSeq) return
    const dead = results.value.filter((r) => r.status !== 'ok').length
    toast.success(
      dead ? `检测完成：${dead} 个地址异常` : '检测完成：全部地址正常',
    )
  } catch (e) {
    if (!disposed && seq === checkSeq) toast.error(`检测失败：${errorText(e)}`)
  } finally {
    if (seq === checkSeq) checking.value = false
  }
}

async function recheckRow(row: DeadLinkResult) {
  const key = `${row.cardId}:${row.kind}`
  if (recheckingKey.value || checking.value) return // 与全量检测互斥
  recheckingKey.value = key
  const seq = checkSeq
  snapshotUrls()
  try {
    const res = await api.checkDeadLinks({
      cardIds: [row.cardId],
      kinds: [row.kind === 'lan' ? 'lan' : 'other'],
    })
    if (disposed || seq !== checkSeq) return
    healthCheckEnabled.value = res.healthCheckEnabled
    if (res.results?.length) mergeResults(res.results)
    else results.value = results.value.filter((r) => `${r.cardId}:${r.kind}` !== key)
  } catch (e) {
    if (!disposed) toast.error(`复检失败：${errorText(e)}`)
  } finally {
    recheckingKey.value = ''
  }
}

/** 结果先按分组过滤（检测后切换分组即时生效），汇总与列表同口径 */
const groupResults = computed(() =>
  selectedGroupIds.value === null
    ? results.value
    : results.value.filter((r) => selectedGroupIds.value!.has(r.groupId)),
)
const summary = computed(() => ({
  total: groupResults.value.length,
  ok: groupResults.value.filter((r) => r.status === 'ok').length,
  down: groupResults.value.filter((r) => r.status === 'down').length,
  invalid: groupResults.value.filter((r) => r.status === 'invalid').length,
}))

const visibleResults = computed(() => {
  const list =
    filter.value === 'dead'
      ? groupResults.value.filter((r) => r.status !== 'ok')
      : [...groupResults.value]
  const rank = (r: DeadLinkResult) => (r.status === 'ok' ? 1 : 0)
  return list.sort(
    (a, b) =>
      rank(a) - rank(b) ||
      a.cardName.localeCompare(b.cardName, 'zh-CN') ||
      String(a.kind).localeCompare(String(b.kind)),
  )
})

function kindLabel(kind: string): string {
  if (kind === 'lan') return '局域网地址'
  if (kind === 'other') return '其他地址'
  const m = /^other(\d+)$/.exec(kind)
  return m ? `其他地址 ${m[1]}` : kind
}
function statusLabel(row: DeadLinkResult): string {
  if (row.status === 'ok') return '正常'
  if (row.status === 'invalid') return '地址无效'
  return '无法访问'
}
function groupName(groupId: number): string {
  return groups.value.find((g) => g.id === groupId)?.name ?? ''
}

/* ---------- 编辑 / 删除卡片（复用 CardEditor） ---------- */
const editingCard = ref<Card | null>(null)
const pendingDelete = ref<Card | null>(null)
const deleting = ref(false)

function openEditor(row: DeadLinkResult) {
  const card = cards.value.find((c) => c.id === row.cardId)
  if (!card) {
    toast.info('这张卡片已不存在，刷新后再试')
    return
  }
  editingCard.value = card
}

const savingCard = ref(false)
async function saveCard(input: CardInput, id: number | null) {
  if (savingCard.value) return
  savingCard.value = true
  try {
    if (id === null) {
      const created = await api.createCard(input)
      cards.value.push(created)
    } else {
      const updated = await api.updateCard(id, input)
      const idx = cards.value.findIndex((c) => c.id === id)
      if (idx >= 0) cards.value[idx] = updated
      // 地址可能已改，旧检测结果作废，提示复检
      results.value = results.value.filter((r) => r.cardId !== id)
    }
    editingCard.value = null
    toast.success('已保存，可重新检测确认')
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    savingCard.value = false
  }
}

async function confirmDelete() {
  const target = pendingDelete.value
  if (!target) return
  deleting.value = true
  try {
    await api.deleteCard(target.id)
    cards.value = cards.value.filter((c) => c.id !== target.id)
    results.value = results.value.filter((r) => r.cardId !== target.id)
    pendingDelete.value = null
    toast.success('已删除')
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    deleting.value = false
  }
}
</script>

<template>
  <div>
    <div class="toolbar text-panel">
      <div class="kind-checks">
        <label v-for="k in kindOptions" :key="k.value" class="kind-check">
          <input
            type="checkbox"
            :checked="selectedKinds.includes(k.value)"
            @change="toggleKind(k.value)"
          />
          {{ k.label }}
        </label>
      </div>
      <button class="btn btn-primary" :disabled="checking || loadingCards" @click="checkAll">
        <span v-if="checking" class="spinner" />
        {{ hasRun ? '重新检测' : '开始检测' }}（{{ targetCards.length }} 张）
      </button>
    </div>

    <div v-if="groups.length > 1" class="group-filter text-panel">
      <span class="faint small">检测分组：</span>
      <button
        class="chip chip-btn"
        :class="{ active: selectedGroupIds === null }"
        @click="selectedGroupIds = null"
      >
        全部分组
      </button>
      <button
        v-for="g in groups"
        :key="g.id"
        class="chip chip-btn"
        :class="{ active: selectedGroupIds !== null && isGroupSelected(g.id) }"
        :title="`只检测「${g.name}」（可多选，再点一次取消）`"
        @click="toggleGroup(g.id)"
      >
        {{ g.name }} · {{ groupCardCounts.get(g.id) ?? 0 }}
      </button>
    </div>

    <p v-if="healthCheckEnabled === false" class="note-box">
      全局「卡片健康状态点」当前已关闭，首页不会显示状态点；这里的手动检测不受影响，照常运行。
    </p>

    <div v-if="checking || (hasRun && progressTotal)" class="progress-wrap">
      <div class="progress">
        <div
          :style="{
            width: `${progressTotal ? Math.round((progressDone / progressTotal) * 100) : 0}%`,
            background: 'var(--accent)',
          }"
        />
      </div>
      <span class="muted small">
        {{ checking ? '检测中' : '已检测' }} {{ progressDone }}/{{ progressTotal }} 张卡片
        <template v-if="lastCheckedAt && !checking">
          · {{ formatDateTime(lastCheckedAt) }}
        </template>
      </span>
    </div>

    <div v-if="loadingCards" class="empty-state"><span class="spinner" /> 加载中…</div>
    <div v-else-if="loadError" class="empty-state load-failed">
      加载失败：{{ loadError }}
      <div style="margin-top: 12px"><button class="btn" @click="loadCards">重试</button></div>
    </div>
    <div v-else-if="!cards.length" class="empty-state">
      还没有卡片，先去首页添加，再回来检测。
    </div>
    <div v-else-if="!hasRun" class="empty-state">
      点「开始检测」逐个探测所选分组卡片的局域网 / 其他地址，
      找出打不开的死链。当前选中 {{ targetCards.length }} 张卡片，检测可能需要一些时间。
    </div>

    <template v-else>
      <!-- 汇总/筛选吸顶：结果表很长时切换全部/仅死链、重新检测
           不用滚回顶部（上方类型/分组选择是检测前设置，不吸顶，
           避免两层吸顶条叠压） -->
      <div class="summary-row sticky-bar">
        <span class="chip">共 {{ summary.total }} 个地址</span>
        <span class="chip green">正常 {{ summary.ok }}</span>
        <span v-if="summary.down" class="chip red">无法访问 {{ summary.down }}</span>
        <span v-if="summary.invalid" class="chip amber">地址无效 {{ summary.invalid }}</span>
        <div class="segmented filter-seg">
          <button :class="{ active: filter === 'all' }" @click="filter = 'all'">全部</button>
          <button :class="{ active: filter === 'dead' }" @click="filter = 'dead'">
            仅死链
          </button>
        </div>
        <button
          class="btn btn-sm btn-primary"
          :disabled="checking || loadingCards"
          @click="checkAll"
        >
          <span v-if="checking" class="spinner" />
          重新检测
        </button>
      </div>

      <div v-if="!checking && !groupResults.length" class="empty-state">
        没有可检测的地址（卡片可能都没填地址，或所选类型下无地址）。
      </div>
      <div v-else-if="!visibleResults.length" class="empty-state">
        🎉 没有死链，全部地址正常。
      </div>
      <div v-else class="table-wrap glass deadlinks-wrap">
        <table class="data deadlinks-table">
          <colgroup>
            <col class="col-card" />
            <col class="col-kind" />
            <col class="col-url" />
            <col class="col-status" />
            <col class="col-http" />
            <col class="col-ms" />
            <col class="col-time" />
            <col class="col-actions" />
          </colgroup>
          <thead>
            <tr>
              <th>卡片</th>
              <th>类型</th>
              <th>地址</th>
              <th>状态</th>
              <th>HTTP</th>
              <th>响应</th>
              <th>检测时间</th>
              <th class="actions-head">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in visibleResults" :key="`${row.cardId}:${row.kind}`">
              <td class="card-cell">
                <div class="card-name" :title="row.cardName">{{ row.cardName }}</div>
                <div v-if="groupName(row.groupId)" class="faint small">
                  {{ groupName(row.groupId) }}
                </div>
              </td>
              <td class="nowrap">{{ kindLabel(row.kind) }}</td>
              <td class="url-cell mono" :title="row.error || row.url">{{ row.url }}</td>
              <td class="nowrap">
                <span
                  class="chip"
                  :class="row.status === 'ok' ? 'green' : row.status === 'invalid' ? 'amber' : 'red'"
                  :title="row.error || ''"
                >
                  {{ statusLabel(row) }}
                </span>
                <div v-if="row.error && row.status !== 'ok'" class="error-text" :title="row.error">
                  {{ row.error }}
                </div>
              </td>
              <td class="nowrap">{{ row.statusCode || '—' }}</td>
              <td class="nowrap">{{ row.responseMs ? `${row.responseMs} ms` : '—' }}</td>
              <td class="nowrap faint small">{{ formatDateTime(row.checkedAt) }}</td>
              <td class="nowrap actions-cell">
                <div class="row-actions">
                  <button
                    class="btn btn-ghost btn-sm"
                    :disabled="!!recheckingKey || checking"
                    @click="recheckRow(row)"
                  >
                    <span v-if="recheckingKey === `${row.cardId}:${row.kind}`" class="spinner" />
                    复检
                  </button>
                  <button class="btn btn-ghost btn-sm" @click="openEditor(row)">编辑</button>
                  <button
                    class="btn btn-ghost btn-sm danger-text"
                    @click="
                      pendingDelete = cards.find((c) => c.id === row.cardId) ?? null
                    "
                  >
                    删除
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>

    <CardEditor
      v-if="editingCard"
      :card="editingCard"
      :groups="groups"
      :default-group-id="editingCard.groupId"
      :saving="savingCard"
      @save="saveCard"
      @close="editingCard = null"
      @remove="
        editingCard = null;
        pendingDelete = $event
      "
    />
    <ConfirmDialog
      v-if="pendingDelete"
      title="删除卡片"
      :message="`确定删除卡片「${pendingDelete.name}」？`"
      :busy="deleting"
      @confirm="confirmDelete"
      @cancel="pendingDelete = null"
    />
  </div>
</template>

<style scoped>
.toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  flex-wrap: wrap;
  margin-bottom: 14px;
}
.kind-checks {
  display: flex;
  gap: 16px;
  flex-wrap: wrap;
}
.kind-check {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 14px;
  cursor: pointer;
}
.kind-check input {
  width: auto;
  accent-color: var(--accent);
}
.note-box {
  margin: 0 0 14px;
  padding: 10px 14px;
  border-radius: var(--radius-sm);
  background: rgba(217, 119, 6, 0.1);
  color: var(--text-2);
  font-size: 13.5px;
}
.progress-wrap {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 16px;
}
.progress-wrap .progress {
  flex: 1;
}
.summary-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  margin-bottom: 14px;
  padding: 8px 12px;
}
.filter-seg {
  margin-left: auto;
}
.group-filter {
  display: flex;
  align-items: center;
  gap: 7px;
  flex-wrap: wrap;
  margin-bottom: 14px;
}
.chip-btn {
  cursor: pointer;
  border: 1px solid var(--border);
  font: inherit;
}
.chip-btn.active {
  background: var(--accent);
  border-color: var(--accent);
  color: #fff;
}
/* 固定列宽：长 URL/错误文本只省略号截断，绝不把操作列挤出可视区 */
.deadlinks-table {
  table-layout: fixed;
  min-width: 920px;
}
.deadlinks-table .col-card { width: 15%; }
.deadlinks-table .col-kind { width: 9%; }
.deadlinks-table .col-url { width: 24%; }
.deadlinks-table .col-status { width: 17%; }
.deadlinks-table .col-http { width: 7%; }
.deadlinks-table .col-ms { width: 9%; }
.deadlinks-table .col-time { width: 13%; }
.deadlinks-table .col-actions { width: 176px; }
.deadlinks-table td {
  overflow: hidden;
}
/* 操作列吸右：窄屏横向滚动时复检/编辑/删除始终可见 */
.deadlinks-table .actions-head,
.deadlinks-table .actions-cell {
  position: sticky;
  right: 0;
  background: var(--surface-solid);
  box-shadow: -8px 0 12px -8px rgba(0, 0, 0, 0.25);
  z-index: 1;
}
.card-cell .faint {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.card-name {
  font-weight: 600;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.nowrap {
  white-space: nowrap;
}
.url-cell {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12.5px;
  color: var(--text-2);
}
.error-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12px;
  color: var(--red);
  margin-top: 2px;
}
.row-actions {
  display: flex;
  gap: 2px;
  flex-wrap: nowrap;
  justify-content: flex-end;
}
.danger-text {
  color: var(--red);
}
@media (max-width: 720px) {
  .toolbar .btn {
    flex: 1;
    min-height: 44px;
  }
  .filter-seg {
    margin-left: 0;
  }
  /* 吸顶汇总条手机端：chips 与筛选/重新检测两行内排完，
     按钮触控高 >=40px */
  .summary-row {
    padding: 7px 10px;
    gap: 6px;
  }
  .summary-row .btn {
    min-height: 40px;
    margin-left: auto;
  }
  .filter-seg button {
    min-height: 40px;
  }
}
</style>
