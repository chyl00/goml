<script setup lang="ts">
import { computed } from 'vue'
import type { SelectOption } from '@/shared/types'

type SelectValue = string | string[] | undefined

const props = withDefaults(defineProps<{
  value?: SelectValue
  options: SelectOption[]
  placeholder?: string
  loading?: boolean
  mode?: 'multiple'
  allowClear?: boolean
  disabled?: boolean
}>(), {
  allowClear: true,
  disabled: false,
})

const emit = defineEmits<{
  (e: 'update:value', value: SelectValue): void
  (e: 'change', value: SelectValue): void
}>()

const current = computed({
  // 空字符串统一视为未选择，避免 Ant Design Select 因 value="" 而不显示 placeholder
  get: () => (props.value === '' ? undefined : props.value),
  set: (v: SelectValue) => {
    emit('update:value', v)
    emit('change', v)
  },
})

function filterOption(input: string, option: Record<string, unknown>): boolean {
  const q = input.trim().toLowerCase()
  if (!q) return true
  const label = String(option.label ?? '').toLowerCase()
  const value = String(option.value ?? '').toLowerCase()
  return label.includes(q) || value.includes(q)
}
</script>

<template>
  <a-select
    v-model:value="current"
    class="resource-select"
    :options="options"
    :placeholder="placeholder"
    :loading="loading"
    :mode="mode"
    :allow-clear="allowClear"
    :disabled="disabled"
    :show-search="mode !== 'multiple' || true"
    :filter-option="filterOption"
    :not-found-content="loading ? '加载中…' : '暂无可选项，请稍后重试'"
  />
</template>