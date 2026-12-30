<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { PlusOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons-vue'
import message from '@/shared/utils/message'
import { useAuthStore } from '@/stores/auth'
import { apiGet, apiPost } from '@/shared/api/endpoints'
import { useAutoRefresh } from '@/shared/composables/useAutoRefresh'
import { useList } from '@/shared/composables/useCrud'
import { notifyOk, useFormModal } from '@/shared/composables/useFormModal'
import { formatDateTime, joinList } from '@/shared/utils/format'
import { matchesKeyword } from '@/shared/utils/display'
import { getErrorMessage } from '@/shared/utils/error'
import { mergeOptions, useFormOptions } from '@/shared/composables/formOptions'
import type { ExportJob, ModelVersion, ExperimentData, Project } from '@/shared/types'
import ListPage from '@/shared/components/ListPage.vue'
import ListLimitNotice from '@/shared/components/ListLimitNotice.vue'
import FormModal from '@/shared/components/FormModal.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import ResourceSelect from '@/shared/components/ResourceSelect.vue'

const LIST_LIMIT = 200
const auth = useAuthStore()
const canCreate = computed(() => auth.hasPermission('exports:write') || auth.hasPermission('models:write') || auth.hasPermission('experiments:write'))
const { loading, data, error, reload } = useList<ExportJob>((limit = LIST_LIMIT) => apiGet.exports(limit), { defaultLimit: LIST_LIMIT })
const { options: formOptions } = useFormOptions()
const search = ref('')
const searching = computed(() => search.value.trim() !== '')

// 有 pending/running 导出任务时静默轮询刷新，全部完成后自动停止。
useAutoRefresh(
  data,
  () => data.value.some((job) => job.status === 'pending' || job.status === 'running'),
  () => reload({ silent: true }),
  3000,
)

const typeLabels: Record<string, string> = {
  model_version: '模型版本',
  experiment_data: '实验数据',
  batch: '批量混合',
}

const visibleData = computed(() => data.value.filter((job) => matchesKeyword(
  search.value,
  job.id,
  typeLabels[job.type] || job.type,
  joinList(job.targetIds),
  job.format,
  job.status,
  job.error,
  job.destPath,
  job.resultPath,
  job.projectId,
  job.createdBy,
)))

// 候选资源：模型版本/实验数据/项目均来自后端列表接口，按当前用户可见范围返回。
const modelVersions = ref<ModelVersion[]>([])
const experimentDataList = ref<ExperimentData[]>([])
const projects = ref<Project[]>([])
const candidatesLoading = ref(false)

async function loadCandidates() {
  candidatesLoading.value = true
  try {
    const [mvRes, edRes, pRes] = await Promise.allSettled([
      apiGet.modelVersions(200),
      apiGet.experimentData(200),
      apiGet.projects(200),
    ])
    if (mvRes.status === 'fulfilled') modelVersions.value = mvRes.value
    if (edRes.status === 'fulfilled') experimentDataList.value = edRes.value
    if (pRes.status === 'fulfilled') projects.value = pRes.value
    if ([mvRes, edRes, pRes].some((r) => r.status === 'rejected')) {
      message.warning('部分候选资源加载失败，下拉选项可能不完整')
    }
  } finally {
    candidatesLoading.value = false
  }
}

const modelVersionOptions = computed(() => modelVersions.value.map((mv) => ({
  value: mv.id,
  label: `${mv.modelName} ${mv.version}（${mv.id}）`,
})))
const experimentDataOptions = computed(() => experimentDataList.value.map((ed) => ({
  value: ed.id,
  label: `${ed.dataVersion}${ed.sourceDataset ? ` · ${ed.sourceDataset}` : ''}（${ed.id}）`,
})))
const targetOptions = computed(() => {
  if (form.type === 'model_version') return modelVersionOptions.value
  if (form.type === 'experiment_data') return experimentDataOptions.value
  return mergeOptions(modelVersionOptions.value, experimentDataOptions.value)
})
const exportTypeOptions = computed(() => formOptions.exportTypes.map((t) => ({
  value: t,
  label: typeLabels[t] || t,
})))
const exportFormatOptions = computed(() => formOptions.exportFormats.map((f) => ({ value: f, label: f })))
const projectOptions = computed(() => projects.value.map((p) => ({
  value: p.id,
  label: p.name ? `${p.name}（${p.id}）` : p.id,
})))

function onTypeChange() {
  form.targetIds = []
}

// 创建导出：ID 由后端自动生成；targetIds 多选已有模型版本/实验数据，避免手填 ID 出错。
const { modalOpen, submitting, form, open, submit: submitForm } = useFormModal(
  () => ({ type: 'model_version', targetIds: [] as string[], format: 'zip', destPath: '', projectId: '' }),
  async (f) => {
    if (!f.targetIds.length) throw new Error('请至少选择一个导出目标')
    const job = await apiPost.createExport({
      type: f.type,
      targetIds: f.targetIds,
      format: f.format,
      destPath: f.destPath.trim() || undefined,
      projectId: f.projectId || undefined,
    })
    notifyOk(`已创建导出任务 ${job.id}，正在后台打包`)
    await reload({ silent: true })
  },
)

function openExport() {
  open()
  loadCandidates()
}

function archiveName(record: ExportJob): string {
  return `${record.id}.${record.format || 'zip'}`
}

const downloadingId = ref('')
async function download(record: ExportJob) {
  downloadingId.value = record.id
  try {
    const name = await apiPost.downloadExport(record.id, archiveName(record))
    notifyOk(`已开始下载 ${name}`)
  } catch (e) {
    message.error(getErrorMessage(e, '下载失败'))
  } finally {
    downloadingId.value = ''
  }
}

onMounted(() => {
  reload()
  loadCandidates()
})
</script>

<template>
  <ListPage
    :data-source="visibleData"
    :loading="loading"
    :error="error"
    :pagination="{ pageSize: 20 }"
    row-key="id"
    description="创建模型版本与实验数据的离线导出包，任务完成后可下载归档。"
    :empty-text="searching ? '没有匹配的导出任务' : '暂无导出任务'"
    :empty-hint="searching ? '试试更换关键字，或清空搜索查看全部导出任务' : '创建第一个导出任务，打包模型元数据与产物'"
    :empty-action-text="searching ? '' : canCreate ? '创建导出' : ''"
    @retry="reload()"
    @empty-action="openExport"
  >
    <template #toolbar>
      <a-input v-model:value="search" allow-clear placeholder="搜索导出 ID、类型、目标、状态或目录" class="filter-input" aria-label="搜索导出任务">
        <template #prefix><SearchOutlined aria-hidden="true" /></template>
      </a-input>
      <span class="toolbar-spacer" />
      <a-button :loading="loading" @click="reload()">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
      <a-button v-if="canCreate" type="primary" @click="openExport">
        <PlusOutlined aria-hidden="true" /> 创建导出
      </a-button>
    </template>
    <template #before-table>
      <ListLimitNotice :count="data.length" :limit="LIST_LIMIT" label="导出任务" />
    </template>
    <a-table-column key="id" title="导出 ID" data-index="id" :width="200" ellipsis>
      <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
    </a-table-column>
    <a-table-column key="type" title="类型" :width="100">
      <template #default="{ record }">{{ typeLabels[record.type] || record.type }}</template>
    </a-table-column>
    <a-table-column key="targetIds" title="目标 ID" data-index="targetIds" ellipsis>
      <template #default="{ record }">{{ joinList(record.targetIds) }}</template>
    </a-table-column>
    <a-table-column key="format" title="格式" data-index="format" :width="76" />
    <a-table-column key="status" title="状态" data-index="status" :width="110">
      <template #default="{ record }">
        <StatusTag :phase="record.status" />
        <div v-if="record.error" class="error-text">{{ record.error }}</div>
      </template>
    </a-table-column>
    <a-table-column key="destPath" title="自定义目录" data-index="destPath" :width="130" ellipsis>
      <template #default="{ record }">{{ record.destPath || '-' }}</template>
    </a-table-column>
    <a-table-column key="resultPath" title="导出结果路径" data-index="resultPath" ellipsis>
      <template #default="{ record }">{{ record.resultPath || '-' }}</template>
    </a-table-column>
    <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="170">
      <template #default="{ record }">
        <span :title="record.createdAt">{{ formatDateTime(record.createdAt) }}</span>
      </template>
    </a-table-column>
    <a-table-column key="actions" title="操作" :width="110" fixed="right">
      <template #default="{ record }">
        <a-button
          v-if="record.status === 'completed'"
          type="link"
          size="small"
          :loading="downloadingId === record.id"
          @click="download(record)"
        >下载归档</a-button>
        <span v-else class="muted">-</span>
      </template>
    </a-table-column>

    <template #extra>
      <FormModal v-model:open="modalOpen" title="创建导出任务" :confirm-loading="submitting" :width="560" @ok="submitForm">
        <a-form layout="vertical">
          <a-alert
            type="info"
            show-icon
            message="从已有模型版本/实验数据中搜索并多选目标；模型版本与实验数据页面勾选后也可一键导出。导出完成后在列表点击「下载归档」。"
            style="margin-bottom: var(--space-3)"
          />
          <a-form-item label="导出类型" required>
            <ResourceSelect v-model:value="form.type" :options="exportTypeOptions" :allow-clear="false" @change="onTypeChange" />
          </a-form-item>
          <a-form-item label="导出目标（可搜索多选）" required>
            <ResourceSelect
              v-model:value="form.targetIds"
              mode="multiple"
              :options="targetOptions"
              :loading="candidatesLoading"
              :placeholder="form.type === 'model_version' ? '选择模型版本' : form.type === 'experiment_data' ? '选择实验数据' : '选择模型版本或实验数据'"
            />
            <div class="muted" style="margin-top: 4px">
              {{ targetOptions.length ? `当前可见 ${targetOptions.length} 个候选；支持按名称或 ID 搜索。` : '暂无可选资源，请先创建模型版本或实验数据。' }}
            </div>
          </a-form-item>
          <a-form-item label="所属项目（可选）">
            <ResourceSelect v-model:value="form.projectId" :options="projectOptions" placeholder="留空 = 未绑定项目（仅创建者/管理员可见）" />
          </a-form-item>
          <a-row :gutter="12">
            <a-col :span="12">
              <a-form-item label="归档格式">
                <ResourceSelect v-model:value="form.format" :options="exportFormatOptions" :allow-clear="false" />
              </a-form-item>
            </a-col>
            <a-col :span="12">
              <a-form-item label="自定义存储子目录（可选）">
                <a-input v-model:value="form.destPath" placeholder="如 batch-1227/gpr" />
              </a-form-item>
            </a-col>
          </a-row>
          <div class="muted">自定义目录为导出根目录（EXPORT_ROOT_DIR）下的相对路径；留空则保存在默认导出任务目录。</div>
        </a-form>
      </FormModal>
    </template>
  </ListPage>
</template>

<style scoped>
.muted {
  color: var(--mcp-text-muted);
  font-size: var(--font-size-xs);
}
.error-text {
  color: var(--mcp-danger-text);
  font-size: var(--font-size-xs);
  word-break: break-all;
}
</style>