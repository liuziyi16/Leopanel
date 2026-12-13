<script setup lang="ts">
import CertsTab from './console/CertsTab.vue'
import GithubTab from './console/GithubTab.vue'
import PortsTab from './console/PortsTab.vue'

export type ConsoleTab = 'certs' | 'github' | 'ports'

defineProps<{ tab: ConsoleTab }>()
const emit = defineEmits<{ 'update:tab': [tab: ConsoleTab] }>()

const tabs: { value: ConsoleTab; label: string }[] = [
  { value: 'certs', label: '证书监控' },
  { value: 'github', label: 'GitHub 发布' },
  { value: 'ports', label: '端口清单' },
]
</script>

<template>
  <div>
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
    <CertsTab v-if="tab === 'certs'" />
    <GithubTab v-else-if="tab === 'github'" />
    <PortsTab v-else />
  </div>
</template>

<style scoped>
.page-title {
  font-size: 24px;
  margin: 10px 0 16px;
}
.tab-bar {
  display: flex;
  gap: 4px;
  border-bottom: 1px solid var(--border);
  margin-bottom: 20px;
}
.tab-btn {
  border: none;
  background: transparent;
  color: var(--text-2);
  font-size: 15px;
  padding: 9px 16px;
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
</style>
