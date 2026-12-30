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
import { ENV_KEY_PATTERN, rowsToRecord, type KeyValueRow } from '@/shared/utils/keyValue'
import { matchesKeyword } from '@/shared/utils/display'
import { formatDateTime } from '@/shared/utils/format'
import type { Task } from '@/shared/types'
import ListPage from '@/shared/components/ListPage.vue'
import ListLimitNotice from '@/shared/components/ListLimitNotice.vue'
import FormModal from '@/shared/components/FormModal.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import LogViewer from '@/shared/components/LogViewer.vue'
import KeyValueEditor from '@/shared/components/KeyValueEditor.vue'

const LIST_LIMIT = 200
const search = ref('')
const { loading, data, error, reload } = useList(apiGet.tasks, { defaultLimit: LIST_LIMIT })
const route = useRoute()
const router = useRouter()
const taskFilter = computed(() => String(route.query.id || '').trim())

function commandText(task: Task): string {
  return [...(task.entrypoint || []), ...(task.command || [])].join(' ').trim()
}

function taskDisplayName(task: Task): string {
  return task.name?.trim() || commandText(task) || '镜像默认命令'
}

function taskResourceText(task: Task): string {
  const r = task.resources || {}
  const parts: string[] = []
  if (r.cpu) parts.push(`${r.cpu} 核`)
  if (r.memory) parts.push(r.memory)
  if (r['nvidia.com/gpu']) parts.push(`${r['nvidia.com/gpu']} GPU`)
  return parts.length ? parts.join(' · ') : '未声明资源'
}

const visibleData = computed(() => data.value.filter((t: Task) => {
  if (taskFilter.value && t.id !== taskFilter.value) return false
  return matchesKeyword(
    search.value,
    t.id, t.name, t.image, t.submitter, t.phase, t.concurrencyGroup,
    taskResourceText(t), commandText(t), t.workingDir,
  )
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

// 通用任务只提供通用镜像示例 + 历史任务镜像，不再把训练镜像作为默认值。
const imageOptions = computed(() => mergeOptions(
  [
    { value: 'alpine:3.20', label: 'alpine:3.20（Shell 脚本 / 通用工具）' },
    { value: 'python:3.12-slim', label: 'python:3.12-slim（Python 脚本）' },
    { value: 'busybox:1.36', label: 'busybox:1.36（轻量命令）' },
  ],
  stringOptions(formOptions.taskImages),
))
const commandOptions = computed(() => stringOptions(
  data.value.flatMap((t: Task) => [(t.entrypoint || []).join(' '), (t.command || []).join(' ')]),
))
const concurrencyOptions = computed(() => stringOptions([
  'default',
  ...formOptions.concurrencyGroups,
  ...data.value.map((t: Task) => t.concurrencyGroup),
]).map((o) => ({ value: o.value, label: o.value })))
const dependsOptions = computed(() => data.value.map((t: Task) => ({
  value: t.id,
  label: `${taskDisplayName(t)} · ${t.phase}`,
})))

const { modalOpen, submitting, form, open, close, submit: submitForm } = useFormModal(
  () => ({
    name: '',
    image: '',
    entrypoint: '',
    command: '',
    workingDir: '',
    envRows: [] as KeyValueRow[],
    cpu: '1',
    memory: '512Mi',
    gpu: 0,
    timeoutMinutes: 60,
    backoffLimit: 2,
    concurrencyGroup: 'default',
    priority: 0,
    dependsOn: [] as string[],
    spot: false,
    callbackUrl: '',
  }),
  async (f) => {
    if (!canWrite.value) throw new Error('需要 tasks:write 权限才能提交任务')
    const image = f.image.trim()
    if (!image) throw new Error('请填写容器镜像，例如 alpine:3.20 或 python:3.12-slim')
    const entrypoint = f.entrypoint.trim() ? splitCommandLine(f.entrypoint) : []
    const command = f.command.trim() ? splitCommandLine(f.command) : []
    const workingDir = f.workingDir.trim()
    if (workingDir && !workingDir.startsWith('/')) {
      throw new Error('工作目录必须是容器内绝对路径，例如 /app')
    }
    const env = rowsToRecord(f.envRows, '环境变量', {
      validateKey: (key) => ENV_KEY_PATTERN.test(key),
      keyHint: '需以字母或下划线开头，且只包含字母、数字和下划线',
    })
    const resources = buildTaskResources(f.cpu, f.memory, f.gpu)
    const timeoutMinutes = Number(f.timeoutMinutes)
    if (!Number.isFinite(timeoutMinutes) || timeoutMinutes < 1 || timeoutMinutes > 1440) {
      throw new Error('超时时间需在 1 到 1440 分钟之间')
    }
    const backoffLimit = Number(f.backoffLimit)
    if (!Number.isInteger(backoffLimit) || backoffLimit < 0 || backoffLimit > 10) {
      throw new Error('失败重试次数需为 0 到 10 的整数')
    }
    const priority = Number(f.priority) || 0
    if (!Number.isInteger(priority) || priority < 0 || priority > 1000) {
      throw new Error('优先级需为 0 到 1000 的整数')
    }
    const callbackUrl = f.callbackUrl.trim()
    if (callbackUrl && !/^https?:\/\//i.test(callbackUrl)) {
      throw new Error('回调 URL 需以 http:// 或 https:// 开头')
    }
    const created = await apiPost.createTask({
      id: genId('task'),
      name: f.name.trim(),
      image,
      entrypoint,
      command,
      workingDir,
      env,
      resources,
      timeoutSeconds: Math.round(timeoutMinutes * 60),
      backoffLimit,
      concurrencyGroup: f.concurrencyGroup.trim() || 'default',
      priority,
      dependsOn: f.dependsOn.map((id) => id.trim()).filter(Boolean),
      spot: f.spot,
      callbackUrl,
      submitter: currentUser.value,
    })
    invalidateFormOptions()
    await reload()
    close()
    if (created?.id) viewLogs(created.id)
  },
)

const advancedOpen = ref<string[]>([])

function buildTaskResources(cpuRaw: string, memoryRaw: string, gpuRaw: number): Record<string, string> {
  const resources: Record<string, string> = {}
  const cpu = cpuRaw.trim()
  if (cpu) {
    if (!/^(?:\d+(?:\.\d+)?|\.\d+|\d+m)$/.test(cpu)) {
      throw new Error('CPU 格式示例：1、0.5 或 500m')
    }
    resources.cpu = cpu
  }
  const memory = memoryRaw.trim()
  if (memory) {
    if (!/^\d+(?:\.\d+)?(?:Ki|Mi|Gi|Ti|K|M|G|T)?$/.test(memory)) {
      throw new Error('内存格式示例：512Mi、2Gi')
    }
    resources.memory = memory
  }
  const gpu = Number(gpuRaw) || 0
  if (!Number.isInteger(gpu) || gpu < 0) throw new Error('GPU 卡数需为非负整数')
  if (gpu > 0) resources['nvidia.com/gpu'] = String(gpu)
  return resources
}

// 快速填充示例：帮助新用户理解“任意镜像 + 任意命令”，填充后仍可自由修改。
function applyPreset(kind: 'shell' | 'python' | 'clear') {
  form.entrypoint = ''
  form.workingDir = ''
  form.envRows = []
  if (kind === 'clear') {
    form.image = ''
    form.command = ''
    form.cpu = '1'
    form.memory = '512Mi'
    form.gpu = 0
    return
  }
  if (kind === 'shell') {
    form.image = 'alpine:3.20'
    form.command = 'sh -c "echo hello from general task && uname -a"'
    form.cpu = '1'
    form.memory = '128Mi'
    form.gpu = 0
    return
  }
  form.image = 'python:3.12-slim'
  form.command = 'python3 -c "import platform; print(\'hello from Python\', platform.python_version())"'
  form.cpu = '1'
  form.memory = '256Mi'
  form.gpu = 0
}

function openTask() {
  if (!canWrite.value) return
  open()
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
  const label = taskDisplayName(record)
  await confirm('取消任务', `确定取消任务「${label}」吗？该操作不可恢复。`, async () => {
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
    description="运行任意容器镜像的批处理、脚本或数据处理任务；不绑定数据集、模型或实验追踪。需要训练模型请使用「训练作业」。"
    :empty-text="taskFilter ? `未找到任务 ${taskFilter}` : search.trim() ? '没有匹配的任务' : '暂无通用任务'"
    :empty-hint="search.trim() ? '可尝试更换关键词或清空搜索' : '使用任意容器镜像提交一个脚本或批处理任务，无需数据集和模型'"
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
      <a-input v-model:value="search" allow-clear placeholder="搜索任务名称、命令、镜像或提交人" class="filter-input" aria-label="搜索通用任务">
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
    <a-table-column key="task" title="任务" :width="360">
      <template #default="{ record }">
        <div class="task-cell">
          <div class="task-name" :title="taskDisplayName(record)">{{ taskDisplayName(record) }}</div>
          <div class="task-meta mono" :title="`${record.id} · ${record.image}`">{{ record.image }}</div>
        </div>
      </template>
    </a-table-column>
    <a-table-column key="phase" title="状态" data-index="phase" :width="110">
      <template #default="{ record }"><StatusTag :phase="record.phase" /></template>
    </a-table-column>
    <a-table-column key="resources" title="资源规格" :width="160">
      <template #default="{ record }">{{ taskResourceText(record) }}</template>
    </a-table-column>
    <a-table-column key="createdAt" title="创建时间" :width="150">
      <template #default="{ record }">{{ formatDateTime(record.createdAt) }}</template>
    </a-table-column>
    <a-table-column key="submitter" title="提交人" data-index="submitter" :width="100" />
    <a-table-column key="op" title="操作" :width="150" fixed="right">
      <template #default="{ record }">
        <a-space size="small">
          <a-button size="small" @click="viewLogs(record.id)">日志</a-button>
          <a-button v-if="canWrite && ['Pending','Queued','Running','Blocked'].includes(record.phase)" size="small" danger @click="cancel(record)">取消</a-button>
        </a-space>
      </template>
    </a-table-column>

    <template #extra>
      <FormModal v-model:open="modalOpen" title="提交通用任务" :confirm-loading="submitting" :width="720" @ok="submitForm">
        <a-form layout="vertical">
          <div class="preset-box">
            <div class="preset-title">快速模板</div>
            <div class="preset-actions">
              <a-button size="small" @click="applyPreset('shell')">Shell 脚本</a-button>
              <a-button size="small" @click="applyPreset('python')">Python 脚本</a-button>
              <a-button size="small" @click="applyPreset('clear')">清空</a-button>
            </div>
            <div class="field-hint">通用任务只负责运行容器镜像，不需要选择数据集或模型；提交后会直接进入调度并输出实时日志。</div>
          </div>
          <a-form-item label="任务名称（可选）">
            <a-input v-model:value="form.name" placeholder="例如：每日数据清洗" :maxlength="120" />
          </a-form-item>
          <a-form-item label="容器镜像" required>
            <a-auto-complete
              v-model:value="form.image"
              :options="imageOptions"
              placeholder="例如 alpine:3.20、python:3.12-slim，或输入自己的镜像地址"
              style="width: 100%"
            />
            <div class="field-hint">支持任意可拉取的容器镜像；平台不预设训练镜像。</div>
          </a-form-item>
          <a-form-item label="启动参数（可选）">
            <a-auto-complete
              v-model:value="form.command"
              :options="commandOptions"
              placeholder='例如：sh -c "echo hello" 或 python3 /app/job.py --limit 100'
              style="width: 100%"
            />
            <div class="field-hint">按空格拆分为参数；镜像有 ENTRYPOINT 时作为其参数，否则替换镜像默认 CMD。留空使用镜像默认命令。</div>
          </a-form-item>
          <a-form-item label="环境变量（可选）">
            <KeyValueEditor
              v-model="form.envRows"
              add-text="添加环境变量"
              empty-text="暂未配置环境变量"
              key-placeholder="变量名，例如 BATCH_SIZE"
              value-placeholder="值"
            />
          </a-form-item>
          <a-row :gutter="12">
            <a-col :span="8">
              <a-form-item label="CPU（核）"><a-input v-model:value="form.cpu" placeholder="1" /></a-form-item>
            </a-col>
            <a-col :span="8">
              <a-form-item label="内存"><a-input v-model:value="form.memory" placeholder="512Mi" /></a-form-item>
            </a-col>
            <a-col :span="8">
              <a-form-item label="GPU（卡）">
                <a-input-number v-model:value="form.gpu" :min="0" :max="8" style="width: 100%" />
              </a-form-item>
            </a-col>
          </a-row>
          <div class="field-hint resource-hint">CPU 示例 1、0.5 或 500m；内存示例 512Mi、2Gi；GPU 填 0 表示不申请。</div>
          <a-row :gutter="12">
            <a-col :span="12">
              <a-form-item label="超时时间（分钟）">
                <a-input-number v-model:value="form.timeoutMinutes" :min="1" :max="1440" style="width: 100%" />
              </a-form-item>
            </a-col>
            <a-col :span="12">
              <a-form-item label="失败重试次数">
                <a-input-number v-model:value="form.backoffLimit" :min="0" :max="10" style="width: 100%" />
              </a-form-item>
            </a-col>
          </a-row>
          <a-collapse v-model:activeKey="advancedOpen" ghost>
            <a-collapse-panel key="advanced" header="高级选项（入口命令、工作目录、依赖、优先级、并发分组、Spot、回调）">
              <a-row :gutter="12">
                <a-col :span="12">
                  <a-form-item label="入口命令（可选）">
                    <a-input v-model:value="form.entrypoint" placeholder="例如 /bin/sh" />
                  </a-form-item>
                </a-col>
                <a-col :span="12">
                  <a-form-item label="容器工作目录（可选）">
                    <a-input v-model:value="form.workingDir" placeholder="例如 /app" />
                  </a-form-item>
                </a-col>
              </a-row>
              <div class="field-hint">入口命令会覆盖镜像 ENTRYPOINT，仅在镜像自带入口且需要替换时填写。</div>
              <a-form-item label="依赖的上游任务（可选）">
                <a-select
                  v-model:value="form.dependsOn"
                  mode="tags"
                  :options="dependsOptions"
                  placeholder="选择或输入上游任务 ID，填写后仅在上游任务成功后运行"
                  style="width: 100%"
                />
              </a-form-item>
              <a-row :gutter="12">
                <a-col :span="12">
                  <a-form-item label="优先级（0-1000，越大越优先）">
                    <a-input-number v-model:value="form.priority" :min="0" :max="1000" style="width: 100%" />
                  </a-form-item>
                </a-col>
                <a-col :span="12">
                  <a-form-item label="并发分组（可选）">
                    <a-auto-complete
                      v-model:value="form.concurrencyGroup"
                      :options="concurrencyOptions"
                      placeholder="default"
                      style="width: 100%"
                    />
                  </a-form-item>
                </a-col>
              </a-row>
              <a-form-item label="回调 URL（可选）">
                <a-input v-model:value="form.callbackUrl" placeholder="https://example.com/hooks/task-finished" />
              </a-form-item>
              <a-form-item label="使用 Spot 抢占式节点">
                <a-switch v-model:checked="form.spot" />
              </a-form-item>
            </a-collapse-panel>
          </a-collapse>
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

<style scoped>
.task-cell { min-width: 0; }
.task-name { font-weight: 500; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.task-meta { font-size: var(--font-size-xs); color: var(--mcp-text-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.preset-box { padding: 10px 12px; margin-bottom: 14px; border: 1px dashed var(--mcp-border); border-radius: 6px; background: var(--mcp-bg-subtle, transparent); }
.preset-title { font-size: var(--font-size-sm); font-weight: 500; margin-bottom: 6px; }
.preset-actions { display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 4px; }
.field-hint { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); line-height: 1.5; }
.resource-hint { margin: -10px 0 12px; }
</style>
