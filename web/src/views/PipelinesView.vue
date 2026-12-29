<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ReloadOutlined } from '@ant-design/icons-vue'
import { apiGet, apiPost } from '@/shared/api/endpoints'
import { useList, useConfirm, withSubmit } from '@/shared/composables/useCrud'
import { useAuthStore } from '@/stores/auth'
import { formatDateTime } from '@/shared/utils/format'
import ListPage from '@/shared/components/ListPage.vue'
import StatusTag from '@/shared/components/StatusTag.vue'

const { loading, data, error, reload } = useList(apiGet.pipelines)
const confirm = useConfirm()
const auth = useAuthStore()
const canWrite = computed(() => auth.hasPermission('pipelines:write'))
const submitting = ref(false)

onMounted(() => reload({ limit: 20 }))

async function retry(id: string) {
  if (!canWrite.value) return
  await confirm('重试流水线', `确定重试流水线 ${id} 吗？`, async () => {
    return withSubmit(submitting, async () => {
      await apiPost.retryPipeline(id)
      await reload({ silent: true })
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
    @retry="reload({ limit: 20 })"
  >
    <template #toolbar>
      <span class="toolbar-spacer" />
      <a-button :loading="loading" @click="reload({ limit: 20 })">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
    </template>
    <a-table-column key="id" title="流水线 ID" data-index="id" :width="240" ellipsis>
      <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
    </a-table-column>
    <a-table-column key="phase" title="状态" data-index="phase" :width="110">
      <template #default="{ record }"><StatusTag :phase="record.phase" /></template>
    </a-table-column>
    <a-table-column key="currentStep" title="当前步骤" data-index="currentStep" :width="160" ellipsis>
      <template #default="{ record }">
        <span :title="record.currentStep">{{ record.currentStep || '—' }}</span>
      </template>
    </a-table-column>
    <a-table-column key="message" title="最近消息" data-index="message" ellipsis>
      <template #default="{ record }">
        <span :title="record.message">{{ record.message || '—' }}</span>
      </template>
    </a-table-column>
    <a-table-column key="attempt" title="尝试次数" data-index="attempt" :width="100" />
    <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="170">
      <template #default="{ record }">
        <span :title="record.createdAt">{{ formatDateTime(record.createdAt) }}</span>
      </template>
    </a-table-column>
    <a-table-column key="op" title="操作" :width="100" fixed="right">
      <template #default="{ record }">
        <!-- 后端仅允许 Failed 状态重试，且需 pipelines:write 权限 -->
        <a-button
          size="small"
          :loading="submitting"
          :disabled="!canWrite || record.phase !== 'Failed'"
          :title="record.phase !== 'Failed' ? '仅失败（Failed）状态的流水线可重试' : '需要 pipelines:write 权限'"
          @click="retry(record.id)"
        >重试</a-button>
      </template>
    </a-table-column>
  </ListPage>
</template>
