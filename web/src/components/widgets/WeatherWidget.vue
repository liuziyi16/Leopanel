<script setup lang="ts">
/**
 * 天气小组件：薄封装，内容复用常驻天气面板 WeatherCapsule
 * （variant=widget，按实例尺寸 1x1/2x1/2x2 收缩）。
 *
 * 数据双通道：后端 catalog 的 Fetch 若返回完整 WeatherData 信封，
 * 直接用 data prop；若返回占位标记（如 {standalone:true}）或尚未
 * 集成后端，面板走共享单例自取 /api/weather——两种集成方式都可用。
 * 因此这里不把信封 error 传给 WidgetShell（会遮住可自愈的面板），
 * 面板自带加载/失败占位与重试；刷新钮同时触发信封重取与面板重取。
 */
import { computed, ref } from 'vue'
import type { WeatherData } from '../../types'
import type { WidgetInstance } from '../../widget-api'
import WeatherCapsule, {
  analyzePrecip,
  isWeatherData,
  useSharedWeather,
} from '../WeatherCapsule.vue'
import WidgetShell from './WidgetShell.vue'
import { paramText } from './format'

const props = defineProps<{
  instance: WidgetInstance
  data: WeatherData | Record<string, unknown> | null
  loading: boolean
  error: string
}>()
const emit = defineEmits<{ refresh: [] }>()

const shared = useSharedWeather()
const panel = ref<{ reload: () => Promise<void> } | null>(null)

const effective = computed<WeatherData | null>(() =>
  isWeatherData(props.data) ? props.data : shared.weather.value,
)
const title = computed(() => {
  const custom = paramText(props.instance.params, 'title', '')
  if (custom) return custom
  return effective.value ? `天气 · ${effective.value.city}` : '天气'
})
/** 带伞状态点：正在/即将降水 amber，可能降水也 amber，其余不显示 */
const status = computed<'warn' | 'none'>(() => {
  if (!effective.value) return 'none'
  const level = analyzePrecip(effective.value).umbrella.level
  return level === 'now' || level === 'soon' || level === 'maybe' ? 'warn' : 'none'
})

function onRefresh() {
  emit('refresh')
  void panel.value?.reload()
}
</script>

<template>
  <WidgetShell :title="title" :status="status" @refresh="onRefresh">
    <WeatherCapsule
      ref="panel"
      variant="widget"
      :size="instance.size"
      :data="isWeatherData(data) ? data : null"
    />
  </WidgetShell>
</template>
