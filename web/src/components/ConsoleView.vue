<script setup lang="ts">
import { onErrorCaptured, ref, watch } from 'vue'
import CertsTab from './console/CertsTab.vue'
import DeadLinksTab from './console/DeadLinksTab.vue'
import GithubTab from './console/GithubTab.vue'
import NotificationsTab from './console/NotificationsTab.vue'
import PortsTab from './console/PortsTab.vue'
import UsageTab from './console/UsageTab.vue'

export type ConsoleTab =
  | 'notifications'
  | 'usage'
  | 'certs'
  | 'github'
  | 'ports'
  | 'deadlinks'

const props = defineProps<{ tab: ConsoleTab }>()
const emit = defineEmits<{ 'update:tab': [tab: ConsoleTab] }>()

/* 错误边界：任一页签渲染抛错只显示本区错误+重试，不整页白屏。 */
const tabError = ref('')
const remountKey = ref(0)
onErrorCaptured((err) => {
  tabError.value = err instanceof Error ? err.message : String(err)
  return false
})
watch(
  () => props.tab,
  () => {
    tabError.value = ''
  },
)
function retryTab() {
  tabError.value = ''
  remountKey.value++
}

const tabs: { value: ConsoleTab; label: string }[] = [
  { value: 'notifications', label: '通知中心' },
  { value: 'usage', label: '用量查询' },
  { value: 'certs', label: '证书监控' },
  { value: 'github', label: 'GitHub 发布' },
  { value: 'ports', label: '端口清单' },
  { value: 'deadlinks', label: '死链检测' },
]
</script>

<template>
  <div>
    <div class="console-head text-panel">
    <h1 class="page-title">控制台</h1>
    <div class="tab-bar">
      <button
        v-for="t in tabs"
        :key="t.value"
        class="tab-btn"
        :class="{ active: tab === t.value }"
        @click="emit('update:tab', t.value)"
      >
        {{ t.label }}
      </button>
    </div>
    </div>
    <div v-if="tabError" class="tab-error glass">
      <p>该页签渲染出错：{{ tabError }}</p>
      <button class="btn" @click="retryTab">重新加载</button>
    </div>
    <div v-else :key="remountKey">
      <NotificationsTab v-if="tab === 'notifications'" />
      <UsageTab v-else-if="tab === 'usage'" />
      <CertsTab v-else-if="tab === 'certs'" />
      <GithubTab v-else-if="tab === 'github'" />
      <PortsTab v-else-if="tab === 'ports'" />
      <DeadLinksTab v-else />
    </div>
  </div>
</template>

<style scoped>
.console-head {
  padding: 4px 16px 0;
  margin-bottom: 20px;
}
.page-title {
  font-size: 24px;
  margin: 10px 0 8px;
}
.tab-error {
  padding: 22px;
  border-radius: var(--radius-sm);
  color: var(--red);
  font-size: 14px;
}
.tab-error p {
  margin: 0 0 14px;
  word-break: break-word;
}
.tab-bar {
  display: flex;
  gap: 4px;
  overflow-x: auto;
  scrollbar-width: none;
  -webkit-overflow-scrolling: touch;
  border-bottom: 1px solid var(--border);
}
.tab-btn {
  border: none;
  background: transparent;
  color: color-mix(in srgb, var(--text) 72%, transparent);
  font-weight: 550;
  font-size: 15px;
  padding: 9px 16px;
  min-height: 44px;
  white-space: nowrap;
  flex: none;
  border-bottom: 2px solid transparent;
  margin-bottom: -1px;
  transition: color 0.15s ease, border-color 0.15s ease;
}
.tab-btn:hover {
  color: var(--text);
}
.tab-btn.active {
  color: var(--text);
  font-weight: 650;
  border-bottom-color: var(--accent);
}
@media (max-width: 720px) {
  .page-title {
    font-size: 21px;
  }
  .tab-btn {
    padding: 9px 12px;
    font-size: 14.5px;
  }
}
</style>
