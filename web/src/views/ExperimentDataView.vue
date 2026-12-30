<script setup lang="ts">
import { filterLabelOption } from '@/shared/utils/display'
import { computed, onMounted, reactive, ref } from 'vue'
import { DownloadOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons-vue'
import message from '@/shared/utils/message'
import { useAuthStore } from '@/stores/auth'
import { apiGet, apiPost } from '@/shared/api/endpoints'
import { useList } from '@/shared/composables/useCrud'
import { notifyOk, useFormModal } from '@/shared/composables/useFormModal'
import { formatDateTime, formatJsonCell } from '@/shared/utils/format'
import { archiveStatusLabel } from '@/shared/constants/status'
import { parseJsonField } from '@/shared/utils/json'
import { getErrorMessage } from '@/shared/utils/error'
import { invalidateFormOptions, mergeOptions, stringOptions, useFormOptions } from '@/shared/composables/formOptions'
import type {
  CreateExperimentDataReq, Dataset, DatasetVersion, ExperimentData, ExperimentLineageEdge, ExperimentLineageResp,
  ModelVersion, Project, TrainingJob,
} from '@/shared/types'
import ListPage from '@/shared/components/ListPage.vue'
import ListLimitNotice from '@/shared/components/ListLimitNotice.vue'
import FormModal from '@/shared/components/FormModal.vue'
import ResourceSelect from '@/shared/components/ResourceSelect.vue'

const LIST_LIMIT = 200
const auth = useAuthStore()
const canWrite = computed(() => auth.hasPermission('experiments:write'))
const canExport = computed(() => auth.hasPermission('exports:write') || auth.hasPermission('experiments:write'))
const { options: formOptions } = useFormOptions()

const emptyFilters = () => ({
  keyword: '', dataVersion: '', sourceDataset: '', modelVersionId: '', modelName: '',
  experimentBatch: '', experimenter: '',
  hyperparamName: '', hyperparamMin: '', hyperparamMax: '',
  metricName: '', metricMin: '', metricMax: '',
})
const filters = reactive(emptyFilters())
const { loading, data, error, reload } = useList<ExperimentData>((limit = LIST_LIMIT) => apiGet.experimentData(limit, { ...filters }), { defaultLimit: LIST_LIMIT })

const search = () => reload({ limit: LIST_LIMIT })
const filtersActive = computed(() => Object.values(filters).some((v) => v !== '' && v !== undefined && v !== null))
function resetFilters() {
  Object.assign(filters, emptyFilters())
  reload({ limit: LIST_LIMIT })
}

const selectedRowKeys = ref<string[]>([])
const rowSelection = computed(() => ({
  selectedRowKeys: selectedRowKeys.value,
  onChange: (keys: (string | number)[]) => { selectedRowKeys.value = keys.map(String) },
}))

function jsonKeys(value: unknown): string[] {
  if (!value) return []
  let obj: unknown = value
  if (typeof value === 'string') {
    try { obj = JSON.parse(value) } catch { return [] }
  }
  return obj && typeof obj === 'object' && !Array.isArray(obj) ? Object.keys(obj as Record<string, unknown>) : []
}

// 候选资源统一来自后端列表接口（按可见范围），供筛选与创建表单下拉/级联使用。
const projects = ref<Project[]>([])
const datasets = ref<Dataset[]>([])
const modelVersions = ref<ModelVersion[]>([])
const trainings = ref<TrainingJob[]>([])
const datasetVersions = ref<DatasetVersion[]>([])
const candidatesLoading = ref(false)
const versionLoading = ref(false)

async function loadCandidates() {
  candidatesLoading.value = true
  try {
    const [pRes, dRes, mvRes, tRes] = await Promise.allSettled([
      apiGet.projects(200),
      apiGet.datasets(200),
      apiGet.modelVersions(200),
      apiGet.trainings(200),
    ])
    if (pRes.status === 'fulfilled') projects.value = pRes.value
    if (dRes.status === 'fulfilled') datasets.value = dRes.value
    if (mvRes.status === 'fulfilled') modelVersions.value = mvRes.value
    if (tRes.status === 'fulfilled') trainings.value = tRes.value
    if ([pRes, dRes, mvRes, tRes].some((r) => r.status === 'rejected')) {
      message.warning('部分候选资源加载失败，筛选下拉选项可能不完整')
    }
  } finally {
    candidatesLoading.value = false
  }
}

const filterDataVersionOptions = computed(() => stringOptions([...formOptions.dataVersions, ...data.value.map((x) => x.dataVersion)]))
const filterSourceDatasetOptions = computed(() => stringOptions([
  ...formOptions.sourceDatasets,
  ...data.value.map((x) => x.sourceDataset),
  ...datasets.value.flatMap((d) => [d.id, d.name]),
]))
const filterModelVersionOptions = computed(() => mergeOptions(
  modelVersions.value.map((mv) => ({ value: mv.id, label: `${mv.modelName} ${mv.version}（${mv.id}）` })),
  data.value.filter((x) => x.modelVersionId).map((x) => ({
    value: x.modelVersionId || '',
    label: x.modelVersion ? `${x.modelVersion.modelName} ${x.modelVersion.version}（${x.modelVersionId}）` : x.modelVersionId || '',
  })),
))
const filterModelNameOptions = computed(() => stringOptions([
  ...formOptions.modelNames,
  ...data.value.map((x) => x.modelVersion?.modelName),
  ...modelVersions.value.map((x) => x.modelName),
]))
const filterBatchOptions = computed(() => stringOptions([...formOptions.experimentBatches, ...data.value.map((x) => x.experimentBatch)]))
const filterExperimenterOptions = computed(() => stringOptions([...formOptions.experimenters, ...data.value.map((x) => x.experimenter)]))
const filterHyperparamOptions = computed(() => stringOptions([
  ...formOptions.hyperparameterNames,
  ...data.value.flatMap((x) => jsonKeys(x.hyperparams)),
]))
const filterMetricOptions = computed(() => stringOptions([
  ...formOptions.metricNames,
  ...data.value.flatMap((x) => jsonKeys(x.metrics)),
]))

const projectOptions = computed(() => projects.value.map((p) => ({
  value: p.id,
  label: p.name ? `${p.name}（${p.id}）` : p.id,
})))
const sourceDatasetOptions = computed(() => mergeOptions(
  datasets.value.map((d) => ({ value: d.id, label: `${d.name}（${d.id} · 最新 ${d.latestVersion || '未上传'}）` })),
  stringOptions([...formOptions.sourceDatasets, ...data.value.map((x) => x.sourceDataset)]),
))
const sourceDatasetVersionOptions = computed(() => {
  const matched = datasets.value.find((d) => d.id === form.sourceDataset)
  if (matched) return datasetVersions.value.map((v) => ({
    value: v.version,
    label: `${v.version}（${v.rowCount} 行 · ${v.status}）`,
  }))
  return stringOptions([...formOptions.sourceDatasetVersions, ...data.value.map((x) => x.sourceDatasetVersion), form.sourceDatasetVersion])
})
const formModelVersionOptions = computed(() => mergeOptions(
  modelVersions.value.map((mv) => ({
    value: mv.id,
    label: `${mv.modelName} ${mv.version}（${mv.id}）`,
  })),
  stringOptions([form.modelVersionId]),
))
const formExperimenterOptions = computed(() => stringOptions([
  ...formOptions.experimenters,
  ...data.value.map((x) => x.experimenter),
]))
const formBatchOptions = computed(() => stringOptions([
  ...formOptions.experimentBatches,
  ...data.value.map((x) => x.experimentBatch),
]))
const trainingJobOptions = computed(() => mergeOptions(
  trainings.value.map((t) => ({ value: t.id, label: `${t.id}${t.name ? ` · ${t.name}` : ''}${t.phase ? `（${t.phase}）` : ''}` })),
  stringOptions(formOptions.trainingJobIds),
))
const codeVersionOptions = computed(() => stringOptions([
  ...formOptions.codeVersions,
  ...data.value.map((x) => x.codeVersion),
]))
const weightPathOptions = computed(() => stringOptions([
  ...modelVersions.value.map((x) => x.weightPath),
  ...data.value.map((x) => x.weightPath),
  ...trainings.value.map((t) => t.checkpointS3Uri),
]))

async function onSourceDatasetChange(value: unknown) {
  form.sourceDataset = typeof value === 'string' ? value : ''
  form.sourceDatasetVersion = ''
  datasetVersions.value = []
  const dataset = datasets.value.find((d) => d.id === form.sourceDataset)
  if (!dataset) return
  versionLoading.value = true
  try {
    datasetVersions.value = await apiGet.datasetVersions(dataset.id, 50)
  } catch {
    datasetVersions.value = []
  } finally {
    versionLoading.value = false
  }
}

function openExperimentData() {
  open()
  loadCandidates()
}

function jsonOrUndefined(text: string): Record<string, unknown> | undefined {
  return text.trim() ? parseJsonField(text) as Record<string, unknown> : undefined
}

// 创建实验数据：ID 自动生成，dataVersion 可留空；关联模型版本时自动补齐权重/超参数/批次等并写入关系映射。
const { modalOpen, submitting, form, open, submit: submitForm } = useFormModal(
  () => ({
    dataVersion: '', sourceDataset: '', sourceDatasetVersion: '',
    modelVersionId: '', weightPath: '', hyperparams: '', trainingEnv: '',
    experimenter: '', metrics: '', experimentBatch: '', trainingJobId: '',
    codeVersion: '', description: '', projectId: '',
  }),
  async (f) => {
    const payload: CreateExperimentDataReq = {
      dataVersion: f.dataVersion.trim() || undefined,
      sourceDataset: f.sourceDataset.trim() || undefined,
      sourceDatasetVersion: f.sourceDatasetVersion.trim() || undefined,
      modelVersionId: f.modelVersionId || undefined,
      weightPath: f.weightPath.trim() || undefined,
      hyperparams: jsonOrUndefined(f.hyperparams),
      trainingEnv: jsonOrUndefined(f.trainingEnv),
      experimenter: f.experimenter.trim() || undefined,
      metrics: jsonOrUndefined(f.metrics),
      experimentBatch: f.experimentBatch.trim() || undefined,
      trainingJobId: f.trainingJobId || undefined,
      codeVersion: f.codeVersion.trim() || undefined,
      description: f.description.trim() || undefined,
      projectId: f.projectId || undefined,
    }
    const ed = await apiPost.createExperimentData(payload)
    notifyOk(`已创建实验数据版本 ${ed.dataVersion}`)
    invalidateFormOptions()
    await reload({ limit: LIST_LIMIT, silent: true })
  },
)

// 血缘与关系视图
const lineageOpen = ref(false)
const lineageLoading = ref(false)
const lineage = ref<ExperimentLineageResp | null>(null)
const lineageTarget = ref<ExperimentData | null>(null)

const relationLabels: Record<string, string> = {
  derived_from: '来源数据集',
  used_model: '使用模型版本',
  produced_by: '训练任务产出',
  used_code: '代码版本',
}

function relationRowKey(record: ExperimentLineageEdge): string {
  return `${record.sourceType}-${record.sourceId}-${record.relation}`
}

async function openLineage(record: ExperimentData) {
  lineageOpen.value = true
  lineageTarget.value = record
  lineage.value = null
  lineageLoading.value = true
  try {
    lineage.value = await apiGet.experimentDataLineage(record.id)
  } catch (e) {
    message.error(getErrorMessage(e, '加载实验血缘失败'))
  } finally {
    lineageLoading.value = false
  }
}

// 单条 / 批量导出
const exporting = ref(false)
async function exportData(ids: string[]) {
  if (!ids.length) {
    message.warning('请先勾选要导出的实验数据')
    return
  }
  exporting.value = true
  try {
    const job = await apiPost.createExport({ type: 'experiment_data', targetIds: ids, format: 'zip' })
    notifyOk(`已创建导出任务 ${job.id}，请到「导出中心」查看进度并下载`)
    selectedRowKeys.value = []
  } catch (e) {
    message.error(getErrorMessage(e, '创建导出任务失败'))
  } finally {
    exporting.value = false
  }
}

onMounted(() => {
  reload({ limit: LIST_LIMIT })
  loadCandidates()
})
</script>

<template>
  <ListPage
    :data-source="data"
    :loading="loading"
    :error="error"
    :pagination="{ pageSize: 20 }"
    row-key="id"
    :row-selection="rowSelection"
    description="按数据集、模型版本与超参数检索实验记录，查看指标并追踪全链路数据血缘。"
    :empty-text="filtersActive ? '没有匹配的实验数据' : '暂无实验数据'"
    :empty-hint="filtersActive ? '试试调整或重置筛选条件' : '登记第一条实验数据，建立可追溯的实验血缘'"
    :empty-action-text="canWrite && !filtersActive ? '创建实验数据' : ''"
    @retry="search"
    @empty-action="openExperimentData"
  >
    <template #toolbar>
      <a-button :loading="exporting" :disabled="!canExport || !selectedRowKeys.length" @click="exportData(selectedRowKeys)">
        <DownloadOutlined v-if="!exporting" aria-hidden="true" /> 批量导出
      </a-button>
      <a-button :loading="loading" @click="search">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
      <span class="toolbar-spacer" />
      <a-button v-if="canWrite" type="primary" @click="openExperimentData">
        <PlusOutlined aria-hidden="true" /> 创建实验数据
      </a-button>
    </template>

    <template #before-table>
      <ListLimitNotice :count="data.length" :limit="LIST_LIMIT" label="实验数据" />
      <a-form layout="inline" class="filter-bar">
        <a-form-item label="关键字"><a-input v-model:value="filters.keyword" allow-clear placeholder="版本/数据集/说明" style="width: 140px" @press-enter="search" /></a-form-item>
        <a-form-item label="数据版本">
          <ResourceSelect v-model:value="filters.dataVersion" :options="filterDataVersionOptions" placeholder="全部版本" style="width: 120px" />
        </a-form-item>
        <a-form-item label="来源数据集">
          <ResourceSelect v-model:value="filters.sourceDataset" :options="filterSourceDatasetOptions" placeholder="全部数据集" style="width: 150px" />
        </a-form-item>
        <a-form-item label="模型版本">
          <ResourceSelect v-model:value="filters.modelVersionId" :options="filterModelVersionOptions" :loading="candidatesLoading" placeholder="全部模型版本" style="width: 190px" />
        </a-form-item>
        <a-form-item label="模型名">
          <ResourceSelect v-model:value="filters.modelName" :options="filterModelNameOptions" placeholder="全部模型" style="width: 130px" />
        </a-form-item>
        <a-form-item label="批次">
          <ResourceSelect v-model:value="filters.experimentBatch" :options="filterBatchOptions" placeholder="全部批次" style="width: 130px" />
        </a-form-item>
        <a-form-item label="实验人">
          <ResourceSelect v-model:value="filters.experimenter" :options="filterExperimenterOptions" placeholder="全部实验人" style="width: 120px" />
        </a-form-item>
        <a-form-item label="超参数范围">
          <ResourceSelect v-model:value="filters.hyperparamName" aria-label="超参数名" :options="filterHyperparamOptions" placeholder="参数名" style="width: 120px" />
          <a-input v-model:value="filters.hyperparamMin" allow-clear placeholder="最小" style="width: 68px" />
          <span style="margin: 0 var(--space-1)">~</span>
          <a-input v-model:value="filters.hyperparamMax" allow-clear placeholder="最大" style="width: 68px" />
        </a-form-item>
        <a-form-item label="指标范围">
          <ResourceSelect v-model:value="filters.metricName" aria-label="指标名" :options="filterMetricOptions" placeholder="指标名" style="width: 120px" />
          <a-input v-model:value="filters.metricMin" allow-clear placeholder="最小" style="width: 68px" />
          <span style="margin: 0 var(--space-1)">~</span>
          <a-input v-model:value="filters.metricMax" allow-clear placeholder="最大" style="width: 68px" />
        </a-form-item>
        <a-form-item>
          <a-space>
            <a-button type="primary" @click="search">查询</a-button>
            <a-button @click="resetFilters">重置</a-button>
          </a-space>
        </a-form-item>
      </a-form>
    </template>

    <a-table-column key="dataVersion" title="数据版本" data-index="dataVersion" :width="110" />
    <a-table-column key="sourceDataset" title="来源数据集" :width="160">
      <template #default="{ record }">
        <div>{{ record.sourceDataset || '-' }}</div>
        <div v-if="record.sourceDatasetVersion" class="muted">{{ record.sourceDatasetVersion }}</div>
      </template>
    </a-table-column>
    <a-table-column key="modelVersion" title="关联模型版本" :width="170">
      <template #default="{ record }">
        <template v-if="record.modelVersion">
          <a-tag color="blue">{{ record.modelVersion.modelName }} {{ record.modelVersion.version }}</a-tag>
          <div class="muted">{{ record.modelVersion.id }}</div>
        </template>
        <template v-else>{{ record.modelVersionId || '-' }}</template>
      </template>
    </a-table-column>
    <a-table-column key="experimentBatch" title="批次" :width="110">
      <template #default="{ record }">{{ record.experimentBatch || '-' }}</template>
    </a-table-column>
    <a-table-column key="hyperparams" title="超参数" data-index="hyperparams" ellipsis>
      <template #default="{ record }">{{ formatJsonCell(record.hyperparams, '-') }}</template>
    </a-table-column>
    <a-table-column key="metrics" title="指标" data-index="metrics" ellipsis>
      <template #default="{ record }">{{ formatJsonCell(record.metrics, '-') }}</template>
    </a-table-column>
    <a-table-column key="experimenter" title="实验人" :width="90">
      <template #default="{ record }">{{ record.experimenter || '-' }}</template>
    </a-table-column>
    <a-table-column key="weightPath" title="权重路径" data-index="weightPath" ellipsis>
      <template #default="{ record }">{{ record.weightPath || '-' }}</template>
    </a-table-column>
    <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="170">
      <template #default="{ record }">
        <span :title="record.createdAt">{{ formatDateTime(record.createdAt) }}</span>
      </template>
    </a-table-column>
    <a-table-column key="actions" title="操作" :width="140" fixed="right">
      <template #default="{ record }">
        <a-space size="small">
          <a-button type="link" size="small" @click="openLineage(record)">血缘</a-button>
          <a-button v-if="canExport" type="link" size="small" @click="exportData([record.id])">导出</a-button>
        </a-space>
      </template>
    </a-table-column>

    <template #extra>
      <FormModal v-model:open="modalOpen" title="创建实验数据" :confirm-loading="submitting" :width="800" @ok="submitForm">
        <a-form layout="vertical">
          <a-alert
            type="info"
            show-icon
            message="数据版本可留空自动生成；选择关联模型版本后，权重路径/超参数/批次等留空项会自动从模型版本补齐，并写入全链路关系映射。"
            style="margin-bottom: var(--space-3)"
          />
          <a-row :gutter="12">
            <a-col :span="12"><a-form-item label="数据版本（可选）"><a-input v-model:value="form.dataVersion" placeholder="自动 dv-N" /></a-form-item></a-col>
            <a-col :span="12">
              <a-form-item label="实验人">
                <a-auto-complete
                  v-model:value="form.experimenter"
                  :options="formExperimenterOptions"
                  :filter-option="filterLabelOption"
                  placeholder="选择已有实验人，或输入新名称"
                  style="width: 100%"
                />
              </a-form-item>
            </a-col>
          </a-row>
          <a-row :gutter="12">
            <a-col :span="12">
              <a-form-item label="来源数据集（可搜索选择已注册数据集或输入）">
                <a-auto-complete
                  v-model:value="form.sourceDataset"
                  :options="sourceDatasetOptions"
                  :filter-option="filterLabelOption"
                  :loading="candidatesLoading"
                  placeholder="选择数据集，或输入外部数据集名称"
                  style="width: 100%"
                  @change="onSourceDatasetChange"
                />
              </a-form-item>
            </a-col>
            <a-col :span="12">
              <a-form-item label="来源数据集版本">
                <a-auto-complete
                  v-model:value="form.sourceDatasetVersion"
                  :options="sourceDatasetVersionOptions"
                  :filter-option="filterLabelOption"
                  :loading="versionLoading"
                  :placeholder="datasets.some((d) => d.id === form.sourceDataset) ? '选择版本（留空自动回填最新版本）' : '输入或选择版本（如 v2.1）'"
                  style="width: 100%"
                />
              </a-form-item>
            </a-col>
          </a-row>
          <a-row :gutter="12">
            <a-col :span="12">
              <a-form-item label="关联模型版本">
                <ResourceSelect
                  v-model:value="form.modelVersionId"
                  :options="formModelVersionOptions"
                  :loading="candidatesLoading"
                  placeholder="选择已注册模型版本（可选，自动继承元数据）"
                />
              </a-form-item>
            </a-col>
            <a-col :span="12">
              <a-form-item label="实验批次">
                <a-auto-complete
                  v-model:value="form.experimentBatch"
                  :options="formBatchOptions"
                  :filter-option="filterLabelOption"
                  placeholder="选择已有批次，或输入新批次"
                  style="width: 100%"
                />
              </a-form-item>
            </a-col>
          </a-row>
          <a-row :gutter="12">
            <a-col :span="12">
              <a-form-item label="训练任务">
                <ResourceSelect
                  v-model:value="form.trainingJobId"
                  :options="trainingJobOptions"
                  :loading="candidatesLoading"
                  placeholder="选择训练任务（可选）"
                />
              </a-form-item>
            </a-col>
            <a-col :span="12">
              <a-form-item label="代码版本（commit / tag）">
                <a-auto-complete
                  v-model:value="form.codeVersion"
                  :options="codeVersionOptions"
                  :filter-option="filterLabelOption"
                  placeholder="选择历史代码版本，或输入 commit/tag"
                  style="width: 100%"
                />
              </a-form-item>
            </a-col>
          </a-row>
          <a-row :gutter="12">
            <a-col :span="12">
              <a-form-item label="所属项目（可选）">
                <ResourceSelect v-model:value="form.projectId" :options="projectOptions" placeholder="留空 = 未绑定项目" />
              </a-form-item>
            </a-col>
            <a-col :span="12">
              <a-form-item label="权重路径（留空继承关联模型版本权重）">
                <a-auto-complete
                  v-model:value="form.weightPath"
                  :options="weightPathOptions"
                  :filter-option="filterLabelOption"
                  placeholder="选择历史权重路径，或输入新路径"
                  style="width: 100%"
                />
              </a-form-item>
            </a-col>
          </a-row>
          <a-row :gutter="12">
            <a-col :span="12"><a-form-item label="超参数（JSON，留空继承模型版本）"><a-textarea v-model:value="form.hyperparams" :rows="2" /></a-form-item></a-col>
            <a-col :span="12"><a-form-item label="实验指标（JSON）"><a-textarea v-model:value="form.metrics" :rows="2" placeholder='{"psnr":31.2}' /></a-form-item></a-col>
          </a-row>
          <a-form-item label="训练环境（JSON）"><a-textarea v-model:value="form.trainingEnv" :rows="2" placeholder='{"gpu":"RTX 5090 D","torch":"2.11+cu128"}' /></a-form-item>
          <a-form-item label="说明"><a-input v-model:value="form.description" /></a-form-item>
        </a-form>
      </FormModal>

      <a-modal v-model:open="lineageOpen" title="实验数据全链路血缘" :footer="null" :width="960">
        <a-spin :spinning="lineageLoading">
          <a-empty v-if="!lineage && !lineageLoading" description="暂无血缘数据" />
          <template v-if="lineage">
            <a-descriptions bordered size="small" :column="2" title="实验数据">
              <a-descriptions-item label="数据版本">{{ lineage.experimentData.dataVersion }}</a-descriptions-item>
              <a-descriptions-item label="数据 ID">{{ lineage.experimentData.id }}</a-descriptions-item>
              <a-descriptions-item label="来源数据集">
                {{ lineage.experimentData.sourceDataset || '-' }}
                <span v-if="lineage.experimentData.sourceDatasetVersion" class="muted">（{{ lineage.experimentData.sourceDatasetVersion }}）</span>
              </a-descriptions-item>
              <a-descriptions-item label="实验人 / 批次">
                {{ lineage.experimentData.experimenter || '-' }} / {{ lineage.experimentData.experimentBatch || '-' }}
              </a-descriptions-item>
              <a-descriptions-item label="训练任务 / 代码版本">
                {{ lineage.experimentData.trainingJobId || '-' }} / {{ lineage.experimentData.codeVersion || '-' }}
              </a-descriptions-item>
              <a-descriptions-item label="权重路径">{{ lineage.experimentData.weightPath || '-' }}</a-descriptions-item>
              <a-descriptions-item label="超参数" :span="2">{{ formatJsonCell(lineage.experimentData.hyperparams, '-') }}</a-descriptions-item>
              <a-descriptions-item label="指标" :span="2">{{ formatJsonCell(lineage.experimentData.metrics, '-') }}</a-descriptions-item>
            </a-descriptions>

            <template v-if="lineage.modelVersion">
              <a-descriptions bordered size="small" :column="2" title="关联模型版本" style="margin-top: var(--space-4)">
                <a-descriptions-item label="模型 / 版本">
                  {{ lineage.modelVersion.modelName }} {{ lineage.modelVersion.version }}
                </a-descriptions-item>
                <a-descriptions-item label="版本 ID">{{ lineage.modelVersion.id }}</a-descriptions-item>
                <a-descriptions-item label="消融组 / 批次">
                  {{ lineage.modelVersion.ablationGroup || '-' }} / {{ lineage.modelVersion.experimentBatch || '-' }}
                </a-descriptions-item>
                <a-descriptions-item label="权重归档">
                  <a-tag>{{ archiveStatusLabel(lineage.modelVersion.archiveStatus) }}</a-tag>
                  {{ lineage.modelVersion.weightArchivePath || lineage.modelVersion.weightPath || '-' }}
                </a-descriptions-item>
                <a-descriptions-item label="超参数" :span="2">{{ formatJsonCell(lineage.modelVersion.hyperparams, '-') }}</a-descriptions-item>
                <a-descriptions-item label="指标" :span="2">{{ formatJsonCell(lineage.modelVersion.metrics, '-') }}</a-descriptions-item>
              </a-descriptions>
            </template>

            <div class="section-title">关系映射（{{ lineage.relations.length }}）</div>
            <a-table :data-source="lineage.relations" :pagination="false" :scroll="{ x: 'max-content' }" size="small" :row-key="relationRowKey">
              <a-table-column title="来源类型" data-index="sourceType" :width="110" />
              <a-table-column title="来源 ID" data-index="sourceId" :width="170" ellipsis />
              <a-table-column title="关系" :width="110">
                <template #default="{ record }">{{ relationLabels[record.relation] || record.relation }}</template>
              </a-table-column>
              <a-table-column title="元数据" data-index="metadata" ellipsis>
                <template #default="{ record }">{{ formatJsonCell(record.metadata, '-') }}</template>
              </a-table-column>
            </a-table>

            <div class="section-title">同模型 / 同批次关联实验（{{ lineage.relatedData.length }}）</div>
            <a-table :data-source="lineage.relatedData" :pagination="false" :scroll="{ x: 'max-content' }" size="small" row-key="id">
              <a-table-column title="数据版本" data-index="dataVersion" :width="100" />
              <a-table-column title="来源数据集" data-index="sourceDataset" :width="150" ellipsis />
              <a-table-column title="批次" :width="110">
                <template #default="{ record }">{{ record.experimentBatch || '-' }}</template>
              </a-table-column>
              <a-table-column title="指标" data-index="metrics" ellipsis>
                <template #default="{ record }">{{ formatJsonCell(record.metrics, '-') }}</template>
              </a-table-column>
            </a-table>
            <div v-if="lineageTarget" class="muted" style="margin-top: var(--space-2)">当前查看：{{ lineageTarget.dataVersion }}（{{ lineageTarget.id }}）</div>
          </template>
        </a-spin>
      </a-modal>
    </template>
  </ListPage>
</template>

<style scoped>
.filter-bar {
  margin-bottom: var(--space-3);
  row-gap: var(--space-2);
}
.filter-bar :deep(.ant-form-item) {
  margin-bottom: var(--space-1);
}
.muted {
  color: var(--mcp-text-muted);
  font-size: var(--font-size-xs);
}
.section-title {
  margin: var(--space-4) 0 var(--space-2);
  font-weight: 600;
}
</style>