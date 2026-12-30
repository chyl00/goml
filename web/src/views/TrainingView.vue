<script setup lang="ts">
import message from '@/shared/utils/message'
import { filterLabelOption } from '@/shared/utils/display'
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { PlusOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons-vue'
import { apiGet, apiPost, apiStreamUrl } from '@/shared/api/endpoints'
import { useAuthStore } from '@/stores/auth'
import { useList, useConfirm, withSubmit } from '@/shared/composables/useCrud'
import { useAutoRefresh } from '@/shared/composables/useAutoRefresh'
import { useLogStream } from '@/shared/composables/useLogStream'
import { useFormModal } from '@/shared/composables/useFormModal'
import { isTerminalPhase } from '@/shared/constants/status'
import { invalidateFormOptions, mergeOptions, stringOptions, useFormOptions } from '@/shared/composables/formOptions'
import { useGpuCapacity } from '@/shared/composables/useGpuCapacity'
import { genId } from '@/shared/utils/id'
import type { Dataset, DatasetVersion, LLMModel, RunMetricPoint, TrainingJob } from '@/shared/types'
import { matchesKeyword, recordLabel } from '@/shared/utils/display'
import ListPage from '@/shared/components/ListPage.vue'
import ListLimitNotice from '@/shared/components/ListLimitNotice.vue'
import FormModal from '@/shared/components/FormModal.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import ResourceSelect from '@/shared/components/ResourceSelect.vue'
import LogViewer from '@/shared/components/LogViewer.vue'
import GpuCapacityPanel from '@/shared/components/GpuCapacityPanel.vue'

const auth = useAuthStore()
const canWrite = computed(() => auth.hasPermission('training:write'))
const LIST_LIMIT = 200
const search = ref('')
const { loading, data, error, reload } = useList(apiGet.trainings, { defaultLimit: LIST_LIMIT })
const route = useRoute()
const router = useRouter()
const jobFilter = computed(() => String(route.query.job || '').trim())
const visibleData = computed(() => data.value.filter((j: TrainingJob) => {
  if (jobFilter.value && j.id !== jobFilter.value) return false
  return matchesKeyword(search.value, j.id, j.name, j.modelName, j.experimentName, j.image, j.submitter, j.phase, j.config)
}))
function clearJobFilter() {
  const query = { ...route.query }
  delete query.job
  router.replace({ path: route.path, query })
}
const confirm = useConfirm()
const acting = ref(false)
const cloningFrom = ref<string | null>(null)
const { options: formOptions } = useFormOptions()

const finetuneLabels: Record<string, string> = {
  lora: 'LoRA（参数高效微调）',
  qlora: 'QLoRA（4bit 量化 LoRA）',
  sft: 'SFT（全参数监督微调）',
  full: 'Full（全量继续预训练）',
  rlhf: 'RLHF（人类反馈强化学习）',
}
const finetuneOptions = computed(() => formOptions.finetuneTypes.map((value) => ({
  value,
  label: finetuneLabels[value] || value,
})))

// 下拉候选全部来自后端已有资源：LLM 模型目录、模型版本/训练/实验聚合选项与数据集列表。
const llmModels = ref<LLMModel[]>([])
const datasets = ref<Dataset[]>([])
const datasetVersions = ref<DatasetVersion[]>([])
const datasetVersionsLoading = ref(false)
const candidatesLoading = ref(false)
async function loadCandidates() {
  candidatesLoading.value = true
  try {
    const [mRes, dRes] = await Promise.allSettled([apiGet.llmModels(), apiGet.datasets(200)])
    if (mRes.status === 'fulfilled') llmModels.value = mRes.value
    if (dRes.status === 'fulfilled') datasets.value = dRes.value
    if (mRes.status === 'rejected' || dRes.status === 'rejected') {
      message.warning('部分候选资源加载失败，模型或数据集下拉可能不完整')
    }
  } finally {
    candidatesLoading.value = false
  }
}

function configValue(config: string | undefined, key: string): string {
  const m = new RegExp(`^\\s*${key}:\\s*(.+?)\\s*$`, 'm').exec(config || '')
  return m ? m[1].replace(/^["']|["']$/g, '') : ''
}
function configNumber(config: string | undefined, key: string, fallback: number): number {
  const n = Number(configValue(config, key))
  return Number.isFinite(n) && n > 0 ? n : fallback
}
const modelNameOptions = computed(() => stringOptions([
  ...llmModels.value.map((m) => m.id),
  ...formOptions.modelNames,
  ...data.value.map((t: TrainingJob) => t.modelName),
]))
const experimentOptions = computed(() => stringOptions([
  ...formOptions.experimentNames,
  ...data.value.map((t: TrainingJob) => t.experimentName),
]))
const imageTagLabel = (image: string) => {
  if (image.endsWith(':cpu')) return `${image}（CPU 版）`
  if (image.endsWith(':gpu')) return `${image}（GPU / CUDA 版）`
  return image
}
const imageOptions = computed(() => mergeOptions(
  [{ value: formOptions.defaultTrainingImage, label: `${formOptions.defaultTrainingImage}（默认 CPU 训练镜像）` }],
  stringOptions([...formOptions.trainingImages, ...data.value.map((t: TrainingJob) => t.image)])
    .map((o) => ({ ...o, label: imageTagLabel(o.value) })),
))
const baseModelOptions = computed(() => stringOptions([
  ...llmModels.value.map((m) => m.id),
  ...formOptions.modelNames,
  ...data.value.map((t: TrainingJob) => configValue(t.config, 'base_model')),
]))
const datasetOptions = computed(() => datasets.value.map((ds) => ({
  value: ds.id,
  label: `${ds.name}（${ds.id} · 最新 ${ds.latestVersion || '未上传'}）`,
})))
const datasetVersionOptions = computed(() => datasetVersions.value.map((v) => ({
  value: v.version,
  label: `${v.version} · ${v.format || '—'} · ${v.rowCount ?? 0} 行${v.status === 'ready' ? '' : `（${v.status}）`}`,
  disabled: v.status !== 'ready',
})))
let datasetVersionReq = 0
async function loadDatasetVersions(datasetId: string, preferredVersion = '') {
  const reqId = ++datasetVersionReq
  datasetVersionsLoading.value = true
  try {
    const list = datasetId ? await apiGet.datasetVersions(datasetId, 50) : []
    if (reqId !== datasetVersionReq || form.datasetId !== datasetId) return
    datasetVersions.value = list
    const ready = list.filter((v) => v.status === 'ready')
    const wanted = preferredVersion || form.datasetVersion
    if (wanted && ready.some((v) => v.version === wanted)) {
      form.datasetVersion = wanted
    } else {
      form.datasetVersion = ready[0]?.version || ''
    }
  } catch (e) {
    if (reqId === datasetVersionReq) {
      datasetVersions.value = []
      message.warning(e instanceof Error ? e.message : '加载数据集版本失败')
    }
  } finally {
    if (reqId === datasetVersionReq) datasetVersionsLoading.value = false
  }
}
watch(() => form.datasetId, (id) => {
  if (!modalOpen.value) return
  const preferred = form.datasetVersion
  datasetVersions.value = []
  form.datasetVersion = ''
  void loadDatasetVersions(id || '', preferred)
})
const cpuImageSelected = computed(() => {
  const img = (form.image || formOptions.defaultTrainingImage || '').trim()
  if (!form.gpuPerWorker) return false
  return img.endsWith(':cpu') || img === 'mini-ml-trainer:latest' || img === 'mini-ml-trainer'
})
const checkpointOptions = computed(() => stringOptions([
  ...data.value.map((t: TrainingJob) => t.checkpointS3Uri),
]))

// 对齐后端 types.SubmitTrainingReq：id 由前端自动生成幂等键；config 默认由可视化微调参数生成，仅在手动 YAML 模式下直接使用。
const defaultTrainingForm = () => ({
  name: '', modelName: '', experimentName: '', image: '',
  workers: 1, gpuPerWorker: 0, config: '', customConfig: false, timeoutSeconds: 3600,
  finetuneType: 'lora', baseModel: '', datasetId: '', datasetVersion: '', lr: 0.0002, epochs: 3, batchSize: 8,
  loraRank: 16, loraAlpha: 32, resume: false, spot: false, checkpointS3Uri: '',
})
const advancedOpen = ref<string[]>([])

// buildFinetuneYaml 把微调表单转成后端 validateTrainingConfig 认可的训练 YAML（仍可手工编辑）。
function buildFinetuneYaml(f: ReturnType<typeof defaultTrainingForm>): string {
  const lines = [
    `finetune_type: ${f.finetuneType}`,
    `lr: ${Number(f.lr) || 0.0002}`,
    `epochs: ${Math.max(1, Math.round(Number(f.epochs) || 3))}`,
    `batch_size: ${Math.max(1, Math.round(Number(f.batchSize) || 8))}`,
  ]
  if (f.baseModel.trim()) lines.push(`base_model: ${f.baseModel.trim()}`)
  if (f.datasetId.trim()) {
    lines.push(`dataset_id: ${f.datasetId.trim()}`)
    if (f.datasetVersion.trim()) lines.push(`dataset_version: ${f.datasetVersion.trim()}`)
  }
  if (f.finetuneType === 'lora' || f.finetuneType === 'qlora') {
    lines.push(`lora_rank: ${Math.max(1, Math.round(Number(f.loraRank) || 16))}`)
    lines.push(`lora_alpha: ${Math.max(1, Math.round(Number(f.loraAlpha) || 32))}`)
    if (f.finetuneType === 'qlora') lines.push('load_in_4bit: true')
  }
  if (f.finetuneType === 'rlhf') lines.push('rlhf: true')
  return lines.join('\n') + '\n'
}

function finetuneTypeOf(config?: string): string {
  const m = /finetune_type:\s*([a-zA-Z0-9_-]+)/.exec(config || '')
  return m ? m[1].toUpperCase() : '—'
}

const { modalOpen, submitting, form, open, close, submit: submitForm } = useFormModal(
  defaultTrainingForm,
  async (f) => {
    const newId = genId('train')
    guardTrainingGpu(f)
    // 手动 YAML 模式才直接采用文本框内容；普通模式始终根据上方可视化参数重新生成，避免旧 YAML 静默覆盖表单修改。
    const config = f.customConfig ? f.config.trim() : buildFinetuneYaml(f).trim()
    if (!config) throw new Error('请填写训练配置 YAML，或关闭「手动编辑 YAML」由表单自动生成')
    const overrides = {
      image: f.image,
      modelName: f.modelName,
      experimentName: f.experimentName,
      workers: f.workers,
      gpuPerWorker: f.gpuPerWorker,
      config,
      datasetId: f.datasetId.trim(),
      datasetVersion: f.datasetId.trim() ? f.datasetVersion.trim() : '',
      timeoutSeconds: f.timeoutSeconds,
      resume: f.resume,
      spot: f.spot,
      checkpointS3Uri: f.checkpointS3Uri,
    }
    const created = cloningFrom.value
      ? await apiPost.cloneTraining({ from: cloningFrom.value, id: newId, name: f.name, overrides })
      : await apiPost.createTraining({
        id: newId, name: f.name, modelName: f.modelName, experimentName: f.experimentName,
        image: f.image, workers: f.workers, gpuPerWorker: f.gpuPerWorker,
        config, datasetId: f.datasetId.trim() || undefined,
        datasetVersion: f.datasetId.trim() ? (f.datasetVersion.trim() || undefined) : undefined,
        timeoutSeconds: f.timeoutSeconds,
        resume: f.resume, spot: f.spot, checkpointS3Uri: f.checkpointS3Uri,
      })
    await reload()
    invalidateFormOptions()
    close()
    if (created?.id) viewLogs(created.id, 0, created.workers || f.workers)
  },
)

// 训练作业表单与实验运行共用同一套实时 GPU 容量数据与动态上限逻辑。
const gpuPerWorkerModel = computed({
  get: () => form.gpuPerWorker,
  set: (value: number) => { form.gpuPerWorker = value },
})
const {
  capacity: gpuCapacity,
  loading: gpuCapacityLoading,
  error: gpuCapacityError,
  supported: gpuCapacitySupported,
  remaining: myRemainingGpus,
  maxPerWorker: gpuMaxPerWorker,
  options: gpuOptions,
  load: loadGpuCapacity,
  reset: resetGpuCapacity,
} = useGpuCapacity(computed(() => form.workers), gpuPerWorkerModel)

function guardTrainingGpu(f: { workers: number; gpuPerWorker: number }) {
  if (!gpuCapacitySupported.value) return
  const requested = Math.max(0, Math.floor(Number(f.workers) || 0)) * Math.max(0, Math.floor(Number(f.gpuPerWorker) || 0))
  if (f.gpuPerWorker > gpuMaxPerWorker.value || requested > myRemainingGpus.value) {
    throw new Error(`GPU 算力不足：当前空闲 ${myRemainingGpus.value} 卡，本作业申请 ${requested} 卡`)
  }
}

// 训练日志 SSE（按 rank 查看对应 worker；后端事件为 data: <日志行>）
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
const logRank = ref(0)
const logWorkerCount = ref(1)

onMounted(() => {
  reload()
  loadCandidates()
})
// 有非终态训练作业时每 4s 静默刷新状态（Pending→Running→Succeeded/Failed），全部终态自动停
useAutoRefresh(
  data,
  () => data.value.some((r: TrainingJob) => !isTerminalPhase(r.phase)),
  () => reload({ silent: true }),
  4000,
)

function openModal() {
  cloningFrom.value = null
  advancedOpen.value = []
  datasetVersions.value = []
  resetGpuCapacity()
  open()
  if (!form.image) form.image = formOptions.defaultTrainingImage
  loadCandidates()
  void loadGpuCapacity()
}

function openCloneModal(record: TrainingJob) {
  const cfg = record.config || ''
  const ft = configValue(cfg, 'finetune_type').toLowerCase()
  cloningFrom.value = record.id
  open({
    name: record.name ? `${record.name}-clone` : `${record.id}-clone`,
    modelName: record.modelName || '',
    experimentName: record.experimentName || '',
    image: record.image || formOptions.defaultTrainingImage,
    workers: record.workers || 1,
    gpuPerWorker: record.gpuPerWorker || 0,
    config: cfg,
    // 克隆时原 YAML 可能含自定义字段：默认保留手动模式，并同步解析出的可视参数方便切换。
    customConfig: Boolean(cfg.trim()),
    timeoutSeconds: record.timeoutSeconds || 3600,
    finetuneType: finetuneOptions.value.some((o) => o.value === ft) ? ft : 'lora',
    baseModel: configValue(cfg, 'base_model'),
    datasetId: record.datasetId || configValue(cfg, 'dataset_id'),
    datasetVersion: record.datasetVersion || configValue(cfg, 'dataset_version'),
    lr: configNumber(cfg, 'lr', 0.0002),
    epochs: configNumber(cfg, 'epochs', 3),
    batchSize: configNumber(cfg, 'batch_size', 8),
    loraRank: configNumber(cfg, 'lora_rank', 16),
    loraAlpha: configNumber(cfg, 'lora_alpha', 32),
    resume: Boolean(record.resume),
    spot: Boolean(record.spot),
    checkpointS3Uri: record.checkpointS3Uri || '',
  })
  advancedOpen.value = form.customConfig ? ['advanced'] : []
  datasetVersions.value = []
  if (form.datasetId) void loadDatasetVersions(form.datasetId, form.datasetVersion)
  resetGpuCapacity()
  void loadGpuCapacity()
}

async function retry(id: string) {
  await withSubmit(acting, async () => {
    await apiPost.retryTraining(id)
    reload()
  })
}

async function cancel(record: TrainingJob) {
  const label = recordLabel(record.name || record.modelName || record.experimentName, record.id)
  await confirm('取消训练作业', `确定取消训练作业 ${label} 吗？该操作不可恢复。`, async () => {
    await apiPost.cancelTraining(record.id)
    reload()
  })
}

function viewLogs(id: string, rank = 0, workers = 1) {
  currentLogId.value = id
  logRank.value = rank
  logWorkerCount.value = Math.max(1, workers || 1)
  startLogs(apiStreamUrl.trainingLogs(id, rank))
}

// ---- 训练监控：读取 MLflow Run 指标历史（loss / lr / gpu_util / throughput 等由训练脚本上报）----
interface MetricSeries {
  name: string
  points: RunMetricPoint[]
  latest: string
  min: string
  max: string
}
const monitorOpen = ref(false)
const monitorLoading = ref(false)
const monitorError = ref('')
const monitorJobId = ref('')
const monitorRunId = ref('')
const monitorStatus = ref('')
const monitorSeries = ref<MetricSeries[]>([])
const monitorTags = ref<Record<string, string>>({})

function formatMetric(v: number): string {
  if (!Number.isFinite(v)) return '—'
  if (Math.abs(v) >= 1000) return v.toFixed(1)
  if (Math.abs(v) >= 1) return v.toFixed(3)
  return v.toPrecision(4)
}

function sparklinePoints(points: RunMetricPoint[]): string {
  if (!points.length) return ''
  const w = 520
  const h = 72
  const xs = points.map((p, i) => Number(p.step ?? i))
  const ys = points.map((p) => Number(p.value))
  const minX = Math.min(...xs)
  const maxX = Math.max(...xs)
  const minY = Math.min(...ys)
  const maxY = Math.max(...ys)
  const spanX = maxX - minX || 1
  const spanY = maxY - minY || 1
  return points
    .map((p, i) => {
      const x = ((xs[i] - minX) / spanX) * (w - 8) + 4
      const y = h - 4 - ((ys[i] - minY) / spanY) * (h - 8)
      return `${x.toFixed(1)},${y.toFixed(1)}`
    })
    .join(' ')
}

async function openMonitor(record: TrainingJob) {
  monitorOpen.value = true
  monitorJobId.value = record.id
  monitorRunId.value = record.mlflowRunId || ''
  monitorStatus.value = record.phase
  monitorError.value = ''
  monitorSeries.value = []
  monitorTags.value = {}
  if (!record.mlflowRunId) {
    monitorError.value = '该训练作业未关联 MLflow Run（提交时 MLflow 不可用或任务尚未创建 Run），暂无指标曲线。'
    return
  }
  monitorLoading.value = true
  try {
    const res = await apiGet.run(record.mlflowRunId)
    monitorTags.value = res?.run?.tags ?? {}
    const history = res?.history ?? {}
    const metrics = res?.run?.metrics ?? {}
    const names = Array.from(new Set([...Object.keys(history), ...Object.keys(metrics)]))
    monitorSeries.value = names.map((name) => {
      const points = history[name] ?? []
      const vals = points.length ? points.map((p) => Number(p.value)) : [Number(metrics[name] ?? 0)]
      return {
        name,
        points,
        latest: formatMetric(Number(metrics[name] ?? vals[vals.length - 1] ?? 0)),
        min: formatMetric(Math.min(...vals)),
        max: formatMetric(Math.max(...vals)),
      }
    })
    if (!monitorSeries.value.length) monitorError.value = 'MLflow Run 暂无已上报指标（训练脚本调用 mlflow.log_metric 后即可在此查看曲线）。'
  } catch (e) {
    monitorError.value = e instanceof Error ? e.message : '加载训练指标失败'
  } finally {
    monitorLoading.value = false
  }
}
</script>

<template>
  <ListPage
    :data-source="visibleData"
    :loading="loading"
    :error="error"
    :pagination="{ pageSize: 20 }"
    row-key="id"
    description="托管训练作业，支持 LoRA / QLoRA / SFT 微调、实时日志、MLflow 指标监控与断点续训。"
    :empty-text="jobFilter ? `未找到训练作业 ${jobFilter}` : search.trim() ? '没有匹配的训练作业' : '暂无训练作业'"
    :empty-hint="search.trim() ? '可尝试更换关键词或清空搜索' : '去创建第一个训练作业，支持 DDP Gang 与断点续训'"
    :empty-action-text="canWrite ? '创建训练作业' : ''"
    @retry="reload()"
    @empty-action="openModal"
  >
    <template #before-table>
      <ListLimitNotice :count="data.length" :limit="LIST_LIMIT" label="训练作业" />
      <a-alert v-if="jobFilter" type="info" show-icon style="margin-bottom: var(--space-3)" :message="`仅显示训练作业 ${jobFilter}`">
        <template #action>
          <a-button size="small" @click="clearJobFilter">查看全部</a-button>
        </template>
      </a-alert>
    </template>
    <template #toolbar>
      <a-input v-model:value="search" allow-clear placeholder="搜索作业 ID、名称、模型、实验或镜像" class="filter-input" aria-label="搜索训练作业">
        <template #prefix><SearchOutlined aria-hidden="true" /></template>
      </a-input>
      <span class="toolbar-spacer" />
      <a-button :loading="loading" @click="reload()">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
      <a-button v-if="canWrite" type="primary" @click="openModal">
        <PlusOutlined aria-hidden="true" /> 创建训练作业
      </a-button>
    </template>
    <a-table-column key="id" title="作业 ID" data-index="id" :width="220" ellipsis>
      <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
    </a-table-column>
    <a-table-column key="phase" title="状态" data-index="phase" :width="120">
      <template #default="{ record }">
        <a-tooltip v-if="record.phase === 'Failed' && record.diagnosis" :title="`${record.diagnosis.likelyCause || ''} ${record.diagnosis.suggestion || ''}`">
          <StatusTag :phase="record.phase" />
        </a-tooltip>
        <StatusTag v-else :phase="record.phase" />
      </template>
    </a-table-column>
    <a-table-column key="modelName" title="模型" data-index="modelName" :width="140" ellipsis />
    <a-table-column key="finetune" title="微调类型" :width="100">
      <template #default="{ record }">{{ finetuneTypeOf(record.config) }}</template>
    </a-table-column>
    <a-table-column key="dataset" title="数据集" :width="170" ellipsis>
      <template #default="{ record }">
        <span v-if="record.datasetId">{{ record.datasetId }}<template v-if="record.datasetVersion"> · {{ record.datasetVersion }}</template></span>
        <span v-else class="cell-muted">—</span>
      </template>
    </a-table-column>
    <a-table-column key="image" title="镜像" data-index="image" ellipsis />
    <a-table-column key="workers" title="Worker" data-index="workers" :width="90" />
    <a-table-column key="op" title="操作" :width="300" fixed="right">
      <template #default="{ record }">
        <a-space size="small">
          <a-button size="small" @click="viewLogs(record.id, 0, record.workers || 1)">日志</a-button>
          <a-button size="small" :disabled="!record.mlflowRunId" title="查看 MLflow 指标历史曲线" @click="openMonitor(record)">监控</a-button>
          <a-button v-if="canWrite" size="small" @click="openCloneModal(record)">克隆</a-button>
          <a-button v-if="canWrite && ['Pending', 'Queued', 'Running', 'Blocked'].includes(record.phase)" size="small" danger @click="cancel(record)">取消</a-button>
          <a-button v-if="canWrite && ['Failed', 'Cancelled', 'TimedOut'].includes(record.phase)" size="small" @click="retry(record.id)">重试</a-button>
        </a-space>
      </template>
    </a-table-column>

    <template #extra>
      <FormModal
        v-model:open="modalOpen"
        :title="cloningFrom ? `克隆训练作业（源：${cloningFrom}）` : '创建训练作业'"
        :confirm-loading="submitting"
        :width="760"
        @ok="submitForm"
      >
        <a-form layout="vertical">
          <GpuCapacityPanel
            :capacity="gpuCapacity"
            :loading="gpuCapacityLoading"
            :error="gpuCapacityError"
            :supported="gpuCapacitySupported"
            @refresh="loadGpuCapacity"
          />
          <a-form-item label="作业名称" required><a-input v-model:value="form.name" /></a-form-item>
          <a-row :gutter="12">
            <a-col :span="12">
              <a-form-item label="模型名（可搜索选择已有模型或输入新名称）">
                <a-auto-complete
                  v-model:value="form.modelName"
                  :options="modelNameOptions"
                  :filter-option="filterLabelOption"
                  placeholder="选择已有模型，或输入新的模型名"
                  style="width: 100%"
                />
              </a-form-item>
            </a-col>
            <a-col :span="12">
              <a-form-item label="MLflow 实验名（可搜索选择或输入新名称）">
                <a-auto-complete
                  v-model:value="form.experimentName"
                  :options="experimentOptions"
                  :filter-option="filterLabelOption"
                  placeholder="选择已有实验，或输入新实验名"
                  style="width: 100%"
                />
              </a-form-item>
            </a-col>
          </a-row>
          <a-form-item label="训练镜像（默认 CPU 版；GPU 训练请选择 :gpu 镜像）">
            <a-auto-complete
              v-model:value="form.image"
              :options="imageOptions"
              :filter-option="filterLabelOption"
              placeholder="默认 mini-ml-trainer:cpu；GPU 训练请选 mini-ml-trainer:gpu"
              style="width: 100%"
            />
            <a-alert
              v-if="cpuImageSelected"
              type="warning"
              show-icon
              style="margin-top: var(--space-2)"
              message="已申请 GPU，但当前镜像为 CPU 版（默认 mini-ml-trainer:cpu）"
              description="CPU 版 PyTorch 不会使用 GPU；请将训练镜像改为 mini-ml-trainer:gpu（或自备 CUDA 镜像）。"
            />
          </a-form-item>
          <a-row :gutter="12">
            <a-col :span="8"><a-form-item label="Worker 数"><a-input-number v-model:value="form.workers" :min="1" style="width: 100%" /></a-form-item></a-col>
            <a-col :span="8">
              <a-form-item label="每 Worker GPU">
                <a-select
                  v-model:value="form.gpuPerWorker"
                  :options="gpuOptions"
                  :loading="gpuCapacityLoading"
                  aria-label="每 Worker GPU 数"
                  style="width: 100%"
                />
                <div class="field-hint" style="margin-top: 4px">
                  {{ gpuCapacitySupported
                    ? `总空闲 ${gpuCapacity?.availableGpus ?? 0} 卡，本作业共申请 ${form.workers * form.gpuPerWorker} 卡；当前最多可选 ${gpuMaxPerWorker} 卡。`
                    : '当前无法读取节点算力状态，每 Worker 可选 0–8 卡兜底，提交时由平台再次校验。' }}
                </div>
              </a-form-item>
            </a-col>
            <a-col :span="8"><a-form-item label="超时（秒）"><a-input-number v-model:value="form.timeoutSeconds" :min="1" style="width: 100%" /></a-form-item></a-col>
          </a-row>
          <a-divider orientation="left">微调配置（自动生成 training.yaml）</a-divider>
          <a-row :gutter="12">
            <a-col :span="12">
              <a-form-item label="微调类型">
                <ResourceSelect v-model:value="form.finetuneType" :options="finetuneOptions" :allow-clear="false" />
              </a-form-item>
            </a-col>
            <a-col :span="12">
              <a-form-item label="基座模型（可搜索选择已有模型或输入 HF 模型名）">
                <a-auto-complete
                  v-model:value="form.baseModel"
                  :options="baseModelOptions"
                  :filter-option="filterLabelOption"
                  placeholder="如 Qwen/Qwen2.5-7B-Instruct"
                  style="width: 100%"
                />
              </a-form-item>
            </a-col>
          </a-row>
          <a-row :gutter="12">
            <a-col :span="12">
              <a-form-item label="数据集（来自「数据集管理」）">
                <a-select
                  v-model:value="form.datasetId"
                  :options="datasetOptions"
                  :loading="candidatesLoading"
                  show-search
                  option-filter-prop="label"
                  allow-clear
                  placeholder="选择已上传的数据集（推荐）"
                  style="width: 100%"
                />
              </a-form-item>
            </a-col>
            <a-col :span="12">
              <a-form-item label="数据集版本">
                <a-select
                  v-model:value="form.datasetVersion"
                  :options="datasetVersionOptions"
                  :loading="datasetVersionsLoading"
                  :disabled="!form.datasetId"
                  placeholder="选择数据集版本"
                  style="width: 100%"
                />
                <div class="field-hint" style="margin-top: 4px">
                  提交时后端自动解析该版本的对象路径与 SHA-256，并注入训练容器环境变量，无需填写 bucket/key。
                </div>
              </a-form-item>
            </a-col>
          </a-row>
          <a-form-item label="每卡/超参 batch size"><a-input-number v-model:value="form.batchSize" :min="1" style="width: 100%" /></a-form-item>
          <a-row :gutter="12">
            <a-col :span="8"><a-form-item label="学习率 (lr)"><a-input-number v-model:value="form.lr" :min="0.000001" :max="1" :step="0.0001" style="width: 100%" /></a-form-item></a-col>
            <a-col :span="8"><a-form-item label="Epochs"><a-input-number v-model:value="form.epochs" :min="1" :max="1000" style="width: 100%" /></a-form-item></a-col>
            <a-col :span="8" v-if="form.finetuneType === 'lora' || form.finetuneType === 'qlora'">
              <a-form-item label="LoRA rank"><a-input-number v-model:value="form.loraRank" :min="1" :max="1024" style="width: 100%" /></a-form-item>
            </a-col>
          </a-row>
          <a-row :gutter="12" v-if="form.finetuneType === 'lora' || form.finetuneType === 'qlora'">
            <a-col :span="8"><a-form-item label="LoRA alpha"><a-input-number v-model:value="form.loraAlpha" :min="1" :max="4096" style="width: 100%" /></a-form-item></a-col>
            <a-col :span="16">
              <a-form-item label="参数说明">
                <span class="field-hint inline-hint">{{ form.finetuneType === 'qlora' ? 'QLoRA 将自动写入 load_in_4bit: true（4bit 量化基座）' : 'LoRA 仅训练低秩适配器，写入 lora_rank / lora_alpha' }}</span>
              </a-form-item>
            </a-col>
          </a-row>
          <a-collapse v-model:activeKey="advancedOpen" style="margin-top: var(--space-2)">
            <a-collapse-panel key="advanced" header="高级配置（Checkpoint / Spot / 手动 YAML，一般无需修改）">
              <a-form-item label="Checkpoint 续训">
                <a-switch v-model:checked="form.resume" checked-children="开启" un-checked-children="关闭" />
              </a-form-item>
              <a-form-item label="Spot 抢占式 GPU">
                <a-switch v-model:checked="form.spot" checked-children="开启" un-checked-children="关闭" />
              </a-form-item>
              <a-form-item label="Checkpoint 地址（可选，历史路径）">
                <a-auto-complete
                  v-model:value="form.checkpointS3Uri"
                  :options="checkpointOptions"
                  :filter-option="filterLabelOption"
                  placeholder="留空即可，平台自动管理"
                  style="width: 100%"
                />
              </a-form-item>
              <a-form-item label="训练配置">
                <a-checkbox v-model:checked="form.customConfig">高级：手动编辑训练配置 YAML</a-checkbox>
                <div class="field-hint" style="margin-top: 4px">
                  关闭时，提交会按上方微调类型、基座模型、数据集和超参数自动生成配置；开启后仅使用下方 YAML，上方微调参数不会写入配置。
                </div>
                <a-alert
                  v-if="form.customConfig"
                  type="warning"
                  show-icon
                  style="margin-top: var(--space-2)"
                  message="手动 YAML 模式已开启"
                  description="请确认 YAML 中的 lr、epochs、base_model 等与上方表单保持一致；自定义字段会原样提交。"
                />
                <a-textarea
                  v-if="form.customConfig"
                  v-model:value="form.config"
                  :rows="6"
                  class="config-textarea"
                  placeholder="finetune_type: lora&#10;base_model: Qwen/Qwen2.5-7B-Instruct&#10;lr: 0.0002"
                />
              </a-form-item>
            </a-collapse-panel>
          </a-collapse>
        </a-form>
      </FormModal>

      <a-modal v-model:open="logsOpen" :title="`训练日志（实时流）${currentLogId ? ' · ' + currentLogId : ''}`" :footer="null" width="780px" @cancel="closeLogs()">
        <LogViewer
          :logs="logs"
          :loading="logsLoading"
          :error="logsError"
          :filename="`training-${currentLogId || 'job'}-rank-${logRank}-logs.txt`"
          empty-text="暂无日志输出（任务可能仍在排队）"
          @retry="retryLogs"
        >
          <template v-if="logWorkerCount > 1 || logRank > 0" #toolbar>
            <div class="log-rank-bar">
              <span>Worker Rank</span>
              <a-input-number v-model:value="logRank" :min="0" :max="logWorkerCount - 1" size="small" />
              <a-button size="small" @click="viewLogs(currentLogId, logRank, logWorkerCount)">切换</a-button>
            </div>
          </template>
        </LogViewer>
      </a-modal>

      <a-drawer v-model:open="monitorOpen" title="训练监控 · 指标曲线" :width="640">
        <a-alert
          v-if="monitorError"
          type="warning"
          show-icon
          style="margin-bottom: var(--space-3)"
          :message="monitorError"
        />
        <a-spin v-if="monitorLoading" />
        <template v-else>
          <div class="monitor-meta">
            <span>作业：<code class="mono">{{ monitorJobId }}</code></span>
            <span>状态：<StatusTag :phase="monitorStatus" /></span>
            <span v-if="monitorRunId">MLflow Run：<code class="mono">{{ monitorRunId }}</code></span>
          </div>
          <div v-if="Object.keys(monitorTags).length" class="monitor-tags">
            <a-tag v-for="(v, k) in monitorTags" :key="k">{{ k }}={{ v }}</a-tag>
          </div>
          <a-alert
            v-if="monitorSeries.length"
            type="info"
            show-icon
            style="margin-bottom: var(--space-3)"
            message="指标来自 MLflow 历史：loss / lr / gpu_util / throughput 等由训练脚本上报，Step 为横轴"
          />
          <div v-for="s in monitorSeries" :key="s.name" class="metric-card">
            <div class="metric-head">
              <span class="metric-name">{{ s.name }}</span>
              <span class="metric-latest">最新 {{ s.latest }}</span>
              <span class="metric-range">min {{ s.min }} / max {{ s.max }}</span>
            </div>
            <svg v-if="s.points.length" class="sparkline" viewBox="0 0 520 72" preserveAspectRatio="none" role="img" :aria-label="`${s.name} 指标曲线`">
              <polyline :points="sparklinePoints(s.points)" fill="none" stroke="currentColor" stroke-width="2" />
            </svg>
            <div v-else class="cell-muted">暂无历史点（仅有最新值）</div>
          </div>
        </template>
      </a-drawer>
    </template>
  </ListPage>
</template>

<style scoped>
.log-rank-bar { display: flex; align-items: center; gap: var(--space-2); font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.config-textarea { margin-top: var(--space-2); font-family: var(--font-mono); }
.field-hint { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); line-height: 1.5; }
.inline-hint { margin-left: var(--space-2); display: inline-block; }
.cell-muted { color: var(--mcp-text-muted); font-size: var(--font-size-2xs); }
.monitor-meta { display: flex; flex-wrap: wrap; gap: var(--space-3); margin-bottom: var(--space-2); font-size: var(--font-size-sm); color: var(--mcp-text-soft); }
.monitor-tags { margin-bottom: var(--space-3); display: flex; flex-wrap: wrap; gap: var(--space-1); }
.metric-card {
  border: 1px solid var(--mcp-border); border-radius: var(--radius-md);
  padding: var(--space-3); margin-bottom: var(--space-3); background: var(--mcp-bg-elevated);
}
.metric-head { display: flex; align-items: baseline; gap: var(--space-2); margin-bottom: var(--space-2); }
.metric-name { font-weight: 600; color: var(--mcp-text-strong); }
.metric-latest { color: var(--mcp-primary); font-weight: 600; }
.metric-range { margin-left: auto; font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }
.sparkline { width: 100%; height: 72px; color: var(--mcp-primary); }
</style>