<script setup lang="ts">
// 状态标签：按 phase/status 映射为 antd 彩色 Tag（任务/训练/推理/流水线/导出通用）
// 映射表统一维护在 shared/constants/status.ts，视图禁止再定义局部 phaseColor/statusColor。
import { computed } from 'vue'
import { statusColor, statusLabel } from '../constants/status'

const props = defineProps<{
  phase?: string | null
  label?: string
}>()

const color = computed(() => statusColor(props.phase))
const text = computed(() => props.label ?? statusLabel(props.phase))
const rawTitle = computed(() => (props.phase && props.label == null ? props.phase : undefined))
</script>

<template>
  <a-tag :color="color" :title="rawTitle">{{ text }}</a-tag>
</template>