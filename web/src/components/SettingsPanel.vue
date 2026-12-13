<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { api, ApiError } from '../api'
import { setTheme } from '../composables/useTheme'
import { errorText, toast } from '../composables/useToast'
import type { Settings, ThemeMode, WeatherProvider } from '../types'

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
onMounted(load)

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
.account-actions {
  display: flex;
  gap: 10px;
  justify-content: space-between;
}
</style>
