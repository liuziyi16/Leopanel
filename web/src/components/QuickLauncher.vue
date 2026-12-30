<script setup lang="ts">
import { useModalOverlay } from '../composables/useOverlay'
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import type { Card, Group } from '../types'
import { isImeComposing } from '../utils'
import { widgetApi } from '../widget-api'

/**
 * Ctrl/Cmd+K 快速启动器：模糊搜索卡片 / 分组 / 小组件 / 面板动作，
 * ↑↓ 选择、Enter 打开、Esc 关闭。卡片按其打开方式打开（HomeView 处理）。
 * 拼音匹配未做：无现成拼音库（前端仅 Vue 一个依赖），不引入半成品映射表。
 */
export interface LauncherAction {
  key: string
  label: string
  hint?: string
  keywords?: string
}

const props = defineProps<{
  cards: Card[]
  groups: Group[]
  actions: LauncherAction[]
}>()
const emit = defineEmits<{
  close: []
  'open-card': [card: Card]
  'goto-group': [group: Group]
  'goto-widgets': []
  action: [key: string]
}>()

interface Item {
  key: string
  kind: '卡片' | '分组' | '小组件' | '动作'
  label: string
  sub: string
  haystack: string
  run: () => void
}

const query = ref('')
const activeIndex = ref(0)
const inputEl = ref<HTMLInputElement | null>(null)
const listEl = ref<HTMLElement | null>(null)
const widgetItems = ref<Item[]>([])

onMounted(async () => {
  inputEl.value?.focus()
  // 小组件实例：标题来自 catalog，选中滚动到首页小组件区
  try {
    const [catalog, instances] = await Promise.all([
      widgetApi.catalog(),
      widgetApi.instances(),
    ])
    const names = new Map(catalog.map((c) => [c.id, c.name]))
    widgetItems.value = instances
      .filter((i) => i.enabled)
      .map((i) => {
        const label = names.get(i.widgetId) ?? i.widgetId
        return {
          key: `widget-${i.id}`,
          kind: '小组件' as const,
          label,
          sub: '首页小组件区',
          haystack: `${label} ${i.widgetId}`.toLowerCase(),
          run: () => emit('goto-widgets'),
        }
      })
  } catch {
    widgetItems.value = []
  }
})

const allItems = computed<Item[]>(() => {
  const groupName = new Map(props.groups.map((g) => [g.id, g.name]))
  const cardItems: Item[] = props.cards.map((c) => ({
    key: `card-${c.id}`,
    kind: '卡片',
    label: c.name,
    sub: [groupName.get(c.groupId), c.note].filter(Boolean).join(' · '),
    haystack:
      `${c.name} ${c.note} ${groupName.get(c.groupId) ?? ''} ${c.lanUrl} ${(c.otherUrls ?? []).join(' ')} ${(c.labelUrls ?? []).join(' ')} ${c.wanUrl} ${c.customUrl} ${c.containerName}`.toLowerCase(),
    run: () => emit('open-card', c),
  }))
  const groupItems: Item[] = props.groups.map((g) => ({
    key: `group-${g.id}`,
    kind: '分组',
    label: g.name,
    sub: '滚动到分组',
    haystack: g.name.toLowerCase(),
    run: () => emit('goto-group', g),
  }))
  const actionItems: Item[] = props.actions.map((a) => ({
    key: `action-${a.key}`,
    kind: '动作',
    label: a.label,
    sub: a.hint ?? '',
    haystack: `${a.label} ${a.keywords ?? ''}`.toLowerCase(),
    run: () => emit('action', a.key),
  }))
  return [...cardItems, ...groupItems, ...widgetItems.value, ...actionItems]
})

/** 模糊打分：子串 > 前缀 > 子序列；-1 = 不匹配 */
function fuzzyScore(query: string, haystack: string): number {
  const q = query.trim().toLowerCase()
  if (!q) return 0
  const idx = haystack.indexOf(q)
  if (idx === 0) return 1000 - haystack.length
  if (idx > 0) return 800 - idx
  let pos = 0
  let gaps = 0
  for (const ch of q) {
    const found = haystack.indexOf(ch, pos)
    if (found < 0) return -1
    gaps += found - pos
    pos = found + 1
  }
  return 400 - gaps
}

const results = computed<Item[]>(() => {
  const q = query.value.trim()
  if (!q) return allItems.value.slice(0, 30)
  return allItems.value
    .map((item) => ({ item, score: fuzzyScore(q, item.haystack) }))
    .filter((r) => r.score >= 0)
    .sort((a, b) => b.score - a.score)
    .slice(0, 30)
    .map((r) => r.item)
})

watch(results, () => (activeIndex.value = 0))

async function scrollActiveIntoView() {
  await nextTick()
  listEl.value
    ?.querySelector('.launcher-item.active')
    ?.scrollIntoView({ block: 'nearest' })
}

function move(delta: number) {
  const n = results.value.length
  if (!n) return
  activeIndex.value = (activeIndex.value + delta + n) % n
  void scrollActiveIntoView()
}

function pick(item: Item | undefined) {
  if (!item) return
  emit('close')
  item.run()
}

function onKeydown(e: KeyboardEvent) {
  if (isImeComposing(e)) return // IME 选词回车不触发打开/移动
  if (e.key === 'ArrowDown') {
    e.preventDefault()
    move(1)
  } else if (e.key === 'ArrowUp') {
    e.preventDefault()
    move(-1)
  } else if (e.key === 'Enter') {
    e.preventDefault()
    pick(results.value[activeIndex.value])
  }
  // Escape 由 useModalOverlay 的 Esc 栈处理（只关最上层）
}
const backdropEl = ref<HTMLElement | null>(null)
const overlay = useModalOverlay(() => emit('close'), backdropEl)
</script>

<template>
  <Teleport to="body">
    <div ref="backdropEl" class="quick-launcher-backdrop" @mousedown="overlay.onBackdropMouseDown" @mouseup="overlay.onBackdropMouseUp">
      <div class="quick-launcher" role="dialog" aria-modal="true" aria-label="快速打开">
        <input
          ref="inputEl"
          v-model="query"
          class="launcher-input"
          placeholder="搜索卡片、分组、小组件或动作…"
          autocomplete="off"
          @keydown="onKeydown"
        />
        <div ref="listEl" class="launcher-list" role="listbox">
          <button
            v-for="(item, i) in results"
            :key="item.key"
            type="button"
            class="launcher-item"
            :class="{ active: i === activeIndex }"
            role="option"
            :aria-selected="i === activeIndex"
            @mouseenter="activeIndex = i"
            @click="pick(item)"
          >
            <span class="launcher-kind">{{ item.kind }}</span>
            <span class="launcher-label">{{ item.label }}</span>
            <span v-if="item.sub" class="launcher-sub">{{ item.sub }}</span>
          </button>
          <p v-if="!results.length" class="launcher-empty">没有匹配「{{ query }}」的结果</p>
        </div>
        <p class="launcher-foot">↑↓ 选择 · Enter 打开 · Esc 关闭</p>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.quick-launcher-backdrop {
  position: fixed;
  inset: 0;
  z-index: 400;
  background: rgba(10, 10, 12, 0.42);
  backdrop-filter: blur(4px);
  -webkit-backdrop-filter: blur(4px);
  display: flex;
  justify-content: center;
  align-items: flex-start;
  padding: 12vh 16px 16px;
}
.quick-launcher {
  width: min(560px, 100%);
  border-radius: 16px;
  background: var(--popover-bg);
  border: 1px solid var(--border-strong);
  box-shadow: var(--shadow-lg);
  backdrop-filter: blur(20px) saturate(1.5);
  -webkit-backdrop-filter: blur(20px) saturate(1.5);
  overflow: hidden;
  animation: launcher-in 0.14s ease;
}
@keyframes launcher-in {
  from {
    opacity: 0;
    transform: translateY(-6px) scale(0.99);
  }
  to {
    opacity: 1;
    transform: none;
  }
}
.launcher-input {
  width: 100%;
  border: none;
  border-bottom: 1px solid var(--border);
  background: transparent;
  color: var(--text);
  font: inherit;
  font-size: 16px;
  padding: 15px 18px;
  outline: none;
}
.launcher-list {
  max-height: min(52vh, 440px);
  overflow-y: auto;
  padding: 6px;
}
.launcher-item {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  text-align: left;
  border: none;
  background: transparent;
  color: var(--text);
  font: inherit;
  font-size: 14.5px;
  padding: 9px 11px;
  border-radius: 10px;
  cursor: pointer;
}
.launcher-item.active {
  background: var(--accent-soft);
}
.launcher-kind {
  flex: none;
  font-size: 11.5px;
  color: var(--accent);
  border: 1px solid var(--accent);
  border-radius: 999px;
  padding: 0 7px;
  line-height: 1.7;
}
.launcher-label {
  font-weight: 600;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.launcher-sub {
  color: var(--text-3);
  font-size: 12.5px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.launcher-empty {
  margin: 14px;
  color: var(--text-3);
  font-size: 14px;
  text-align: center;
}
.launcher-foot {
  margin: 0;
  padding: 8px 14px;
  border-top: 1px solid var(--border);
  color: var(--text-3);
  font-size: 12px;
}
@media (max-width: 720px) {
  .quick-launcher-backdrop {
    padding: calc(10px + env(safe-area-inset-top)) 10px 10px;
  }
  .launcher-item {
    padding: 12px 11px;
  }
  .launcher-list {
    max-height: 62vh;
  }
}
</style>
