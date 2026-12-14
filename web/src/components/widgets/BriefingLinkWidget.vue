<script setup lang="ts">
import { computed } from 'vue'
import { toast } from '../../composables/useToast'
import type { BriefingLinkData, WidgetInstance } from '../../widget-api'
import { normalizeUrl } from '../../utils'
import WidgetShell from './WidgetShell.vue'
import { paramText } from './format'

const props = defineProps<{
  instance: WidgetInstance
  data: BriefingLinkData | null
  loading: boolean
  error: string
}>()
const emit = defineEmits<{ refresh: [] }>()

const title = computed(
  () => props.data?.title || paramText(props.instance.params, 'title', '简报'),
)
const url = computed(() =>
  normalizeUrl(props.data?.url || paramText(props.instance.params, 'url', '')),
)
const status = computed<'ok' | 'bad' | 'none'>(() =>
  props.data ? (props.data.ok ? 'ok' : 'bad') : 'none',
)

function open() {
  if (!url.value) {
    toast.info('还没有填链接地址，编辑小组件补一下')
    return
  }
  window.open(url.value, '_blank', 'noopener')
}
</script>

<template>
  <div class="briefing" role="link" tabindex="0" @click="open" @keydown.enter="open">
    <WidgetShell
      :title="title"
      :status="status"
      :loading="loading"
      :error="error"
      @refresh="emit('refresh')"
    >
      <template v-if="data">
        <div class="main">
          <span class="state" :class="{ bad: !data.ok }">
            {{ data.ok ? '已更新' : '未响应' }}
          </span>
          <span class="muted small">点击打开 ↗</span>
        </div>
        <div class="foot faint small" :data-float-tip="data.url">
          <template v-if="data.ok">
            HTTP {{ data.statusCode }} · {{ data.latencyMs }} ms
          </template>
          <template v-else>{{ data.error || data.url }}</template>
        </div>
      </template>
      <div v-else class="faint small">探活中…</div>
    </WidgetShell>
  </div>
</template>

<style scoped>
.briefing {
  height: 100%;
  cursor: pointer;
  border-radius: var(--radius);
}
.briefing:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
}
.main {
  display: flex;
  align-items: baseline;
  gap: 9px;
  flex: 1;
  align-content: center;
  flex-wrap: wrap;
}
.state {
  font-size: 26px;
  font-weight: 700;
  color: var(--green);
  line-height: 1.15;
}
.state.bad {
  color: var(--text-3);
}
.foot {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

@media (max-width: 760px) {
  .main { gap: 4px 8px; min-width: 0; }
  .state { font-size: 24px; }
  .foot { font-size: 12.5px; }
}

</style>
