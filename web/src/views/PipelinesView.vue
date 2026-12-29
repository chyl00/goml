<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ReloadOutlined, SearchOutlined } from '@ant-design/icons-vue'
import { apiGet, apiPost, apiStreamUrl } from '@/shared/api/endpoints'
import { useList, useConfirm, withSubmit } from '@/shared/composables/useCrud'
import { useLogStream } from '@/shared/composables/useLogStream'
import { useAuthStore } from '@/stores/auth'
import { formatDateTime } from '@/shared/utils/format'
import { matchesKeyword, recordLabel } from '@/shared/utils/display'
import ListPage from '@/shared/components/ListPage.vue'
import ListLimitNotice from '@/shared/components/ListLimitNotice.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import LogViewer from '@/shared/components/LogViewer.vue'
import type { Pipeline } from '@/shared/types'

const LIST_LIMIT = 200
const search = ref('')
const { loading, data, error, reload } = useList(apiGet.pipelines, { defaultLimit: LIST_LIMIT })
const visibleData = computed(() => data.value.filter((p: Pipeline) => matchesKeyword(
  search.value, p.id, p.name, p.modelName, p.phase, p.currentStep, p.message, p.submitter,
)))
const confirm = useConfirm()
const auth = useAuthStore()
const router = useRouter()
const canWrite = computed(() => auth.hasPermission('pipelines:write'))
const retryingId = ref('')

const detailOpen = ref(false)
const selected = ref<Pipeline | null>(null)
const detailLoading = ref(false)
const detailError = ref('')

const STEP_LABELS: Record<string, string> = {
  data_prepare: '数据准备',
  train: '模型训练',
  evaluate: '模型评估',
  register: '模型注册',
}

function stepLabel(step?: string): string {
  if (!step) return '—'
  return STEP_LABELS[step] || step
}

// 重试按钮禁用原因：仅失败状态且具备 pipelines:write 权限才可重试。
// 返回空字符串时表示可点击（a-tooltip 空标题不会弹出误导提示）。
function retryDisabledReason(record: Pipeline): string {
  if (record.phase !== 'Failed') return '仅失败（Failed）状态的流水线可重试'
  if (!canWrite.value) return '需要 pipelines:write 权限'
  return ''
}

onMounted(() => reload())

async function refreshDetail(id?: string) {
  const targetId = id || selected.value?.id
  if (!targetId) return
  detailLoading.value = true
  detailError.value = ''
  try {
    const fresh = await apiGet.pipeline(targetId)
    if (selected.value?.id === targetId) selected.value = fresh
  } catch {
    detailError.value = '流水线详情刷新失败，当前展示列表中已加载的数据'
  } finally {
    detailLoading.value = false
  }
}

function openDetail(record: Pipeline) {
  selected.value = record
  detailOpen.value = true
  void refreshDetail(record.id)
}

async function retry(record: Pipeline) {
  if (!canWrite.value) return
  const id = record.id
  const label = recordLabel(record.name || record.modelName, id)
  await confirm('重试流水线', `确定重试流水线 ${label} 吗？`, async () => {
    const loadingState = {
      get value() { return retryingId.value === id },
      set value(v: boolean) { retryingId.value = v ? id : '' },
    }
    const ok = await withSubmit(loadingState, async () => {
      await apiPost.retryPipeline(id)
      await reload({ silent: true })
      if (detailOpen.value && selected.value?.id === id) await refreshDetail(id)
    })
    return ok
  }, { okText: '重试', successMessage: '已提交重试' })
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
const logsJobId = ref('')

function viewLogs(jobId?: string) {
  if (!jobId) return
  logsJobId.value = jobId
  startLogs(apiStreamUrl.trainingLogs(jobId, 0))
}

function goTraining(jobId?: string) {
  if (!jobId) return
  detailOpen.value = false
  router.push({ path: '/training', query: { job: jobId } })
}

function goTask(taskId?: string) {
  if (!taskId) return
  detailOpen.value = false
  router.push({ path: '/tasks', query: { id: taskId } })
}
</script>

<template>
  <ListPage
    :data-source="visibleData"
    :loading="loading"
    :error="error"
    :pagination="{ pageSize: 20 }"
    row-key="id"
    description="查看训练编排流水线的阶段进度、步骤时间线与训练日志，失败后可一键重试。"
    :empty-text="search.trim() ? '没有匹配的流水线' : '暂无流水线'"
    :empty-hint="search.trim() ? '可尝试更换关键词或清空搜索' : '提交训练作业后流水线状态将在此展示'"
    @retry="reload()"
  >
    <template #toolbar>
      <a-input v-model:value="search" allow-clear placeholder="搜索流水线 ID、模型、状态或消息" class="filter-input" aria-label="搜索流水线">
        <template #prefix><SearchOutlined aria-hidden="true" /></template>
      </a-input>
      <span class="toolbar-spacer" />
      <a-button :loading="loading" @click="reload()">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
    </template>
    <template #before-table>
      <ListLimitNotice :count="data.length" :limit="LIST_LIMIT" label="流水线" />
    </template>
    <a-table-column key="id" title="流水线 ID" data-index="id" :width="230" ellipsis>
      <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
    </a-table-column>
    <a-table-column key="phase" title="状态" data-index="phase" :width="110">
      <template #default="{ record }"><StatusTag :phase="record.phase" /></template>
    </a-table-column>
    <a-table-column key="modelName" title="模型" data-index="modelName" :width="140" ellipsis>
      <template #default="{ record }">{{ record.modelName || '—' }}</template>
    </a-table-column>
    <a-table-column key="currentStep" title="当前步骤" data-index="currentStep" :width="130" ellipsis>
      <template #default="{ record }">
        <span :title="stepLabel(record.currentStep)">{{ stepLabel(record.currentStep) }}</span>
      </template>
    </a-table-column>
    <a-table-column key="message" title="最近消息" data-index="message" ellipsis>
      <template #default="{ record }">
        <span :title="record.message">{{ record.message || '—' }}</span>
      </template>
    </a-table-column>
    <a-table-column key="attempt" title="尝试次数" data-index="attempt" :width="90" />
    <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="170">
      <template #default="{ record }">
        <span :title="record.createdAt">{{ formatDateTime(record.createdAt) }}</span>
      </template>
    </a-table-column>
    <a-table-column key="op" title="操作" :width="150" fixed="right">
      <template #default="{ record }">
        <a-space size="small">
          <a-button size="small" @click="openDetail(record)">详情</a-button>
          <!-- 后端仅允许 Failed 状态重试，且需 pipelines:write 权限 -->
          <a-tooltip :title="retryDisabledReason(record)">
            <span class="retry-wrap">
              <a-button
                size="small"
                :loading="retryingId === record.id"
                :disabled="!canWrite || record.phase !== 'Failed'"
                @click="retry(record)"
              >重试</a-button>
            </span>
          </a-tooltip>
        </a-space>
      </template>
    </a-table-column>

    <template #extra>
      <a-drawer
        v-model:open="detailOpen"
        title="训练流水线详情"
        :width="660"
        :destroy-on-close="false"
        @close="detailOpen = false"
      >
        <template v-if="selected">
          <div class="detail-head">
            <StatusTag :phase="selected.phase" />
            <strong class="detail-title">{{ selected.name || selected.modelName || selected.id }}</strong>
            <span class="detail-attempt">第 {{ selected.attempt || 1 }} 次尝试</span>
          </div>

          <a-alert
            v-if="selected.message"
            :type="selected.phase === 'Failed' ? 'error' : 'info'"
            show-icon
            :message="selected.message"
            class="detail-alert"
          />

          <div class="detail-actions">
            <a-button size="small" :loading="detailLoading" @click="refreshDetail()">
              <ReloadOutlined v-if="!detailLoading" aria-hidden="true" /> 刷新
            </a-button>
            <a-button v-if="selected.trainJobId" size="small" @click="goTraining(selected.trainJobId)">查看训练作业</a-button>
            <a-button v-if="selected.trainJobId" size="small" @click="viewLogs(selected.trainJobId)">查看训练日志</a-button>
            <a-button v-if="selected.dataTaskId" size="small" @click="goTask(selected.dataTaskId)">查看计算任务</a-button>
            <a-tooltip v-if="selected.phase === 'Failed'" :title="retryDisabledReason(selected)">
              <span class="retry-wrap">
                <a-button
                  size="small"
                  type="primary"
                  :loading="retryingId === selected.id"
                  :disabled="!canWrite"
                  @click="retry(selected)"
                >重试流水线</a-button>
              </span>
            </a-tooltip>
          </div>

          <a-alert v-if="detailError" type="warning" show-icon :message="detailError" class="detail-alert" />

          <a-descriptions :column="2" size="small" bordered class="detail-desc">
            <a-descriptions-item label="流水线 ID" :span="2"><code>{{ selected.id }}</code></a-descriptions-item>
            <a-descriptions-item label="模型">{{ selected.modelName || '—' }}</a-descriptions-item>
            <a-descriptions-item label="评估门槛 / 分数">{{ selected.minAccuracy ?? '—' }} / {{ selected.evalScore ?? '—' }}</a-descriptions-item>
            <a-descriptions-item label="提交人">{{ selected.submitter || '—' }}</a-descriptions-item>
            <a-descriptions-item label="创建时间">{{ formatDateTime(selected.createdAt) }}</a-descriptions-item>
            <a-descriptions-item label="更新时间" :span="2">{{ formatDateTime(selected.updatedAt) }}</a-descriptions-item>
            <a-descriptions-item v-if="selected.dataTaskId" label="数据准备任务" :span="2">
              <a-button type="link" size="small" class="link-inline" @click="goTask(selected.dataTaskId)">{{ selected.dataTaskId }}</a-button>
            </a-descriptions-item>
            <a-descriptions-item v-if="selected.trainJobId" label="训练作业" :span="2">
              <a-button type="link" size="small" class="link-inline" @click="goTraining(selected.trainJobId)">{{ selected.trainJobId }}</a-button>
            </a-descriptions-item>
            <a-descriptions-item v-if="selected.mlflowRunId" label="MLflow Run" :span="2"><code>{{ selected.mlflowRunId }}</code></a-descriptions-item>
            <a-descriptions-item v-if="selected.modelVersion" label="登记模型版本" :span="2"><code>{{ selected.modelVersion }}</code></a-descriptions-item>
          </a-descriptions>

          <div class="detail-section-title">步骤时间线</div>
          <a-timeline v-if="selected.steps?.length" class="step-timeline">
            <a-timeline-item v-for="step in selected.steps" :key="step.id">
              <div class="step-head">
                <strong>{{ stepLabel(step.step) }}</strong>
                <StatusTag :phase="step.phase" />
                <span class="step-time">{{ formatDateTime(step.createdAt) }}</span>
              </div>
              <div v-if="step.message" class="step-msg">{{ step.message }}</div>
            </a-timeline-item>
          </a-timeline>
          <a-empty v-else :image="null" description="暂无步骤记录（可能仍在排队或尚未开始执行）" class="step-empty" />
        </template>
        <a-empty v-else description="请选择一条流水线查看详情" />
      </a-drawer>

      <a-modal
        v-model:open="logsOpen"
        :title="`训练日志 · ${logsJobId || '训练任务'}`"
        width="880"
        :footer="null"
        centered
        @cancel="closeLogs"
      >
        <LogViewer
          :logs="logs"
          :loading="logsLoading"
          :error="logsError"
          :filename="`pipeline-training-${logsJobId || 'job'}-logs.txt`"
          empty-text="暂无日志输出（任务可能仍在排队）"
          @retry="retryLogs"
        />
      </a-modal>
    </template>
  </ListPage>
</template>

<style scoped>
.retry-wrap { display: inline-flex; }
.detail-head { display: flex; align-items: center; gap: 8px; margin-bottom: 12px; flex-wrap: wrap; }
.detail-title { font-size: var(--font-size-base); color: var(--mcp-text-strong); }
.detail-attempt { margin-left: auto; font-size: var(--font-size-sm); color: var(--mcp-text-muted); }
.detail-alert { margin-bottom: 12px; }
.detail-actions { display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 14px; }
.detail-desc { margin-bottom: 16px; }
.link-inline { padding: 0; height: auto; }
.detail-section-title { font-weight: 600; color: var(--mcp-text-strong); margin: 4px 0 12px; }
.step-head { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.step-time { font-size: var(--font-size-sm); color: var(--mcp-text-muted); }
.step-msg { margin-top: 4px; color: var(--mcp-text-secondary); word-break: break-word; white-space: pre-wrap; }
.step-empty { margin: 12px 0; }
</style>
