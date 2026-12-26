<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { useList, useConfirm, withSubmit } from '@/composables/useCrud'

const { loading, data, reload } = useList(apiGet.pipelines)
const confirm = useConfirm()
const submitting = ref(false)

const phaseColor: Record<string, string> = {
  Pending: 'default', Queued: 'processing', Blocked: 'warning', Running: 'processing',
  Succeeded: 'success', Failed: 'error', Cancelled: 'default', TimedOut: 'error',
}

onMounted(reload)

async function retry(id: string) {
  await confirm('重试流水线', `确定重试流水线 ${id} 吗？`, async () => {
    await withSubmit(submitting, async () => {
      await apiPost.retryPipeline(id)
      reload()
    })
  })
}
</script>

<template>
  <div class="page">
    <div class="toolbar"><a-button @click="reload">刷新</a-button></div>
    <a-table :data-source="data" :loading="loading" :pagination="{ pageSize: 20 }" size="small" row-key="id">
      <a-table-column key="id" title="流水线 ID" data-index="id" :width="240" ellipsis>
        <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
      </a-table-column>
      <a-table-column key="phase" title="状态" data-index="phase" :width="110">
        <template #default="{ record }"><a-tag :color="phaseColor[record.phase]">{{ record.phase }}</a-tag></template>
      </a-table-column>
      <a-table-column key="failedStage" title="失败阶段" data-index="failedStage" :width="110" />
      <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="180" />
      <a-table-column key="op" title="操作" :width="100" fixed="right">
        <template #default="{ record }">
          <a-button size="small" :disabled="record.phase === 'Running'" @click="retry(record.id)">重试</a-button>
        </template>
      </a-table-column>
    </a-table>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
