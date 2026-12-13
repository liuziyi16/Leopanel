<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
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
  { value: 'lan', label: '内网地址' },
  { value: 'wan', label: '外网地址' },
  { value: 'custom', label: '自定义地址' },
]
const selectedKinds = ref<DeadLinkKind[]>(['lan', 'wan', 'custom'])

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

function mergeResults(incoming: DeadLinkResult[]) {
  const map = new Map(results.value.map((r) => [`${r.cardId}:${r.kind}`, r]))
  for (const r of incoming) map.set(`${r.cardId}:${r.kind}`, r)
  results.value = [...map.values()]
}

async function checkAll() {
  if (checking.value) return
  if (!selectedKinds.value.length) {
    toast.info('至少勾选一种地址类型')
    return
  }
  await loadCards()
  if (loadError.value) return
  checking.value = true
  hasRun.value = true
  results.value = []
  progressDone.value = 0
  progressTotal.value = cards.value.length
  const kinds = kindsPayload()
  try {
    for (let i = 0; i < cards.value.length; i += BATCH_SIZE) {
      const batch = cards.value.slice(i, i + BATCH_SIZE)
      const res = await api.checkDeadLinks({
        cardIds: batch.map((c) => c.id),
        ...(kinds ? { kinds } : {}),
      })
      healthCheckEnabled.value = res.healthCheckEnabled
      lastCheckedAt.value = res.checkedAt
      mergeResults(res.results ?? [])
      progressDone.value += batch.length
    }
    const dead = results.value.filter((r) => r.status !== 'ok').length
    toast.success(
      dead ? `检测完成：${dead} 个地址异常` : '检测完成：全部地址正常',
    )
  } catch (e) {
    toast.error(`检测失败：${errorText(e)}`)
  } finally {
    checking.value = false
  }
}

async function recheckRow(row: DeadLinkResult) {
  const key = `${row.cardId}:${row.kind}`
  if (recheckingKey.value) return
  recheckingKey.value = key
  try {
    const res = await api.checkDeadLinks({
      cardIds: [row.cardId],
      kinds: [row.kind as DeadLinkKind],
    })
    healthCheckEnabled.value = res.healthCheckEnabled
    if (res.results?.length) mergeResults(res.results)
    else results.value = results.value.filter((r) => `${r.cardId}:${r.kind}` !== key)
  } catch (e) {
    toast.error(`复检失败：${errorText(e)}`)
  } finally {
    recheckingKey.value = ''
  }
}

const summary = computed(() => ({
  total: results.value.length,
  ok: results.value.filter((r) => r.status === 'ok').length,
  down: results.value.filter((r) => r.status === 'down').length,
  invalid: results.value.filter((r) => r.status === 'invalid').length,
}))

const visibleResults = computed(() => {
  const list =
    filter.value === 'dead'
      ? results.value.filter((r) => r.status !== 'ok')
      : [...results.value]
  const rank = (r: DeadLinkResult) => (r.status === 'ok' ? 1 : 0)
  return list.sort(
    (a, b) =>
      rank(a) - rank(b) ||
      a.cardName.localeCompare(b.cardName, 'zh-CN') ||
      String(a.kind).localeCompare(String(b.kind)),
  )
})

function kindLabel(kind: string): string {
  return kindOptions.find((k) => k.value === kind)?.label ?? kind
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

async function saveCard(input: CardInput, id: number | null) {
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
    <div class="toolbar">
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
        {{ hasRun ? '重新检测全部' : '检测全部卡片' }}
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
    <div v-else-if="loadError" class="empty-state">
      加载失败：{{ loadError }}
      <div style="margin-top: 12px"><button class="btn" @click="loadCards">重试</button></div>
    </div>
    <div v-else-if="!cards.length" class="empty-state">
      还没有卡片，先去首页添加，再回来检测。
    </div>
    <div v-else-if="!hasRun" class="empty-state">
      点「检测全部卡片」逐个探测每张卡片的内网 / 外网 / 自定义地址，
      找出打不开的死链。共 {{ cards.length }} 张卡片，检测可能需要一些时间。
    </div>

    <template v-else>
      <div class="summary-row">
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
      </div>

      <div v-if="!checking && !results.length" class="empty-state">
        没有可检测的地址（卡片可能都没填地址，或所选类型下无地址）。
      </div>
      <div v-else-if="!visibleResults.length" class="empty-state">
        🎉 没有死链，全部地址正常。
      </div>
      <div v-else class="table-wrap glass">
        <table class="data">
          <thead>
            <tr>
              <th>卡片</th>
              <th>类型</th>
              <th>地址</th>
              <th>状态</th>
              <th>HTTP</th>
              <th>响应</th>
              <th>检测时间</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in visibleResults" :key="`${row.cardId}:${row.kind}`">
              <td>
                <div class="card-name">{{ row.cardName }}</div>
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
              <td class="nowrap">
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
}
.filter-seg {
  margin-left: auto;
}
.card-name {
  font-weight: 600;
  white-space: nowrap;
}
.nowrap {
  white-space: nowrap;
}
.url-cell {
  max-width: 320px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12.5px;
  color: var(--text-2);
}
.error-text {
  max-width: 220px;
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
}
</style>
