<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api } from '../../api'
import { errorText, toast } from '../../composables/useToast'
import { serviceApi, type TrendingItem } from '../../service-api'
import { widgetApi } from '../../widget-api'
import type { GithubRepo } from '../../types'
import { formatDate, formatStars, normalizeUrl, relativeTime, storageGet, storageSet } from '../../utils'
import ConfirmDialog from '../ConfirmDialog.vue'
import GithubTrendingModal from '../GithubTrendingModal.vue'

const repos = ref<GithubRepo[]>([])
const trending = ref<TrendingItem[]>([])
const showTrendingModal = ref(false)
const loading = ref(true)
/* A4：首载失败与空数据区分；已有数据时刷新失败保留列表 + stale 横幅 */
const loadError = ref('')
const trendingError = ref('')
const loadedOnce = ref(false)
const refreshing = ref(false)
const adding = ref(false)
const newRepo = ref('')
const expanded = ref<Set<number>>(new Set())
const expandedBody = ref<Set<string>>(new Set())
const pendingDelete = ref<GithubRepo | null>(null)
const deleting = ref(false)
const addingTrending = ref<string | null>(null)
const containerNames = ref<string[]>([])
const bindingDraft = ref<Record<number, { containerName: string; versionOverride: string }>>({})
const savingBinding = ref<number | null>(null)

/* 分组折叠：发布监控 / 热门发现各自可折叠，状态持久化 */
const monitorCollapsed = ref(storageGet('leopanel-github-monitor-collapsed') === '1')
const trendingCollapsed = ref(storageGet('leopanel-github-trending-collapsed') === '1')
function toggleMonitor() {
  monitorCollapsed.value = !monitorCollapsed.value
  storageSet('leopanel-github-monitor-collapsed', monitorCollapsed.value ? '1' : '0')
}
function toggleTrending() {
  trendingCollapsed.value = !trendingCollapsed.value
  storageSet('leopanel-github-trending-collapsed', trendingCollapsed.value ? '1' : '0')
}

/* 监控排序：拖拽（桌面）+ 上下移（触屏兜底），顺序持久化到服务端 sort */
const dragId = ref<number | null>(null)
const dropTarget = ref<{ id: number; pos: 'before' | 'after' } | null>(null)
async function persistOrder() {
  repos.value.forEach((r, i) => (r.sort = i))
  try {
    await api.reorderRepos(repos.value.map((r) => r.id))
  } catch (e) {
    toast.error(`排序保存失败：${errorText(e)}`)
    load()
  }
}
async function moveBy(repo: GithubRepo, delta: number) {
  const list = [...repos.value]
  const from = list.findIndex((r) => r.id === repo.id)
  const to = from + delta
  if (from < 0 || to < 0 || to >= list.length) return
  const [moved] = list.splice(from, 1)
  list.splice(to, 0, moved)
  repos.value = list
  await persistOrder()
}
function onDragStart(repo: GithubRepo, e: DragEvent) {
  dragId.value = repo.id
  e.dataTransfer?.setData('text/plain', `repo:${repo.id}`)
  if (e.dataTransfer) e.dataTransfer.effectAllowed = 'move'
}
function onDragOver(repo: GithubRepo, e: DragEvent) {
  if (dragId.value === null || dragId.value === repo.id) return
  e.preventDefault()
  const rect = (e.currentTarget as HTMLElement).getBoundingClientRect()
  dropTarget.value = { id: repo.id, pos: e.clientY < rect.top + rect.height / 2 ? 'before' : 'after' }
  if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'
}
async function onDrop(repo: GithubRepo, e: DragEvent) {
  e.preventDefault()
  const draggedId = dragId.value
  const pos = dropTarget.value?.id === repo.id ? dropTarget.value.pos : 'before'
  dragId.value = null
  dropTarget.value = null
  if (draggedId === null || draggedId === repo.id) return
  const dragged = repos.value.find((r) => r.id === draggedId)
  if (!dragged) return
  const list = repos.value.filter((r) => r.id !== draggedId)
  let insertAt = list.findIndex((r) => r.id === repo.id)
  if (insertAt < 0) insertAt = list.length
  else if (pos === 'after') insertAt += 1
  list.splice(insertAt, 0, dragged)
  repos.value = list
  await persistOrder()
}
function clearDrag() {
  dragId.value = null
  dropTarget.value = null
}

const monitored = computed(() => new Set(repos.value.map((r) => r.fullName.toLowerCase())))

async function load() {
  if (!loadedOnce.value) loading.value = true
  try {
    const [r, t] = await Promise.all([
      api.listRepos(),
      serviceApi
        .githubTrending('week')
        .then((res) => {
          trendingError.value = ''
          return res.items ?? []
        })
        .catch((e) => {
          // 趋势榜失败不冒充「没有热门仓库」：保留旧数据并在该区报错
          trendingError.value = errorText(e)
          return trending.value
        }),
    ])
    repos.value = r
    trending.value = t
    loadedOnce.value = true
    loadError.value = ''
    widgetApi
      .containers()
      .then((res) => (containerNames.value = res.containers.map((c) => c.name).sort()))
      .catch(() => {})
  } catch (e) {
    loadError.value = errorText(e)
  } finally {
    loading.value = false
  }
  // 方案口径：进页清零新版标记（本次视图仍能看到红点，下次进入清掉）
  api.seenGithub().catch(() => {})
}
onMounted(load)

async function refreshAll() {
  refreshing.value = true
  try {
    const r = await api.refreshGithub()
    repos.value = await api.listRepos()
    if (r.refreshed) toast.success('已刷新')
    else toast.info('刚刷新过，1 分钟内不重复拉取')
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    refreshing.value = false
  }
}

async function addRepo(fullName: string) {
  const name = fullName.trim()
  if (!/^[\w.-]+\/[\w.-]+$/.test(name)) {
    toast.info('格式应为 owner/repo，如 vuejs/core')
    return
  }
  adding.value = true
  try {
    const repo = await api.createRepo(name)
    repos.value.push(repo)
    newRepo.value = ''
    toast.success(`已加入监控 ${repo.fullName}`)
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    adding.value = false
  }
}

async function addTrending(t: TrendingItem) {
  addingTrending.value = t.fullName
  try {
    const repo = await api.createRepo(t.fullName)
    repos.value.push(repo)
    toast.success(`已加入监控 ${repo.fullName}`)
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    addingTrending.value = null
  }
}

/** 趋势榜弹窗里加入监控后，同步刷新监控列表 */
async function onTrendingAdded() {
  try {
    repos.value = await api.listRepos()
  } catch {
    // 列表刷新失败不打扰，弹窗内已提示加入成功
  }
}

async function toggleEnabled(repo: GithubRepo) {
  const next = !repo.enabled
  repo.enabled = next
  try {
    await api.setRepoEnabled(repo.id, next)
  } catch (e) {
    repo.enabled = !next
    toast.error(errorText(e))
  }
}

async function confirmDelete() {
  if (!pendingDelete.value) return
  deleting.value = true
  try {
    await api.deleteRepo(pendingDelete.value.id)
    repos.value = repos.value.filter((r) => r.id !== pendingDelete.value?.id)
    pendingDelete.value = null
    toast.success('已移除')
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    deleting.value = false
  }
}

function lagText(repo: GithubRepo): string {
  if (!repo.currentVersion) return ''
  const cur = `当前 ${repo.currentVersion}`
  if (repo.currentSource === 'revision') return `${cur} · 上游参考`
  if (repo.lagCount === null) return `${cur} · 落后无法确定`
  if (repo.lagCount === 0) return `${cur} · 已最新`
  return `${cur} · 落后 ${repo.lagCapped ? '≥' : ''}${repo.lagCount} 版`
}

function draftOf(repo: GithubRepo) {
  if (!bindingDraft.value[repo.id]) {
    bindingDraft.value[repo.id] = {
      containerName: repo.containerName ?? '',
      versionOverride: repo.versionOverride ?? '',
    }
  }
  return bindingDraft.value[repo.id]
}

async function saveBinding(repo: GithubRepo) {
  const draft = draftOf(repo)
  savingBinding.value = repo.id
  try {
    const updated = await api.updateRepoBinding(
      repo.id,
      draft.containerName,
      draft.versionOverride.trim(),
    )
    const idx = repos.value.findIndex((r) => r.id === repo.id)
    if (idx >= 0) repos.value[idx] = updated
    delete bindingDraft.value[repo.id]
    toast.success('已保存版本绑定')
  } catch (e) {
    toast.error(errorText(e))
  } finally {
    savingBinding.value = null
  }
}

function toggleExpanded(id: number) {
  const s = new Set(expanded.value)
  if (s.has(id)) s.delete(id)
  else s.add(id)
  expanded.value = s
}

function toggleBody(key: string) {
  const s = new Set(expandedBody.value)
  if (s.has(key)) s.delete(key)
  else s.add(key)
  expandedBody.value = s
}
</script>

<template>
  <div>
    <!-- 添加/全部刷新/趋势榜吸顶：仓库列表很长时不用滚回顶部 -->
    <form class="add-bar sticky-bar" @submit.prevent="addRepo(newRepo)">
      <input v-model="newRepo" placeholder="添加仓库，格式 owner/repo，如 vuejs/core" class="grow mono" />
      <button type="submit" class="btn btn-primary" :disabled="adding">
        <span v-if="adding" class="spinner" />
        加入监控
      </button>
      <button type="button" class="btn" :disabled="refreshing" @click="refreshAll">
        <span v-if="refreshing" class="spinner" />
        全部刷新
      </button>
      <button type="button" class="btn" @click="showTrendingModal = true">★ 趋势榜</button>
    </form>

    <div class="section-title-row text-panel">
      <button class="section-title-btn" :aria-expanded="!monitorCollapsed" @click="toggleMonitor">
        <h2>发布监控</h2>
        <span class="chip">{{ repos.length }}</span>
        <span class="chevron" :class="{ folded: monitorCollapsed }" aria-hidden="true">▾</span>
      </button>
      <span class="faint small">拖 ⠿ 或 ↑↓ 排序</span>
    </div>
    <div v-if="loading" class="empty-state"><span class="spinner" /> 加载中…</div>
    <div v-else-if="loadError && !loadedOnce" class="empty-state load-failed">
      仓库列表加载失败：{{ loadError }}
      <div style="margin-top: 12px"><button class="btn" @click="load">重试</button></div>
    </div>
    <template v-else>
    <p v-if="loadError" class="stale-banner">
      <span>刷新失败（{{ loadError }}），下方为上次数据，可能已过期。</span>
      <button class="btn btn-sm" @click="load">重试</button>
    </p>
    <div v-if="!repos.length" class="empty-state">还没有监控的仓库</div>
    <div v-else-if="!monitorCollapsed" class="repo-list">
      <article
        v-for="repo in repos"
        :key="repo.id"
        class="repo-card glass"
        :class="{
          disabled: !repo.enabled,
          dragging: dragId === repo.id,
          'drop-before': dropTarget?.id === repo.id && dropTarget.pos === 'before',
          'drop-after': dropTarget?.id === repo.id && dropTarget.pos === 'after',
        }"
        @dragover="onDragOver(repo, $event)"
        @drop="onDrop(repo, $event)"
      >
        <div class="repo-head" @click="toggleExpanded(repo.id)">
          <span
            class="drag-grip"
            title="拖动排序"
            draggable="true"
            @click.stop
            @dragstart="onDragStart(repo, $event)"
            @dragend="clearDrag"
          >⠿</span>
          <span v-if="repo.isNew" class="new-dot" title="有新版本" />
          <span class="repo-name mono">{{ repo.fullName }}</span>
          <span v-if="repo.latestTag" class="chip green">{{ repo.latestTag }}</span>
          <span
            v-if="lagText(repo)"
            class="chip"
            :class="repo.lagCount && repo.lagCount > 0 ? 'amber' : ''"
            :title="repo.containerName ? `绑定容器 ${repo.containerName}` : '手动填写的当前版本'"
          >{{ lagText(repo) }}</span>
          <span v-if="repo.latestAt" class="faint small">
            {{ formatDate(repo.latestAt) }} · {{ relativeTime(repo.latestAt) }}
          </span>
          <span class="spacer" />
          <button class="icon-btn" title="上移" aria-label="上移" @click.stop="moveBy(repo, -1)">↑</button>
          <button class="icon-btn" title="下移" aria-label="下移" @click.stop="moveBy(repo, 1)">↓</button>
          <button
            class="switch"
            :class="{ on: repo.enabled }"
            :title="repo.enabled ? '已启用轮询，点击停用' : '已停用，点击启用'"
            @click.stop="toggleEnabled(repo)"
          />
          <button class="icon-btn danger" title="移除" @click.stop="pendingDelete = repo">
            ✕
          </button>
          <span class="chevron" :class="{ open: expanded.has(repo.id) }">▾</span>
        </div>
        <p v-if="repo.lastError" class="repo-error">拉取失败：{{ repo.lastError }}</p>

        <div v-if="expanded.has(repo.id)" class="releases">
          <div class="binding-row">
            <label class="binding-field">
              <span class="faint small">绑定容器（解析当前版本）</span>
              <select v-model="draftOf(repo).containerName">
                <option value="">未绑定</option>
                <option
                  v-if="draftOf(repo).containerName && !containerNames.includes(draftOf(repo).containerName)"
                  :value="draftOf(repo).containerName"
                >{{ draftOf(repo).containerName }}（不存在）</option>
                <option v-for="name in containerNames" :key="name" :value="name">{{ name }}</option>
              </select>
            </label>
            <label class="binding-field">
              <span class="faint small">手动当前版本（优先）</span>
              <input v-model="draftOf(repo).versionOverride" placeholder="如 2.0.2，留空自动" class="mono" />
            </label>
            <button class="btn btn-sm" :disabled="savingBinding === repo.id" @click="saveBinding(repo)">
              <span v-if="savingBinding === repo.id" class="spinner" />
              保存
            </button>
          </div>
          <div v-if="!repo.releases.length" class="faint small">暂无 Release 记录</div>
          <div v-for="rel in repo.releases.slice(0, 10)" :key="rel.tag" class="release">
            <div class="release-head">
              <a :href="normalizeUrl(rel.url) || undefined" target="_blank" rel="noopener" class="mono rel-tag">
                {{ rel.tag }}
              </a>
              <span v-if="rel.prerelease" class="chip amber">预发布</span>
              <span v-if="rel.name && rel.name !== rel.tag" class="rel-name">{{ rel.name }}</span>
              <span class="spacer" />
              <span class="faint small">
                {{ formatDate(rel.publishedAt) }} · {{ relativeTime(rel.publishedAt) }}
              </span>
              <a :href="normalizeUrl(rel.url) || undefined" target="_blank" rel="noopener" class="small">查看 ↗</a>
            </div>
            <template v-if="rel.body">
              <button class="btn btn-ghost btn-sm body-toggle" @click="toggleBody(repo.id + rel.tag)">
                {{ expandedBody.has(repo.id + rel.tag) ? '收起说明' : '展开说明' }}
              </button>
              <pre v-if="expandedBody.has(repo.id + rel.tag)" class="release-body">{{ rel.body }}</pre>
            </template>
          </div>
        </div>
      </article>
    </div>

    </template>

    <section class="trending">
      <div class="trending-title-row text-panel">
        <button class="section-title-btn" :aria-expanded="!trendingCollapsed" @click="toggleTrending">
          <h2>热门发现</h2>
          <span class="chevron" :class="{ folded: trendingCollapsed }" aria-hidden="true">▾</span>
        </button>
        <button class="btn btn-sm" @click="showTrendingModal = true">查看趋势榜</button>
      </div>
      <template v-if="!trendingCollapsed">
      <p class="faint small trending-sub text-panel">近一周新晋热门仓库，点击卡片打开趋势榜，一键加入监控（首页也可添加「GitHub 趋势榜」小组件常驻查看）</p>
      <p v-if="trendingError" class="stale-banner">
        <span>热门发现加载失败（{{ trendingError }}）{{ trending.length ? '，下方为上次数据，可能已过期' : '' }}。</span>
        <button class="btn btn-sm" @click="load">重试</button>
      </p>
      <div v-if="trending.length" class="trending-grid">
        <article
          v-for="t in trending"
          :key="t.fullName"
          class="trending-card glass"
          title="打开 GitHub 趋势榜"
          @click="showTrendingModal = true"
        >
          <div class="trending-head">
            <a
              :href="normalizeUrl(t.url) || undefined"
              target="_blank"
              rel="noopener"
              class="mono trending-name"
              @click.stop
            >
              {{ t.fullName }}
            </a>
            <span class="chip">★ {{ formatStars(t.stars) }}</span>
            <span v-if="t.language" class="chip">{{ t.language }}</span>
          </div>
          <p class="trending-desc muted small">{{ t.description || '（无简介）' }}</p>
          <button
            class="btn btn-sm"
            :disabled="monitored.has(t.fullName.toLowerCase()) || addingTrending === t.fullName"
            @click.stop="addTrending(t)"
          >
            <span v-if="addingTrending === t.fullName" class="spinner" />
            {{ monitored.has(t.fullName.toLowerCase()) ? '已在监控' : '加入监控' }}
          </button>
        </article>
      </div>
      </template>
    </section>

    <GithubTrendingModal
      v-if="showTrendingModal"
      :monitored="monitored"
      @close="showTrendingModal = false"
      @added="onTrendingAdded"
    />

    <ConfirmDialog
      v-if="pendingDelete"
      title="移除仓库监控"
      :message="`确定不再监控 ${pendingDelete.fullName} 的发布？`"
      confirm-text="移除"
      :busy="deleting"
      @confirm="confirmDelete"
      @cancel="pendingDelete = null"
    />
  </div>
</template>

<style scoped>
.add-bar {
  display: flex;
  gap: 10px;
  padding: 14px;
  margin-bottom: 18px;
  flex-wrap: wrap;
}
.add-bar .grow {
  flex: 1;
  min-width: 240px;
}
.section-title-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
}
.section-title-btn {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 4px 6px;
  margin: -4px -6px;
  border: none;
  border-radius: 10px;
  background: transparent;
  color: inherit;
  cursor: pointer;
}
.section-title-btn h2 {
  margin: 0;
  font-size: 16px;
}
.section-title-btn .chevron {
  color: var(--text-3);
  transition: transform 0.18s ease;
}
.section-title-btn .chevron.folded {
  transform: rotate(-90deg);
}
.drag-grip {
  flex: none;
  color: var(--text-3);
  cursor: grab;
  padding: 4px 2px;
  user-select: none;
  -webkit-user-select: none;
}
.drag-grip:active {
  cursor: grabbing;
}
.repo-card.dragging {
  opacity: 0.45;
}
.repo-card.drop-before {
  box-shadow: 0 -3px 0 0 var(--accent);
}
.repo-card.drop-after {
  box-shadow: 0 3px 0 0 var(--accent);
}
.repo-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.repo-card {
  padding: 13px 16px;
}
.repo-card.disabled {
  opacity: 0.55;
}
.repo-head {
  display: flex;
  align-items: center;
  gap: 10px;
  cursor: pointer;
  flex-wrap: wrap;
}
.new-dot {
  width: 9px;
  height: 9px;
  border-radius: 50%;
  background: var(--red);
  flex: none;
}
.repo-name {
  font-weight: 650;
  font-size: 15px;
}
.spacer {
  flex: 1;
}
.chevron {
  color: var(--text-3);
  transition: transform 0.18s ease;
}
.chevron.open {
  transform: rotate(180deg);
}
.repo-error {
  margin: 10px 0 0;
  color: var(--red);
  font-size: 13px;
}
.binding-row {
  display: flex;
  align-items: flex-end;
  gap: 10px;
  flex-wrap: wrap;
  padding: 10px 0 4px;
}
.binding-field {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.binding-field select,
.binding-field input {
  min-width: 180px;
}
.releases {
  margin-top: 12px;
  border-top: 1px solid var(--border);
  padding-top: 6px;
}
.release {
  padding: 9px 0;
  border-bottom: 1px solid var(--border);
}
.release:last-child {
  border-bottom: none;
}
.release-head {
  display: flex;
  align-items: center;
  gap: 9px;
  flex-wrap: wrap;
}
.rel-tag {
  font-weight: 650;
  color: var(--text);
}
.rel-name {
  color: var(--text-2);
  font-size: 13.5px;
}
.body-toggle {
  margin-top: 4px;
  padding-left: 0;
}
.release-body {
  margin: 8px 0 2px;
  padding: 12px 14px;
  background: var(--chip-bg);
  border-radius: var(--radius-sm);
  font-family: var(--font);
  font-size: 13px;
  line-height: 1.6;
  white-space: pre-wrap;
  word-break: break-word;
  max-height: 320px;
  overflow-y: auto;
}
.trending {
  margin-top: 34px;
}
.trending h2 {
  font-size: 16px;
  margin: 0;
}
.trending-title-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.trending-sub {
  margin: 4px 0 14px;
}
.trending-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
  gap: 12px;
}
.trending-card {
  padding: 15px 16px;
  display: flex;
  flex-direction: column;
  gap: 8px;
  align-items: flex-start;
  cursor: pointer;
  transition: transform 0.15s ease, background 0.15s ease;
}
.trending-card:hover {
  background: var(--surface-hover);
  transform: translateY(-2px);
}
@media (hover: none) {
  .trending-card:hover {
    transform: none;
  }
}
.trending-head {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.trending-name {
  font-weight: 650;
  color: var(--text);
}
.trending-desc {
  margin: 0;
  flex: 1;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
@media (max-width: 760px) {
  /* 吸顶条手机端紧凑化：输入框整行 + 三按钮等分一行，
     总高约 96px，避免吸顶占太多纵向空间；触控高仍 >=40px */
  .add-bar {
    padding: 8px;
    gap: 6px;
    margin-bottom: 14px;
  }
  .add-bar .grow {
    flex: 1 1 100%;
    min-width: 0;
    min-height: 40px;
    font-size: 16px; /* 防 iOS 聚焦缩放 */
  }
  .add-bar .btn {
    flex: 1;
    min-height: 40px;
    padding: 6px 4px;
    font-size: 13px;
  }
  .repo-head .icon-btn {
    min-width: 40px;
    min-height: 40px;
  }
  .drag-grip {
    display: none; /* 手机用 ↑↓ 排序 */
  }
}
</style>
