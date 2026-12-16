<script setup lang="ts">
// 影视推荐：TMDB 近期热门高分电影 / 电视剧 / 综艺，tabs 切换，每日缓存
// （后端 internal/widgets/media.go）。无 TMDB key 时显示配置提示。
// 综艺 = TMDB TV 的 Reality/Talk 类型近似，中文综艺覆盖较薄。
import { computed, ref } from 'vue'
import type { WidgetInstance } from '../../widget-api'
import WidgetShell from './WidgetShell.vue'

interface MediaItem {
  id: number
  title: string
  year: string
  rating: number
  voteCount: number
  posterUrl: string
  url: string
}
interface MediaData {
  configured: boolean
  note?: string
  stale?: boolean
  fetchedAt?: string
  movies: MediaItem[]
  tv: MediaItem[]
  variety: MediaItem[]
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
const items = computed<MediaItem[]>(() => props.data?.[tab.value] ?? [])
const status = computed<'ok' | 'warn' | 'none'>(() => {
  if (!props.data?.configured) return 'warn'
  return props.data.stale ? 'warn' : 'ok'
})

function openItem(item: MediaItem) {
  if (item.url) window.open(item.url, '_blank', 'noopener')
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
        <span class="small muted">{{ data.note || '未配置 TMDB API Key。' }}</span>
      </div>
      <template v-else>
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
          <span class="tab-spacer" />
          <span v-if="data.stale" class="chip amber">上次数据</span>
        </div>
        <p v-if="data.note" class="note faint small">{{ data.note }}</p>
        <div v-if="items.length" class="poster-grid">
          <button
            v-for="item in items"
            :key="item.id"
            class="poster-card"
            :data-float-tip="`${item.title}${item.year ? ` (${item.year})` : ''} · TMDB ${item.rating.toFixed(1)}`"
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
            </span>
            <span class="item-title">{{ item.title }}</span>
            <span class="item-year faint">{{ item.year || '—' }}</span>
          </button>
        </div>
        <div v-else class="empty">
          <span class="small muted">这一类暂时没有符合条件的新片，明天再看看。</span>
        </div>
        <p class="source faint">
          数据 TMDB · 每日更新<template v-if="tab === 'variety'"> · 综艺为真人秀/脱口秀类型近似</template>
        </p>
      </template>
    </template>
    <div v-else class="faint small">加载中…</div>
  </WidgetShell>
</template>

<style scoped>
.tabs {
  display: flex;
  align-items: center;
  gap: 4px;
  margin-bottom: 8px;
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
.tab-spacer {
  flex: 1;
}
.note {
  margin: 0 0 6px;
}
.poster-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(72px, 1fr));
  gap: 10px;
  overflow-y: auto;
  min-height: 0;
  padding-right: 2px;
}
/* 4x2 宽版：海报放大、一行排更多，横向拉长不留空 */
.size-4-2 .poster-grid {
  grid-template-columns: repeat(auto-fill, minmax(86px, 1fr));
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
.item-title {
  font-size: 12px;
  line-height: 1.35;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.item-year {
  font-size: 11px;
}
.source {
  margin: 7px 0 0;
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
  .tabs {
    gap: 2px;
    margin-bottom: 6px;
    overflow-x: auto;
    scrollbar-width: none;
    overscroll-behavior-x: contain;
  }
  .tabs::-webkit-scrollbar {
    display: none;
  }
  .tabs button {
    flex: none;
    min-height: 40px;
    padding: 6px 13px;
    font-size: 13px;
  }
  .tabs .chip {
    flex: none;
  }
  .note {
    display: -webkit-box;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  .poster-grid {
    flex: 1;
    min-height: 0;
    max-height: 324px;
    gap: 8px;
    overscroll-behavior: contain;
    align-content: start;
  }
  .item-title {
    font-size: 12.5px;
    overflow-wrap: anywhere;
    -webkit-line-clamp: 1;
  }
  .item-year { display: none; }
  .poster-grid { grid-template-columns: repeat(auto-fill, minmax(64px, 72px)); }
  .source {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    margin-top: 5px;
  }
  /* 1x1：海报网格单列时一张海报比格子还高、只剩纵向滚动陷阱。
     降级为横向海报条（有意横滑）：藏 tabs/来源/年份，标题单行 */
  .size-1-1 .tabs,
  .size-1-1 .source,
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
