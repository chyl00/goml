<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ReloadOutlined } from '@ant-design/icons-vue'
import { apiGet, apiPost } from '@/shared/api/endpoints'
import { useList, useConfirm, withSubmit } from '@/shared/composables/useCrud'
import { formatDateTime } from '@/shared/utils/format'
import ListPage from '@/shared/components/ListPage.vue'
import StatusTag from '@/shared/components/StatusTag.vue'

const { loading, data, error, reload } = useList(apiGet.pipelines)
const confirm = useConfirm()
const submitting = ref(false)

onMounted(reload)

async function retry(id: string) {
  await confirm('重试流水线', `确定重试流水线 ${id} 吗？`, async () => {
    return withSubmit(submitting, async () => {
      await apiPost.retryPipeline(id)
      reload()
    })
  })
}
</script>

<template>
  <ListPage
    :data-source="data"
    :loading="loading"
    :error="error"
    :pagination="{ pageSize: 20 }"
    row-key="id"
    description="查看训练编排流水线的阶段进度，并在失败后一键重试。"
    empty-text="暂无流水线"
    empty-hint="提交训练作业后流水线状态将在此展示"
    @retry="reload()"
  >
    <template #toolbar>
      <span class="toolbar-spacer" />
      <a-button :loading="loading" @click="reload()">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
    </template>
    <a-table-column key="id" title="流水线 ID" data-index="id" :width="240" ellipsis>
      <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
    </a-table-column>
    <a-table-column key="phase" title="状态" data-index="phase" :width="110">
      <template #default="{ record }"><StatusTag :phase="record.phase" /></template>
    </a-table-column>
    <a-table-column key="failedStage" title="失败阶段" data-index="failedStage" :width="110" />
    <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="170">
      <template #default="{ record }">
        <span :title="record.createdAt">{{ formatDateTime(record.createdAt) }}</span>
      </template>
    </a-table-column>
    <a-table-column key="op" title="操作" :width="100" fixed="right">
      <template #default="{ record }">
        <a-button size="small" :disabled="record.phase === 'Running'" @click="retry(record.id)">重试</a-button>
      </template>
    </a-table-column>
  </ListPage>
</template>