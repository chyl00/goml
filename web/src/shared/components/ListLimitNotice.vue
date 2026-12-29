<script setup lang="ts">
defineProps<{
  count: number
  limit: number
  label?: string
}>()
</script>

<script lang="ts">
export default {
  name: 'ListLimitNotice',
}
</script>

<template>
  <div v-if="count >= limit" class="list-limit-notice" role="status">
    当前仅展示最近 {{ limit }} 条{{ label || '' }}，更早的历史记录暂未加载。
  </div>
</template>

<style scoped>
.list-limit-notice {
  margin-bottom: var(--space-3);
  padding: 8px 12px;
  font-size: var(--font-size-2xs);
  color: var(--mcp-text-muted);
  background: var(--mcp-surface);
  border: 1px dashed var(--mcp-border);
  border-radius: var(--radius-md);
  line-height: 1.5;
}
</style>