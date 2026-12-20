import { computed, ref } from 'vue'
import { api } from '../api'
import type { NetworkMode } from '../types'
import { isTailscaleAddress, storageGet, storageRemove, storageSet } from '../utils'

const STORAGE_KEY = 'leopanel-network-mode'

const detected = ref<NetworkMode | null>(null)
const clientIp = ref('')
const manual = ref<NetworkMode | null>(readManual())

function readManual(): NetworkMode | null {
  const v = storageGet(STORAGE_KEY)
  return v === 'lan' || v === 'wan' ? v : null
}

/** 生效模式：手动选择优先，其次后端检测，兜底内网 */
const effective = computed<NetworkMode>(() => manual.value ?? detected.value ?? 'lan')
const isManual = computed(() => manual.value !== null)
/** 来源 IP 是否在 Tailscale 段（100.64.0.0/10）：自动模式下优先用卡片的 Tailscale 地址 */
const isTailscaleClient = computed(() => isTailscaleAddress(clientIp.value))

export async function initNetwork() {
  try {
    const info = await api.network()
    detected.value = info.detected
    clientIp.value = info.clientIp
  } catch {
    // 检测失败不阻塞：用手动值或默认内网
  }
}

/** 手动切换；传 null 回到跟随自动检测 */
export function setNetworkMode(m: NetworkMode | null) {
  manual.value = m
  if (m) storageSet(STORAGE_KEY, m)
  else storageRemove(STORAGE_KEY)
}

export function useNetwork() {
  return { detected, clientIp, manual, effective, isManual, isTailscaleClient, setNetworkMode }
}
