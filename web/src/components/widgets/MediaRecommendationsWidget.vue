<script setup lang="ts">
// 影视推荐：多源聚合近期热门电影 / 电视剧 / 综艺（后端
// internal/widgets/media.go + media_sources.go），来源切换 + 分类
// tabs，每日缓存。国内源免 Key，TMDB Key 可选（填了多一个来源）。
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import type { MediaItem, WidgetInstance } from '../../widget-api'
import MediaDetailModal from './MediaDetailModal.vue'
import WidgetShell from './WidgetShell.vue'

interface MediaSource {
  id: string
  label: string
  note?: string
  movies: MediaItem[]
  tv: MediaItem[]
  variety: MediaItem[]
}
interface MediaData {
  configured: boolean
  note?: string
  stale?: boolean
  fetchedAt?: string
  movies: MediaItem[]
  tv: MediaItem[]
  variety: MediaItem[]
  sources?: MediaSource[]
}

const props = defineProps<{
  instance: WidgetInstance
  data: MediaData | null
  loading: boolean
  error: string
}>()
const emit = defineEmits<{ refresh: [] }>()

type Tab = 'movies' | 'tv' | 'variety'
const tabs: { key: Tab; label: string }[] = [
  { key: 'movies', label: '电影' },
  { key: 'tv', label: '电视剧' },
  { key: 'variety', label: '综艺' },
]
const tab = ref<Tab>('movies')

// 来源切换：聚合 + 各平台（后端 sources 顺序），选择全局持久化。
const SOURCE_KEY = 'leopanel-media-source'
const sourceId = ref<string>(localStorage.getItem(SOURCE_KEY) || 'aggregate')
watch(sourceId, (v) => localStorage.setItem(SOURCE_KEY, v))
const sources = computed<MediaSource[]>(() => props.data?.sources ?? [])
const activeSource = computed<MediaSource | null>(
  () => sources.value.find((s) => s.id === sourceId.value) ?? sources.value[0] ?? null,
)
const items = computed<MediaItem[]>(
  () => activeSource.value?.[tab.value] ?? props.data?.[tab.value] ?? [],
)
function itemTip(item: MediaItem): string {
  const parts = [item.title + (item.year ? ` (${item.year})` : '')]
  if (item.source) parts.push(item.source)
  if (item.rating > 0) parts.push(`★ ${item.rating.toFixed(1)}`)
  return parts.join(' · ')
}
const status = computed<'ok' | 'warn' | 'none'>(() => {
  if (!props.data?.configured) return 'warn'
  return props.data.stale ? 'warn' : 'ok'
})

// 来源 chips 与分类 tabs 同一行（chips 横滚）：选中项滚到可见区，
// 只滚容器本身，不带动页面。窄尺寸下 chips 可能只露一两个。
const sourcesEl = ref<HTMLElement | null>(null)
function scrollActiveChip() {
  const box = sourcesEl.value
  const chip = box?.querySelector<HTMLElement>('button.active')
  if (!box || !chip) return
  box.scrollLeft = chip.offsetLeft - (box.clientWidth - chip.clientWidth) / 2
}
onMounted(() => nextTick(scrollActiveChip))
watch([sourceId, sources], () => nextTick(scrollActiveChip))

// 点击海报打开详情弹窗（评分/剧情/演职员 + 打开原站）；
// 旧缓存数据没有 sourceId 时退回直接外跳。
const selected = ref<MediaItem | null>(null)
function openItem(item: MediaItem) {
  if (item.sourceId) selected.value = item
  else if (item.url) window.open(item.url, '_blank', 'noopener')
}
</script>

<template>
  <WidgetShell
    :class="`size-${instance.size.replace('x', '-')}`"
    title="影视推荐"
    :status="status"
    :loading="loading"
    :error="error"
    @refresh="emit('refresh')"
  >
    <template v-if="data">
      <div v-if="!data.configured" class="empty">
        <span class="faint">🎬</span>
        <span class="small muted">{{ data.note || '影视来源暂时拉不到数据，稍后刷新重试。' }}</span>
      </div>
      <template v-else>
        <!-- 来源 chips + 分类 tabs 合并一行：两行控制区在 2 行高尺寸里
             会把首行海报挤到裁切（见样式区尺寸审计注释） -->
        <div class="controls">
          <div
            v-if="sources.length > 1"
            ref="sourcesEl"
            class="sources"
            role="tablist"
            aria-label="影视来源"
          >
            <button
              v-for="s in sources"
              :key="s.id"
              role="tab"
              :aria-selected="activeSource?.id === s.id"
              :class="{ active: activeSource?.id === s.id }"
              @click="sourceId = s.id"
            >
              {{ s.label }}
            </button>
          </div>
          <span v-else class="controls-spacer" />
          <span v-if="data.stale" class="chip amber stale-chip">上次数据</span>
          <div class="tabs" role="tablist" aria-label="影视分类">
            <button
              v-for="t in tabs"
              :key="t.key"
              role="tab"
              :aria-selected="tab === t.key"
              :class="{ active: tab === t.key }"
              @click="tab = t.key"
            >
              {{ t.label }}
            </button>
          </div>
        </div>
        <p v-if="data.note" class="note faint small" :title="data.note">{{ data.note }}</p>
        <div v-if="items.length" class="poster-grid">
          <button
            v-for="item in items"
            :key="`${item.source || ''}-${item.id}-${item.title}`"
            class="poster-card"
            :data-float-tip="itemTip(item)"
            @click="openItem(item)"
          >
            <span class="poster-wrap">
              <img
                v-if="item.posterUrl"
                :src="item.posterUrl"
                :alt="item.title"
                loading="lazy"
                referrerpolicy="no-referrer"
              />
              <span v-else class="poster-fallback">{{ item.title.slice(0, 1) }}</span>
              <span v-if="item.rating > 0" class="rating">★ {{ item.rating.toFixed(1) }}</span>
              <span
                v-if="item.source && activeSource?.id === 'aggregate'"
                class="source-badge"
              >{{ item.source }}</span>
            </span>
            <span class="item-title">{{ item.title }}</span>
            <span class="item-year faint">{{ item.year || '—' }}</span>
          </button>
        </div>
        <div v-else class="empty">
          <span class="small muted">这一来源的这一类暂时没有数据，换个来源或明天再看看。</span>
        </div>
      </template>
    </template>
    <div v-else class="faint small">加载中…</div>
  </WidgetShell>
  <MediaDetailModal
    v-if="selected"
    :item="selected"
    :kind="selected.kind ?? tab"
    @close="selected = null"
  />
</template>

<style scoped>
/* 尺寸审计（2026-12-16，多源 chips 加入后）：
   桌面标准密度行高 128 / 间距 14，shell 内边距 13、标题行 22、
   body 上边距 6 → 内容区高：1 行尺寸 74px，2 行尺寸 216px。
   原布局 chips 行(~28) + tabs 行(~32) + 页脚(~22) = 82px：
   2x1 海报区为负、页脚被裁；2x2/4x2 海报视口只剩 134px，
   首行海报卡(~167px) 必裁。故 chips 与 tabs 合并一行、删页脚
   （来源名已在选中 chip 上），2 行尺寸海报视口回到 ~184px，
   首行完整可见；1 行尺寸藏控制区改横向海报条（见下方）。 */
.controls {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
  min-width: 0;
}
.controls-spacer {
  flex: 1;
}
.sources {
  display: flex;
  flex: 1;
  min-width: 0;
  gap: 4px;
  overflow-x: auto;
  scrollbar-width: none;
  overscroll-behavior-x: contain;
  /* 右缘渐隐提示可横滚（选中 chip 会自动滚入可见区） */
  mask-image: linear-gradient(to right, #000 calc(100% - 14px), transparent);
}
.sources::-webkit-scrollbar {
  display: none;
}
.sources button {
  flex: none;
  border: 1px solid var(--border);
  background: transparent;
  color: var(--text-2);
  font-size: 11.5px;
  padding: 2px 8px;
  border-radius: 999px;
  cursor: pointer;
  white-space: nowrap;
}
.sources button.active {
  background: var(--chip-bg);
  color: var(--text);
  font-weight: 650;
}
.source-badge {
  position: absolute;
  right: 4px;
  top: 4px;
  padding: 1px 5px;
  border-radius: 999px;
  background: rgba(0, 0, 0, 0.62);
  color: #fff;
  font-size: 10px;
  line-height: 1.5;
  white-space: nowrap;
}
.tabs {
  display: flex;
  flex: none;
  align-items: center;
  gap: 4px;
}
.stale-chip {
  flex: none;
}
.tabs button {
  border: 1px solid transparent;
  background: transparent;
  color: var(--text-2);
  font-size: 12.5px;
  padding: 3px 10px;
  border-radius: 999px;
  cursor: pointer;
}
.tabs button.active {
  background: var(--chip-bg);
  border-color: var(--border);
  color: var(--text);
  font-weight: 650;
}
.note {
  margin: 0 0 6px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.poster-grid {
  display: grid;
  flex: 1;
  grid-template-columns: repeat(auto-fill, minmax(72px, 1fr));
  gap: 10px;
  overflow-y: auto;
  min-height: 0;
  align-content: start;
  padding-right: 2px;
}
/* 4x2 宽版：海报放大、一行排更多（标准密度 1600 宽约 12 张，
   默认每类 12 条正好一行），横向拉长不留空 */
.size-4-2 .poster-grid {
  grid-template-columns: repeat(auto-fill, minmax(86px, 1fr));
}
/* 紧凑密度 2 行尺寸内容区仅 ~187px，海报视口 ~155px：
   封顶海报宽，首行卡片(~144px) 不裁 */
:root[data-density='compact'] .size-2-2 .poster-grid {
  grid-template-columns: repeat(auto-fill, minmax(64px, 78px));
}
:root[data-density='compact'] .size-4-2 .poster-grid {
  grid-template-columns: repeat(auto-fill, minmax(72px, 78px));
}
/* 1 行高尺寸（1x1 / 2x1）：内容区仅 ~74px，控制区+海报网格
   无论如何排都裁。降级为纯横向海报条（沿用已记住的来源/分类，
   切换需放大尺寸），藏标题/年份/角标，悬停浮层看全名+评分。
   卡宽按密度内容区高反推：标准 46(海报 69) / 紧凑 40(60) /
   宽松 52(78)，均留 ≥4px 余量不裁。 */
.size-1-1 .controls,
.size-1-1 .note,
.size-2-1 .controls,
.size-2-1 .note {
  display: none;
}
.size-1-1 .poster-grid,
.size-2-1 .poster-grid {
  display: flex;
  overflow-x: auto;
  overflow-y: hidden;
  scroll-snap-type: x proximity;
  overscroll-behavior-x: contain;
  scrollbar-width: none;
  align-items: flex-start;
  gap: 8px;
  padding-right: 0;
}
.size-1-1 .poster-grid::-webkit-scrollbar,
.size-2-1 .poster-grid::-webkit-scrollbar {
  display: none;
}
.size-1-1 .poster-card,
.size-2-1 .poster-card {
  flex: 0 0 46px;
  scroll-snap-align: start;
}
:root[data-density='compact'] .size-1-1 .poster-card,
:root[data-density='compact'] .size-2-1 .poster-card {
  flex-basis: 40px;
}
:root[data-density='loose'] .size-1-1 .poster-card,
:root[data-density='loose'] .size-2-1 .poster-card {
  flex-basis: 52px;
}
.size-1-1 .item-title,
.size-1-1 .item-year,
.size-1-1 .source-badge,
.size-2-1 .item-title,
.size-2-1 .item-year,
.size-2-1 .source-badge {
  display: none;
}
.size-1-1 .rating,
.size-2-1 .rating {
  font-size: 10px;
  padding: 0 4px;
  left: 3px;
  bottom: 3px;
}
.poster-card {
  display: flex;
  flex-direction: column;
  gap: 3px;
  padding: 0;
  border: none;
  background: transparent;
  color: inherit;
  text-align: left;
  cursor: pointer;
  min-width: 0;
}
.poster-wrap {
  position: relative;
  display: block;
  aspect-ratio: 2 / 3;
  border-radius: 8px;
  overflow: hidden;
  background: var(--chip-bg);
  border: 1px solid var(--border);
}
.poster-wrap img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
  transition: transform 0.15s ease;
}
.poster-card:hover .poster-wrap img {
  transform: scale(1.04);
}
.poster-fallback {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 100%;
  font-size: 22px;
  font-weight: 700;
  color: var(--text-3);
}
.rating {
  position: absolute;
  left: 4px;
  bottom: 4px;
  padding: 1px 5px;
  border-radius: 999px;
  background: rgba(0, 0, 0, 0.62);
  color: #fbbf24;
  font-size: 11px;
  font-weight: 650;
  font-variant-numeric: tabular-nums;
}
/* 标题单行（全名在悬停浮层）：两行标题会让首行卡片在
   2 行尺寸里高出海报视口被裁 */
.item-title {
  font-size: 12px;
  line-height: 1.35;
  white-space: nowrap;
  text-overflow: ellipsis;
  overflow: hidden;
}
.item-year {
  font-size: 11px;
}
.empty {
  display: flex;
  flex-direction: column;
  gap: 4px;
  justify-content: center;
  flex: 1;
}

@media (max-width: 760px) {
  /* 手机行高自然：控制区合并一行后省 44px（原 chips 40 + tabs 40）。
     360px 内宽 ~306：tabs 约 159 固定，chips 占余下 ~139 横滚，
     选中 chip 自动滚入；「上次数据」chip 藏起（状态点已示警） */
  .controls {
    margin-bottom: 6px;
    gap: 6px;
  }
  .stale-chip {
    display: none;
  }
  .tabs {
    gap: 2px;
  }
  .tabs button {
    flex: none;
    min-height: 40px;
    padding: 6px 10px;
    font-size: 13px;
  }
  .sources button {
    min-height: 40px;
    padding: 6px 12px;
    font-size: 12.5px;
  }
  /* 海报区封顶：2x2 两行完整（卡 ~125×2+间距 8=258）；
     4x2 手机同为全宽，给三行档与 2x2 拉开差距 */
  .poster-grid {
    flex: 1;
    min-height: 0;
    max-height: 262px;
    gap: 8px;
    overscroll-behavior: contain;
    align-content: start;
    grid-template-columns: repeat(auto-fill, minmax(64px, 72px));
  }
  .size-4-2 .poster-grid {
    max-height: 324px;
  }
  .item-title {
    font-size: 12.5px;
  }
  .item-year { display: none; }
  /* 2x1 手机是全宽：恢复控制区，海报改单行横滑条（卡 64，
     海报 96+标题一行），整卡约 210px 高，与 2x2 明确区分；
     桌面 1 行尺寸藏控制区/标题的规则在此逐项恢复 */
  .size-2-1 .controls {
    display: flex;
  }
  .size-2-1 .note {
    display: block;
  }
  .size-2-1 .poster-grid {
    max-height: none;
    gap: 10px;
    padding-bottom: 2px;
  }
  .size-2-1 .poster-card {
    flex: 0 0 64px;
  }
  :root[data-density='compact'] .size-2-1 .poster-card,
  :root[data-density='loose'] .size-2-1 .poster-card {
    flex-basis: 64px;
  }
  .size-2-1 .item-title {
    display: block;
    font-size: 12px;
  }
  .size-2-1 .source-badge {
    display: block;
  }
  .size-2-1 .rating {
    font-size: 11px;
    padding: 1px 5px;
    left: 4px;
    bottom: 4px;
  }
  /* 1x1：半宽 + 保底行高，海报网格只剩纵向滚动陷阱。
     降级为横向海报条（有意横滑）：藏控制区/年份，标题单行 */
  .size-1-1 .item-year {
    display: none;
  }
  .size-1-1 .poster-grid {
    display: flex;
    overflow-x: auto;
    overflow-y: hidden;
    scroll-snap-type: x proximity;
    overscroll-behavior-x: contain;
    scrollbar-width: none;
    flex: 1;
    align-items: flex-start;
    padding-bottom: 2px;
  }
  .size-1-1 .poster-grid::-webkit-scrollbar {
    display: none;
  }
  .size-1-1 .poster-card {
    flex: 0 0 40px;
    scroll-snap-align: start;
  }
  /* 桌面按密度放大的卡宽在手机保底行高下会裁，统一回 40 */
  :root[data-density='compact'] .size-1-1 .poster-card,
  :root[data-density='loose'] .size-1-1 .poster-card {
    flex-basis: 40px;
  }
  .size-1-1 .item-title {
    display: block;
    white-space: nowrap;
    text-overflow: ellipsis;
    font-size: 11.5px;
  }
  .size-1-1 .rating {
    font-size: 10.5px;
    padding: 0 4px;
  }
}

</style>
