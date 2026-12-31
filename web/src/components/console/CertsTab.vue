<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { api } from '../../api'
import { errorText, toast } from '../../composables/useToast'
import type { Cert } from '../../types'
import { formatDate, formatDateTime } from '../../utils'
import ConfirmDialog from '../ConfirmDialog.vue'

const certs = ref<Cert[]>([])
const loading = ref(true)
/* A4：首载失败与空数据区分；已有数据时刷新失败保留列表 + stale 横幅 */
const loadError = ref('')
const loadedOnce = ref(false)
const adding = ref(false)
const checkingId = ref<number | null>(null)
const pendingDelete = ref<Cert | null>(null)
const deleting = ref(false)

const form = reactive({ domain: '', label: '', port: '' })

async function load() {
  if (!loadedOnce.value) loading.value = true
  try {
    certs.value = await api.listCerts()
    loadedOnce.value = true
    loadError.value = ''
  } catch (e) {
    loadError.value = errorText(e)
  } finally {
    loading.value = false
  }
}
onMounted(load)

async function add() {
  const domain = form.domain.trim()
  if (!domain) {
    toast.info('请填写域名')
    return
  }
  const port = form.port.trim() ? Number(form.port) : undefined
  if (port !== undefined && (!Number.isInteger(port) || port < 1 || port > 65535)) {
    toast.info('端口不合法')
    return
  }
  adding.value = true
  try {
    const cert = await api.createCert(domain, form.label.trim(), port)
    certs.value.push(cert)
    form.domain = form.label = form.port = ''
    toast.success('已添加并完成首次检查')
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    adding.value = false
  }
}

async function recheck(cert: Cert) {
  checkingId.value = cert.id
  try {
    const updated = await api.checkCert(cert.id)
    const idx = certs.value.findIndex((c) => c.id === cert.id)
    if (idx >= 0) certs.value[idx] = updated
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    checkingId.value = null
  }
}

async function confirmDelete() {
  if (!pendingDelete.value) return
  deleting.value = true
  try {
    await api.deleteCert(pendingDelete.value.id)
    certs.value = certs.value.filter((c) => c.id !== pendingDelete.value?.id)
    pendingDelete.value = null
    toast.success('已删除')
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    deleting.value = false
  }
}

/** 状态色：>30 绿、15–30 黄、≤15 红、过期深红、未知灰 */
function statusColor(daysLeft: number | null): string {
  if (daysLeft === null) return 'var(--text-3)'
  if (daysLeft < 0) return 'var(--red-deep)'
  if (daysLeft <= 15) return 'var(--red)'
  if (daysLeft <= 30) return 'var(--amber)'
  return 'var(--green)'
}

function progressWidth(daysLeft: number | null): string {
  if (daysLeft === null || daysLeft < 0) return '100%'
  return `${Math.min(100, (daysLeft / 90) * 100)}%`
}

function daysText(cert: Cert): string {
  if (cert.daysLeft === null) return '未知'
  if (cert.daysLeft < 0) return `已过期 ${-cert.daysLeft} 天`
  return `剩余 ${cert.daysLeft} 天`
}
</script>

<template>
  <div>
    <form class="add-bar glass" @submit.prevent="add">
      <input v-model="form.domain" placeholder="域名，如 example.com" class="grow" />
      <input v-model="form.label" placeholder="标签（可空）" maxlength="30" class="label-input" />
      <input v-model="form.port" placeholder="端口 443" inputmode="numeric" class="port-input" />
      <button type="submit" class="btn btn-primary" :disabled="adding">
        <span v-if="adding" class="spinner" />
        添加监控
      </button>
    </form>

    <div v-if="loading" class="empty-state"><span class="spinner" /> 加载中…</div>
    <div v-else-if="loadError && !loadedOnce" class="empty-state load-failed">
      证书列表加载失败：{{ loadError }}
      <div style="margin-top: 12px"><button class="btn" @click="load">重试</button></div>
    </div>
    <template v-else>
    <p v-if="loadError" class="stale-banner">
      <span>刷新失败（{{ loadError }}），下方为上次数据，可能已过期。</span>
      <button class="btn btn-sm" @click="load">重试</button>
    </p>
    <div v-if="!certs.length" class="empty-state">
      还没有监控的证书，在上方添加域名开始
    </div>
    <div v-else class="cert-grid">
      <article v-for="cert in certs" :key="cert.id" class="cert-card glass">
        <div class="cert-head">
          <div class="cert-title">
            <span class="domain mono">{{ cert.domain }}</span>
            <span v-if="cert.port && cert.port !== 443" class="faint small">:{{ cert.port }}</span>
            <span v-if="cert.label" class="chip">{{ cert.label }}</span>
          </div>
          <div class="cert-actions">
            <button
              class="icon-btn"
              title="立即检查"
              :disabled="checkingId === cert.id"
              @click="recheck(cert)"
            >
              <span v-if="checkingId === cert.id" class="spinner" />
              <span v-else>↻</span>
            </button>
            <button class="icon-btn danger" title="删除" @click="pendingDelete = cert">✕</button>
          </div>
        </div>

        <div class="days-line">
          <span class="days" :style="{ color: statusColor(cert.daysLeft) }">
            {{ daysText(cert) }}
          </span>
          <span class="muted small">到期 {{ formatDate(cert.notAfter) }}</span>
        </div>
        <div class="progress">
          <div
            :style="{ width: progressWidth(cert.daysLeft), background: statusColor(cert.daysLeft) }"
          />
        </div>

        <dl class="cert-meta">
          <template v-if="cert.issuer">
            <dt>颁发者</dt>
            <dd>{{ cert.issuer }}</dd>
          </template>
          <template v-if="cert.subject">
            <dt>颁发给</dt>
            <dd class="mono">{{ cert.subject }}</dd>
          </template>
          <template v-if="cert.san.length">
            <dt>SAN</dt>
            <dd class="mono">{{ cert.san.join(', ') }}</dd>
          </template>
          <template v-if="cert.checkedAt">
            <dt>上次检查</dt>
            <dd>{{ formatDateTime(cert.checkedAt) }}</dd>
          </template>
        </dl>
        <p v-if="cert.lastError" class="cert-error">检查失败：{{ cert.lastError }}</p>
      </article>
    </div>

    </template>
    <ConfirmDialog
      v-if="pendingDelete"
      title="删除证书监控"
      :message="`确定不再监控 ${pendingDelete.domain} 的证书？`"
      :busy="deleting"
      @confirm="confirmDelete"
      @cancel="pendingDelete = null"
    />
  </div>
</template>

<style scoped>
.add-bar {
  display: flex;
  gap: 10px;
  padding: 14px;
  margin-bottom: 18px;
  flex-wrap: wrap;
}
.add-bar .grow {
  flex: 1;
  min-width: 200px;
}
.label-input {
  width: 150px;
}
.port-input {
  width: 100px;
}
.cert-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(330px, 1fr));
  gap: 14px;
}
.cert-card {
  padding: 18px;
}
.cert-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
}
.cert-title {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  min-width: 0;
}
.domain {
  font-weight: 650;
  font-size: 15.5px;
  word-break: break-all;
}
.cert-actions {
  display: flex;
  gap: 2px;
  flex: none;
}
.days-line {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  margin: 14px 0 8px;
}
.days {
  font-size: 19px;
  font-weight: 700;
}
.cert-meta {
  margin: 14px 0 0;
  display: grid;
  grid-template-columns: 64px 1fr;
  row-gap: 5px;
  font-size: 13px;
}
.cert-meta dt {
  color: var(--text-3);
}
.cert-meta dd {
  margin: 0;
  color: var(--text-2);
  word-break: break-all;
}
.cert-error {
  margin: 12px 0 0;
  color: var(--red);
  font-size: 13px;
  background: rgba(220, 38, 38, 0.08);
  border-radius: 8px;
  padding: 8px 11px;
  word-break: break-all;
}
</style>
