<script setup lang="ts">
// 影视详情弹窗：点击海报打开（参考 MoviePilot 探索插件的详情页
// 逻辑）——先用列表元数据即时渲染，再异步拉服务端聚合详情
// （平台详情 + TMDB 精确匹配补全评分/剧情/类型/演职员/集数），
// 「打开原站」保留外跳。页脚「订阅」一键订阅到 MoviePilot：
// 打开先查订阅状态（详情带回 tmdbId/bangumiId 后再精确复查一次）。
// Esc / 点遮罩关闭；手机端底部抽屉式。
import { useModalOverlay } from '../../composables/useOverlay'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { errorText } from '../../composables/useToast'
import {
  moviepilotApi,
  type MoviePilotKind,
  type MoviePilotSubscribeInput,
} from '../../moviepilot-api'
import { widgetApi, type MediaDetail, type MediaItem, type MediaKind } from '../../widget-api'

const props = defineProps<{ item: MediaItem; kind: MediaKind }>()
const emit = defineEmits<{ close: [] }>()

// 即时兜底：列表已知的字段先上屏，详情回来后整体替换。
const detail = ref<MediaDetail>({
  title: props.item.title,
  sourceId: props.item.sourceId ?? '',
  source: props.item.source ?? '',
  nativeId: props.item.nativeId,
  kind: props.item.kind ?? props.kind,
  year: props.item.year,
  rating: props.item.rating,
  voteCount: props.item.voteCount,
  posterUrl: props.item.posterUrl,
  url: props.item.url,
  overview: props.item.overview,
  genres: props.item.genres,
  episodeInfo: props.item.episodeInfo,
})
const loading = ref(true)
const loadError = ref('')

const metaLine = computed(() => {
  const d = detail.value
  const parts: string[] = []
  if (d.releaseDate) parts.push(d.releaseDate)
  else if (d.year) parts.push(d.year)
  if (d.runtime) parts.push(d.runtime)
  if (d.episodeInfo) parts.push(d.episodeInfo)
  if (d.status) parts.push(d.status)
  return parts.join(' · ')
})
const kindLabel = computed(
  () => ({ movies: '电影', tv: '电视剧', variety: '综艺' })[detail.value.kind ?? props.kind],
)

function openOriginal() {
  if (detail.value.url) window.open(detail.value.url, '_blank', 'noopener')
}

/* ---------- MoviePilot 订阅 ----------
 * 状态机：checking（查状态中）→ unconfigured（未配置，提示去设置）
 * / idle（可订阅）/ subscribed（已订阅）/ error（失败可重试，附原因）；
 * idle 点订阅 → subscribing（提交中）→ pending 时 confirming
 * （已提交确认中，轮询 status）→ subscribed/completed/error。
 * MP 创建同步且慢，pending 不是失败，绝不显示重试误导重复提交。
 * kind 映射：movies→movie，tv/variety→tv。 */
type SubState = 'checking' | 'unconfigured' | 'idle' | 'subscribing' | 'confirming' | 'subscribed' | 'completed' | 'error'
const subState = ref<SubState>('checking')
const subMessage = ref('')
const subErrorPhase = ref<'status' | 'subscribe'>('status')
let subSeq = 0 // 防旧请求回写（详情复查/重试/关闭后）

function subscribeInput(): MoviePilotSubscribeInput {
  const d = detail.value
  const kind: MoviePilotKind = (d.kind ?? props.kind) === 'movies' ? 'movie' : 'tv'
  const input: MoviePilotSubscribeInput = {
    title: d.title,
    year: d.year || d.releaseDate?.slice(0, 4) || props.item.year || '',
    kind,
  }
  if (d.tmdbId != null && d.tmdbId !== '') input.tmdbId = d.tmdbId
  if (d.bangumiId != null && d.bangumiId !== '') input.bangumiId = d.bangumiId
  return input
}

async function checkSubscribeStatus() {
  const seq = ++subSeq
  if (subState.value !== 'subscribed' && subState.value !== 'completed') subState.value = 'checking'
  try {
    const r = await moviepilotApi.subscribeStatus(subscribeInput())
    if (seq !== subSeq) return
    if (!r.configured) {
      subState.value = 'unconfigured'
      subMessage.value = r.message || ''
    } else if (r.status === 'completed' || r.completed) {
      subState.value = 'completed'
      subMessage.value = r.message || '已完成订阅，不能重复订阅'
    } else if (r.subscribed) {
      subState.value = 'subscribed'
      subMessage.value = r.message || ''
    } else if (r.pending || r.status === 'pending') {
      subState.value = 'confirming'
      subMessage.value = r.message || '已提交 MoviePilot，正在确认订阅状态…'
      void pollConfirm(seq)
    } else {
      subState.value = 'idle'
      // 已配置但状态查询带提示（如 MP 暂时连不上）：仍允许尝试订阅
      subMessage.value = r.message || ''
    }
  } catch (e) {
    if (seq !== subSeq) return
    // 复查失败不推翻已确认的「已订阅」
    if (subState.value === 'subscribed' || subState.value === 'completed' || subState.value === 'confirming') return
    subState.value = 'error'
    subErrorPhase.value = 'status'
    subMessage.value = errorText(e)
  }
}


// confirming 轮询：每 2s 查 status，最长约 90s。active/completed
// 落定；jobState=error 是真实失败可重试；超时仍 confirming 并
// 提示稍后查看（已提交，不谎报失败）。seq 失效（关闭/重试）即停。
async function pollConfirm(seq: number) {
  for (let i = 0; i < 45; i++) {
    await new Promise((r) => setTimeout(r, 2000))
    if (seq !== subSeq || subState.value !== 'confirming') return
    try {
      const r = await moviepilotApi.subscribeStatus(subscribeInput())
      if (seq !== subSeq) return
      if (r.status === 'completed' || r.completed) {
        subState.value = 'completed'
        subMessage.value = r.message || '已完成订阅，不能重复订阅'
        return
      }
      if (r.subscribed) {
        subState.value = 'subscribed'
        subMessage.value = r.message || '已在 MoviePilot 订阅中'
        return
      }
      if (r.jobState === 'error') {
        subState.value = 'error'
        subErrorPhase.value = 'subscribe'
        subMessage.value = r.message || 'MoviePilot 订阅失败'
        return
      }
    } catch {
      // 单次轮询失败继续下一轮，不推翻已提交状态
    }
  }
  if (seq === subSeq && subState.value === 'confirming') {
    subMessage.value = '已提交 MoviePilot，确认超时，可关闭后稍后在订阅列表查看'
  }
}

async function subscribe() {
  if (subState.value === 'error' && subErrorPhase.value === 'status') {
    void checkSubscribeStatus()
    return
  }
  if (subState.value !== 'idle' && subState.value !== 'error') return
  const seq = ++subSeq
  subState.value = 'subscribing'
  subMessage.value = ''
  try {
    const r = await moviepilotApi.subscribe(subscribeInput())
    if (seq !== subSeq) return
    if (r.ok && r.state === 'pending') {
      subState.value = 'confirming'
      subMessage.value = r.message || '已提交 MoviePilot，正在确认订阅状态…'
      void pollConfirm(seq)
    } else if (r.ok && r.state === 'completed') {
      subState.value = 'completed'
      subMessage.value = r.message || '已完成订阅，不能重复订阅'
    } else if (r.ok && (r.state === 'subscribed' || r.state === 'already')) {
      subState.value = 'subscribed'
      subMessage.value =
        r.message || (r.state === 'already' ? 'MoviePilot 里已经订阅了这部。' : '')
    } else {
      subState.value = 'error'
      subErrorPhase.value = 'subscribe'
      subMessage.value = r.message || 'MoviePilot 未返回成功状态'
    }
  } catch (e) {
    if (seq !== subSeq) return
    subState.value = 'error'
    subErrorPhase.value = 'subscribe'
    subMessage.value = errorText(e)
  }
}

const subButtonLabel = computed(() => {
  switch (subState.value) {
    case 'checking':
      return '确认订阅状态…'
    case 'unconfigured':
      return '未配置 MoviePilot'
    case 'subscribing':
      return '提交中…'
    case 'confirming':
      return '已提交，确认中…'
    case 'subscribed':
      return '订阅中'
    case 'completed':
      return '✓ 已完成订阅'
    case 'error':
      return subErrorPhase.value === 'status' ? '状态确认失败，点击重试' : '订阅失败，点击重试'
    default:
      return '＋ 订阅'
  }
})
const subButtonDisabled = computed(
  () =>
    subState.value === 'checking' ||
    subState.value === 'unconfigured' ||
    subState.value === 'subscribing' ||
    subState.value === 'confirming' ||
    subState.value === 'subscribed' ||
    subState.value === 'completed',
)
const subHint = computed(() => {
  if (subState.value === 'unconfigured') {
    return (
      subMessage.value ||
      '去「设置 → 服务集成」填写 MoviePilot 地址与 API Key 后，这里可一键订阅。'
    )
  }
  if (subState.value === 'error') return subMessage.value
  if (subState.value === 'subscribed' || subState.value === 'completed' || subState.value === 'idle' || subState.value === 'confirming')
    return subMessage.value
  return ''
})
const closeBtn = ref<HTMLButtonElement | null>(null)
const backdropEl = ref<HTMLElement | null>(null)
const overlay = useModalOverlay(() => emit('close'), backdropEl)

onMounted(async () => {
  closeBtn.value?.focus()
  // 先用列表元数据查订阅状态，按钮尽快可用；详情回来带
  // tmdbId/bangumiId 时再精确复查（未订阅/未配置才需要）。
  void checkSubscribeStatus()
  try {
    detail.value = await widgetApi.mediaDetail(props.item, props.kind)
    if (
      (detail.value.tmdbId != null || detail.value.bangumiId != null) &&
      subState.value !== 'subscribed' &&
      subState.value !== 'subscribing' &&
      subState.value !== 'confirming'
    ) {
      void checkSubscribeStatus()
    }
  } catch {
    loadError.value = '详情加载失败，已展示列表信息'
  } finally {
    loading.value = false
  }
})
onUnmounted(() => {
  subSeq++ // 在途订阅请求回写失效
})
</script>

<template>
  <Teleport to="body">
    <div ref="backdropEl" class="modal-backdrop media-detail-backdrop" @mousedown="overlay.onBackdropMouseDown" @mouseup="overlay.onBackdropMouseUp">
      <div
        class="modal-card media-detail-card"
        role="dialog"
        aria-modal="true"
        :aria-label="`${detail.title} 详情`"
      >
        <div class="detail-head">
          <span class="poster-wrap">
            <img
              v-if="detail.posterUrl"
              :src="detail.posterUrl"
              :alt="detail.title"
              referrerpolicy="no-referrer"
            />
            <span v-else class="poster-fallback">{{ detail.title.slice(0, 1) }}</span>
          </span>
          <div class="detail-meta">
            <div class="title-row">
              <h3>{{ detail.title }}</h3>
              <button
                ref="closeBtn"
                class="icon-btn"
                aria-label="关闭"
                @click="emit('close')"
              >
                ✕
              </button>
            </div>
            <p
              v-if="detail.originalTitle && detail.originalTitle !== detail.title"
              class="original faint"
            >
              {{ detail.originalTitle }}
            </p>
            <p class="badges">
              <span v-if="detail.source" class="chip">{{ detail.source }}</span>
              <span class="chip">{{ kindLabel }}</span>
              <span v-if="detail.enrichedBy" class="chip">详情补全 · {{ detail.enrichedBy }}</span>
            </p>
            <p v-if="detail.rating" class="rating-line">
              <span class="rating">★ {{ detail.rating.toFixed(1) }}</span>
              <span v-if="detail.voteCount" class="faint small">
                {{ detail.voteCount.toLocaleString() }} 人评分
              </span>
            </p>
            <p v-if="metaLine" class="meta-line muted">{{ metaLine }}</p>
            <p v-if="detail.genres?.length" class="genres">
              <span v-for="g in detail.genres" :key="g" class="genre">{{ g }}</span>
            </p>
          </div>
        </div>

        <div class="detail-body">
          <p v-if="loading" class="faint small loading-line">正在加载详细介绍…</p>
          <section v-if="detail.overview">
            <h4>剧情简介</h4>
            <p class="overview">{{ detail.overview }}</p>
          </section>
          <section v-if="detail.directors?.length">
            <h4>导演 / 主创</h4>
            <p>{{ detail.directors.join('、') }}</p>
          </section>
          <section v-if="detail.cast?.length">
            <h4>演员</h4>
            <p>{{ detail.cast.join('、') }}</p>
          </section>
          <p v-if="!loading && !detail.overview && !detail.cast?.length" class="muted small">
            暂无更多详细介绍。
          </p>
          <p v-if="detail.note || loadError" class="faint small note">
            {{ loadError || detail.note }}
          </p>
        </div>

        <p
          v-if="subHint"
          class="sub-hint small"
          :class="{ 'sub-hint-error': subState === 'error' }"
          role="status"
        >
          {{ subHint }}
        </p>
        <div class="modal-foot detail-foot">
          <button class="btn" @click="emit('close')">关闭</button>
          <button v-if="detail.url" class="btn" @click="openOriginal">打开原站 ↗</button>
          <button
            class="btn sub-btn"
            :class="{
              'btn-primary': subState === 'idle' || subState === 'subscribing',
              'sub-done': subState === 'subscribed' || subState === 'completed',
              'sub-failed': subState === 'error',
            }"
            :disabled="subButtonDisabled"
            title="订阅到 MoviePilot"
            @click="subscribe"
          >
            <span v-if="subState === 'checking' || subState === 'subscribing'" class="spinner" />
            {{ subButtonLabel }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.media-detail-card {
  max-width: 620px;
}
.detail-head {
  display: flex;
  gap: 18px;
  align-items: flex-start;
}
.poster-wrap {
  flex: none;
  width: 148px;
  aspect-ratio: 2 / 3;
  border-radius: 12px;
  overflow: hidden;
  background: var(--chip-bg);
  border: 1px solid var(--border);
}
.poster-wrap img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}
.poster-fallback {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 100%;
  font-size: 40px;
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
  font-size: 20px;
  line-height: 1.3;
  overflow-wrap: anywhere;
}
.original {
  margin: 4px 0 0;
  font-size: 13px;
  overflow-wrap: anywhere;
}
.badges {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin: 10px 0 0;
}
.rating-line {
  display: flex;
  align-items: baseline;
  gap: 8px;
  margin: 12px 0 0;
}
.rating {
  color: #f59e0b;
  font-size: 19px;
  font-weight: 750;
  font-variant-numeric: tabular-nums;
}
.meta-line {
  margin: 8px 0 0;
  font-size: 13.5px;
}
.genres {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin: 10px 0 0;
}
.genre {
  padding: 2px 9px;
  border: 1px solid var(--border);
  border-radius: 999px;
  font-size: 12px;
  color: var(--text-2);
}
.detail-body {
  margin-top: 18px;
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.detail-body section h4 {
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
.loading-line,
.note {
  margin: 0;
}
.detail-foot {
  /* 与全局 .modal-foot 同口径预留条高，滚到底内容不被玻璃条遮住 */
  margin-top: 76px;
}
.sub-hint {
  margin: 16px 0 -8px;
  color: var(--text-3);
  overflow-wrap: anywhere;
}
.sub-hint-error {
  color: var(--red);
}
.sub-btn.sub-done {
  color: var(--green);
  border-color: rgba(22, 163, 74, 0.4);
  background: rgba(22, 163, 74, 0.1);
  opacity: 1;
}
.sub-btn.sub-failed {
  color: var(--red);
  border-color: rgba(220, 38, 38, 0.4);
}

@media (max-width: 720px) {
  /* 手机端底部抽屉：贴底、全宽、顶部圆角，可滚动 */
  .media-detail-backdrop {
    align-items: flex-end;
    padding: 0;
  }
  .media-detail-card {
    max-width: none;
    max-height: calc(100dvh - 56px);
    border-radius: 20px 20px 0 0;
    padding: 18px 16px calc(18px + env(safe-area-inset-bottom));
  }
  .detail-head {
    gap: 14px;
  }
  .poster-wrap {
    width: 96px;
    border-radius: 10px;
  }
  .title-row h3 {
    font-size: 17.5px;
  }
  .rating {
    font-size: 17px;
  }
  /* 三钮一行放不下长状态文案（nowrap 会溢出）：订阅钮整行置顶，
     关闭/打开原站平分第二行 */
  .detail-foot {
    flex-wrap: wrap;
    margin-top: 118px;
  }
  .detail-foot .btn {
    min-height: 44px;
    flex: 1;
  }
  .detail-foot .sub-btn {
    order: -1;
    flex: 1 1 100%;
  }
}
</style>
