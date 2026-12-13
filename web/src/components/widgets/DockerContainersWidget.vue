<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { errorText, toast } from '../../composables/useToast'
import {
  widgetApi,
  type ContainerAction,
  type ContainerInfo,
  type DockerContainersData,
  type WidgetInstance,
} from '../../widget-api'
import ConfirmDialog from '../ConfirmDialog.vue'
import WidgetShell from './WidgetShell.vue'

const props = defineProps<{
  instance: WidgetInstance
  data: DockerContainersData | null
  loading: boolean
  error: string
}>()
const emit = defineEmits<{ refresh: [] }>()

const status = computed<'ok' | 'warn' | 'bad' | 'none'>(() => {
  const d = props.data
  if (!d) return 'none'
  if (!d.available) return 'warn'
  if (d.abnormal > 0) return 'bad'
  return 'ok'
})

/* 容器启停：开关在 WidgetGrid 编辑模式里；这里只读状态决定是否显示按钮 */
const controlEnabled = ref(false)
onMounted(async () => {
  try {
    controlEnabled.value = await widgetApi.getContainerControl()
  } catch {
    controlEnabled.value = false
  }
})

const busyId = ref('')
const pending = ref<{ container: ContainerInfo; action: ContainerAction } | null>(null)

const actionLabel: Record<ContainerAction, string> = {
  start: '启动',
  stop: '停止',
  restart: '重启',
}

function actionsOf(c: ContainerInfo): ContainerAction[] {
  if (c.state === 'running') return ['restart', 'stop']
  if (c.state === 'restarting') return ['stop']
  if (c.state === 'paused') return []
  return ['start']
}

function onAction(c: ContainerInfo, action: ContainerAction) {
  if (action === 'start') {
    runAction(c, action)
  } else {
    pending.value = { container: c, action }
  }
}

async function runAction(c: ContainerInfo, action: ContainerAction) {
  busyId.value = c.id
  try {
    await widgetApi.containerAction(c.id, action)
    toast.success(`「${c.name}」${actionLabel[action]}指令已执行`)
    emit('refresh')
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    busyId.value = ''
    pending.value = null
  }
}

function stateText(c: ContainerInfo): string {
  return c.status || c.state
}

function stateClass(c: ContainerInfo): string {
  if (c.state === 'running') return 'green'
  if (c.state === 'restarting' || c.state === 'dead') return 'red'
  if (c.state === 'exited') return 'amber'
  return ''
}
</script>

<template>
  <WidgetShell
    title="Docker 容器"
    :status="status"
    :loading="loading"
    :error="error"
    @refresh="emit('refresh')"
  >
    <template v-if="data">
      <div v-if="!data.available" class="unavailable">
        <span class="faint">—</span>
        <span class="small muted">
          docker.sock 未挂载，容器状态不可用（端口清单同理）。挂载后刷新即可。
        </span>
        <span v-if="data.error" class="faint small mono">{{ data.error }}</span>
      </div>
      <template v-else>
        <div class="summary">
          <span class="big">{{ data.running }}<span class="faint">/{{ data.total }}</span></span>
          <span class="muted small">运行中</span>
          <span v-if="data.abnormal" class="chip red">{{ data.abnormal }} 异常</span>
          <span v-else class="chip green">全部正常</span>
        </div>
        <div class="list">
          <div v-for="c in data.containers" :key="c.id" class="row">
            <span class="name" :title="`${c.name} · ${c.image}`">{{ c.name }}</span>
            <span class="chip" :class="stateClass(c)">{{ stateText(c) }}</span>
            <span v-if="controlEnabled" class="row-actions">
              <button
                v-for="action in actionsOf(c)"
                :key="action"
                class="btn btn-ghost btn-sm action-btn"
                :disabled="busyId === c.id"
                @click.stop="onAction(c, action)"
              >
                <span v-if="busyId === c.id" class="spinner" />
                {{ actionLabel[action] }}
              </button>
            </span>
          </div>
          <div v-if="!data.containers.length" class="faint small">没有容器</div>
        </div>
      </template>
    </template>
    <div v-else class="faint small">加载中…</div>

    <ConfirmDialog
      v-if="pending"
      :title="`${actionLabel[pending.action]}容器`"
      :message="`确定${actionLabel[pending.action]}容器「${pending.container.name}」？`"
      :confirm-text="actionLabel[pending.action]"
      :busy="busyId === pending.container.id"
      @confirm="runAction(pending.container, pending.action)"
      @cancel="pending = null"
    />
  </WidgetShell>
</template>

<style scoped>
.summary {
  display: flex;
  align-items: baseline;
  gap: 8px;
}
.big {
  font-size: 26px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  line-height: 1.1;
}
.list {
  margin-top: 6px;
  overflow-y: auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
}
.row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 3px 0;
  font-size: 13.5px;
}
.row .name {
  flex: 1;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.row .chip {
  max-width: 46%;
  overflow: hidden;
  text-overflow: ellipsis;
}
.row-actions {
  display: inline-flex;
  gap: 2px;
  flex: none;
}
.action-btn {
  padding: 2px 7px;
  font-size: 12.5px;
}
.unavailable {
  display: flex;
  flex-direction: column;
  gap: 3px;
  justify-content: center;
  flex: 1;
}
</style>
