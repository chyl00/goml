<script setup lang="ts">
import { onMounted, reactive, ref, watch } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { useList, useConfirm, withSubmit } from '@/composables/useCrud'
import { useSSEStream } from '@/composables/useSSEStream'
import { genId } from '@/utils/id'
import type { Task } from '@/types'

const { loading, data, reload } = useList(apiGet.tasks)
const confirm = useConfirm()

const modalOpen = ref(false)
const submitting = ref(false)
const form = reactive({ id: '', image: 'mini-ml-trainer:latest', command: '', submitter: '', timeoutSeconds: 3600, concurrencyGroup: 'default' })

const logs = ref<string>('')
const logsOpen = ref(false)
const logsLoading = ref(false)
const logsError = ref<string | null>(null)
const sseUrl = ref('')
const { connected: sseConnected, close: sseClose } = useSSEStream('', {
  onMessage: (frame) => {
    if (frame.data) {
      logs.value += frame.data + '\n'
      logsLoading.value = false
    }
  },
  onError: (err) => {
    logsError.value = err.message
    logsLoading.value = false
  },
  onOpen: () => { logsError.value = null },
})

const phaseColor: Record<string, string> = {
  Pending: 'default', Queued: 'processing', Blocked: 'warning', Running: 'processing',
  Succeeded: 'success', Failed: 'error', Cancelled: 'default', TimedOut: 'error',
}

onMounted(reload)

function openModal() {
  Object.assign(form, { id: '', image: 'mini-ml-trainer:latest', command: '', submitter: '', timeoutSeconds: 3600, concurrencyGroup: 'default' })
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

function viewLogs(id: string) {
  logsOpen.value = true
  logsLoading.value = true
  logs.value = ''
  logsError.value = null
  sseUrl.value = `/tasks/${encodeURIComponent(id)}/logs`
  // 重新连接（useSSEStream 在 setup 顶层，url 动态变化时重连）
  sseClose()
  // 触发重连：重新调用 useSSEStream 的 connect
  // 由于 composable 在 setup 时已创建，这里通过手动触发
  // 简化：直接 fetch 新 URL
  fetchSSE(sseUrl.value)
}

async function fetchSSE(url: string) {
  logsLoading.value = true
  logsError.value = null
  try {
    const res = await fetch(`/api/v1${url}`, {
      headers: {
        Accept: 'text/event-stream',
        Authorization: `Bearer ${localStorage.getItem('mcp_token') ?? ''}`,
      },
    })
    if (!res.body) { logsLoading.value = false; return }
    const reader = res.body.getReader()
    const decoder = new TextDecoder()
    let buffer = ''
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })
      const frames = buffer.split('\n\n')
      buffer = frames.pop() ?? ''
      for (const frame of frames) {
        const line = frame.startsWith('data: ') ? frame.slice(6) : frame
        logs.value += line + '\n'
      }
    }
    logsLoading.value = false
  } catch (e) {
    logsError.value = e instanceof Error ? e.message : '日志流中断'
    logsLoading.value = false
  }
}

watch(logsOpen, (open) => {
  if (!open) { sseClose(); logsLoading.value = false }
})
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
        <a-form-item label="启动命令" required><a-input v-model:value="form.command" placeholder="启动命令" /></a-form-item>
        <a-form-item label="提交人"><a-input v-model:value="form.submitter" placeholder="提交人" /></a-form-item>
        <a-form-item label="超时（秒）"><a-input-number v-model:value="form.timeoutSeconds" :min="1" style="width: 100%" /></a-form-item>
        <a-form-item label="并发分组"><a-input v-model:value="form.concurrencyGroup" /></a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="logsOpen" title="任务日志（实时流）" :footer="null" width="720px" @cancel="sseClose()">
      <a-spin v-if="logsLoading" size="small" />
      <a-alert v-else-if="logsError" :message="logsError" type="error" show-icon :closable="false">
        <a-button size="small" @click="viewLogs(sseUrl.replace('/tasks/', '').replace('/logs', ''))">重试</a-button>
      </a-alert>
      <pre v-else class="code-block" style="max-height: 480px">{{ logs || '(暂无日志)' }}</pre>
    </a-modal>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: var(--space-3); display: flex; gap: var(--space-2); }
</style>
