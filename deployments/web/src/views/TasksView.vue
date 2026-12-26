<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { TOKEN_KEY } from '@/api/client'
import { useList, useConfirm, withSubmit } from '@/composables/useCrud'
import { genId } from '@/utils/id'

const { loading, data, reload } = useList(apiGet.tasks)
const confirm = useConfirm()

const modalOpen = ref(false)
const submitting = ref(false)
// 对齐后端 types.SubmitReq：id(必填幂等键) / image / command[] / submitter / timeoutSeconds / concurrencyGroup
const form = reactive({ id: '', image: 'mini-ml-trainer:latest', command: 'echo hello', submitter: 'dev', timeoutSeconds: 3600, concurrencyGroup: 'default' })
const logs = ref<string>('')
const logsOpen = ref(false)
const logsLoading = ref(false)

const phaseColor: Record<string, string> = {
  Pending: 'default', Queued: 'processing', Blocked: 'warning', Running: 'processing',
  Succeeded: 'success', Failed: 'error', Cancelled: 'default', TimedOut: 'error',
}

onMounted(reload)

function openModal() {
  Object.assign(form, { id: '', image: 'mini-ml-trainer:latest', command: 'echo hello', submitter: 'dev', timeoutSeconds: 3600, concurrencyGroup: 'default' })
  modalOpen.value = true
}

async function submit() {
  await withSubmit(submitting, async () => {
    const created = await apiPost.createTask({
      ...form,
      id: form.id || genId('task'),
      command: form.command.split(/\s+/).filter(Boolean),
    })
    modalOpen.value = false
    reload()
    if (created?.id) viewLogs(created.id)
  })
}

async function cancel(id: string) {
  await confirm('取消任务', `确定取消任务 ${id} 吗？该操作不可恢复。`, async () => {
    await apiPost.cancelTask(id)
    reload()
  })
}

async function viewLogs(id: string) {
  logsOpen.value = true
  logsLoading.value = true
  logs.value = ''
  try {
    const res = await fetch(`/api/v1/tasks/${encodeURIComponent(id)}/logs`, {
      headers: { Authorization: `Bearer ${localStorage.getItem(TOKEN_KEY) ?? ''}` },
    })
    const reader = res.body?.getReader()
    const decoder = new TextDecoder()
    if (!reader) return
    let buffer = ''
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })
      // 标准 SSE：按空行分帧，取 data: 前缀内容
      const frames = buffer.split('\n\n')
      buffer = frames.pop() ?? ''
      for (const frame of frames) {
        const line = frame.startsWith('data: ') ? frame.slice(6) : frame
        logs.value += line
      }
    }
  } finally {
    logsLoading.value = false
  }
}
</script>

<template>
  <div class="page">
    <div class="toolbar">
      <a-button type="primary" @click="openModal">提交任务</a-button>
      <a-button @click="reload">刷新</a-button>
    </div>
    <a-table :data-source="data" :loading="loading" :pagination="{ pageSize: 20 }" size="small" row-key="id">
      <a-table-column key="id" title="ID" data-index="id" :width="220" ellipsis>
        <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
      </a-table-column>
      <a-table-column key="phase" title="状态" data-index="phase" :width="110">
        <template #default="{ record }"><a-tag :color="phaseColor[record.phase]">{{ record.phase }}</a-tag></template>
      </a-table-column>
      <a-table-column key="image" title="镜像" data-index="image" ellipsis />
      <a-table-column key="submitter" title="提交人" data-index="submitter" :width="100" />
      <a-table-column key="priority" title="优先级" data-index="priority" :width="80" />
      <a-table-column key="op" title="操作" :width="140" fixed="right">
        <template #default="{ record }">
          <a-button size="small" @click="viewLogs(record.id)">日志</a-button>
          <a-button v-if="['Pending','Queued','Running'].includes(record.phase)" size="small" danger @click="cancel(record.id)">取消</a-button>
        </template>
      </a-table-column>
    </a-table>

    <a-modal v-model:open="modalOpen" title="提交任务" :confirm-loading="submitting" @ok="submit" width="560px">
      <a-form layout="vertical">
        <a-form-item label="任务 ID（可选，留空自动生成）"><a-input v-model:value="form.id" placeholder="auto" /></a-form-item>
        <a-form-item label="镜像" required><a-input v-model:value="form.image" /></a-form-item>
        <a-form-item label="启动命令" required><a-input v-model:value="form.command" /></a-form-item>
        <a-form-item label="提交人"><a-input v-model:value="form.submitter" /></a-form-item>
        <a-form-item label="超时（秒）"><a-input-number v-model:value="form.timeoutSeconds" :min="1" style="width: 100%" /></a-form-item>
        <a-form-item label="并发分组"><a-input v-model:value="form.concurrencyGroup" /></a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="logsOpen" title="任务日志（实时流）" :footer="null" width="720px">
      <pre v-if="logsLoading" class="skeleton-row" style="height: 200px" />
      <pre v-else class="code-block" style="max-height: 480px">{{ logs || '(暂无日志)' }}</pre>
    </a-modal>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
