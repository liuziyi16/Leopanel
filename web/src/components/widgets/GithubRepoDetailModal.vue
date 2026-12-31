<script setup lang="ts">
// GitHub 仓库详情弹窗：趋势榜点击项目打开——先用列表元数据即时
// 渲染，再异步拉服务端详情（简介/Star/Fork/语言/Topics/最近更新/
// 最新正式版+发布说明摘要/是否已监控）。页脚「进入项目首页」外跳，
// 「加入监控」一键进发布监控（已监控则禁用提示）。Esc / 点遮罩
// 关闭；手机端底部抽屉式，与影视详情弹窗一致。
import { useModalOverlay } from '../../composables/useOverlay'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api } from '../../api'
import { errorText, toast } from '../../composables/useToast'
import { serviceApi, type GithubRepoDetail, type TrendingItem } from '../../service-api'
import { formatDate, formatStars, normalizeUrl, relativeTime } from '../../utils'

const props = defineProps<{ item: TrendingItem }>()
const emit = defineEmits<{ close: [] }>()

// 即时兜底：列表已知的字段先上屏，详情回来后整体替换。
const detail = ref<GithubRepoDetail>({
  fullName: props.item.fullName,
  description: props.item.description,
  stars: props.item.stars,
  forks: props.item.forks,
  language: props.item.language,
  topics: props.item.topics ?? [],
  url: props.item.url,
  avatarUrl: props.item.avatarUrl,
  createdAt: props.item.createdAt,
  updatedAt: '',
  pushedAt: '',
  openIssues: 0,
  monitored: false,
})
const loading = ref(true)
const loadError = ref('')

const metaLine = computed(() => {
  const d = detail.value
  const parts: string[] = []
  if (d.createdAt) parts.push(`创建于 ${formatDate(d.createdAt)}`)
  const updated = d.pushedAt || d.updatedAt
  if (updated) parts.push(`最近更新 ${formatDate(updated)}（${relativeTime(updated)}）`)
  if (d.license) parts.push(d.license)
  if (d.openIssues) parts.push(`Open Issues ${d.openIssues}`)
  return parts.join(' · ')
})

function openHome() {
  const url = normalizeUrl(detail.value.url || props.item.url)
  if (url) window.open(url, '_blank', 'noopener')
}
function openRelease() {
  const url = normalizeUrl(detail.value.release?.url ?? '')
  if (url) window.open(url, '_blank', 'noopener')
}

/* ---------- 加入监控 ----------
 * 状态机：idle（可加入）/ adding / monitored（已在监控，含详情
 * 带回与 409 冲突）/ error（失败可重试）。 */
type MonState = 'idle' | 'adding' | 'monitored' | 'error'
const monState = ref<MonState>('idle')
let seq = 0 // 防旧请求回写（关闭/重试后）

async function addMonitor() {
  if (monState.value !== 'idle' && monState.value !== 'error') return
  const my = ++seq
  monState.value = 'adding'
  try {
    await api.createRepo(detail.value.fullName)
    if (my !== seq) return
    monState.value = 'monitored'
    toast.success(`已加入监控 ${detail.value.fullName}`)
  } catch (e) {
    if (my !== seq) return
    if (errorText(e).includes('已在监控')) {
      monState.value = 'monitored'
      return
    }
    monState.value = 'error'
    toast.error(`加入监控失败：${errorText(e)}`)
  }
}

const monButtonLabel = computed(() => {
  switch (monState.value) {
    case 'adding':
      return '加入中…'
    case 'monitored':
      return '✓ 已在监控'
    case 'error':
      return '加入失败，点击重试'
    default:
      return '＋ 加入监控'
  }
})

const closeBtn = ref<HTMLButtonElement | null>(null)
const backdropEl = ref<HTMLElement | null>(null)
const overlay = useModalOverlay(() => emit('close'), backdropEl)

onMounted(async () => {
  closeBtn.value?.focus()
  const my = seq
  try {
    const d = await serviceApi.githubRepoDetail(props.item.fullName)
    if (my !== seq) return
    detail.value = d
    if (d.monitored && monState.value === 'idle') monState.value = 'monitored'
    if (d.error) loadError.value = '详情拉取失败，已展示列表信息'
  } catch {
    if (my === seq) loadError.value = '详情加载失败，已展示列表信息'
  } finally {
    if (my === seq) loading.value = false
  }
})
onUnmounted(() => {
  seq++ // 在途请求回写失效
})
</script>

<template>
  <Teleport to="body">
    <div ref="backdropEl" class="modal-backdrop repo-detail-backdrop" @mousedown="overlay.onBackdropMouseDown" @mouseup="overlay.onBackdropMouseUp">
      <div
        class="modal-card repo-detail-card"
        role="dialog"
        aria-modal="true"
        :aria-label="`${detail.fullName} 详情`"
      >
        <div class="detail-head">
          <span class="avatar-wrap">
            <img
              v-if="detail.avatarUrl"
              :src="detail.avatarUrl"
              :alt="detail.fullName"
              referrerpolicy="no-referrer"
            />
            <span v-else class="avatar-fallback">{{ detail.fullName.slice(0, 1).toUpperCase() }}</span>
          </span>
          <div class="detail-meta">
            <div class="title-row">
              <h3 class="mono">{{ detail.fullName }}</h3>
              <button ref="closeBtn" class="icon-btn" aria-label="关闭" @click="emit('close')">
                ✕
              </button>
            </div>
            <p class="badges">
              <span v-if="detail.language" class="chip">{{ detail.language }}</span>
              <span v-if="detail.archived" class="chip amber">已归档</span>
              <span v-if="monState === 'monitored'" class="chip green">已在监控</span>
            </p>
            <p class="stats-line">
              <span class="stars">★ {{ formatStars(detail.stars) }}</span>
              <span class="faint small">Fork {{ formatStars(detail.forks) }}</span>
            </p>
            <p v-if="metaLine" class="meta-line muted">{{ metaLine }}</p>
          </div>
        </div>

        <div class="detail-body">
          <p v-if="loading" class="faint small loading-line">正在加载项目详情…</p>
          <section v-if="detail.description">
            <h4>项目简介</h4>
            <p class="overview">{{ detail.description }}</p>
          </section>
          <p v-if="detail.topics?.length" class="topics">
            <span v-for="t in detail.topics" :key="t" class="topic">{{ t }}</span>
          </p>
          <section v-if="detail.release">
            <h4>
              最近发布
              <button class="release-tag mono" @click="openRelease">
                {{ detail.release.tag }} ↗
              </button>
              <span v-if="detail.release.prerelease" class="chip amber">预发布</span>
            </h4>
            <p class="muted small release-meta">
              <template v-if="detail.release.name && detail.release.name !== detail.release.tag">
                {{ detail.release.name }} ·
              </template>
              {{ formatDate(detail.release.publishedAt) }}（{{
                relativeTime(detail.release.publishedAt)
              }}）
            </p>
            <p v-if="detail.release.notes" class="notes">{{ detail.release.notes }}</p>
          </section>
          <p v-else-if="!loading" class="muted small">暂无正式发布（Release）。</p>
          <p v-if="loadError" class="faint small note">{{ loadError }}</p>
        </div>

        <div class="modal-foot detail-foot">
          <button class="btn" @click="emit('close')">关闭</button>
          <button class="btn" @click="openHome">进入项目首页 ↗</button>
          <button
            class="btn mon-btn"
            :class="{
              'btn-primary': monState === 'idle' || monState === 'adding',
              'mon-done': monState === 'monitored',
              'mon-failed': monState === 'error',
            }"
            :disabled="monState === 'adding' || monState === 'monitored'"
            title="加入 GitHub 发布监控"
            @click="addMonitor"
          >
            <span v-if="monState === 'adding'" class="spinner" />
            {{ monButtonLabel }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.repo-detail-card {
  max-width: 620px;
}
.detail-head {
  display: flex;
  gap: 16px;
  align-items: flex-start;
}
.avatar-wrap {
  flex: none;
  width: 64px;
  height: 64px;
  border-radius: 14px;
  overflow: hidden;
  background: var(--chip-bg);
  border: 1px solid var(--border);
}
.avatar-wrap img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}
.avatar-fallback {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 100%;
  font-size: 26px;
  font-weight: 700;
  color: var(--text-3);
}
.detail-meta {
  flex: 1;
  min-width: 0;
}
.title-row {
  display: flex;
  align-items: flex-start;
  gap: 8px;
}
.title-row h3 {
  flex: 1;
  margin: 0;
  font-size: 19px;
  line-height: 1.3;
  overflow-wrap: anywhere;
}
.badges {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin: 8px 0 0;
}
.chip.green {
  color: var(--green);
  border-color: rgba(22, 163, 74, 0.4);
  background: rgba(22, 163, 74, 0.1);
}
.stats-line {
  display: flex;
  align-items: baseline;
  gap: 10px;
  margin: 10px 0 0;
}
.stars {
  color: #f59e0b;
  font-size: 18px;
  font-weight: 750;
  font-variant-numeric: tabular-nums;
}
.meta-line {
  margin: 6px 0 0;
  font-size: 13px;
}
.detail-body {
  margin-top: 16px;
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.detail-body section h4 {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0 0 5px;
  font-size: 13px;
  font-weight: 650;
  color: var(--text-2);
}
.detail-body section p {
  margin: 0;
  font-size: 14px;
  line-height: 1.65;
  overflow-wrap: anywhere;
}
.topics {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin: 0;
}
.topic {
  padding: 2px 9px;
  border: 1px solid var(--border);
  border-radius: 999px;
  font-size: 12px;
  color: var(--text-2);
}
.release-tag {
  padding: 1px 8px;
  border: 1px solid var(--border);
  border-radius: 999px;
  background: var(--chip-bg);
  color: inherit;
  font-size: 12.5px;
  font-weight: 650;
  cursor: pointer;
}
.release-tag:hover {
  border-color: var(--accent);
  color: var(--accent);
}
.release-meta {
  margin-bottom: 6px !important;
}
.notes {
  white-space: pre-wrap;
  max-height: 180px;
  overflow-y: auto;
  overscroll-behavior: contain;
  font-size: 13px !important;
  color: var(--text-2);
}
.loading-line,
.note {
  margin: 0;
}
.detail-foot {
  /* 与全局 .modal-foot 同口径预留条高，滚到底内容不被玻璃条遮住 */
  margin-top: 76px;
}
.mon-btn.mon-done {
  color: var(--green);
  border-color: rgba(22, 163, 74, 0.4);
  background: rgba(22, 163, 74, 0.1);
  opacity: 1;
}
.mon-btn.mon-failed {
  color: var(--red);
  border-color: rgba(220, 38, 38, 0.4);
}

@media (max-width: 720px) {
  /* 手机端底部抽屉：贴底、全宽、顶部圆角，可滚动 */
  .repo-detail-backdrop {
    align-items: flex-end;
    padding: 0;
  }
  .repo-detail-card {
    max-width: none;
    max-height: calc(100dvh - 56px);
    border-radius: 20px 20px 0 0;
    padding: 18px 16px calc(18px + env(safe-area-inset-bottom));
  }
  .detail-head {
    gap: 12px;
  }
  .avatar-wrap {
    width: 52px;
    height: 52px;
    border-radius: 12px;
  }
  .title-row h3 {
    font-size: 16.5px;
  }
  .detail-foot {
    flex-wrap: wrap;
    margin-top: 118px;
  }
  .detail-foot .btn {
    min-height: 44px;
    flex: 1;
  }
  .detail-foot .mon-btn {
    order: -1;
    flex: 1 1 100%;
  }
}
</style>
