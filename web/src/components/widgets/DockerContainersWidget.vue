<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { errorText, toast } from '../../composables/useToast'
import { nameHue, normalizeUrl } from '../../utils'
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

/* stale：后端供旧数据刷新中，或本地 widget-data 快照首绘
 * （fetchedAt 超过一个刷新周期量级）——都标「更新中」+ 变淡，
 * 与绑定卡片同一口径，不冒充实时。 */
const isStale = computed(() => {
  const d = props.data
  if (!d?.available) return false
  if (d.stale) return true
  if (!d.fetchedAt) return false
  const age = Date.now() - Date.parse(d.fetchedAt)
  return Number.isFinite(age) && age > 15_000
})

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
  if (action === 'start') runAction(c, action)
  else pending.value = { container: c, action }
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

function isRunning(c: ContainerInfo): boolean {
  return c.state === 'running' || c.state === 'paused'
}

function stateLabel(c: ContainerInfo): string {
  if (c.state === 'running') return '运行中'
  if (c.state === 'paused') return '已暂停'
  if (c.state === 'restarting') return '重启中'
  if (c.state === 'created') return '未启动'
  return '已停止'
}

/* 站点图标：标签地址 > Web 端口 favicon > 镜像通用图标 > 首字母 */
const iconFailed = ref<Record<string, boolean>>({})

function siteUrlOf(c: ContainerInfo): string {
  if (c.webUrl) return normalizeUrl(c.webUrl)
  const port = c.ports.find((p) => p.hostPort > 0 && p.proto === 'tcp')
  if (!port) return ''
  return `http://${window.location.hostname || 'localhost'}:${port.hostPort}/`
}

function iconUrlOf(c: ContainerInfo): string {
  if (iconFailed.value[c.id]) return ''
  const icon = (c.icon ?? '').trim()
  if (icon.startsWith('/') || /^https?:\/\//i.test(icon)) {
    return icon.startsWith('/api/')
      ? icon
      : `/api/site-icon?url=${encodeURIComponent(icon)}`
  }
  const site = siteUrlOf(c)
  return site ? `/api/site-icon?url=${encodeURIComponent(site)}` : ''
}

const genericIcons: [string, string][] = [
  ['qbittorrent', '🧲'], ['transmission', '⬇️'], ['emby', '▶️'],
  ['jellyfin', '🎬'], ['plex', '🎞️'], ['homeassistant', '🏠'],
  ['home-assistant', '🏠'], ['moviepilot', '🎥'], ['nocodb', '🗄️'],
  ['hermes', '🤖'], ['alist', '📁'], ['vaultwarden', '🔐'],
  ['portainer', '🐳'], ['grafana', '📊'], ['prometheus', '🔥'],
  ['nextcloud', '☁️'], ['immich', '🖼️'], ['syncthing', '🔄'],
  ['nginx', '🌐'], ['postgres', '🐘'], ['redis', '🧱'],
  ['mysql', '🐬'], ['mariadb', '🦭'], ['wireguard', '🛡️'],
  ['tailscale', '🔗'], ['docker', '🐳'],
]

function genericIconOf(c: ContainerInfo): string {
  const haystack = `${c.name} ${c.image}`.toLowerCase()
  for (const [key, icon] of genericIcons) {
    if (haystack.includes(key)) return icon
  }
  const icon = (c.icon ?? '').trim()
  return icon && !icon.startsWith('/') && !/^https?:\/\//i.test(icon) ? icon : ''
}

function initialOf(c: ContainerInfo): string {
  return (c.name.trim()[0] ?? '?').toUpperCase()
}

function tileStyle(c: ContainerInfo) {
  const hue = nameHue(c.name)
  return {
    background: `linear-gradient(135deg, hsl(${hue} 62% 52%), hsl(${(hue + 36) % 360} 62% 42%))`,
  }
}

/* CPU / RAM 占用 */
function formatBytes(bytes: number): string {
  if (!bytes) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024)))
  const value = bytes / 1024 ** i
  return `${value >= 100 ? value.toFixed(0) : value.toFixed(1)} ${units[i]}`
}

function cpuText(c: ContainerInfo): string {
  if (!isRunning(c)) return '已停止'
  return c.cpuPercent === null ? 'CPU —' : `CPU ${c.cpuPercent.toFixed(1)}%`
}

function ramText(c: ContainerInfo): string {
  if (!isRunning(c)) return c.status || '—'
  if (!c.memoryUsageBytes) return 'RAM —'
  return `RAM ${formatBytes(c.memoryUsageBytes)}`
}

function barWidth(percent: number | null): string {
  if (percent === null || !Number.isFinite(percent)) return '0%'
  return `${Math.min(100, Math.max(0, percent))}%`
}

function barClass(percent: number | null): string {
  if (percent === null) return ''
  if (percent >= 90) return 'hot'
  if (percent >= 70) return 'warm'
  return ''
}
</script>

<template>
  <WidgetShell
    :class="`size-${instance.size.replace('x', '-')}`"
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
          <span v-if="isStale" class="chip stale-chip" title="上次状态，正在更新">更新中</span>
        </div>
        <div class="container-grid" :class="{ stale: isStale }">
          <article
            v-for="c in data.containers"
            :key="c.id"
            class="container-card dyn-status-host"
            :class="{ stopped: !isRunning(c) }"
            :data-float-tip="`${c.name} · ${c.image} · ${stateLabel(c)}`"
          >
            <!-- 状态点：桌面悬停容器卡时展开为状态文字 pill；状态不再进 title 防重复
                 （已停止在用量行有文字，运行中可由 CPU/RAM 读出，触屏不丢关键信息） -->
            <span
              class="state-dot dyn-status"
              :class="{
                running: c.state === 'running',
                warn: c.state === 'restarting' || c.state === 'paused',
              }"
              :data-status="stateLabel(c)"
              aria-hidden="true"
            />
            <div class="container-main">
              <div v-if="iconUrlOf(c)" class="container-icon image">
                <img :src="iconUrlOf(c)" alt="" loading="lazy" @error="iconFailed[c.id] = true" />
              </div>
              <div v-else-if="genericIconOf(c)" class="container-icon emoji">
                {{ genericIconOf(c) }}
              </div>
              <div v-else class="container-icon letter" :style="tileStyle(c)">
                {{ initialOf(c) }}
              </div>
              <div class="usage">
                <div class="usage-line"><span>{{ cpuText(c) }}</span></div>
                <div class="bar" aria-hidden="true">
                  <span
                    :class="barClass(c.cpuPercent)"
                    :style="{ width: isRunning(c) ? barWidth(c.cpuPercent) : '0%' }"
                  />
                </div>
                <div class="usage-line">
                  <span>{{ ramText(c) }}</span>
                  <span v-if="isRunning(c) && c.memoryPercent !== null" class="faint">
                    {{ c.memoryPercent.toFixed(1) }}%
                  </span>
                </div>
                <div class="bar" aria-hidden="true">
                  <span
                    :class="barClass(c.memoryPercent)"
                    :style="{ width: isRunning(c) ? barWidth(c.memoryPercent) : '0%' }"
                  />
                </div>
              </div>
            </div>
            <div class="container-name">{{ c.name }}</div>
            <div v-if="controlEnabled" class="row-actions">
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
            </div>
          </article>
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
  margin-bottom: 8px;
}
.big {
  font-size: 26px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  line-height: 1.1;
}
.container-grid {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(148px, 1fr));
  gap: 10px;
  align-content: start;
  padding-right: 2px;
}
.container-card {
  position: relative;
  border: 1px solid var(--border);
  border-radius: 14px;
  background: var(--chip-bg);
  padding: 12px 12px 9px;
  backdrop-filter: blur(12px) saturate(1.4);
  -webkit-backdrop-filter: blur(12px) saturate(1.4);
}
.container-card.stopped {
  opacity: 0.72;
}
.state-dot {
  position: absolute;
  top: 9px;
  right: 9px;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #9ca3af;
}
.state-dot.running {
  background: var(--green);
  box-shadow: 0 0 0 3px rgba(22, 163, 74, 0.16);
}
.state-dot.warn {
  background: var(--amber);
}
.container-main {
  display: flex;
  align-items: center;
  gap: 11px;
  min-height: 52px;
}
.container-icon {
  flex: none;
  width: 48px;
  height: 48px;
  border-radius: 13px;
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
}
.container-icon.image,
.container-icon.emoji {
  background: var(--surface);
}
.container-icon.image img {
  width: 100%;
  height: 100%;
  object-fit: contain;
  padding: 5px;
}
.container-icon.emoji {
  font-size: 27px;
}
.container-icon.letter {
  color: #fff;
  font-size: 20px;
  font-weight: 700;
}
.usage {
  flex: 1;
  min-width: 0;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
.usage-line {
  display: flex;
  justify-content: space-between;
  gap: 8px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.bar {
  height: 4px;
  border-radius: 999px;
  background: rgba(127, 127, 127, 0.28);
  overflow: hidden;
  margin: 3px 0 6px;
}
.bar > span {
  display: block;
  height: 100%;
  border-radius: inherit;
  background: var(--accent);
  transition: width 0.45s ease;
}
.bar > span.warm {
  background: var(--amber);
}
.bar > span.hot {
  background: var(--red);
}
.container-name {
  margin-top: 7px;
  text-align: center;
  font-size: 13px;
  font-weight: 600;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.row-actions {
  display: flex;
  justify-content: center;
  gap: 2px;
  margin-top: 3px;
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
@media (max-width: 720px) {
  .container-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 8px;
  }
  .container-card {
    padding: 10px 9px 8px;
  }
  .container-icon {
    width: 42px;
    height: 42px;
    border-radius: 11px;
  }
  .usage {
    font-size: 11px;
  }
}

@media (max-width: 760px) {
  .summary {
    flex-wrap: wrap;
    gap: 4px 8px;
    margin-bottom: 6px;
  }
  .big {
    font-size: 24px;
  }
  .container-grid {
    overscroll-behavior: contain;
    /* 手机网格行高自然：滚动区封顶，容器再多也不撑爆整页 */
    max-height: 264px;
  }
  .size-1-1 .container-grid {
    max-height: 180px;
  }
  .container-main {
    gap: 8px;
    min-height: 44px;
  }
  .container-icon {
    width: 38px;
    height: 38px;
    border-radius: 10px;
  }
  .container-icon.emoji {
    font-size: 22px;
  }
  .usage-line > span:first-child {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .container-name {
    font-size: 12.5px;
  }
  .row-actions {
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 5px;
  }
  .action-btn {
    min-height: 40px;
    padding: 6px 12px;
    font-size: 13px;
  }
  /* 1x1（约 159px 宽）：双列容器卡每张只剩 60px、用量文字全挤没。
     降级为单列紧凑行：图标 + 名称，藏用量条（点开 2x 尺寸看详情） */
  .size-1-1 .summary .chip {
    display: none;
  }
  .size-1-1 .big {
    font-size: 20px;
  }
  .size-1-1 .container-grid {
    grid-template-columns: minmax(0, 1fr);
    gap: 6px;
  }
  .size-1-1 .container-card {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 9px;
    padding: 7px 9px;
  }
  .size-1-1 .container-main {
    min-height: 0;
  }
  .size-1-1 .container-icon {
    width: 34px;
    height: 34px;
  }
  .size-1-1 .usage {
    display: none;
  }
  .size-1-1 .container-name {
    flex: 1;
    min-width: 0;
    margin-top: 0;
    text-align: left;
  }
  .size-1-1 .state-dot {
    top: 7px;
    right: 7px;
  }
  .size-1-1 .row-actions {
    margin-top: 0;
    flex: 1 0 100%;
    justify-content: flex-end;
  }
}

.stale-chip {
  color: var(--text-3);
  border: 1px dashed color-mix(in srgb, var(--text-3) 55%, transparent);
  background: transparent;
}
.container-grid.stale .usage,
.container-grid.stale .state-dot {
  opacity: 0.55;
}
</style>
