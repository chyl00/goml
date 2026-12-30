<script setup lang="ts">
import { filterLabelOption } from '@/shared/utils/display'
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { DownloadOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons-vue'
import message from '@/shared/utils/message'
import { useAuthStore } from '@/stores/auth'
import { apiDel, apiGet, apiPost } from '@/shared/api/endpoints'
import { useConfirm, useList } from '@/shared/composables/useCrud'
import { notifyOk, useFormModal } from '@/shared/composables/useFormModal'
import { formatJsonCell } from '@/shared/utils/format'
import { parseJsonField } from '@/shared/utils/json'
import { getErrorMessage } from '@/shared/utils/error'
import { archiveStatusLabel } from '@/shared/constants/status'
import { invalidateFormOptions, mergeOptions, stringOptions, useFormOptions } from '@/shared/composables/formOptions'
import type {
  AblationCompareResp, AblationGroupSummary, CreateModelVersionReq, ModelVersion, Project, TrainingJob,
} from '@/shared/types'
import ListPage from '@/shared/components/ListPage.vue'
import ListLimitNotice from '@/shared/components/ListLimitNotice.vue'
import FormModal from '@/shared/components/FormModal.vue'
import ResourceSelect from '@/shared/components/ResourceSelect.vue'

const LIST_LIMIT = 200
const auth = useAuthStore()
const canWrite = computed(() => auth.hasPermission('models:write'))
const canExport = computed(() => auth.hasPermission('exports:write') || auth.hasPermission('models:write'))
const { options: formOptions } = useFormOptions()
const confirm = useConfirm()
const deletingId = ref('')

// 筛选条件：所有字段均可选，空值不会发送到后端。
const emptyFilters = () => ({
  modelName: '', ablationGroup: '', experimentBatch: '', experimenter: '',
  archiveStatus: undefined as string | undefined, metricName: '', metricMin: '', metricMax: '',
})
const filters = reactive(emptyFilters())
const { loading, data, error, reload } = useList<ModelVersion>((limit = LIST_LIMIT) => apiGet.modelVersions(limit, { ...filters }), { defaultLimit: LIST_LIMIT })

const search = () => reload({ limit: LIST_LIMIT })
const filtersActive = computed(() => Object.values(filters).some((v) => v !== '' && v !== undefined && v !== null))
function resetFilters() {
  Object.assign(filters, emptyFilters())
  reload({ limit: LIST_LIMIT })
}

function jsonKeys(value: unknown): string[] {
  if (!value) return []
  let obj: unknown = value
  if (typeof value === 'string') {
    try { obj = JSON.parse(value) } catch { return [] }
  }
  return obj && typeof obj === 'object' && !Array.isArray(obj) ? Object.keys(obj as Record<string, unknown>) : []
}

// 筛选候选：后端聚合的可见维度 + 当前已加载数据，支持搜索与清空。
const filterModelOptions = computed(() => stringOptions([...formOptions.modelNames, ...data.value.map((x) => x.modelName)]))
const filterGroupOptions = computed(() => stringOptions([...formOptions.ablationGroups, ...data.value.map((x) => x.ablationGroup)]))
const filterBatchOptions = computed(() => stringOptions([...formOptions.experimentBatches, ...data.value.map((x) => x.experimentBatch)]))
const filterExperimenterOptions = computed(() => stringOptions([...formOptions.experimenters, ...data.value.map((x) => x.experimenter)]))
const filterMetricOptions = computed(() => stringOptions([
  ...formOptions.metricNames,
  ...data.value.flatMap((x) => jsonKeys(x.metrics)),
]))
const exportFormatOptions = computed(() => formOptions.exportFormats.map((f) => ({ value: f, label: f })))

// 注册表单候选：项目/训练任务/权重路径全部来自后端可见资源。
const projects = ref<Project[]>([])
const trainings = ref<TrainingJob[]>([])
const candidatesLoading = ref(false)
async function loadCandidates() {
  candidatesLoading.value = true
  try {
    const [pRes, tRes] = await Promise.allSettled([apiGet.projects(200), apiGet.trainings(200)])
    if (pRes.status === 'fulfilled') projects.value = pRes.value
    if (tRes.status === 'fulfilled') trainings.value = tRes.value
    if (pRes.status === 'rejected' || tRes.status === 'rejected') {
      message.warning('部分候选资源加载失败，项目或训练作业下拉可能不完整')
    }
  } finally {
    candidatesLoading.value = false
  }
}
const projectOptions = computed(() => projects.value.map((p) => ({
  value: p.id,
  label: p.name ? `${p.name}（${p.id}）` : p.id,
})))
const trainingJobOptions = computed(() => mergeOptions(
  trainings.value.map((t) => ({ value: t.id, label: `${t.id}${t.name ? ` · ${t.name}` : ''}${t.phase ? `（${t.phase}）` : ''}` })),
  stringOptions(formOptions.trainingJobIds),
))
const formModelOptions = computed(() => stringOptions([
  ...formOptions.modelNames,
  ...data.value.map((x) => x.modelName),
]))
const formGroupOptions = computed(() => stringOptions([
  ...formOptions.ablationGroups,
  ...data.value.map((x) => x.ablationGroup),
]))
const formBatchOptions = computed(() => stringOptions([
  ...formOptions.experimentBatches,
  ...data.value.map((x) => x.experimentBatch),
]))
const formExperimenterOptions = computed(() => stringOptions([
  ...formOptions.experimenters,
  ...data.value.map((x) => x.experimenter),
]))
const weightPathOptions = computed(() => stringOptions([
  ...data.value.map((x) => x.weightPath),
  ...trainings.value.map((t) => t.checkpointS3Uri),
]))
const baselineOptions = computed(() => {
  const group = form.ablationGroup.trim()
  if (!group) return []
  return data.value
    .filter((x) => x.ablationGroup === group)
    .map((x) => ({ value: x.id, label: `${x.modelName} ${x.version}（${x.id}）` }))
})

const selectedRowKeys = ref<string[]>([])
const rowSelection = computed(() => ({
  selectedRowKeys: selectedRowKeys.value,
  onChange: (keys: (string | number)[]) => { selectedRowKeys.value = keys.map(String) },
}))

function jsonOrUndefined(text: string): Record<string, unknown> | undefined {
  return text.trim() ? parseJsonField(text) as Record<string, unknown> : undefined
}

// 注册版本：ID / 版本号由系统自动生成；本地权重路径自动归档并计算 SHA256；
// 消融组内未填写 ablationVars 时后端自动相对基线计算差异。
const { modalOpen, submitting, form, open, submit: submitForm } = useFormModal(
  () => ({
    modelName: '', version: '', trainingJobId: '', weightPath: '',
    metrics: '', hyperparams: '', ablationGroup: '', ablationVars: '',
    baselineVersionId: '', experimentBatch: '', iteration: undefined as number | undefined,
    experimenter: '', description: '', projectId: '',
  }),
  async (f) => {
    const payload: CreateModelVersionReq = {
      modelName: f.modelName.trim(),
      version: f.version.trim() || undefined,
      trainingJobId: f.trainingJobId || undefined,
      weightPath: f.weightPath.trim() || undefined,
      metrics: jsonOrUndefined(f.metrics),
      hyperparams: jsonOrUndefined(f.hyperparams),
      ablationGroup: f.ablationGroup.trim() || undefined,
      ablationVars: jsonOrUndefined(f.ablationVars),
      baselineVersionId: f.baselineVersionId || undefined,
      experimentBatch: f.experimentBatch.trim() || undefined,
      iteration: f.iteration ?? undefined,
      experimenter: f.experimenter.trim() || undefined,
      description: f.description.trim() || undefined,
      projectId: f.projectId || undefined,
    }
    const mv = await apiPost.createModelVersion(payload)
    notifyOk(`已注册 ${mv.modelName} ${mv.version}（${mv.archiveStatus || '未归档'}）`)
    invalidateFormOptions()
    await reload({ limit: LIST_LIMIT, silent: true })
  },
)

watch(() => form.ablationGroup, () => {
  if (form.baselineVersionId && !baselineOptions.value.some((o) => o.value === form.baselineVersionId)) {
    form.baselineVersionId = ''
  }
})

function onTrainingJobChange(id: string | string[] | undefined) {
  const job = trainings.value.find((t) => t.id === id)
  if (!job) return
  if (!form.modelName.trim() && job.modelName) form.modelName = job.modelName
  if (!form.weightPath.trim() && job.checkpointS3Uri) form.weightPath = job.checkpointS3Uri
}

function openModelVersion() {
  open()
  loadCandidates()
}

// 消融组对比
const compareOpen = ref(false)
const compareLoading = ref(false)
const groups = ref<AblationGroupSummary[]>([])
const compareGroup = ref<string>('')
const compareData = ref<AblationCompareResp | null>(null)

async function runCompare() {
  if (!compareGroup.value) {
    compareData.value = null
    return
  }
  compareLoading.value = true
  try {
    compareData.value = await apiGet.compareAblationGroup(compareGroup.value, 200)
  } catch (e) {
    message.error(getErrorMessage(e, '消融对比失败'))
  } finally {
    compareLoading.value = false
  }
}

async function openCompare(group?: string) {
  compareOpen.value = true
  try {
    groups.value = await apiGet.ablationGroups(100)
  } catch (e) {
    message.error(getErrorMessage(e, '加载消融组失败'))
  }
  compareGroup.value = group || selectedGroup.value || groups.value[0]?.group || ''
  await runCompare()
}

const selectedGroup = computed(() => {
  const mv = data.value.find((x) => x.id === selectedRowKeys.value[0])
  return mv?.ablationGroup || ''
})

// 重新归档权重
const archivingId = ref('')
async function archive(record: ModelVersion) {
  archivingId.value = record.id
  try {
    const mv = await apiPost.archiveModelVersion(record.id)
    notifyOk(`已处理 ${mv.modelName} ${mv.version} 的权重归档（${mv.archiveStatus}）`)
    await reload({ limit: LIST_LIMIT, silent: true })
  } catch (e) {
    message.error(getErrorMessage(e, '归档失败'))
  } finally {
    archivingId.value = ''
  }
}

// 删除平台模型版本：被推理服务或实验数据引用时后端返回 409；归档权重由后端联动清理
async function removeVersion(record: ModelVersion) {
  const label = `${record.modelName} ${record.version}`
  await confirm('删除模型版本', `确定删除平台模型版本 ${label} 吗？仍被推理服务或实验数据引用时会被拒绝删除；删除后归档权重会清理（不影响 MLflow 指标与外部对象存储权重），且不可恢复。`, async () => {
    if (deletingId.value) return false
    deletingId.value = record.id
    try {
      await apiDel.deleteModelVersion(record.id)
      notifyOk(`已删除平台模型版本 ${label}`)
      await reload({ limit: LIST_LIMIT, silent: true })
    } catch (e) {
      message.error(getErrorMessage(e, '删除模型版本失败'))
      return false
    } finally {
      deletingId.value = ''
    }
  }, { successMessage: false })
}

// 单条 / 批量导出
const exportFormat = ref('zip')
const exporting = ref(false)
async function exportVersions(ids: string[]) {
  if (!ids.length) {
    message.warning('请先勾选要导出的模型版本')
    return
  }
  exporting.value = true
  try {
    const job = await apiPost.createExport({ type: 'model_version', targetIds: ids, format: exportFormat.value })
    notifyOk(`已创建导出任务 ${job.id}，请到「导出中心」查看进度并下载`)
    selectedRowKeys.value = []
  } catch (e) {
    message.error(getErrorMessage(e, '创建导出任务失败'))
  } finally {
    exporting.value = false
  }
}

function archiveTagColor(status?: string) {
  if (status === 'archived') return 'green'
  if (status === 'external') return 'blue'
  if (status === 'missing') return 'orange'
  return 'default'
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
    description="管理平台模型版本、指标与消融实验组，支持多版本对比、权重归档与批量导出。指标与注册阶段以 MLflow 为准，物理权重存于对象存储/归档目录。"
    :empty-text="filtersActive ? '没有匹配的模型版本' : '暂无模型版本'"
    :empty-hint="filtersActive ? '试试调整或重置筛选条件' : '注册第一个模型版本并关联实验数据'"
    :empty-action-text="canWrite && !filtersActive ? '注册版本' : ''"
    @retry="search"
    @empty-action="openModelVersion"
  >
    <template #toolbar>
      <a-button :loading="loading" @click="search">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
      <a-space :size="8">
        <ResourceSelect v-model:value="exportFormat" :options="exportFormatOptions" :allow-clear="false" aria-label="导出格式" style="width: 112px" />
        <a-button :loading="exporting" :disabled="!canExport || !selectedRowKeys.length" @click="exportVersions(selectedRowKeys)">
          <DownloadOutlined v-if="!exporting" aria-hidden="true" /> 批量导出
        </a-button>
      </a-space>
      <a-button :disabled="!selectedRowKeys.length" @click="openCompare()">消融对比</a-button>
      <span class="toolbar-spacer" />
      <a-button v-if="canWrite" type="primary" @click="openModelVersion">
        <PlusOutlined aria-hidden="true" /> 注册版本
      </a-button>
    </template>

    <template #before-table>
      <ListLimitNotice :count="data.length" :limit="LIST_LIMIT" label="模型版本" />
      <a-alert
        type="info"
        show-icon
        style="margin-bottom: var(--space-3)"
        message="事实源分工：MLflow 管实验指标与 Model Registry 阶段；MinIO/归档目录存物理权重；本页平台模型版本管权限、版本索引、消融对比与血缘。"
      />
      <a-form layout="inline" class="filter-bar">
        <a-form-item label="模型名">
          <ResourceSelect v-model:value="filters.modelName" :options="filterModelOptions" placeholder="全部模型" style="width: 150px" />
        </a-form-item>
        <a-form-item label="消融组">
          <ResourceSelect v-model:value="filters.ablationGroup" :options="filterGroupOptions" aria-label="消融组" placeholder="全部消融组" style="width: 140px" />
        </a-form-item>
        <a-form-item label="批次">
          <ResourceSelect v-model:value="filters.experimentBatch" :options="filterBatchOptions" aria-label="实验批次" placeholder="全部批次" style="width: 140px" />
        </a-form-item>
        <a-form-item label="实验人">
          <ResourceSelect v-model:value="filters.experimenter" :options="filterExperimenterOptions" aria-label="实验人" placeholder="全部实验人" style="width: 120px" />
        </a-form-item>
        <a-form-item label="归档状态">
          <a-select v-model:value="filters.archiveStatus" aria-label="归档状态" allow-clear style="width: 110px" placeholder="全部">
            <a-select-option value="archived">已归档</a-select-option>
            <a-select-option value="external">外部权重</a-select-option>
            <a-select-option value="missing">权重缺失</a-select-option>
          </a-select>
        </a-form-item>
        <a-form-item label="指标">
          <ResourceSelect v-model:value="filters.metricName" aria-label="指标名称" :options="filterMetricOptions" placeholder="全部指标" style="width: 120px" />
          <a-input v-model:value="filters.metricMin" aria-label="指标最小值" allow-clear placeholder="最小" style="width: 72px" />
          <span style="margin: 0 var(--space-1)">~</span>
          <a-input v-model:value="filters.metricMax" aria-label="指标最大值" allow-clear placeholder="最大" style="width: 72px" />
        </a-form-item>
        <a-form-item>
          <a-space>
            <a-button type="primary" @click="search">查询</a-button>
            <a-button @click="resetFilters">重置</a-button>
          </a-space>
        </a-form-item>
      </a-form>
    </template>

    <a-table-column key="modelName" title="模型" data-index="modelName" :width="130" />
    <a-table-column key="version" title="版本" data-index="version" :width="76" />
    <a-table-column key="ablationGroup" title="消融组" data-index="ablationGroup" :width="110">
      <template #default="{ record }">{{ record.ablationGroup || '-' }}</template>
    </a-table-column>
    <a-table-column key="experimentBatch" title="批次 / 迭代" :width="130">
      <template #default="{ record }">{{ record.experimentBatch || '-' }} / {{ record.iteration ?? '-' }}</template>
    </a-table-column>
    <a-table-column key="archiveStatus" title="权重归档" :width="150">
      <template #default="{ record }">
        <a-tag :color="archiveTagColor(record.archiveStatus)">{{ archiveStatusLabel(record.archiveStatus) }}</a-tag>
        <span v-if="record.archiveStatus === 'archived'" class="muted">{{ record.weightSize ?? 0 }} B</span>
      </template>
    </a-table-column>
    <a-table-column key="metrics" title="指标" data-index="metrics" ellipsis>
      <template #default="{ record }">{{ formatJsonCell(record.metrics, '-') }}</template>
    </a-table-column>
    <a-table-column key="hyperparams" title="超参数" data-index="hyperparams" ellipsis>
      <template #default="{ record }">{{ formatJsonCell(record.hyperparams, '-') }}</template>
    </a-table-column>
    <a-table-column key="experimenter" title="实验人" :width="90">
      <template #default="{ record }">{{ record.experimenter || '-' }}</template>
    </a-table-column>
    <a-table-column key="weightPath" title="权重路径" data-index="weightPath" ellipsis>
      <template #default="{ record }">{{ record.weightArchivePath || record.weightPath || '-' }}</template>
    </a-table-column>
    <a-table-column key="actions" title="操作" :width="260" fixed="right">
      <template #default="{ record }">
        <a-space size="small">
          <a-button v-if="canWrite" type="link" size="small" :loading="archivingId === record.id" @click="archive(record)">归档</a-button>
          <a-button v-if="record.ablationGroup" type="link" size="small" @click="openCompare(record.ablationGroup)">对比</a-button>
          <a-button v-if="canExport" type="link" size="small" @click="exportVersions([record.id])">导出</a-button>
          <a-button v-if="canWrite" type="link" size="small" danger :loading="deletingId === record.id" @click="removeVersion(record)">删除</a-button>
        </a-space>
      </template>
    </a-table-column>

    <template #extra>
      <FormModal v-model:open="modalOpen" title="注册模型版本" :confirm-loading="submitting" :width="780" @ok="submitForm">
        <a-form layout="vertical">
          <a-alert
            type="info"
            show-icon
            message="版本号可留空，由系统自动生成；填写本地权重路径后会自动归档并记录 SHA256。"
            style="margin-bottom: var(--space-3)"
          />
          <a-row :gutter="12">
            <a-col :span="12">
              <a-form-item label="模型名" required>
                <a-auto-complete
                  v-model:value="form.modelName"
                  :options="formModelOptions"
                  :filter-option="filterLabelOption"
                  placeholder="选择已有模型，或输入新模型名（如 gpr-net）"
                  style="width: 100%"
                />
              </a-form-item>
            </a-col>
            <a-col :span="12"><a-form-item label="版本号（留空自动生成 vN）"><a-input v-model:value="form.version" placeholder="自动" /></a-form-item></a-col>
          </a-row>
          <a-row :gutter="12">
            <a-col :span="12">
              <a-form-item label="消融实验组">
                <a-auto-complete
                  v-model:value="form.ablationGroup"
                  :options="formGroupOptions"
                  :filter-option="filterLabelOption"
                  placeholder="选择已有组，或输入新组名（如 lr-ablation）"
                  style="width: 100%"
                />
              </a-form-item>
            </a-col>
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
            <a-col :span="8">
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
            <a-col :span="8"><a-form-item label="迭代次数"><a-input-number v-model:value="form.iteration" :min="0" style="width: 100%" /></a-form-item></a-col>
            <a-col :span="8">
              <a-form-item label="关联训练任务">
                <ResourceSelect
                  v-model:value="form.trainingJobId"
                  :options="trainingJobOptions"
                  :loading="candidatesLoading"
                  placeholder="选择已完成的训练任务（可选）"
                  @change="onTrainingJobChange"
                />
              </a-form-item>
            </a-col>
          </a-row>
          <a-row :gutter="12">
            <a-col :span="8">
              <a-form-item label="所属项目（可选）">
                <ResourceSelect v-model:value="form.projectId" :options="projectOptions" placeholder="留空 = 未绑定项目" />
              </a-form-item>
            </a-col>
            <a-col :span="16">
              <a-form-item label="消融基线版本（可选，选择同组已有版本）">
                <ResourceSelect
                  v-model:value="form.baselineVersionId"
                  :options="baselineOptions"
                  :disabled="!form.ablationGroup.trim()"
                  :placeholder="form.ablationGroup.trim() ? '留空则默认取组内最早版本' : '先选择或填写消融实验组'"
                />
              </a-form-item>
            </a-col>
          </a-row>
          <a-form-item label="权重路径（可搜索选择历史路径，或输入本地文件/s3 路径）">
            <a-auto-complete
              v-model:value="form.weightPath"
              :options="weightPathOptions"
              :filter-option="filterLabelOption"
              placeholder="/data/checkpoints/model.pt 或 s3://bucket/model.pt"
              style="width: 100%"
            />
          </a-form-item>
          <a-row :gutter="12">
            <a-col :span="12"><a-form-item label="指标（JSON）"><a-textarea v-model:value="form.metrics" :rows="2" placeholder='{"accuracy":0.91}' /></a-form-item></a-col>
            <a-col :span="12"><a-form-item label="超参数（JSON）"><a-textarea v-model:value="form.hyperparams" :rows="2" placeholder='{"lr":0.001,"batch_size":32}' /></a-form-item></a-col>
          </a-row>
          <a-form-item label="消融变量差异（JSON，留空则相对基线自动计算）"><a-textarea v-model:value="form.ablationVars" :rows="2" /></a-form-item>
          <a-form-item label="版本说明"><a-input v-model:value="form.description" /></a-form-item>
        </a-form>
      </FormModal>

      <a-modal v-model:open="compareOpen" title="消融实验组对比" :footer="null" :width="920">
        <a-space style="margin-bottom: var(--space-3)">
          <a-select v-model:value="compareGroup" placeholder="选择消融实验组" style="width: 300px" @change="runCompare">
            <a-select-option v-for="g in groups" :key="g.group" :value="g.group">
              {{ g.group }}（{{ g.versionCount }} 个版本）
            </a-select-option>
          </a-select>
          <a-button :loading="compareLoading" @click="runCompare">刷新对比</a-button>
        </a-space>
        <a-empty v-if="!compareData" description="请选择消融实验组" />
        <template v-else>
          <a-alert
            type="info"
            show-icon
            :message="`基线版本：${compareData.baselineVersion}（${compareData.baselineId}），共 ${compareData.comparisons.length} 个版本`"
            style="margin-bottom: var(--space-3)"
          />
          <a-list :data-source="compareData.comparisons" size="small" bordered :loading="compareLoading">
            <template #renderItem="{ item }">
              <a-list-item>
                <div style="width: 100%">
                  <a-space>
                    <a-tag color="blue">{{ item.version }}</a-tag>
                    <a-tag v-if="item.isBaseline" color="green">基线</a-tag>
                    <span class="muted">{{ item.versionId }}</span>
                  </a-space>
                  <div v-if="item.diffs.length" style="margin-top: var(--space-1-5)">
                    <span class="muted">变量差异：</span>
                    <a-tag v-for="d in item.diffs" :key="d.field">{{ d.field }}: {{ d.value1 ?? '-' }} → {{ d.value2 ?? '-' }}</a-tag>
                  </div>
                  <div v-if="item.changedMetrics.length" style="margin-top: var(--space-1-5)">
                    <span class="muted">指标变化：</span>
                    <a-tag v-for="m in item.changedMetrics" :key="m" :color="(item.metricDeltas[m] ?? 0) >= 0 ? 'green' : 'red'">
                      {{ m }}: {{ (item.metricDeltas[m] ?? 0) > 0 ? '+' : '' }}{{ (item.metricDeltas[m] ?? 0).toFixed(4) }}
                    </a-tag>
                  </div>
                  <div v-if="item.isBaseline" class="muted" style="margin-top: var(--space-1-5)">基线版本（无相对差异）</div>
                </div>
              </a-list-item>
            </template>
          </a-list>
        </template>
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
</style>