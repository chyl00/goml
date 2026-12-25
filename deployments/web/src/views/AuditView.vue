<script setup lang="ts">
import { onMounted } from 'vue'
import { apiGet } from '@/api/endpoints'
import { useList } from '@/composables/useCrud'

const { loading, data, reload } = useList(apiGet.audit)

onMounted(reload)
</script>

<template>
  <div class="page">
    <div class="toolbar">
      <a-button @click="reload">刷新</a-button>
    </div>
    <a-table :data-source="data" :loading="loading" :pagination="{ pageSize: 20 }" size="small" row-key="id">
      <a-table-column key="id" title="ID" data-index="id" :width="70" />
      <a-table-column key="actor" title="操作人" data-index="actor" :width="120" />
      <a-table-column key="action" title="操作" data-index="action" :width="160" />
      <a-table-column key="resource" title="资源" data-index="resource" ellipsis />
      <a-table-column key="ip" title="IP" data-index="ip" :width="140" />
      <a-table-column key="createdAt" title="时间" data-index="createdAt" :width="180" />
    </a-table>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
