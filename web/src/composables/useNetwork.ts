import { computed, ref } from 'vue'
import { api } from '../api'
import type { NetworkMode } from '../types'
import {
  isTailscaleAddress,
  pickAddress,
  shouldRefreshNetwork,
  storageGet,
  storageRemove,
  storageSet,
  type AddressSet,
} from '../utils'

const STORAGE_KEY = 'leopanel-network-mode'
const DETECTED_KEY = 'leopanel-network-detected'

// 上次判定快照先行：刷新后 /api/network 返回前不回落内网误选地址，
// 接口返回后立即以实测覆盖（换网络时窗口仅一次请求时长）。
function readDetectedSnapshot(): { detected: NetworkMode | null; clientIp: string } {
  try {
    const raw = storageGet(DETECTED_KEY)
    if (raw) {
      const v = JSON.parse(raw) as { detected?: string; clientIp?: string }
      if (v.detected === 'lan' || v.detected === 'wan') {
        return { detected: v.detected, clientIp: v.clientIp ?? '' }
      }
    }
  } catch { /* 快照损坏忽略 */ }
  return { detected: null, clientIp: '' }
}

const snapshot = readDetectedSnapshot()
const detected = ref<NetworkMode | null>(snapshot.detected)
const clientIp = ref(snapshot.clientIp)
const manual = ref<NetworkMode | null>(readManual())

function readManual(): NetworkMode | null {
  const v = storageGet(STORAGE_KEY)
  return v === 'lan' || v === 'wan' ? v : null
}

/** 生效模式：手动选择优先，其次后端检测，兜底内网 */
const effective = computed<NetworkMode>(() => manual.value ?? detected.value ?? 'lan')
const isManual = computed(() => manual.value !== null)
/** 面板自身 host：用户用 100.68.2.33 / *.ts.net 打开面板，本身就是
 * 走了 Tailscale 的直接证据。服务端看到的源 IP 经容器 NAT 可能被
 * 改写成桥网关，不能只信它。 */
const panelHost = typeof location !== 'undefined' ? location.hostname : ''
/** 是否经 Tailscale 访问：源 IP 在 Tailscale 段，或面板 host 是
 * Tailscale 地址。自动模式下优先用卡片的 Tailscale 地址。 */
const isTailscaleClient = computed(
  () => isTailscaleAddress(clientIp.value) || isTailscaleAddress(panelHost),
)

/* A5：回前台复检自动判定。节流 + 在途去重防请求风暴；
 * 手动内/外只影响 effective（manual 优先），复检只更新 detected/
 * clientIp，绝不覆盖手动选择。 */
export const NETWORK_REFRESH_MIN_INTERVAL_MS = 10_000
let lastDetectAt = 0
let detectInFlight = false
let visibilityHooked = false

export async function refreshNetwork(force = false) {
  if (!force && !shouldRefreshNetwork(Date.now(), lastDetectAt, detectInFlight, NETWORK_REFRESH_MIN_INTERVAL_MS)) return
  if (detectInFlight) return
  detectInFlight = true
  lastDetectAt = Date.now()
  try {
    const info = await api.network()
    detected.value = info.detected
    clientIp.value = info.clientIp
    storageSet(DETECTED_KEY, JSON.stringify(info))
  } catch {
    // 检测失败不阻塞：用手动值或默认内网，保留上次判定快照
  } finally {
    detectInFlight = false
  }
}

export function initNetwork() {
  void refreshNetwork(true)
  if (visibilityHooked || typeof document === 'undefined') return
  visibilityHooked = true
  document.addEventListener('visibilitychange', () => {
    if (!document.hidden) void refreshNetwork()
  })
}

/** 手动切换；传 null 回到跟随自动检测 */
export function setNetworkMode(m: NetworkMode | null) {
  manual.value = m
  if (m) storageSet(STORAGE_KEY, m)
  else storageRemove(STORAGE_KEY)
}

/** 按当前内/外/自动状态选地址（pickAddress 的状态绑定版，跳转入口共用） */
export function pickUrl(
  addrs: AddressSet,
  opts?: { deriveTailscaleFromLan?: boolean },
): string {
  return pickAddress(addrs, effective.value, {
    manual: isManual.value,
    tailscaleClient: isTailscaleClient.value,
    panelHost,
    deriveTailscaleFromLan: opts?.deriveTailscaleFromLan,
  })
}

export function useNetwork() {
  return { detected, clientIp, manual, effective, isManual, isTailscaleClient, setNetworkMode, pickUrl }
}
