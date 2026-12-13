<script setup lang="ts">
// GitHub 趋势榜弹窗：近一周/近一月 + 语言筛选，排行列表（头像/Star/Fork/语言/年龄/topics），
// 可一键加入监控。数据来自 GET /api/github/trending（后端缓存，刷新按钮带 refresh=1 回源）。
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { errorText, toast } from '../composables/useToast'
import {
  formatCountK,
  serviceApi,
  type TrendingItem,
  type TrendingPeriod,
} from '../service-api'
import { normalizeUrl } from '../utils'
import Modal from './Modal.vue'

const props = defineProps<{
  /** 已在监控的仓库 fullName 集合（小写）；不传则弹窗内自行拉取 */
  monitored?: Set<string>
}>()
const emit = defineEmits<{
  close: []
  /** 加入监控成功后通知父级同步列表 */
  added: [fullName: string]
}>()

const LANGUAGES = [
  '',
  'TypeScript',
  'JavaScript',
  'Python',
  'Go',
  'Rust',
  'Java',
  'C++',
  'C',
  'Swift',
  'Kotlin',
  'PHP',
  'Ruby',
]

/** 常见语言圆点色（GitHub linguist 近似色），未知语言用中性灰 */
const LANG_COLORS: Record<string, string> = {
  TypeScript: '#3178c6',
  JavaScript: '#f1e05a',
  Python: '#3572A5',
  Go: '#00ADD8',
  Rust: '#dea584',
  Java: '#b07219',
  'C++': '#f34b7d',
  C: '#555555',
  Swift: '#F05138',
  Kotlin: '#A97BFF',
  PHP: '#4F5D95',
  Ruby: '#701516',
  HTML: '#e34c26',
  CSS: '#663399',
  Shell: '#89e051',
  Vue: '#41b883',
  Dart: '#00B4AB',
  'C#': '#178600',
  Zig: '#ec915c',
  Lua: '#000080',
  Dockerfile: '#384d54',
}

const period = ref<TrendingPeriod>('week')
const language = ref('')
const items = ref<TrendingItem[]>([])
const updatedAt = ref('')
const staleError = ref('')
const loading = ref(true)
const refreshing = ref(false)
const loadError = ref('')
const adding = ref<string | null>(null)
const localMonitored = ref<Set<string>>(new Set())

/** 父级传入集合 ∪ 本弹窗刚加入的（父级刷新列表前也立即显示「已在监控」） */
const monitoredSet = computed(() => {
  if (!props.monitored) return localMonitored.value
  const s = new Set(props.monitored)
  for (const name of localMonitored.value) s.add(name)
  return s
})
const subtitle = computed(() =>
  period.value === 'week' ? '近一周新晋热门仓库，按 Star 排序' : '近一月新晋热门仓库，按 Star 排序',
)
const updatedText = computed(() => {
  if (!updatedAt.value) return ''
  const t = new Date(updatedAt.value).getTime()
  if (Number.isNaN(t)) return ''
  const min = Math.max(0, Math.floor((Date.now() - t) / 60000))
  return `更新于 ${min} 分钟前`
})

let requestSeq = 0

async function load(refresh = false) {
  const seq = ++requestSeq
  if (refresh) refreshing.value = true
  else loading.value = true
  try {
    const res = await serviceApi.githubTrending(period.value, language.value, refresh)
    if (seq !== requestSeq) return // 快速切换时丢弃过期响应
    items.value = res.items ?? []
    updatedAt.value = res.updatedAt ?? ''
    staleError.value = res.error ?? ''
    loadError.value = ''
  } catch (e) {
    if (seq !== requestSeq) return
    // 已有旧数据时保留列表，只提示；首次失败才整页报错
    if (items.value.length) staleError.value = errorText(e)
    else loadError.value = errorText(e)
  } finally {
    if (seq === requestSeq) {
      loading.value = false
      refreshing.value = false
    }
  }
}

function setPeriod(p: TrendingPeriod) {
  if (period.value === p) return
  period.value = p
  load()
}

function onLanguageChange() {
  load()
}

async function addToMonitor(item: TrendingItem) {
  adding.value = item.fullName
  try {
    const repo = await api.createRepo(item.fullName)
    const s = new Set(localMonitored.value)
    s.add(repo.fullName.toLowerCase())
    localMonitored.value = s
    emit('added', repo.fullName)
    toast.success(`已加入监控 ${repo.fullName}`)
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    adding.value = null
  }
}

/** 创建年龄：N天前（不足一天显示 今天） */
function ageText(createdAt: string): string {
  if (!createdAt) return ''
  const t = new Date(createdAt).getTime()
  if (Number.isNaN(t)) return ''
  const days = Math.floor((Date.now() - t) / 86400000)
  if (days <= 0) return '今天'
  return `${days} 天前`
}

function langColor(lang: string): string {
  return LANG_COLORS[lang] ?? 'var(--text-3)'
}

onMounted(() => {
  load()
  if (!props.monitored) {
    api
      .listRepos()
      .then((repos) => {
        localMonitored.value = new Set(repos.map((r) => r.fullName.toLowerCase()))
      })
      .catch(() => {})
  }
})
</script>

<template>
  <Modal wide title="GitHub趋势榜 - GitHub Trending" @close="emit('close')">
    <div class="trending-modal">
      <div class="toolbar">
        <div class="segmented" role="tablist" aria-label="时间范围">
          <button :class="{ active: period === 'week' }" @click="setPeriod('week')">近一周</button>
          <button :class="{ active: period === 'month' }" @click="setPeriod('month')">近一月</button>
        </div>
        <select
          v-model="language"
          class="lang-select"
          aria-label="语言"
          @change="onLanguageChange"
        >
          <option v-for="lang in LANGUAGES" :key="lang" :value="lang">
            {{ lang || '全部语言' }}
          </option>
        </select>
        <span class="spacer" />
        <span v-if="updatedText" class="faint small">{{ updatedText }}</span>
        <button class="btn btn-sm" :disabled="refreshing || loading" @click="load(true)">
          <span v-if="refreshing" class="spinner" />
          刷新
        </button>
      </div>
      <p class="faint small subtitle">{{ subtitle }}</p>

      <p v-if="staleError" class="notice">刷新失败，显示缓存数据：{{ staleError }}</p>

      <div v-if="loading" class="empty-state"><span class="spinner" /> 加载中…</div>
      <div v-else-if="loadError" class="empty-state">
        <p>趋势榜加载失败：{{ loadError }}</p>
        <button class="btn btn-sm" @click="load()">重试</button>
      </div>
      <div v-else-if="!items.length" class="empty-state">该条件下暂无热门仓库</div>
      <ol v-else class="rank-list">
        <li v-for="(item, i) in items" :key="item.fullName" class="rank-row">
          <span class="rank">{{ i + 1 }}</span>
          <img
            v-if="item.avatarUrl"
            :src="item.avatarUrl"
            class="avatar"
            alt=""
            loading="lazy"
            referrerpolicy="no-referrer"
          />
          <span v-else class="avatar avatar-fallback" aria-hidden="true">
            {{ item.fullName.charAt(0).toUpperCase() }}
          </span>
          <div class="rank-main">
            <div class="rank-head">
              <a :href="normalizeUrl(item.url) || undefined" target="_blank" rel="noopener" class="repo-link">
                {{ item.fullName }}
              </a>
              <span class="stars" title="Star">★ {{ formatCountK(item.stars) }}</span>
              <span class="forks" title="Fork">⑂ {{ formatCountK(item.forks) }}</span>
              <span class="spacer" />
              <button
                class="btn btn-sm add-btn"
                :disabled="
                  monitoredSet.has(item.fullName.toLowerCase()) || adding === item.fullName
                "
                @click="addToMonitor(item)"
              >
                <span v-if="adding === item.fullName" class="spinner" />
                {{ monitoredSet.has(item.fullName.toLowerCase()) ? '已在监控' : '加入监控' }}
              </button>
            </div>
            <p v-if="item.description" class="desc">{{ item.description }}</p>
            <div class="meta">
              <span v-if="item.language" class="meta-item">
                <span class="lang-dot" :style="{ background: langColor(item.language) }" />
                {{ item.language }}
              </span>
              <span v-if="ageText(item.createdAt)" class="meta-item">
                {{ ageText(item.createdAt) }}
              </span>
              <span
                v-for="topic in (item.topics ?? []).slice(0, 4)"
                :key="topic"
                class="topic-tag"
              >
                {{ topic }}
              </span>
            </div>
          </div>
        </li>
      </ol>
    </div>
  </Modal>
</template>

<style scoped>
.trending-modal {
  min-width: 0;
}
.toolbar {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.lang-select {
  padding: 7px 10px;
  border-radius: 999px;
  border: 1px solid var(--border-strong);
  background: var(--chip-bg);
  color: var(--text);
  font: inherit;
  font-size: 13.5px;
  min-height: 36px;
}
.spacer {
  flex: 1;
}
.subtitle {
  margin: 10px 0 12px;
}
.notice {
  margin: 0 0 12px;
  padding: 9px 12px;
  border-radius: var(--radius-sm);
  font-size: 13px;
  color: var(--amber);
  background: rgba(217, 119, 6, 0.1);
  border: 1px solid rgba(217, 119, 6, 0.35);
  word-break: break-all;
}
.rank-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-height: min(62vh, 640px);
  overflow-y: auto;
  overscroll-behavior: contain;
}
.rank-row {
  display: flex;
  gap: 12px;
  padding: 13px 14px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--chip-bg);
  align-items: flex-start;
}
.rank {
  flex: none;
  width: 22px;
  padding-top: 3px;
  text-align: right;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  color: var(--text-3);
}
.avatar {
  flex: none;
  width: 34px;
  height: 34px;
  border-radius: 9px;
  object-fit: cover;
  background: var(--surface-hover);
}
.avatar-fallback {
  display: flex;
  align-items: center;
  justify-content: center;
  font-weight: 700;
  color: var(--text-2);
  border: 1px solid var(--border);
}
.rank-main {
  flex: 1;
  min-width: 0;
}
.rank-head {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.repo-link {
  font-weight: 650;
  font-size: 15px;
  color: var(--text);
  word-break: break-all;
}
.repo-link:hover {
  color: var(--accent);
}
.stars {
  color: #d97706;
  font-size: 13px;
  font-weight: 650;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.forks {
  color: var(--text-3);
  font-size: 13px;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.add-btn {
  flex: none;
}
.desc {
  margin: 5px 0 0;
  font-size: 13.5px;
  line-height: 1.55;
  color: var(--text-2);
  word-break: break-word;
}
.meta {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  margin-top: 8px;
  font-size: 12.5px;
  color: var(--text-3);
}
.meta-item {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  white-space: nowrap;
}
.lang-dot {
  width: 9px;
  height: 9px;
  border-radius: 50%;
  flex: none;
}
.topic-tag {
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 12px;
  color: #2563eb;
  background: rgba(37, 99, 235, 0.12);
  white-space: nowrap;
}
@media (max-width: 720px) {
  .rank-list {
    max-height: 58vh;
  }
  .rank-row {
    padding: 11px 12px;
    gap: 9px;
  }
  .rank {
    width: 16px;
  }
  .avatar {
    width: 28px;
    height: 28px;
  }
  .add-btn {
    min-height: 36px;
  }
  .lang-select {
    min-height: 40px;
  }
}
</style>
