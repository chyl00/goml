<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { PlusOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons-vue'
import { apiGet, apiPost, apiStreamUrl } from '@/shared/api/endpoints'
import { useList, useConfirm, withSubmit } from '@/shared/composables/useCrud'
import { useAutoRefresh } from '@/shared/composables/useAutoRefresh'
import { useLogStream } from '@/shared/composables/useLogStream'
import { useFormModal } from '@/shared/composables/useFormModal'
import { useAuthStore } from '@/stores/auth'
import { mergeOptions, stringOptions, useFormOptions, invalidateFormOptions } from '@/shared/composables/formOptions'
import { isTerminalPhase } from '@/shared/constants/status'
import { genId } from '@/shared/utils/id'
import { splitCommandLine } from '@/shared/utils/command'
import type { Task } from '@/shared/types'
import { matchesKeyword, recordLabel } from '@/shared/utils/display'
import ListPage from '@/shared/components/ListPage.vue'
import ListLimitNotice from '@/shared/components/ListLimitNotice.vue'
import FormModal from '@/shared/components/FormModal.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import LogViewer from '@/shared/components/LogViewer.vue'

const LIST_LIMIT = 200
const search = ref('')
const { loading, data, error, reload } = useList(apiGet.tasks, { defaultLimit: LIST_LIMIT })
const route = useRoute()
const router = useRouter()
const taskFilter = computed(() => String(route.query.id || '').trim())
const visibleData = computed(() => data.value.filter((t: Task) => {
  if (taskFilter.value && t.id !== taskFilter.value) return false
  return matchesKeyword(search.value, t.id, t.jobName, t.image, t.submitter, t.phase, t.concurrencyGroup, (t.command || []).join(' '))
}))
function clearTaskFilter() {
  const query = { ...route.query }
  delete query.id
  router.replace({ path: route.path, query })
}
const confirm = useConfirm()
const auth = useAuthStore()
const canWrite = computed(() => auth.hasPermission('tasks:write'))
const { options: formOptions } = useFormOptions()
const acting = ref(false)

const currentUser = computed(() => auth.user?.username || '')
// 镜像候选：后端配置默认镜像 + 历史训练/推理/任务镜像；仍保留输入框以支持拉取新镜像。
const imageOptions = computed(() => mergeOptions(
  [{ value: formOptions.defaultTrainingImage, label: `${formOptions.defaultTrainingImage}（默认训练镜像）` }],
  stringOptions([...formOptions.taskImages, ...formOptions.trainingImages, ...formOptions.inferenceImages]),
))
const concurrencyOptions = computed(() => stringOptions([
  'default',
  ...formOptions.concurrencyGroups,
  ...data.value.map((t: Task) => t.concurrencyGroup),
]).map((o) => ({ value: o.value, label: o.value })))

const { modalOpen, submitting, form, open, close, submit: submitForm } = useFormModal(
  () => ({
    image: '',
    command: '',
    timeoutSeconds: 3600,
    concurrencyGroup: 'default',
  }),
  async (f) => {
    if (!canWrite.value) throw new Error('需要 tasks:write 权限才能提交任务')
    const image = f.image.trim()
    if (!image) throw new Error('请选择或输入任务镜像')
    const command = splitCommandLine(f.command)
    if (!command.length) throw new Error('请输入启动命令')
    const created = await apiPost.createTask({
      id: genId('task'),
      image,
      command,
      submitter: currentUser.value,
      timeoutSeconds: f.timeoutSeconds,
      concurrencyGroup: f.concurrencyGroup,
    })
    invalidateFormOptions()
    await reload()
    close()
    if (created?.id) viewLogs(created.id)
  },
)

function openTask() {
  if (!canWrite.value) return
  open()
  if (!form.image) form.image = formOptions.defaultTrainingImage
}

const {
  logs,
  open: logsOpen,
  loading: logsLoading,
  error: logsError,
  start: startLogs,
  close: closeLogs,
  retry: retryLogs,
} = useLogStream()
const currentLogId = ref('')

onMounted(reload)
// 有非终态任务时每 4s 静默刷新（不闪 loading）；全部终态自动停
useAutoRefresh(
  data,
  () => data.value.some((r: Task) => !isTerminalPhase(r.phase)),
  () => reload({ silent: true }),
  4000,
)

async function cancel(record: Task) {
  if (!canWrite.value) return
  const label = recordLabel(record.jobName || record.image, record.id)
  await confirm('取消任务', `确定取消任务 ${label} 吗？该操作不可恢复。`, async () => {
    return withSubmit(acting, async () => {
      await apiPost.cancelTask(record.id)
      reload()
    })
  })
}

function viewLogs(id: string) {
  currentLogId.value = id
  startLogs(apiStreamUrl.taskLogs(id))
}
</script>

<template>
  <ListPage
    :data-source="visibleData"
    :loading="loading"
    :error="error"
    :pagination="{ pageSize: 20 }"
    row-key="id"
    description="提交并跟踪通用计算任务的执行状态、优先级与实时日志。"
    :empty-text="taskFilter ? `未找到任务 ${taskFilter}` : search.trim() ? '没有匹配的任务' : '暂无任务'"
    :empty-hint="search.trim() ? '可尝试更换关键词或清空搜索' : '去提交第一个任务，体验通用计算任务调度'"
    :empty-action-text="canWrite ? '提交任务' : ''"
    @retry="reload()"
    @empty-action="openTask"
  >
    <template #before-table>
      <ListLimitNotice :count="data.length" :limit="LIST_LIMIT" label="任务" />
      <a-alert v-if="taskFilter" type="info" show-icon style="margin-bottom: var(--space-3)" :message="`仅显示任务 ${taskFilter}`">
        <template #action>
          <a-button size="small" @click="clearTaskFilter">查看全部</a-button>
        </template>
      </a-alert>
    </template>
    <template #toolbar>
      <a-input v-model:value="search" allow-clear placeholder="搜索任务 ID、镜像、提交人或命令" class="filter-input" aria-label="搜索任务">
        <template #prefix><SearchOutlined aria-hidden="true" /></template>
      </a-input>
      <span class="toolbar-spacer" />
      <a-button :loading="loading" @click="reload()">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
      <a-button type="primary" :disabled="!canWrite" title="需要 tasks:write 权限" @click="openTask">
        <PlusOutlined aria-hidden="true" /> 提交任务
      </a-button>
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
        <a-space size="small">
          <a-button size="small" @click="viewLogs(record.id)">日志</a-button>
          <a-button v-if="canWrite && ['Pending','Queued','Running','Blocked'].includes(record.phase)" size="small" danger @click="cancel(record)">取消</a-button>
        </a-space>
      </template>
    </a-table-column>

    <template #extra>
      <FormModal v-model:open="modalOpen" title="提交任务" :confirm-loading="submitting" :width="560" @ok="submitForm">
        <a-form layout="vertical">
          <a-form-item label="镜像（可搜索选择已有镜像或直接输入）" required>
            <a-auto-complete
              v-model:value="form.image"
              :options="imageOptions"
              placeholder="选择已有镜像，或输入新的镜像地址"
              style="width: 100%"
            />
            <div class="muted" style="margin-top: 4px">候选来自平台默认镜像与此前训练/推理/任务使用的镜像。</div>
          </a-form-item>
          <a-form-item label="启动命令" required>
            <a-auto-complete
              v-model:value="form.command"
              :options="stringOptions(data.map((t: Task) => (t.command || []).join(' '))).map((o) => ({ value: o.value }))"
              placeholder="如：python train.py --epochs 3"
              style="width: 100%"
            />
          </a-form-item>
          <a-form-item label="超时（秒）"><a-input-number v-model:value="form.timeoutSeconds" :min="1" style="width: 100%" /></a-form-item>
          <a-form-item label="并发分组（可选择已有分组或直接输入）">
            <a-auto-complete
              v-model:value="form.concurrencyGroup"
              :options="concurrencyOptions"
              placeholder="default"
              style="width: 100%"
            />
          </a-form-item>
        </a-form>
      </FormModal>

      <a-modal v-model:open="logsOpen" :title="`任务日志（实时流）${currentLogId ? ' · ' + currentLogId : ''}`" :footer="null" width="760px" @cancel="closeLogs()">
        <LogViewer
          :logs="logs"
          :loading="logsLoading"
          :error="logsError"
          :filename="`task-${currentLogId || 'job'}-logs.txt`"
          empty-text="暂无日志输出（任务可能仍在排队）"
          @retry="retryLogs"
        />
      </a-modal>
    </template>
  </ListPage>
</template>