<script setup lang="ts">
import { onMounted } from 'vue'
import { apiGet } from '@/shared/api/endpoints'
import { useList } from '@/shared/composables/useCrud'
import ListPage from '@/shared/components/ListPage.vue'

const { loading, data, error, reload } = useList(apiGet.audit)

onMounted(reload)
</script>

<template>
  <ListPage
    :data-source="data"
    :loading="loading"
    :error="error"
    :pagination="{ pageSize: 20 }"
    row-key="id"
    empty-text="暂无审计日志"
    empty-hint="用户操作与系统变更将在此留痕"
    @retry="reload()"
  >
    <template #toolbar><a-button @click="reload()">刷新</a-button></template>
    <a-table-column key="id" title="ID" data-index="id" :width="70" />
    <a-table-column key="actor" title="操作人" data-index="actor" :width="120" />
    <a-table-column key="action" title="操作" data-index="action" :width="160" />
    <a-table-column key="resource" title="资源" data-index="resource" ellipsis />
    <a-table-column key="ip" title="IP" data-index="ip" :width="140" />
    <a-table-column key="createdAt" title="时间" data-index="createdAt" :width="180" />
  </ListPage>
</template>