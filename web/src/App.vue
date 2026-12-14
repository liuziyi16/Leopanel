<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, setUnauthorizedHandler } from './api'
import ConsoleView, { type ConsoleTab } from './components/ConsoleView.vue'
import HomeView from './components/HomeView.vue'
import LoginView from './components/LoginView.vue'
import Logo from './components/Logo.vue'
import SettingsPanel from './components/SettingsPanel.vue'
import TodoView from './components/TodoView.vue'
import { initNetwork } from './composables/useNetwork'
import { setTheme } from './composables/useTheme'
import { setPanelSettings, setSiteBranding, siteBranding } from './composables/useSettings'
import { applyWallpaper } from './composables/useWallpaper'
import { errorText, toast, toasts } from './composables/useToast'

type View = 'home' | 'todo' | 'console' | 'settings'

const phase = ref<'loading' | 'login' | 'app'>('loading')
const initialized = ref(true)
const view = ref<View>('home')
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

/* 顶栏单字页签：悬停 title / aria-label 展示全称，给搜索与内外网/编辑腾一行 */
const navItems: { value: View; label: string; short: string }[] = [
  { value: 'home', label: '首页', short: '首' },
  { value: 'todo', label: '待办', short: '待' },
  { value: 'console', label: '控制台', short: '控' },
  { value: 'settings', label: '设置', short: '设' },
]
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
    <header class="topbar">
      <div class="topbar-inner">
        <button class="brand" :title="siteBranding.title" @click="view = 'home'">
          <Logo :size="28" />
          <span>{{ siteBranding.title }}</span>
        </button>
        <!-- 首页控件（搜索/内外网/编辑）由 HomeView Teleport 进顶栏，与页签同一行；
             非首页时 HomeView 卸载，槽位自动为空 -->
        <div id="topbar-search" class="topbar-slot topbar-search-slot"></div>
        <div id="topbar-actions" class="topbar-slot topbar-actions-slot"></div>
        <nav class="main-nav" aria-label="主导航">
          <button
            v-for="item in navItems"
            :key="item.value"
            :class="{ active: view === item.value }"
            :title="item.label"
            :aria-label="item.label"
            :aria-current="view === item.value ? 'page' : undefined"
            @click="view = item.value"
          >
            {{ item.short }}
          </button>
        </nav>
      </div>
    </header>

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
.topbar {
  position: sticky;
  top: 0;
  z-index: 60;
  background: var(--surface);
  backdrop-filter: blur(16px) saturate(1.4);
  -webkit-backdrop-filter: blur(16px) saturate(1.4);
  border-bottom: 1px solid var(--border);
}
.topbar-inner {
  max-width: 1180px;
  margin: 0 auto;
  padding: 8px 24px;
  display: flex;
  align-items: center;
  gap: 12px;
}
.topbar-slot {
  display: flex;
  align-items: center;
  min-width: 0;
}
.topbar-search-slot {
  flex: 1 1 auto;
  justify-content: flex-start;
  min-width: 180px;
}
.topbar-actions-slot {
  flex: none;
}
.brand {
  display: inline-flex;
  align-items: center;
  gap: 9px;
  border: none;
  background: transparent;
  color: var(--text);
  font-size: 16.5px;
  font-weight: 700;
  padding: 2px;
}
.main-nav {
  display: flex;
  gap: 2px;
  background: var(--chip-bg);
  border-radius: 999px;
  padding: 3px;
}
.main-nav {
  flex: none;
  margin-left: auto;
}
.main-nav button {
  border: none;
  background: transparent;
  color: var(--text-2);
  border-radius: 999px;
  width: 38px;
  height: 34px;
  padding: 0;
  font-size: 14.5px;
  transition: background 0.15s ease, color 0.15s ease;
}
.main-nav button.active {
  background: var(--surface-solid);
  color: var(--text);
  font-weight: 600;
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.12);
}
.content {
  max-width: 1180px;
  margin: 0 auto;
  padding: 26px 24px 70px;
}
.brand {
  flex: none;
}
.brand span {
  max-width: 180px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
/* 中屏先藏站点名（Logo+title 兜底），保顶栏一行不挤 */
@media (max-width: 1240px) {
  .brand span {
    display: none;
  }
}
@media (max-width: 720px) {
  /* 手机顶栏两行：首行 Logo+单字页签+内外网/编辑，次行搜索整行（触控 ≥40px） */
  .topbar-inner {
    padding: calc(8px + env(safe-area-inset-top)) 14px 8px;
    gap: 8px;
    flex-wrap: wrap;
  }
  .content {
    padding: 18px 14px calc(56px + env(safe-area-inset-bottom));
  }
  .brand {
    min-width: 40px;
    min-height: 44px;
    justify-content: center;
  }
  .main-nav button {
    width: 40px;
    height: 40px;
    font-size: 15px;
  }
  .main-nav {
    margin-left: auto;
    order: 2;
  }
  .brand { order: 1; }
  .topbar-actions-slot {
    order: 3;
  }
  .topbar-search-slot {
    order: 10;
    flex: 1 1 100%;
  }
}
</style>
