<script setup lang="ts">
import { ref } from 'vue'
import { api } from '../api'
import { errorText } from '../composables/useToast'
import Logo from './Logo.vue'
import { siteBranding } from '../composables/useSettings'

const props = defineProps<{ initialized: boolean }>()
const emit = defineEmits<{ success: [] }>()

const password = ref('')
const confirm = ref('')
const error = ref('')
const busy = ref(false)

async function submit() {
  error.value = ''
  if (!password.value) {
    error.value = '请输入密码'
    return
  }
  if (!props.initialized && password.value !== confirm.value) {
    error.value = '两次输入的密码不一致'
    return
  }
  busy.value = true
  try {
    if (props.initialized) await api.login(password.value)
    else await api.setup(password.value)
    emit('success')
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="login-wrap">
    <form class="login-card glass" @submit.prevent="submit">
      <div class="brand">
        <Logo :size="52" />
        <h1>{{ siteBranding.title }}</h1>
        <p class="muted small">
          {{ initialized ? '输入管理员密码进入面板' : '首次使用，先设置管理员密码' }}
        </p>
      </div>
      <label class="field">
        <span>{{ initialized ? '密码' : '设置管理员密码' }}</span>
        <input
          v-model="password"
          type="password"
          autocomplete="current-password"
          autofocus
          placeholder="请输入密码"
        />
      </label>
      <label v-if="!initialized" class="field">
        <span>再次输入</span>
        <input
          v-model="confirm"
          type="password"
          autocomplete="new-password"
          placeholder="再输一遍确认"
        />
      </label>
      <p v-if="error" class="form-error">{{ error }}</p>
      <button type="submit" class="btn btn-primary btn-block" :disabled="busy">
        <span v-if="busy" class="spinner" />
        {{ initialized ? '登录' : '设置并进入' }}
      </button>
    </form>
  </div>
</template>

<style scoped>
.login-wrap {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
}
.login-card {
  width: 100%;
  max-width: 380px;
  padding: 36px 34px 30px;
  border-radius: 20px;
}
.brand {
  text-align: center;
  margin-bottom: 26px;
}
.brand h1 {
  margin: 14px 0 4px;
  font-size: 26px;
  font-weight: 700;
  letter-spacing: 0.01em;
}
.brand p {
  margin: 0;
}
.login-card .btn-block {
  margin-top: 6px;
}
</style>
