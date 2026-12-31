<script setup lang="ts">
// GitHub 趋势榜：近一周/一月新晋热门仓库（后端 githubmon 30min 缓存，
// 与控制台趋势发现同源）。点击行打开详情弹窗（简介/Star/最新发布，
// 可进入项目首页或一键加入发布监控）。
import { computed, ref } from 'vue'
import type { TrendingItem } from '../../service-api'
import type { WidgetInstance } from '../../widget-api'
import { formatStars } from '../../utils'
import GithubRepoDetailModal from './GithubRepoDetailModal.vue'
import WidgetShell from './WidgetShell.vue'

interface TrendingData {
  items: TrendingItem[]
  updatedAt?: string
  period?: string
  language?: string
  error?: string
  note?: string
}

const props = defineProps<{
  instance: WidgetInstance
  data: TrendingData | null
  loading: boolean
  error: string
}>()
const emit = defineEmits<{ refresh: [] }>()

const limit = computed(() => {
  const n = Number(props.instance.params.limit)
  return Number.isFinite(n) && n >= 3 ? Math.min(20, n) : 10
})
const items = computed(() => (props.data?.items ?? []).slice(0, limit.value))
const periodLabel = computed(() =>
  props.data?.period === 'week' ? '近一周' : '近一月',
)
const status = computed<'ok' | 'warn' | 'none'>(() =>
  props.data?.error ? 'warn' : items.value.length ? 'ok' : 'none',
)

const selected = ref<TrendingItem | null>(null)
</script>

<template>
  <WidgetShell
    :class="`size-${instance.size.replace('x', '-')}`"
    title="GitHub 趋势榜"
    :status="status"
    :loading="loading"
    :error="error"
    @refresh="emit('refresh')"
  >
    <template v-if="data">
      <div class="meta faint small">
        <span>{{ periodLabel }}<template v-if="data.language"> · {{ data.language }}</template></span>
        <span v-if="data.error" class="chip amber" :title="data.error">上次数据</span>
      </div>
      <div v-if="items.length" class="rows">
        <button
          v-for="(item, i) in items"
          :key="item.fullName"
          class="row"
          :data-float-tip="item.description || item.fullName"
          @click="selected = item"
        >
          <span class="rank faint">{{ i + 1 }}</span>
          <span class="main">
            <span class="name mono">{{ item.fullName }}</span>
            <span v-if="item.description" class="desc muted">{{ item.description }}</span>
          </span>
          <span v-if="item.language && !data.language" class="chip lang">{{ item.language }}</span>
          <span class="stars">★ {{ formatStars(item.stars) }}</span>
        </button>
      </div>
      <div v-else class="empty small muted">
        {{ data.note || data.error || '暂时没有趋势数据，稍后刷新看看。' }}
      </div>
    </template>
    <div v-else class="faint small">加载中…</div>
    <GithubRepoDetailModal v-if="selected" :item="selected" @close="selected = null" />
  </WidgetShell>
</template>

<style scoped>
.meta {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 6px;
}
.rows {
  display: flex;
  flex-direction: column;
  overflow-y: auto;
  min-height: 0;
  overscroll-behavior: contain;
  scrollbar-width: none;
}
.rows::-webkit-scrollbar {
  display: none;
}
.row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 4px;
  border: none;
  border-bottom: 1px solid var(--border);
  background: transparent;
  color: inherit;
  text-align: left;
  cursor: pointer;
  min-width: 0;
}
.row:last-child {
  border-bottom: none;
}
.row:hover {
  background: var(--chip-bg);
}
.rank {
  flex: none;
  width: 18px;
  text-align: center;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
.main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 1px;
}
.name {
  font-size: 13px;
  font-weight: 650;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.desc {
  font-size: 12px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.lang {
  flex: none;
}
.stars {
  flex: none;
  font-size: 12.5px;
  font-weight: 650;
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.empty {
  flex: 1;
  display: flex;
  align-items: center;
}
.size-1-1 .desc,
.size-1-1 .lang {
  display: none;
}
@media (max-width: 760px) {
  .row {
    min-height: 44px;
    padding: 6px 2px;
  }
  .rows {
    max-height: 324px;
  }
  .lang {
    display: none;
  }
}
</style>
