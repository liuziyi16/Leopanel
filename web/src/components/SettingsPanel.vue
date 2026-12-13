<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { api, ApiError } from '../api'
import ConfirmDialog from './ConfirmDialog.vue'
import { setTheme } from '../composables/useTheme'
import { errorText, toast } from '../composables/useToast'
import type { ApiToken, Settings, ThemeMode, TokenScope, WeatherProvider } from '../types'
import { formatDateTime, relativeTime } from '../utils'

const emit = defineEmits<{ logout: [] }>()

const loaded = ref<Settings | null>(null)
const loading = ref(true)
const saving = ref(false)

const form = reactive({
  weatherCity: '北京',
  weatherProvider: 'openmeteo' as WeatherProvider,
  gaodeKey: '',
  qweatherKey: '',
  qweatherHost: '',
  theme: 'system' as ThemeMode,
  lanCidrs: '',
})

const pwd = reactive({ old: '', next: '', confirm: '' })
const pwdBusy = ref(false)
const pwdError = ref('')

async function load() {
  loading.value = true
  try {
    const s = await api.getSettings()
    loaded.value = s
    form.weatherCity = s.weatherCity
    form.weatherProvider = s.weatherProvider
    form.gaodeKey = ''
    form.qweatherKey = ''
    form.qweatherHost = s.qweatherHost
    form.theme = s.theme
    form.lanCidrs = s.lanCidrs
    setTheme(s.theme)
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    loading.value = false
  }
}
onMounted(() => {
  load()
  loadTokens()
})

/** 主题即时生效，并立即存后端（用已加载的设置快照，避免把未保存的其他改动一并提交） */
async function onThemeChange(theme: ThemeMode) {
  form.theme = theme
  setTheme(theme)
  const s = loaded.value
  if (!s) return
  try {
    const updated = await api.putSettings({
      weatherCity: s.weatherCity,
      weatherProvider: s.weatherProvider,
      gaodeKey: '',
      qweatherKey: '',
      qweatherHost: s.qweatherHost,
      theme,
      lanCidrs: s.lanCidrs,
    })
    loaded.value = updated
  } catch (e) {
    toast.error(`主题保存失败：${errorText(e)}`)
  }
}

async function save() {
  saving.value = true
  try {
    const updated = await api.putSettings({
      weatherCity: form.weatherCity.trim() || '北京',
      weatherProvider: form.weatherProvider,
      gaodeKey: form.gaodeKey.trim(),
      qweatherKey: form.qweatherKey.trim(),
      qweatherHost: form.qweatherHost.trim(),
      theme: form.theme,
      lanCidrs: form.lanCidrs.trim(),
    })
    loaded.value = updated
    form.gaodeKey = ''
    form.qweatherKey = ''
    setTheme(updated.theme)
    toast.success('设置已保存')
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

async function changePassword() {
  pwdError.value = ''
  if (!pwd.old || !pwd.next) {
    pwdError.value = '请填写旧密码和新密码'
    return
  }
  if (pwd.next !== pwd.confirm) {
    pwdError.value = '两次输入的新密码不一致'
    return
  }
  pwdBusy.value = true
  try {
    await api.changePassword(pwd.old, pwd.next)
    pwd.old = pwd.next = pwd.confirm = ''
    toast.success('密码已修改')
  } catch (e) {
    pwdError.value = errorText(e)
  } finally {
    pwdBusy.value = false
  }
}

// --- API Token / MCP ---
const tokens = ref<ApiToken[]>([])
const tokensLoading = ref(true)
const tokenForm = reactive({ name: '', scope: 'write' as TokenScope, expiresIn: 0 })
const tokenBusy = ref(false)
const createdToken = ref('')
const revokeTarget = ref<ApiToken | null>(null)
const revokeBusy = ref(false)

const mcpEndpoint = computed(() => `${window.location.origin}/mcp`)
const mcpConfigExample = computed(() =>
  JSON.stringify(
    {
      mcpServers: {
        leopanel: {
          type: 'http',
          url: mcpEndpoint.value,
          headers: { Authorization: 'Bearer <你的 API Token>' },
        },
      },
    },
    null,
    2,
  ),
)
const curlExample = computed(
  () =>
    `curl -X POST ${mcpEndpoint.value} \\\n` +
    `  -H "Authorization: Bearer <你的 API Token>" \\\n` +
    `  -H "Content-Type: application/json" \\\n` +
    `  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'`,
)

async function loadTokens() {
  tokensLoading.value = true
  try {
    tokens.value = await api.listTokens()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    tokensLoading.value = false
  }
}

async function createToken() {
  if (!tokenForm.name.trim()) {
    toast.error('请填写 Token 名称')
    return
  }
  tokenBusy.value = true
  try {
    const created = await api.createToken(tokenForm.name.trim(), tokenForm.scope, tokenForm.expiresIn)
    createdToken.value = created.token
    tokenForm.name = ''
    await loadTokens()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    tokenBusy.value = false
  }
}

async function revokeToken() {
  if (!revokeTarget.value) return
  revokeBusy.value = true
  try {
    await api.deleteToken(revokeTarget.value.id)
    revokeTarget.value = null
    toast.success('Token 已吊销')
    await loadTokens()
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    revokeBusy.value = false
  }
}

async function copyText(text: string, label: string) {
  try {
    await navigator.clipboard.writeText(text)
    toast.success(`${label}已复制`)
  } catch {
    toast.error('复制失败，请手动选中复制')
  }
}

function tokenExpired(t: ApiToken): boolean {
  return !!t.expiresAt && new Date(t.expiresAt).getTime() < Date.now()
}

const expiryOptions = [
  { value: 0, label: '永不过期' },
  { value: 30, label: '30 天' },
  { value: 90, label: '90 天' },
  { value: 365, label: '1 年' },
]

const providers: { value: WeatherProvider; label: string }[] = [
  { value: 'openmeteo', label: 'Open-Meteo' },
  { value: 'gaode', label: '高德' },
  { value: 'qweather', label: '和风' },
]
const themes: { value: ThemeMode; label: string }[] = [
  { value: 'light', label: '浅色' },
  { value: 'dark', label: '深色' },
  { value: 'system', label: '跟随系统' },
]
</script>

<template>
  <div class="settings">
    <h1 class="page-title">设置</h1>
    <div v-if="loading" class="empty-state"><span class="spinner" /> 加载中…</div>

    <template v-else-if="loaded">
      <section class="glass panel">
        <h2>外观</h2>
        <div class="row">
          <span class="row-label">主题</span>
          <div class="segmented">
            <button
              v-for="t in themes"
              :key="t.value"
              :class="{ active: form.theme === t.value }"
              @click="onThemeChange(t.value)"
            >
              {{ t.label }}
            </button>
          </div>
        </div>
      </section>

      <section class="glass panel">
        <h2>天气</h2>
        <label class="field">
          <span>城市</span>
          <input v-model="form.weatherCity" placeholder="北京" />
        </label>
        <div class="row" style="margin-bottom: 14px">
          <span class="row-label">服务商</span>
          <div class="segmented">
            <button
              v-for="p in providers"
              :key="p.value"
              :class="{ active: form.weatherProvider === p.value }"
              @click="form.weatherProvider = p.value"
            >
              {{ p.label }}
            </button>
          </div>
        </div>
        <p v-if="!loaded.masterKeySet" class="warn-box">
          未设置 <span class="mono">LEOPANEL_MASTER_KEY</span>
          环境变量，Key 保存功能已禁用（Open-Meteo 免 Key 可正常使用）。
        </p>
        <label v-if="form.weatherProvider === 'gaode'" class="field">
          <span>高德 Web 服务 Key</span>
          <input
            v-model="form.gaodeKey"
            type="password"
            autocomplete="off"
            :disabled="!loaded.masterKeySet"
            :placeholder="loaded.hasGaodeKey ? '已设置，留空沿用' : '在 lbs.amap.com 创建应用后获取'"
          />
        </label>
        <template v-if="form.weatherProvider === 'qweather'">
          <label class="field">
            <span>和风 API Key</span>
            <input
              v-model="form.qweatherKey"
              type="password"
              autocomplete="off"
              :disabled="!loaded.masterKeySet"
              :placeholder="loaded.hasQweatherKey ? '已设置，留空沿用' : '和风天气控制台获取'"
            />
          </label>
          <label class="field">
            <span>和风 API Host</span>
            <input
              v-model="form.qweatherHost"
              placeholder="如 abc123xyz.re.qweatherapi.com"
            />
            <div class="field-hint">账户专属 Host，在和风控制台「设置」里查看。</div>
          </label>
        </template>
        <p class="faint small" style="margin: 0">
          Key 加密存库、不回显；未配 Key 或请求失败时自动回落 Open-Meteo。
        </p>
      </section>

      <section class="glass panel">
        <h2>网络</h2>
        <label class="field" style="margin-bottom: 0">
          <span>自定义内网网段（lanCidrs）</span>
          <input
            v-model="form.lanCidrs"
            class="mono"
            placeholder="如 192.168.1.0/24,10.0.0.0/8（逗号分隔，可空）"
          />
          <div class="field-hint">
            在默认私有网段判定之外，额外算作内网的来源网段；Tailscale 段（100.64.0.0/10）始终算外网。
          </div>
        </label>
      </section>

      <div class="save-row">
        <button class="btn btn-primary" :disabled="saving" @click="save">
          <span v-if="saving" class="spinner" />
          保存设置
        </button>
      </div>

      <section class="glass panel">
        <h2>API Token 与 MCP</h2>
        <p class="faint small" style="margin: 0 0 14px">
          给智能体/脚本用的长期凭据：可通过 REST API 或内置 MCP 服务端管理卡片、分组、证书、GitHub
          监控与端口。只读 Token 只能查询，读写 Token 可增删改。明文只在创建时显示一次，库里只存哈希。
        </p>

        <div v-if="createdToken" class="token-created">
          <div class="small" style="margin-bottom: 6px">
            新 Token 已创建，<strong>只显示这一次</strong>，请立即保存：
          </div>
          <div class="token-plain mono">{{ createdToken }}</div>
          <div class="token-created-actions">
            <button class="btn btn-sm" @click="copyText(createdToken, 'Token')">复制 Token</button>
            <button class="btn btn-sm btn-ghost" @click="createdToken = ''">我已保存，关闭</button>
          </div>
        </div>

        <div v-if="tokensLoading" class="empty-state"><span class="spinner" /> 加载中…</div>
        <div v-else-if="tokens.length" class="table-wrap" style="margin-bottom: 16px">
          <table class="data">
            <thead>
              <tr>
                <th>名称</th>
                <th>前缀</th>
                <th>权限</th>
                <th>创建 / 过期</th>
                <th>最后使用</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="t in tokens" :key="t.id">
                <td>{{ t.name }}</td>
                <td class="mono small">{{ t.prefix }}…</td>
                <td>
                  <span class="chip" :class="t.scope === 'write' ? 'amber' : 'green'">
                    {{ t.scope === 'write' ? '读写' : '只读' }}
                  </span>
                </td>
                <td class="small muted">
                  {{ formatDateTime(t.createdAt) }}
                  <span v-if="t.expiresAt">
                    / {{ tokenExpired(t) ? '已过期' : formatDateTime(t.expiresAt) + ' 过期' }}
                  </span>
                </td>
                <td class="small muted">
                  {{ t.lastUsedAt ? relativeTime(t.lastUsedAt) : '从未使用' }}
                </td>
                <td style="text-align: right">
                  <button class="btn btn-sm btn-danger" @click="revokeTarget = t">吊销</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-else class="faint small" style="margin: 0 0 16px">还没有 Token，在下面创建一个。</p>

        <div class="form-row">
          <label class="field">
            <span>名称</span>
            <input v-model="tokenForm.name" placeholder="如 Hermes / Muse" />
          </label>
          <label class="field">
            <span>过期时间</span>
            <select v-model.number="tokenForm.expiresIn" class="select-input">
              <option v-for="o in expiryOptions" :key="o.value" :value="o.value">
                {{ o.label }}
              </option>
            </select>
          </label>
        </div>
        <div class="row" style="margin-bottom: 14px">
          <span class="row-label">权限范围</span>
          <div class="segmented">
            <button :class="{ active: tokenForm.scope === 'read' }" @click="tokenForm.scope = 'read'">
              只读
            </button>
            <button
              :class="{ active: tokenForm.scope === 'write' }"
              @click="tokenForm.scope = 'write'"
            >
              读写
            </button>
          </div>
        </div>
        <div class="save-row" style="margin-bottom: 20px">
          <button class="btn btn-primary" :disabled="tokenBusy" @click="createToken">
            <span v-if="tokenBusy" class="spinner" />
            创建 Token
          </button>
        </div>

        <h3 class="sub-title">MCP 接入</h3>
        <p class="faint small" style="margin: 0 0 10px">
          端点 <span class="mono">{{ mcpEndpoint }}</span
          >（Streamable HTTP，JSON-RPC 2.0），用上面的 Token 做 Bearer 认证。Claude Code / Hermes
          等 MCP 客户端配置示例：
        </p>
        <pre class="code-block mono">{{ mcpConfigExample }}</pre>
        <div class="save-row" style="margin-bottom: 14px">
          <button class="btn btn-sm" @click="copyText(mcpConfigExample, 'MCP 配置')">复制配置</button>
        </div>
        <p class="faint small" style="margin: 0 0 10px">curl 验证（列出全部工具）：</p>
        <pre class="code-block mono">{{ curlExample }}</pre>
        <div class="save-row" style="margin-bottom: 0">
          <button class="btn btn-sm" @click="copyText(curlExample, 'curl 示例')">复制 curl</button>
        </div>
      </section>

      <section class="glass panel">
        <h2>账号</h2>
        <form @submit.prevent="changePassword">
          <div class="form-row">
            <label class="field">
              <span>旧密码</span>
              <input v-model="pwd.old" type="password" autocomplete="current-password" />
            </label>
            <label class="field">
              <span>新密码</span>
              <input v-model="pwd.next" type="password" autocomplete="new-password" />
            </label>
          </div>
          <label class="field">
            <span>确认新密码</span>
            <input v-model="pwd.confirm" type="password" autocomplete="new-password" />
          </label>
          <p v-if="pwdError" class="form-error">{{ pwdError }}</p>
          <div class="account-actions">
            <button type="submit" class="btn" :disabled="pwdBusy">
              <span v-if="pwdBusy" class="spinner" />
              修改密码
            </button>
            <button type="button" class="btn btn-danger" @click="emit('logout')">
              退出登录
            </button>
          </div>
        </form>
      </section>
    </template>

    <ConfirmDialog
      v-if="revokeTarget"
      title="吊销 Token"
      :message="`确定吊销「${revokeTarget.name}」（${revokeTarget.prefix}…）吗？使用它的智能体/脚本将立即失效。`"
      confirm-text="吊销"
      :busy="revokeBusy"
      @confirm="revokeToken"
      @cancel="revokeTarget = null"
    />
  </div>
</template>

<style scoped>
.settings {
  max-width: 680px;
  margin: 0 auto;
}
.page-title {
  font-size: 24px;
  margin: 10px 0 20px;
}
.panel {
  padding: 20px 22px;
  margin-bottom: 16px;
}
.panel h2 {
  margin: 0 0 16px;
  font-size: 15.5px;
  font-weight: 650;
}
.row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}
.row-label {
  color: var(--text-2);
  font-size: 14px;
}
.warn-box {
  background: rgba(217, 119, 6, 0.1);
  border: 1px solid rgba(217, 119, 6, 0.35);
  color: var(--amber);
  border-radius: var(--radius-sm);
  padding: 10px 14px;
  font-size: 13px;
  margin: 0 0 14px;
}
.save-row {
  display: flex;
  justify-content: flex-end;
  margin-bottom: 16px;
}
.sub-title {
  margin: 0 0 10px;
  font-size: 14px;
  font-weight: 650;
}
.token-created {
  background: rgba(217, 119, 6, 0.1);
  border: 1px solid rgba(217, 119, 6, 0.35);
  border-radius: var(--radius-sm);
  padding: 12px 14px;
  margin-bottom: 16px;
}
.token-plain {
  word-break: break-all;
  font-size: 13px;
  padding: 8px 10px;
  background: var(--chip-bg);
  border-radius: var(--radius-sm);
  margin-bottom: 10px;
}
.token-created-actions {
  display: flex;
  gap: 8px;
}
.select-input {
  width: 100%;
  padding: 9px 12px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border);
  background: var(--chip-bg);
  color: inherit;
  font: inherit;
  font-size: 14px;
}
.code-block {
  font-size: 12.5px;
  line-height: 1.55;
  padding: 12px 14px;
  background: var(--chip-bg);
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  overflow-x: auto;
  margin: 0 0 10px;
  white-space: pre;
}
.account-actions {
  display: flex;
  gap: 10px;
  justify-content: space-between;
}
</style>
