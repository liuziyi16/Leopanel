<script setup lang="ts">
import {
  computed,
  defineAsyncComponent,
  defineComponent,
  h,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
} from 'vue'
import { api, setUnauthorizedHandler } from './api'
import FloatingTip from './components/FloatingTip.vue'
import HomeView from './components/HomeView.vue'
import LoginView from './components/LoginView.vue'
import Logo from './components/Logo.vue'
import TopBar, { type TopBarView } from './components/TopBar.vue'
/* 控制台/设置/待办懒加载：首屏只解析首页代码，切过去才拉对应 chunk。
 * A4：chunk 加载失败显示错误+重试（刷新保 hash 位置），不白屏。 */
const AsyncLoadError = defineComponent({
  setup() {
    return () =>
      h('div', { class: 'empty-state load-failed' }, [
        '页面加载失败（网络中断或版本更新），请重试。',
        h('div', { style: 'margin-top: 12px' }, [
          h(
            'button',
            { class: 'btn', onClick: () => window.location.reload() },
            '重新加载',
          ),
        ]),
      ])
  },
})
const asyncView = (loader: () => Promise<unknown>) =>
  defineAsyncComponent({
    loader: loader as never,
    errorComponent: AsyncLoadError,
    timeout: 30000,
  })
const ConsoleView = asyncView(() => import('./components/ConsoleView.vue'))
const SettingsPanel = asyncView(() => import('./components/SettingsPanel.vue'))
const TodoView = asyncView(() => import('./components/TodoView.vue'))
import { initNetwork } from './composables/useNetwork'
import { setTheme } from './composables/useTheme'
import { setPanelSettings, setSiteBranding } from './composables/useSettings'
import { applyWallpaper } from './composables/useWallpaper'
import { errorText, toast, toasts } from './composables/useToast'
import {
  currentLeaveGuard,
  formatHash,
  parseHash,
  sameRoute,
  type ConsoleTab,
  type Route,
} from './router'

const phase = ref<'loading' | 'login' | 'app'>('loading')
const initialized = ref(true)
/* Hash 路由单一数据源：route 只由 location.hash 驱动（见 router.ts）。
 * 顶栏/快捷动作只写 hash；返回/前进/刷新/深链都走同一条 hashchange 路径。 */
const route = ref<Route>({ view: 'home' })
const view = computed<TopBarView>(() => route.value.view)
const consoleTab = computed<ConsoleTab>(() =>
  route.value.view === 'console' ? route.value.tab : lastConsoleTab.value,
)
/* 顶栏点「控制台」回上次子页（路由化前的保留语义）；#/console 深链用默认子页 */
const lastConsoleTab = ref<ConsoleTab>('certs')
/* 首页 KeepAlive 保活：切控制台/设置再回来不重挂、不重拉、滚动位置保留。
 * sessionEpoch 在登出时递增，强制丢弃缓存的首页（防换账号串数据）。 */
const sessionEpoch = ref(0)
let homeScrollY = 0

function applyRoute(next: Route) {
  if (route.value.view === 'home' && next.view !== 'home') homeScrollY = window.scrollY
  route.value = next
  if (next.view === 'console') lastConsoleTab.value = next.tab
  if (next.view === 'home') void nextTick(() => window.scrollTo(0, homeScrollY))
}

/** 设置页有未保存改动时离开需确认（不自动保存）；返回是否放行。 */
let leaveConfirmPending = false
async function confirmLeaveIfDirty(target: Route): Promise<boolean> {
  if (route.value.view !== 'settings' || target.view === 'settings') return true
  const guard = currentLeaveGuard()
  if (!guard || !guard.isDirty()) return true
  if (leaveConfirmPending) return false
  leaveConfirmPending = true
  try {
    return await guard.confirmLeave()
  } finally {
    leaveConfirmPending = false
  }
}

/** 程序化导航：先过离开守卫（此时 hash 未动，取消不产生历史），再写 hash。 */
async function requestNavigate(target: Route) {
  if (sameRoute(route.value, target)) return
  if (!(await confirmLeaveIfDirty(target))) return
  const hash = formatHash(target)
  if (window.location.hash === hash) applyRoute(target)
  else window.location.hash = hash // hashchange 统一 apply
}

function navigate(v: TopBarView) {
  void requestNavigate(
    v === 'console' ? { view: 'console', tab: lastConsoleTab.value } : { view: v },
  )
}

function goConsole(tab: ConsoleTab) {
  void requestNavigate({ view: 'console', tab })
}

/**
 * hashchange（返回/前进/手动改 hash/程序化写 hash 的回声）：
 * - 未登录时忽略，登录成功后 enterApp 按当前 hash 落目标页（深链）；
 * - 未知 hash 回首页并 replaceState 修正当前条目，不白屏、不加历史；
 * - 离开脏设置页：先 replaceState 把 hash 恢复为设置页（不产生多余
 *   历史，视图不动），弹窗确认放弃后才真正写目标 hash。
 */
async function onHashChange() {
  if (phase.value !== 'app') return
  const parsed = parseHash(window.location.hash)
  const target: Route = parsed ?? { view: 'home' }
  if (sameRoute(route.value, target)) {
    if (!parsed) history.replaceState(null, '', formatHash(route.value))
    return
  }
  if (route.value.view === 'settings' && target.view !== 'settings') {
    const guard = currentLeaveGuard()
    if (guard?.isDirty()) {
      history.replaceState(null, '', formatHash(route.value))
      if (!(await confirmLeaveIfDirty(target))) return
      window.location.hash = formatHash(target)
      return
    }
  }
  if (!parsed) history.replaceState(null, '', formatHash(target))
  applyRoute(target)
}

async function enterApp() {
  phase.value = 'app'
  // 深链直达：按当前 hash 落页；未知 hash 回首页并修正
  const parsed = parseHash(window.location.hash)
  if (!parsed) history.replaceState(null, '', '#/')
  applyRoute(parsed ?? { view: 'home' })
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
  window.addEventListener('hashchange', onHashChange)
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
onBeforeUnmount(() => window.removeEventListener('hashchange', onHashChange))

async function logout() {
  try {
    await api.logout()
  } catch {
    // 退出失败也回到登录页
  }
  initialized.value = true
  sessionEpoch.value++
  homeScrollY = 0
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
    <TopBar :view="view" @navigate="navigate" />

    <main class="content">
      <KeepAlive :key="sessionEpoch" include="HomeView">
        <HomeView
          v-if="view === 'home'"
          @navigate-console="goConsole"
          @open-todos="navigate('todo')"
          @navigate-settings="navigate('settings')"
        />
      </KeepAlive>
      <TodoView v-if="view === 'todo'" />
      <ConsoleView
        v-if="view === 'console'"
        :tab="consoleTab"
        @update:tab="goConsole($event)"
      />
      <SettingsPanel v-if="view === 'settings'" @logout="logout" />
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
