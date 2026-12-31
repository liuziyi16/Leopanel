<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../../api'
import { errorText, toast } from '../../composables/useToast'
import type { ManualPort, ManualPortInput, PortsData } from '../../types'
import ConfirmDialog from '../ConfirmDialog.vue'
import Modal from '../Modal.vue'

const data = ref<PortsData | null>(null)
const loading = ref(true)
/* A4：首载失败显示错误+重试（不再只剩工具栏空白）；刷新失败保留旧表 + stale 横幅 */
const loadError = ref('')
const search = ref('')
const sortAsc = ref(true)

const editor = ref<{ item: ManualPort | null } | null>(null)
const form = reactive<ManualPortInput>({ name: '', port: 0, proto: 'tcp', note: '' })
const formError = ref('')
const saving = ref(false)
const pendingDelete = ref<ManualPort | null>(null)
const deleting = ref(false)
const pendingBlock = ref<string | null>(null)
const blocking = ref(false)
const unblocking = ref<string | null>(null)
/* 多选批量屏蔽 / 恢复（按容器名） */
const selected = ref<Set<string>>(new Set())
const selectedBlocked = ref<Set<string>>(new Set())
const pendingBatchBlock = ref(false)
const batchBusy = ref(false)

/**
 * silent=true 时不切 loading（表格不卸载、页面高度不塌陷），
 * 并恢复滚动位置——屏蔽/恢复后不再跳回顶端。
 */
async function load(silent = false) {
  const scrollY = window.scrollY
  if (!silent) loading.value = true
  try {
    const raw = await api.ports()
    // 防御归一化：后端任何切片为 null（曾出现 host 容器空端口
    // 缓存命中返回 null）都不能让渲染抛错整页白屏。
    raw.containers = (raw.containers ?? []).map((c) => ({ ...c, ports: c.ports ?? [] }))
    raw.blocked = raw.blocked ?? []
    raw.manual = raw.manual ?? []
    raw.conflicts = raw.conflicts ?? []
    data.value = raw
    loadError.value = ''
    // 清掉已不存在的勾选
    const names = new Set(data.value.containers.map((c) => c.name))
    selected.value = new Set([...selected.value].filter((n) => names.has(n)))
    const blockedNames = new Set((data.value.blocked ?? []).map((b) => b.name))
    selectedBlocked.value = new Set(
      [...selectedBlocked.value].filter((n) => blockedNames.has(n)),
    )
  } catch (e) {
    loadError.value = errorText(e)
  } finally {
    loading.value = false
    if (silent) {
      await nextTick()
      window.scrollTo({ top: scrollY })
    }
  }
}
onMounted(load)

interface PortRow {
  key: string
  container: string
  image: string
  state: string
  hostPort: number | null
  hostIp: string
  containerPort: number | null
  proto: string
  hostNetwork: boolean
  /** host 网络端口来源：listen/declared/env，普通映射为空 */
  source: string
  conflict: boolean
}

const rows = computed<PortRow[]>(() => {
  if (!data.value) return []
  const conflicts = new Set(data.value.conflicts)
  const q = search.value.trim().toLowerCase()
  const out: PortRow[] = []
  for (const c of data.value.containers) {
    const isHost = c.networkMode === 'host'
    if (!c.ports.length) {
      out.push({
        key: `${c.name}-none`,
        container: c.name,
        image: c.image,
        state: c.state,
        hostPort: null,
        hostIp: '',
        containerPort: null,
        proto: '',
        hostNetwork: isHost,
        source: '',
        conflict: false,
      })
    } else {
      for (const p of c.ports) {
        out.push({
          // hostIp 必须进 key：同一端口常有 0.0.0.0 与 :: 两条映射，
          // 重复 key 会让 Vue 移除行时 patch 错位。
          key: `${c.name}-${p.hostIp}-${p.hostPort}-${p.containerPort}-${p.proto}`,
          container: c.name,
          image: c.image,
          state: c.state,
          hostPort: p.hostPort,
          hostIp: p.hostIp,
          containerPort: p.containerPort,
          proto: p.proto,
          hostNetwork: isHost,
          source: p.source ?? '',
          conflict: c.state === 'running' && conflicts.has(p.hostPort),
        })
      }
    }
  }
  const filtered = q
    ? out.filter(
        (r) =>
          r.container.toLowerCase().includes(q) ||
          r.image.toLowerCase().includes(q) ||
          String(r.hostPort ?? '').includes(q) ||
          String(r.containerPort ?? '').includes(q),
      )
    : out
  return filtered.sort((a, b) => {
    const av = a.hostPort ?? Number.MAX_SAFE_INTEGER
    const bv = b.hostPort ?? Number.MAX_SAFE_INTEGER
    return sortAsc.value ? av - bv : bv - av
  })
})

const manualRows = computed(() => {
  if (!data.value) return []
  const q = search.value.trim().toLowerCase()
  const conflicts = new Set(data.value.conflicts)
  return data.value.manual
    .filter(
      (m) =>
        !q ||
        m.name.toLowerCase().includes(q) ||
        String(m.port).includes(q) ||
        m.note.toLowerCase().includes(q),
    )
    .map((m) => ({ ...m, conflict: conflicts.has(m.port) }))
    .sort((a, b) => (sortAsc.value ? a.port - b.port : b.port - a.port))
})

const visibleContainers = computed(() => [...new Set(rows.value.map((r) => r.container))])
const allVisibleSelected = computed(
  () =>
    visibleContainers.value.length > 0 &&
    visibleContainers.value.every((n) => selected.value.has(n)),
)
const someVisibleSelected = computed(
  () =>
    visibleContainers.value.some((n) => selected.value.has(n)) &&
    !allVisibleSelected.value,
)
const selectAllRef = ref<HTMLInputElement | null>(null)
const selectAllBlockedRef = ref<HTMLInputElement | null>(null)
watch([allVisibleSelected, someVisibleSelected], async () => {
  await nextTick()
  if (selectAllRef.value) selectAllRef.value.indeterminate = someVisibleSelected.value
})
function toggleSelect(name: string) {
  const next = new Set(selected.value)
  if (next.has(name)) next.delete(name)
  else next.add(name)
  selected.value = next
}
function toggleSelectAll() {
  selected.value = allVisibleSelected.value
    ? new Set()
    : new Set(visibleContainers.value)
}
function toggleSelectBlocked(name: string) {
  const next = new Set(selectedBlocked.value)
  if (next.has(name)) next.delete(name)
  else next.add(name)
  selectedBlocked.value = next
}
const allBlockedSelected = computed(
  () =>
    !!data.value?.blocked?.length &&
    data.value.blocked.every((b) => selectedBlocked.value.has(b.name)),
)
const someBlockedSelected = computed(
  () =>
    !!data.value?.blocked?.some((b) => selectedBlocked.value.has(b.name)) &&
    !allBlockedSelected.value,
)
watch([allBlockedSelected, someBlockedSelected], async () => {
  await nextTick()
  if (selectAllBlockedRef.value)
    selectAllBlockedRef.value.indeterminate = someBlockedSelected.value
})
function toggleSelectAllBlocked() {
  selectedBlocked.value = allBlockedSelected.value
    ? new Set()
    : new Set((data.value?.blocked ?? []).map((b) => b.name))
}

function sourceChip(source: string): { text: string; cls: string } | null {
  if (source === 'listen') return { text: '实际监听', cls: 'green' }
  if (source === 'declared') return { text: '声明', cls: 'amber' }
  if (source === 'env') return { text: '推测', cls: '' }
  return null
}

function stateChip(state: string): string {
  const s = state.toLowerCase()
  if (s.includes('running') || s.startsWith('up')) return 'green'
  if (s.includes('exited') || s.includes('dead')) return 'red'
  return ''
}

function openEditor(item: ManualPort | null) {
  formError.value = ''
  if (item) Object.assign(form, { name: item.name, port: item.port, proto: item.proto, note: item.note })
  else Object.assign(form, { name: '', port: 0, proto: 'tcp', note: '' })
  editor.value = { item }
}

async function saveManual() {
  formError.value = ''
  if (!form.name.trim()) {
    formError.value = '请填写名称'
    return
  }
  if (!Number.isInteger(form.port) || form.port < 1 || form.port > 65535) {
    formError.value = '端口需为 1–65535 的整数'
    return
  }
  saving.value = true
  try {
    const input: ManualPortInput = {
      name: form.name.trim(),
      port: form.port,
      proto: form.proto,
      note: form.note.trim(),
    }
    if (editor.value?.item) await api.updateManualPort(editor.value.item.id, input)
    else await api.createManualPort(input)
    editor.value = null
    toast.success('已保存')
    await load(true)
  } catch (e) {
    formError.value = errorText(e)
  } finally {
    saving.value = false
  }
}

async function confirmBlock() {
  if (!pendingBlock.value) return
  blocking.value = true
  try {
    await api.blockPortContainer(pendingBlock.value)
    toast.success(`已屏蔽「${pendingBlock.value}」，可在下方「已屏蔽」恢复`)
    pendingBlock.value = null
    await load(true)
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    blocking.value = false
  }
}

async function unblock(name: string) {
  unblocking.value = name
  try {
    await api.unblockPortContainer(name)
    toast.success(`已恢复「${name}」`)
    await load(true)
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    unblocking.value = null
  }
}

async function confirmBatchBlock() {
  const names = [...selected.value]
  if (!names.length) return
  batchBusy.value = true
  try {
    const res = await api.blockPortContainers(names)
    toast.success(`已屏蔽 ${res.count} 个容器，可在下方「已屏蔽」恢复`)
    selected.value = new Set()
    pendingBatchBlock.value = false
    await load(true)
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    batchBusy.value = false
  }
}

async function batchUnblock() {
  const names = [...selectedBlocked.value]
  if (!names.length) return
  batchBusy.value = true
  try {
    const res = await api.unblockPortContainers(names)
    toast.success(`已恢复 ${res.count} 个容器`)
    selectedBlocked.value = new Set()
    await load(true)
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    batchBusy.value = false
  }
}

async function confirmDelete() {
  if (!pendingDelete.value) return
  deleting.value = true
  try {
    await api.deleteManualPort(pendingDelete.value.id)
    pendingDelete.value = null
    toast.success('已删除')
    await load(true)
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
      <input v-model="search" placeholder="搜索容器 / 镜像 / 端口" class="search-input" />
      <button class="btn" @click="load(true)">↻ 刷新</button>
    </div>

    <div v-if="loading" class="empty-state"><span class="spinner" /> 加载中…</div>
    <div v-else-if="loadError && !data" class="empty-state load-failed">
      端口清单加载失败：{{ loadError }}
      <div style="margin-top: 12px"><button class="btn" @click="load()">重试</button></div>
    </div>
    <template v-else-if="data">
      <p v-if="loadError" class="stale-banner">
        <span>刷新失败（{{ loadError }}），下方为上次数据，可能已过期。</span>
        <button class="btn btn-sm" @click="load(true)">重试</button>
      </p>
      <p v-if="!data.dockerAvailable" class="docker-warn">
        Docker 不可用，容器端口清单无法读取<span v-if="data.dockerError">（{{ data.dockerError }}）</span>。
        请确认已挂载 docker.sock；下方手动登记不受影响。
      </p>

      <template v-if="data.dockerAvailable">
        <div v-if="selected.size" class="batch-bar glass">
          <span>已选 {{ selected.size }} 个容器</span>
          <button class="btn btn-sm btn-danger" :disabled="batchBusy" @click="pendingBatchBlock = true">
            批量屏蔽
          </button>
          <button class="btn btn-sm btn-ghost" @click="selected = new Set()">清除选择</button>
        </div>
        <div class="table-wrap glass">
          <table class="data">
            <thead>
              <tr>
                <th class="check-col">
                  <input
                    ref="selectAllRef"
                    type="checkbox"
                    :checked="allVisibleSelected"
                    title="全选当前列表的容器"
                    @change="toggleSelectAll"
                  />
                </th>
                <th>容器</th>
                <th>镜像</th>
                <th>状态</th>
                <th class="sortable" @click="sortAsc = !sortAsc">
                  宿主机端口 {{ sortAsc ? '↑' : '↓' }}
                </th>
                <th>容器端口</th>
                <th>协议</th>
                <th class="actions-col">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in rows" :key="row.key" :class="{ conflict: row.conflict }">
                <td class="check-col">
                  <input
                    type="checkbox"
                    :checked="selected.has(row.container)"
                    :title="`选择 ${row.container}（批量屏蔽）`"
                    @change="toggleSelect(row.container)"
                  />
                </td>
                <td class="mono cell-name">
                  <button
                    type="button"
                    class="name-toggle"
                    :class="{ picked: selected.has(row.container) }"
                    :title="`点击${selected.has(row.container) ? '取消选择' : '选择'} ${row.container}（批量屏蔽）`"
                    @click="toggleSelect(row.container)"
                  >
                    {{ row.container }}
                  </button>
                </td>
                <td class="mono muted cell-image">{{ row.image }}</td>
                <td><span class="chip" :class="stateChip(row.state)">{{ row.state }}</span></td>
                <td class="mono" :class="{ 'port-conflict': row.conflict }">
                  <template v-if="row.hostPort !== null && row.hostPort > 0">
                    <span v-if="row.hostIp && row.hostIp !== '0.0.0.0'" class="faint">
                      {{ row.hostIp }}:
                    </span>{{ row.hostPort }}
                    <span v-if="row.conflict" class="chip red">冲突</span>
                  </template>
                  <span v-else class="faint">—</span>
                </td>
                <td class="mono">
                  <template v-if="row.hostNetwork">
                    <span class="chip amber">host 网络</span>
                    <span
                      v-if="sourceChip(row.source)"
                      class="chip"
                      :class="sourceChip(row.source)!.cls"
                      :title="
                        row.source === 'listen'
                          ? '容器内进程实际监听的端口'
                          : row.source === 'declared'
                            ? '镜像/容器声明的端口（未能探测实际监听）'
                            : '根据 PORT 类环境变量推测的端口'
                      "
                    >
                      {{ sourceChip(row.source)!.text }}
                    </span>
                    <span v-if="row.hostPort === null" class="faint small">未探测到端口</span>
                  </template>
                  <template v-else>{{ row.containerPort ?? '—' }}</template>
                </td>
                <td class="mono muted">{{ row.proto || '—' }}</td>
                <td class="actions-col">
                  <button
                    class="btn btn-ghost btn-sm"
                    :title="`屏蔽 ${row.container}（不再出现在端口清单）`"
                    @click="pendingBlock = row.container"
                  >
                    屏蔽
                  </button>
                </td>
              </tr>
              <tr v-if="!rows.length">
                <td colspan="8" class="empty-cell">没有匹配的容器端口</td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-if="data.conflicts.length" class="conflict-note">
          冲突端口（被多个容器/登记占用）：{{ data.conflicts.join('、') }}
        </p>
      </template>

      <section v-if="data.blocked?.length" class="manual">
        <div class="manual-head text-panel">
          <h2>已屏蔽</h2>
          <span class="faint small">这些容器不出现在端口清单，也不计入冲突；恢复后重新显示</span>
        </div>
        <!-- 已屏蔽批量恢复条：与上方批量屏蔽条同款吸顶，勾选滚动时
             恢复/清除始终可点（原按钮在区头，列表长时滚走） -->
        <div v-if="selectedBlocked.size" class="batch-bar glass">
          <span>已选 {{ selectedBlocked.size }} 个已屏蔽容器</span>
          <button class="btn btn-sm btn-primary" :disabled="batchBusy" @click="batchUnblock">
            <span v-if="batchBusy" class="spinner" />
            批量恢复
          </button>
          <button class="btn btn-sm btn-ghost" @click="selectedBlocked = new Set()">
            清除选择
          </button>
        </div>
        <div class="table-wrap glass">
          <table class="data">
            <thead>
              <tr>
                <th class="check-col">
                  <input
                    ref="selectAllBlockedRef"
                    type="checkbox"
                    :checked="allBlockedSelected"
                    title="全选已屏蔽容器"
                    @change="toggleSelectAllBlocked"
                  />
                </th>
                <th>容器</th>
                <th>镜像</th>
                <th>状态</th>
                <th>端口数</th>
                <th class="actions-col">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="b in data.blocked" :key="b.name" class="blocked-row">
                <td class="check-col">
                  <input
                    type="checkbox"
                    :checked="selectedBlocked.has(b.name)"
                    :title="`选择 ${b.name}（批量恢复）`"
                    @change="toggleSelectBlocked(b.name)"
                  />
                </td>
                <td class="mono cell-name">
                  <button
                    type="button"
                    class="name-toggle"
                    :class="{ picked: selectedBlocked.has(b.name) }"
                    :title="`点击${selectedBlocked.has(b.name) ? '取消选择' : '选择'} ${b.name}（批量恢复）`"
                    @click="toggleSelectBlocked(b.name)"
                  >
                    {{ b.name }}
                  </button>
                </td>
                <td class="mono muted cell-image">{{ b.exists ? b.image || '—' : '容器已不存在' }}</td>
                <td>
                  <span v-if="b.exists" class="chip" :class="stateChip(b.state || '')">
                    {{ b.state }}
                  </span>
                  <span v-else class="faint">—</span>
                </td>
                <td class="mono muted">{{ b.exists ? b.portCount : '—' }}</td>
                <td class="actions-col">
                  <button
                    class="btn btn-sm"
                    :disabled="unblocking === b.name"
                    @click="unblock(b.name)"
                  >
                    <span v-if="unblocking === b.name" class="spinner" />
                    恢复
                  </button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>

      <section class="manual">
        <div class="manual-head text-panel">
          <h2>手动登记</h2>
          <span class="faint small">非容器进程的端口，如 DSM 5000/5001</span>
          <span class="spacer" />
          <button class="btn btn-sm" @click="openEditor(null)">＋ 登记端口</button>
        </div>
        <div class="table-wrap glass">
          <table class="data">
            <thead>
              <tr>
                <th>名称</th>
                <th class="sortable" @click="sortAsc = !sortAsc">
                  端口 {{ sortAsc ? '↑' : '↓' }}
                </th>
                <th>协议</th>
                <th>备注</th>
                <th class="actions-col">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="m in manualRows" :key="m.id" :class="{ conflict: m.conflict }">
                <td class="cell-name">{{ m.name }}</td>
                <td class="mono" :class="{ 'port-conflict': m.conflict }">
                  {{ m.port }}
                  <span v-if="m.conflict" class="chip red">冲突</span>
                </td>
                <td class="mono muted">{{ m.proto }}</td>
                <td class="muted">{{ m.note || '—' }}</td>
                <td class="actions-col">
                  <button class="icon-btn" title="编辑" @click="openEditor(m)">✎</button>
                  <button class="icon-btn danger" title="删除" @click="pendingDelete = m">✕</button>
                </td>
              </tr>
              <tr v-if="!manualRows.length">
                <td colspan="5" class="empty-cell">还没有手动登记的端口</td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </template>

    <Modal
      v-if="editor"
      :title="editor.item ? '编辑登记' : '登记端口'"
      @close="editor = null"
    >
      <form @submit.prevent="saveManual">
        <div class="form-row">
          <label class="field">
            <span>名称</span>
            <input v-model="form.name" placeholder="如：DSM" autofocus />
          </label>
          <label class="field">
            <span>端口</span>
            <input v-model.number="form.port" type="number" min="1" max="65535" placeholder="5000" />
          </label>
        </div>
        <div class="form-row">
          <label class="field">
            <span>协议</span>
            <select v-model="form.proto">
              <option value="tcp">tcp</option>
              <option value="udp">udp</option>
            </select>
          </label>
          <label class="field">
            <span>备注</span>
            <input v-model="form.note" placeholder="可空" />
          </label>
        </div>
        <p v-if="formError" class="form-error">{{ formError }}</p>
        <div class="modal-foot plain">
          <button type="button" class="btn" @click="editor = null">取消</button>
          <button type="submit" class="btn btn-primary" :disabled="saving">
            <span v-if="saving" class="spinner" />
            保存
          </button>
        </div>
      </form>
    </Modal>

    <ConfirmDialog
      v-if="pendingBlock"
      title="屏蔽容器"
      :message="`确定把「${pendingBlock}」加入端口清单屏蔽名单？它将不再出现在端口清单中，端口也不计入冲突统计，可随时在「已屏蔽」区恢复。`"
      confirm-text="屏蔽"
      :busy="blocking"
      @confirm="confirmBlock"
      @cancel="pendingBlock = null"
    />

    <ConfirmDialog
      v-if="pendingBatchBlock"
      title="批量屏蔽容器"
      :message="`确定屏蔽选中的 ${selected.size} 个容器？它们将不再出现在端口清单中，端口也不计入冲突统计，可随时在「已屏蔽」区批量恢复。`"
      confirm-text="批量屏蔽"
      :busy="batchBusy"
      @confirm="confirmBatchBlock"
      @cancel="pendingBatchBlock = false"
    />

    <ConfirmDialog
      v-if="pendingDelete"
      title="删除登记"
      :message="`确定删除手动登记「${pendingDelete.name}（${pendingDelete.port}）」？`"
      :busy="deleting"
      @confirm="confirmDelete"
      @cancel="pendingDelete = null"
    />
  </div>
</template>

<style scoped>
.toolbar {
  display: flex;
  gap: 10px;
  margin-bottom: 16px;
}
.search-input {
  max-width: 360px;
  border-radius: 999px;
  background: var(--surface);
  backdrop-filter: blur(12px);
}
.docker-warn {
  background: rgba(217, 119, 6, 0.1);
  border: 1px solid rgba(217, 119, 6, 0.35);
  color: var(--amber);
  border-radius: var(--radius-sm);
  padding: 11px 15px;
  font-size: 13.5px;
  margin: 0 0 16px;
}
th.sortable {
  cursor: pointer;
  user-select: none;
}
th.sortable:hover {
  color: var(--text);
}
.cell-name {
  font-weight: 600;
}
/* 容器名可点复选：与勾选框同效，hover 下划线+变色提示可点，
   已选时 accent 色与勾选框同步 */
.name-toggle {
  border: none;
  background: transparent;
  padding: 2px 0;
  font: inherit;
  font-weight: 600;
  color: inherit;
  cursor: pointer;
  text-align: left;
}
.name-toggle:hover {
  color: var(--accent);
  text-decoration: underline;
  text-underline-offset: 3px;
}
.name-toggle.picked {
  color: var(--accent);
}
.cell-image {
  max-width: 280px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
tr.conflict td {
  background: rgba(220, 38, 38, 0.05);
}
.port-conflict {
  color: var(--red);
  font-weight: 700;
}
.empty-cell {
  text-align: center;
  color: var(--text-3);
  padding: 26px 14px !important;
}
.conflict-note {
  color: var(--red);
  font-size: 13px;
  margin: 10px 2px 0;
}
.manual {
  margin-top: 32px;
}
.manual-head {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 12px;
  flex-wrap: wrap;
}
.manual-head h2 {
  font-size: 16px;
  margin: 0;
}
.spacer {
  flex: 1;
}
.actions-col {
  text-align: right;
  white-space: nowrap;
}
.blocked-row td {
  opacity: 0.72;
}
.check-col {
  width: 36px;
  text-align: center;
}
.check-col input {
  width: auto;
  accent-color: var(--accent);
  cursor: pointer;
}
.batch-bar {
  /* 吸顶：贴在顶栏正下方（--topbar-height 由 TopBar 实测发布，
     桌面/手机/安全区自动跟随），滚动勾选时批量屏蔽/清除始终可点，
     不用滚回顶部。z-index 低于顶栏 60、高于表格内容。 */
  position: sticky;
  top: calc(var(--topbar-height, 57px) + 8px);
  z-index: 40;
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  padding: 9px 14px;
  margin-bottom: 10px;
  border-radius: var(--radius-sm);
  font-size: 13.5px;
  /* 吸顶时下方表格滚动穿过：实底 + 强阴影保证文字/按钮可读，
     不被透出内容干扰（.glass 的半透底在静止时好看、吸顶时发糊） */
  background: var(--surface-solid);
  border: 1px solid var(--border-strong);
  box-shadow: 0 10px 28px rgba(0, 0, 0, 0.22);
}
@media (max-width: 720px) {
  .batch-bar {
    top: calc(var(--topbar-height, 63px) + 6px);
    gap: 8px;
    padding: 8px 12px;
  }
  .batch-bar .btn {
    min-height: 40px;
  }
}
</style>
