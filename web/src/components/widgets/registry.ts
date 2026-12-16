import type { Component } from 'vue'
import BriefingLinkWidget from './BriefingLinkWidget.vue'
import CalendarWidget from './CalendarWidget.vue'
import CountdownWidget from './CountdownWidget.vue'
import DeviceOnlineWidget from './DeviceOnlineWidget.vue'
import DockerContainersWidget from './DockerContainersWidget.vue'
import GithubTrendingWidget from './GithubTrendingWidget.vue'
import HealthCheckWidget from './HealthCheckWidget.vue'
import ImportantDatesWidget from './ImportantDatesWidget.vue'
import MagpieUsageWidget from './MagpieUsageWidget.vue'
import MediaRecommendationsWidget from './MediaRecommendationsWidget.vue'
import MoviePilotSubscriptionsWidget from './MoviePilotSubscriptionsWidget.vue'
import NasStatusWidget from './NasStatusWidget.vue'
import TodoSummaryWidget from './TodoSummaryWidget.vue'
import WeatherWidget from './WeatherWidget.vue'

/**
 * widgetId → 卡片组件。每个组件 props 统一为
 * { instance, data, loading, error }，emit('refresh') 触发强制刷新。
 * 新增小组件：后端 registry 注册 + 这里登记一行。
 */
export const widgetComponents: Record<string, Component> = {
  'nas-status': NasStatusWidget,
  'docker-containers': DockerContainersWidget,
  'health-check': HealthCheckWidget,
  'device-online': DeviceOnlineWidget,
  countdown: CountdownWidget,
  'briefing-link': BriefingLinkWidget,
  'todo-summary': TodoSummaryWidget,
  'magpie-usage': MagpieUsageWidget,
  calendar: CalendarWidget,
  'media-recommendations': MediaRecommendationsWidget,
  weather: WeatherWidget,
  'important-dates': ImportantDatesWidget,
  'github-trending': GithubTrendingWidget,
  'moviepilot-subscriptions': MoviePilotSubscriptionsWidget,
}
