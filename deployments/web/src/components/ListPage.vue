<script setup lang="ts">
// 通用列表页骨架：工具栏插槽 + a-table + loading + 分页。
// 视图只保留列定义与业务操作，消除 13 个视图复制粘贴的脚手架。
defineProps<{
  dataSource: Record<string, unknown>[]
  loading?: boolean
  rowKey?: string
  pagination?: false | Record<string, unknown>
  columns: Array<Record<string, unknown>>
}>()
</script>

<template>
  <div class="page">
    <div class="toolbar"><slot name="toolbar" /></div>
    <a-table
      :data-source="dataSource"
      :loading="loading"
      :row-key="rowKey"
      :columns="columns"
      :pagination="pagination"
      size="small"
    />
  </div>
</template>

<style scoped>
.toolbar {
  margin-bottom: var(--space-3);
  display: flex;
  gap: var(--space-2);
}
</style>
