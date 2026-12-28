<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { apiGet, apiPost } from '@/shared/api/endpoints'
import { useList, useConfirm, withSubmit } from '@/shared/composables/useCrud'
import { useAutoRefresh } from '@/shared/composables/useAutoRefresh'
import { useLogStream } from '@/shared/composables/useLogStream'
import { useFormModal } from '@/shared/composables/useFormModal'
import { isTerminalPhase } from '@/shared/constants/status'
import { genId } from '@/shared/utils/id'
import type { Task } from '@/shared/types'
import ListPage from '@/shared/components/ListPage.vue'
import FormModal from '@/shared/components/FormModal.vue'
import StatusTag from '@/shared/components/StatusTag.vue'

const { loading, data, error, reload } = useList(apiGet.tasks)
const confirm = useConfirm()
const acting = ref(false)

const { modalOpen, submitting, form, open, close, submit: submitForm } = useFormModal(
  () => ({ id: '', image: 'mini-ml-trainer:latest', command: '', submitter: '', timeoutSeconds: 3600, concurrencyGroup: 'default' }),
  async (f) => {
    const created = await apiPost.createTask({
      ...f,
      id: f.id || genId('task'),
      command: f.command.split(/\s+/).filter(Boolean),
    })
    await reload()
    close()
    if (created?.id) viewLogs(created.id)
  },
)

const {
  logs,
  open: logsOpen,
  loading: logsLoading,
  error: logsError,
  start: startLogs,
  close: closeLogs,
  retry: retryLogs,
} = useLogStream()

onMounted(reload)
// 有非终态任务时每 4s 静默刷新（不闪 loading）；全部终态自动停
useAutoRefresh(
  data,
  () => data.value.some((r: Task) => !isTerminalPhase(r.phase)),
  () => reload({ silent: true }),
  4000,
)

async function cancel(id: string) {
  await confirm('取消任务', `确定取消任务 ${id} 吗？该操作不可恢复。`, async () => {
    return withSubmit(acting, async () => {
      await apiPost.cancelTask(id)
      reload()
    })
  })
}

function viewLogs(id: string) {
  startLogs(`/api/v1/tasks/${encodeURIComponent(id)}/logs`)
}
</script>

<template>
  <ListPage
    :data-source="data"
    :loading="loading"
    :error="error"
    :pagination="{ pageSize: 20 }"
    row-key="id"
    empty-text="暂无任务"
    empty-hint="去提交第一个任务，体验通用计算任务调度"
    empty-action-text="提交任务"
    @retry="reload()"
    @empty-action="open()"
  >
    <template #toolbar>
      <a-button type="primary" @click="open()">提交任务</a-button>
      <a-button @click="reload()">刷新</a-button>
    </template>
    <a-table-column key="id" title="ID" data-index="id" :width="220" ellipsis>
      <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
    </a-table-column>
    <a-table-column key="phase" title="状态" data-index="phase" :width="110">
      <template #default="{ record }"><StatusTag :phase="record.phase" /></template>
    </a-table-column>
    <a-table-column key="image" title="镜像" data-index="image" ellipsis />
    <a-table-column key="submitter" title="提交人" data-index="submitter" :width="100" />
    <a-table-column key="priority" title="优先级" data-index="priority" :width="80" />
    <a-table-column key="op" title="操作" :width="140" fixed="right">
      <template #default="{ record }">
        <a-button size="small" @click="viewLogs(record.id)">日志</a-button>
        <a-button v-if="['Pending','Queued','Running','Blocked'].includes(record.phase)" size="small" danger @click="cancel(record.id)">取消</a-button>
      </template>
    </a-table-column>

    <template #extra>
      <FormModal v-model:open="modalOpen" title="提交任务" :confirm-loading="submitting" :width="560" @ok="submitForm">
        <a-form layout="vertical">
          <a-form-item label="任务 ID（可选，留空自动生成）"><a-input v-model:value="form.id" placeholder="auto" /></a-form-item>
          <a-form-item label="镜像" required><a-input v-model:value="form.image" /></a-form-item>
          <a-form-item label="启动命令" required><a-input v-model:value="form.command" placeholder="启动命令" /></a-form-item>
          <a-form-item label="提交人"><a-input v-model:value="form.submitter" placeholder="提交人" /></a-form-item>
          <a-form-item label="超时（秒）"><a-input-number v-model:value="form.timeoutSeconds" :min="1" style="width: 100%" /></a-form-item>
          <a-form-item label="并发分组"><a-input v-model:value="form.concurrencyGroup" /></a-form-item>
        </a-form>
      </FormModal>

      <a-modal v-model:open="logsOpen" title="任务日志（实时流）" :footer="null" width="720px" @cancel="closeLogs()">
        <a-spin v-if="logsLoading" size="small" />
        <a-alert v-else-if="logsError" :message="logsError" type="error" show-icon :closable="false">
          <a-button size="small" @click="retryLogs()">重试</a-button>
        </a-alert>
        <pre v-else class="code-block" style="max-height: 480px">{{ logs || '(暂无日志)' }}</pre>
      </a-modal>
    </template>
  </ListPage>
</template>