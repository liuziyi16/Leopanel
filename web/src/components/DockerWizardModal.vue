<script setup lang="ts">
import { computed, onMounted, ref, watchEffect } from 'vue'
import { api } from '../api'
import { errorText, toast } from '../composables/useToast'
import type {
  CardSize,
  DockerWizardCreateResult,
  DockerWizardItem,
  Group,
  IpLabel,
} from '../types'
import { addressKindLabel, deriveTailscaleUrl, nameHue, selectAllState } from '../utils'
import Modal from './Modal.vue'
import PanelIcon from './PanelIcon.vue'

/**
 * Docker 一键建卡向导：列出容器（已绑定的禁用展示），多选未绑定容器，
 * 可改名/改内网地址、按主机重生成端口地址，选目标分组与卡片尺寸后批量建卡。
 */
const props = defineProps<{ groups: Group[] }>()
const emit = defineEmits<{ close: []; created: [] }>()

interface Row {
  item: DockerWizardItem
  selected: boolean
  name: string
  lanUrl: string
}

const loading = ref(true)
const loadError = ref('')
const available = ref(true)
const unavailableReason = ref('')
const host = ref('')
const rows = ref<Row[]>([])
const creating = ref(false)
const result = ref<DockerWizardCreateResult | null>(null)

/** 目标分组：'new' = 新建（用 newGroupName），否则为分组 id 字符串 */
const targetGroup = ref<string>('new')
const newGroupName = ref('Docker 服务')
const size = ref<CardSize>('1x2')
const sizes: { value: CardSize; label: string }[] = [
  { value: '1x1', label: '小 1×1' },
  { value: '1x2', label: '标准 1×2' },
  { value: '2x2', label: '大 2×2' },
]

const unboundRows = computed(() =>
  rows.value.filter((r) => !r.item.boundCardId && !r.item.nameMatchCardId),
)
const selectedRows = computed(() => unboundRows.value.filter((r) => r.selected))
const allSelected = computed(
  () => unboundRows.value.length > 0 && selectedRows.value.length === unboundRows.value.length,
)
/** 全选框三态：默认只勾运行中容器时是部分选中，必须显示半选而非空框 */
const checkAllState = computed(() =>
  selectAllState(selectedRows.value.length, unboundRows.value.length),
)
const checkAllEl = ref<HTMLInputElement | null>(null)
watchEffect(() => {
  if (checkAllEl.value) checkAllEl.value.indeterminate = checkAllState.value === 'some'
})
/** 本批建卡是否开启健康状态点（绑定容器的卡显示容器状态点，解绑后按此开关探测） */
const healthCheck = ref(true)
/** 本批建卡勾选的 IP 标签（端口取各容器自动映射端口） */
const ipLabels = ref<IpLabel[]>([])
const selectedLabelIds = ref<number[]>([])
function toggleWizardLabel(id: number) {
  const i = selectedLabelIds.value.indexOf(id)
  if (i >= 0) selectedLabelIds.value.splice(i, 1)
  else selectedLabelIds.value.push(id)
}

async function load() {
  api.listIpLabels().then((l) => (ipLabels.value = l)).catch(() => {})
  loading.value = true
  loadError.value = ''
  result.value = null
  try {
    const data = await api.dockerWizard()
    available.value = data.available
    unavailableReason.value = data.error ?? ''
    host.value = data.host ?? ''
    rows.value = (data.items ?? []).map((item) => ({
      item,
      selected: false,
      name: item.suggestedName || item.name,
      lanUrl: item.lanUrl || item.webUrl || '',
    }))
    // 默认选中未绑定且运行中的容器，省一步勾选
    for (const row of rows.value) {
      if (!row.item.boundCardId && !row.item.nameMatchCardId && row.item.state === 'running') row.selected = true
    }
    targetGroup.value = props.groups.length ? String(props.groups[0].id) : 'new'
  } catch (e) {
    loadError.value = errorText(e)
  } finally {
    loading.value = false
  }
}
onMounted(load)

function toggleSelectAll() {
  const next = !allSelected.value
  for (const row of unboundRows.value) row.selected = next
}

/** 用当前主机 + 首个映射端口重生成内网地址（保留原地址的路径部分） */
function regenerateUrls() {
  const h = host.value.trim()
  if (!h) {
    toast.info('先填写主机地址（如 NAS 的局域网 IP）')
    return
  }
  let changed = 0
  for (const row of unboundRows.value) {
    const port = row.item.ports?.find((p) => p.hostPort > 0)
    if (!port) continue
    let path = ''
    try {
      const u = new URL(row.lanUrl || row.item.webUrl || '')
      if (u.pathname && u.pathname !== '/') path = u.pathname
    } catch {
      // 原地址不是完整 URL，不带路径
    }
    row.lanUrl = `http://${h}:${port.hostPort}${path}`
    changed++
  }
  toast.success(changed ? `已按主机 ${h} 重新生成 ${changed} 个地址` : '没有带端口映射的容器可生成地址')
}

function stateLabel(item: DockerWizardItem): string {
  switch (item.state) {
    case 'running':
      return '运行中'
    case 'paused':
      return '已暂停'
    case 'restarting':
      return '重启中'
    case 'created':
      return '未启动'
    default:
      return item.state || '已停止'
  }
}
function portsText(item: DockerWizardItem): string {
  if (!item.ports?.length) return '无端口映射'
  return item.ports
    .map((p) => `${p.hostPort}→${p.containerPort}/${p.proto || 'tcp'}`)
    .join(' · ')
}
function iconOf(item: DockerWizardItem): { icon: string; style: DockerWizardItem['suggestedIconStyle'] } {
  return {
    icon: item.suggestedIcon || item.icon || '',
    style: item.suggestedIconStyle || '',
  }
}
function tileStyle(name: string) {
  return {
    background: `linear-gradient(135deg, hsl(${nameHue(name)} 62% 52%), hsl(${(nameHue(name) + 36) % 360} 62% 42%))`,
  }
}

const canCreate = computed(
  () =>
    !creating.value &&
    selectedRows.value.length > 0 &&
    (targetGroup.value !== 'new' || newGroupName.value.trim().length > 0),
)

async function create() {
  if (!canCreate.value) return
  creating.value = true
  try {
    result.value = await api.dockerWizardCreate({
      groupId: targetGroup.value === 'new' ? 0 : Number(targetGroup.value),
      newGroupName: targetGroup.value === 'new' ? newGroupName.value.trim() : '',
      size: size.value,
      items: selectedRows.value.map((row) => ({
        containerName: row.item.name,
        name: row.name.trim() || row.item.name,
        icon: iconOf(row.item).icon,
        iconStyle: iconOf(row.item).style,
        // 勾了 IP 标签就只用标签生成地址（不写静态局域网 IP，避免
        // 标签改 IP 后旧地址抢先命中）；端口取容器自动映射端口，
        // 无映射时从手写地址解析。
        lanUrl: selectedLabelIds.value.length ? '' : row.lanUrl.trim(),
        wanUrl: row.item.wanUrl ?? '',
        customUrl: row.item.customUrl ?? '',
        otherUrls: [
          row.item.wanUrl,
          row.item.customUrl,
          selectedLabelIds.value.length
            ? ''
            : deriveTailscaleUrl(row.lanUrl.trim(), location.hostname),
        ].filter(Boolean) as string[],
        healthCheckOff: !healthCheck.value,
        note: '',
        ipLabelIds: [...selectedLabelIds.value],
        labelPort:
          row.item.ports?.find((p) => p.hostPort > 0)?.hostPort ??
          Number(row.lanUrl.match(/:(\d{2,5})(\/|$)/)?.[1] ?? 0),
        labelScheme: '',
      })),
    })
    emit('created')
  } catch (e) {
    toast.error(`建卡失败：${errorText(e)}`)
  } finally {
    creating.value = false
  }
}

</script>

<template>
  <Modal title="Docker 一键建卡" wide @close="emit('close')">
    <div v-if="loading" class="empty-state"><span class="spinner" /> 正在读取容器列表…</div>

    <div v-else-if="loadError" class="empty-state">
      读取失败：{{ loadError }}
      <div style="margin-top: 12px"><button class="btn" @click="load">重试</button></div>
    </div>

    <div v-else-if="!available" class="empty-state">
      <p style="margin: 0 0 6px">还读不到 Docker 容器</p>
      <p class="small" style="margin: 0">
        {{ unavailableReason || '后端未挂载 docker.sock，或 Docker 不可用。' }}
        <br />
        给 Leopanel 容器挂载 <span class="mono">/var/run/docker.sock</span>（只读即可）后重试；
        也可以先手动添加卡片，在编辑器里绑定容器名。
      </p>
      <div style="margin-top: 14px"><button class="btn" @click="load">重新检测</button></div>
    </div>

    <!-- 建卡结果汇总 -->
    <template v-else-if="result">
      <p style="margin: 0 0 10px">
        已创建 <strong>{{ result.created.length }}</strong> 张卡片
        <template v-if="result.group">到分组「{{ result.group.name }}」</template>
        <template v-if="result.skipped.length">
          ，跳过 {{ result.skipped.length }} 个
        </template>
        。
      </p>
      <div v-if="result.created.length" class="result-list">
        <span v-for="c in result.created" :key="c.id" class="chip green">{{ c.name }}</span>
      </div>
      <ul v-if="result.skipped.length" class="skipped-list small muted">
        <li v-for="s in result.skipped" :key="s.containerName">
          {{ s.containerName }}：{{ s.reason }}
        </li>
      </ul>
      <div class="modal-foot plain">
        <button class="btn" @click="load">继续添加</button>
        <button class="btn btn-primary" @click="emit('close')">完成</button>
      </div>
    </template>

    <template v-else>
      <div class="wizard-toolbar">
        <label class="check-all">
          <input
            ref="checkAllEl"
            type="checkbox"
            :checked="allSelected"
            :disabled="!unboundRows.length"
            @change="toggleSelectAll"
          />
          全选未绑定（{{ selectedRows.length }}/{{ unboundRows.length }}）
        </label>
        <div class="host-box">
          <input
            v-model="host"
            class="mono"
            placeholder="主机地址，如 192.168.1.10"
            aria-label="主机地址"
          />
          <button class="btn btn-sm" title="按此主机 + 映射端口重新生成内网地址" @click="regenerateUrls">
            重新生成地址
          </button>
        </div>
      </div>

      <div v-if="!rows.length" class="empty-state">没有发现容器。</div>
      <div v-else class="wizard-list">
        <div
          v-for="row in rows"
          :key="row.item.name"
          class="wizard-row"
          :class="{ bound: !!row.item.boundCardId, selected: row.selected }"
        >
          <input
            v-model="row.selected"
            type="checkbox"
            class="row-check"
            :disabled="!!row.item.boundCardId"
            :aria-label="`选择容器 ${row.item.name}`"
          />
          <span class="row-icon">
            <PanelIcon
              v-if="iconOf(row.item).icon"
              :icon="iconOf(row.item).icon"
              :icon-style="iconOf(row.item).style"
              :size="26"
            />
            <span v-else class="row-letter" :style="tileStyle(row.name)">
              {{ (row.name.trim()[0] ?? '?').toUpperCase() }}
            </span>
          </span>
          <div class="row-main">
            <div class="row-top">
              <input
                v-model="row.name"
                class="row-name"
                :disabled="!!row.item.boundCardId"
                aria-label="卡片名称"
              />
              <span class="chip" :class="row.item.state === 'running' ? 'green' : ''">
                {{ stateLabel(row.item) }}
              </span>
              <span v-if="row.item.boundCardId" class="chip amber">
                已绑定「{{ row.item.boundCardName || '已有卡片' }}」
              </span>
              <span
                v-else-if="row.item.nameMatchCardId"
                class="chip amber"
                title="已有同名未绑定卡片：回首页点横幅「一键绑定」即可显示 CPU/内存，无需新建"
              >
                已有同名卡片「{{ row.item.nameMatchCardName }}」，可一键绑定
              </span>
            </div>
            <div class="row-meta faint small">
              <span class="mono">{{ row.item.name }}</span>
              <span v-if="row.item.image"> · {{ row.item.image }}</span>
              <span> · {{ portsText(row.item) }}</span>
              <span v-if="row.item.status"> · {{ row.item.status }}</span>
            </div>
            <span v-if="row.lanUrl.trim() && addressKindLabel(row.lanUrl)" class="chip addr-kind">
              {{ addressKindLabel(row.lanUrl) }}
            </span>
            <input
              v-if="!row.item.boundCardId"
              v-model="row.lanUrl"
              class="row-url mono"
              placeholder="局域网地址，如 http://192.168.1.10:8080"
              aria-label="局域网地址"
            />
          </div>
        </div>
      </div>

      <div class="wizard-options">
        <label class="field">
          <span>目标分组</span>
          <select v-model="targetGroup">
            <option v-for="g in groups" :key="g.id" :value="String(g.id)">{{ g.name }}</option>
            <option value="new">＋ 新建分组…</option>
          </select>
        </label>
        <label v-if="targetGroup === 'new'" class="field">
          <span>新分组名称</span>
          <input v-model="newGroupName" placeholder="如：Docker 服务" />
        </label>
        <div class="field">
          <span>健康状态点</span>
          <label class="check-all">
            <button
              type="button"
              class="switch"
              :class="{ on: healthCheck }"
              aria-label="健康状态点"
              @click="healthCheck = !healthCheck"
            />
            {{ healthCheck ? '开启' : '已关闭' }}
          </label>
          <p class="field-hint">绑定容器的卡显示容器状态点；解绑后按此开关决定是否探测地址。</p>
        </div>
        <div v-if="ipLabels.length" class="field">
          <span>IP 标签（本批建卡）</span>
          <div class="wizard-label-chips">
            <button
              v-for="l in ipLabels"
              :key="l.id"
              type="button"
              class="wizard-label-chip"
              :class="{ active: selectedLabelIds.includes(l.id) }"
              :aria-pressed="selectedLabelIds.includes(l.id)"
              @click="toggleWizardLabel(l.id)"
            >
              {{ selectedLabelIds.includes(l.id) ? '✓ ' : '' }}{{ l.name }} · {{ l.host }}
            </button>
          </div>
          <p class="field-hint">勾选后卡片地址由标签 IP + 各容器自动端口生成，不再写静态局域网 IP；标签改 IP 自动跟随。</p>
        </div>
        <div class="field">
          <span>卡片尺寸</span>
          <div class="segmented">
            <button
              v-for="s in sizes"
              :key="s.value"
              type="button"
              :class="{ active: size === s.value }"
              @click="size = s.value"
            >
              {{ s.label }}
            </button>
          </div>
        </div>
      </div>

      <div class="modal-foot">
        <button class="btn" @click="emit('close')">取消</button>
        <button class="btn btn-primary" :disabled="!canCreate" @click="create">
          <span v-if="creating" class="spinner" />
          创建 {{ selectedRows.length }} 张卡片
        </button>
      </div>
    </template>
  </Modal>
</template>

<style scoped>
.wizard-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  flex-wrap: wrap;
  margin-bottom: 12px;
}
.check-all {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
  cursor: pointer;
}
.check-all input {
  width: auto;
  accent-color: var(--accent);
}
.host-box {
  display: flex;
  gap: 8px;
  align-items: center;
  flex: 1;
  min-width: 260px;
  max-width: 420px;
}
.host-box input {
  flex: 1;
  min-width: 0;
  padding: 6px 10px;
  font-size: 13px;
}
.wizard-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-height: 46vh;
  overflow-y: auto;
  padding-right: 2px;
}
.wizard-row {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--surface);
}
.wizard-row.selected {
  border-color: var(--accent);
  box-shadow: 0 0 0 2px var(--accent-soft);
}
.wizard-row.bound {
  opacity: 0.6;
}
.row-check {
  width: auto;
  margin-top: 8px;
  accent-color: var(--accent);
  flex: none;
}
.row-icon {
  flex: none;
  width: 34px;
  height: 34px;
  border-radius: 10px;
  background: var(--chip-bg);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
}
.row-letter {
  width: 100%;
  height: 100%;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: #fff;
  font-weight: 700;
  font-size: 15px;
}
.row-main {
  flex: 1;
  min-width: 0;
}
.row-top {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.row-name {
  flex: 1;
  min-width: 140px;
  max-width: 280px;
  padding: 5px 10px;
  font-size: 14px;
  font-weight: 600;
}
.row-meta {
  margin-top: 4px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.addr-kind { margin-top: 7px; }
.row-url {
  margin-top: 7px;
  padding: 5px 10px;
  font-size: 12.5px;
}
.wizard-options {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: 12px;
  margin-top: 16px;
}
.wizard-options .field {
  margin-bottom: 0;
}
.result-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.skipped-list {
  margin: 12px 0 0;
  padding-left: 18px;
}
@media (max-width: 720px) {
  .host-box {
    max-width: none;
  }
  .wizard-list {
    max-height: 52dvh;
  }
  .row-name {
    max-width: none;
  }
}
.wizard-label-chips { display: flex; flex-wrap: wrap; gap: 8px; }
.wizard-label-chip { min-height: 36px; padding: 6px 12px; border-radius: 999px; border: 1px solid var(--border); background: var(--surface); color: var(--text-2); cursor: pointer; font-size: 13px; }
.wizard-label-chip.active { border-color: var(--accent); color: var(--accent); font-weight: 600; }
@media (max-width: 720px) { .wizard-label-chip { min-height: 40px; } }
</style>
