<script setup lang="ts">
import { provide } from 'vue'
import {
  WIDGET_COLLAPSE_KEY,
  widgetCollapseContext,
} from '../../composables/useWidgetCollapse'

/** 给单个小组件实例提供折叠上下文，WidgetShell 注入后渲染 chevron */
const props = defineProps<{ instanceId: number; editMode: boolean }>()
const emit = defineEmits<{ expand: [] }>()
provide(
  WIDGET_COLLAPSE_KEY,
  widgetCollapseContext(
    props.instanceId,
    () => props.editMode,
    () => emit('expand'),
  ),
)
</script>

<template>
  <slot />
</template>
