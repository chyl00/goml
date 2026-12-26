<script setup lang="ts">
// 状态标签：按 phase 映射为 antd 彩色 Tag（任务/训练/推理/流水线通用）
import { computed } from 'vue'

const props = defineProps<{
  phase: string
}>()

const COLORS: Record<string, string> = {
  Pending: 'default',
  Queued: 'blue',
  Blocked: 'orange',
  Running: 'processing',
  Succeeded: 'success',
  Failed: 'error',
  Cancelled: 'default',
  TimedOut: 'warning',
  Degraded: 'warning',
  Draft: 'default',
}

const color = computed(() => COLORS[props.phase] ?? 'default')
</script>

<template>
  <a-tag :color="color">{{ phase }}</a-tag>
</template>
