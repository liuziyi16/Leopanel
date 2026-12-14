<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, setUnauthorizedHandler } from './api'
import ConsoleView, { type ConsoleTab } from './components/ConsoleView.vue'
import FloatingTip from './components/FloatingTip.vue'
import HomeView from './components/HomeView.vue'
import LoginView from './components/LoginView.vue'
import Logo from './components/Logo.vue'
import SettingsPanel from './components/SettingsPanel.vue'
import TopBar, { type TopBarView } from './components/TopBar.vue'
import TodoView from './components/TodoView.vue'
import { initNetwork } from './composables/useNetwork'
import { setTheme } from './composables/useTheme'
import { setPanelSettings, setSiteBranding } from './composables/useSettings'
import { applyWallpaper } from './composables/useWallpaper'
import { errorText, toast, toasts } from './composables/useToast'

const phase = ref<'loading' | 'login' | 'app'>('loading')
const initialized = ref(true)
const view = ref<TopBarView>('home')
const consoleTab = ref<ConsoleTab>('certs')

async function enterApp() {
  phase.value = 'app'
  view.value = 'home'
  initNetwork()
  try {
    const settings = await api.getSettings()
    setPanelSettings(settings)
    setTheme(settings.theme)
    applyWallpaper(settings)
  } catch {
    // 主题同步失败不阻塞，沿用本地缓存
  }
}

onMounted(async () => {
  setUnauthorizedHandler(() => {
    if (phase.value === 'app') {
      phase.value = 'login'
      initialized.value = true
      toast.info('登录已过期，请重新登录')
    }
  })
  try {
    const status = await api.authStatus()
    setSiteBranding(status.siteTitle, status.siteLogo, status.siteLogoStyle)
    initialized.value = status.initialized
    if (status.loggedIn) await enterApp()
    else phase.value = 'login'
  } catch (e) {
    toast.error(`无法连接后端：${errorText(e)}`)
    phase.value = 'login'
  }
})

function goConsole(tab: ConsoleTab) {
  consoleTab.value = tab
  view.value = 'console'
}

async function logout() {
  try {
    await api.logout()
  } catch {
    // 退出失败也回到登录页
  }
  initialized.value = true
  phase.value = 'login'
}
</script>

<template>
  <div v-if="phase === 'loading'" class="boot">
    <Logo :size="44" />
    <span class="spinner" />
  </div>

  <LoginView
    v-else-if="phase === 'login'"
    :initialized="initialized"
    @success="enterApp"
  />

  <div v-else class="shell">
    <TopBar :view="view" @navigate="view = $event" />

    <main class="content">
      <HomeView
        v-if="view === 'home'"
        @navigate-console="goConsole"
        @open-todos="view = 'todo'"
        @navigate-settings="view = 'settings'"
      />
      <TodoView v-else-if="view === 'todo'" />
      <ConsoleView
        v-else-if="view === 'console'"
        :tab="consoleTab"
        @update:tab="consoleTab = $event"
      />
      <SettingsPanel v-else @logout="logout" />
    </main>
  </div>

  <FloatingTip />

  <div class="toast-stack">
    <div v-for="t in toasts" :key="t.id" class="toast" :class="t.type">{{ t.text }}</div>
  </div>
</template>

<style scoped>
.boot {
  min-height: 100vh;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 18px;
}
.shell {
  min-height: 100vh;
}
.content {
  /* 与顶栏同宽：style.css 的 --page-max 宽版布局（1600），
     各视图此前已由 style.css 的 #app .content 覆盖按此宽度渲染 */
  max-width: var(--page-max, 1600px);
  margin: 0 auto;
  padding: 22px var(--page-pad-x, 24px) 72px;
}
@media (max-width: 720px) {
  .content {
    padding: 16px 14px calc(56px + env(safe-area-inset-bottom));
  }
}
</style>
