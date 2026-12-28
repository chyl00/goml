<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import message from '@/shared/utils/message'
import { apiGet, apiPost } from '@/shared/api/endpoints'
import { useList } from '@/shared/composables/useCrud'
import { notifyOk, useFormModal } from '@/shared/composables/useFormModal'
import { formatJsonCell } from '@/shared/utils/format'
import { parseJsonField } from '@/shared/utils/json'
import { getErrorMessage } from '@/shared/utils/error'
import type {
  AblationCompareResp, AblationGroupSummary, CreateModelVersionReq, ModelVersion,
} from '@/shared/types'
import ListPage from '@/shared/components/ListPage.vue'
import FormModal from '@/shared/components/FormModal.vue'

// 筛选条件：所有字段均可选，空值不会发送到后端。
const emptyFilters = () => ({
  modelName: '', ablationGroup: '', experimentBatch: '', experimenter: '',
  archiveStatus: undefined as string | undefined, metricName: '', metricMin: '', metricMax: '',
})
const filters = reactive(emptyFilters())
const { loading, data, error, reload } = useList<ModelVersion>((limit = 50) => apiGet.modelVersions(limit, { ...filters }))

const search = () => reload({ limit: 200 })
function resetFilters() {
  Object.assign(filters, emptyFilters())
  reload({ limit: 200 })
}

const selectedRowKeys = ref<string[]>([])
const rowSelection = computed(() => ({
  selectedRowKeys: selectedRowKeys.value,
  onChange: (keys: (string | number)[]) => { selectedRowKeys.value = keys.map(String) },
}))

function jsonOrUndefined(text: string): Record<string, unknown> | undefined {
  return text.trim() ? parseJsonField(text) as Record<string, unknown> : undefined
}

// 注册版本：ID / 版本号留空由后端自动生成；本地权重路径自动归档并计算 SHA256；
// 消融组内未填写 ablationVars 时后端自动相对基线计算差异。
const { modalOpen, submitting, form, open, submit: submitForm } = useFormModal(
  () => ({
    id: '', modelName: '', version: '', trainingJobId: '', weightPath: '',
    metrics: '', hyperparams: '', ablationGroup: '', ablationVars: '',
    experimentBatch: '', iteration: undefined as number | undefined, experimenter: '', description: '',
  }),
  async (f) => {
    const payload: CreateModelVersionReq = {
      id: f.id.trim() || undefined,
      modelName: f.modelName.trim(),
      version: f.version.trim() || undefined,
      trainingJobId: f.trainingJobId.trim() || undefined,
      weightPath: f.weightPath.trim() || undefined,
      metrics: jsonOrUndefined(f.metrics),
      hyperparams: jsonOrUndefined(f.hyperparams),
      ablationGroup: f.ablationGroup.trim() || undefined,
      ablationVars: jsonOrUndefined(f.ablationVars),
      experimentBatch: f.experimentBatch.trim() || undefined,
      iteration: f.iteration ?? undefined,
      experimenter: f.experimenter.trim() || undefined,
      description: f.description.trim() || undefined,
    }
    const mv = await apiPost.createModelVersion(payload)
    notifyOk(`已注册 ${mv.modelName} ${mv.version}（${mv.archiveStatus || '未归档'}）`)
    await reload({ limit: 200, silent: true })
  },
)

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
    notifyOk(`已刷新 ${mv.modelName} ${mv.version} 的权重归档（${mv.archiveStatus}）`)
    await reload({ limit: 200, silent: true })
  } catch (e) {
    message.error(getErrorMessage(e, '归档失败'))
  } finally {
    archivingId.value = ''
  }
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

onMounted(() => reload({ limit: 200 }))
</script>

<template>
  <ListPage
    :data-source="data"
    :loading="loading"
    :error="error"
    :pagination="{ pageSize: 20, showSizeChanger: true }"
    row-key="id"
    :row-selection="rowSelection"
    empty-text="暂无模型版本"
    empty-hint="注册第一个模型版本并关联实验数据"
    empty-action-text="注册版本"
    @retry="search"
    @empty-action="open()"
  >
    <template #toolbar>
      <a-button type="primary" @click="open()">注册版本</a-button>
      <a-button :disabled="!selectedRowKeys.length" @click="openCompare()">消融对比</a-button>
      <a-space>
        <a-select v-model:value="exportFormat" style="width: 96px">
          <a-select-option value="zip">zip</a-select-option>
          <a-select-option value="tar">tar</a-select-option>
          <a-select-option value="tar.gz">tar.gz</a-select-option>
        </a-select>
        <a-button :loading="exporting" :disabled="!selectedRowKeys.length" @click="exportVersions(selectedRowKeys)">批量导出</a-button>
      </a-space>
      <a-button @click="search">刷新</a-button>
    </template>

    <template #before-table>
      <a-form layout="inline" class="filter-bar">
        <a-form-item label="模型名"><a-input v-model:value="filters.modelName" allow-clear placeholder="如 gpr-net" @press-enter="search" /></a-form-item>
        <a-form-item label="消融组"><a-input v-model:value="filters.ablationGroup" aria-label="消融组" allow-clear style="width: 130px" @press-enter="search" /></a-form-item>
        <a-form-item label="批次"><a-input v-model:value="filters.experimentBatch" aria-label="实验批次" allow-clear style="width: 120px" @press-enter="search" /></a-form-item>
        <a-form-item label="实验人"><a-input v-model:value="filters.experimenter" aria-label="实验人" allow-clear style="width: 100px" @press-enter="search" /></a-form-item>
        <a-form-item label="归档状态">
          <a-select v-model:value="filters.archiveStatus" aria-label="归档状态" allow-clear style="width: 110px" placeholder="全部">
            <a-select-option value="archived">archived</a-select-option>
            <a-select-option value="external">external</a-select-option>
            <a-select-option value="missing">missing</a-select-option>
          </a-select>
        </a-form-item>
        <a-form-item label="指标">
          <a-input v-model:value="filters.metricName" aria-label="指标名称" allow-clear placeholder="如 accuracy" style="width: 110px" />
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
        <a-tag :color="archiveTagColor(record.archiveStatus)">{{ record.archiveStatus || '-' }}</a-tag>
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
    <a-table-column key="actions" title="操作" :width="210" fixed="right">
      <template #default="{ record }">
        <a-space size="small">
          <a-button type="link" size="small" :loading="archivingId === record.id" @click="archive(record)">归档</a-button>
          <a-button v-if="record.ablationGroup" type="link" size="small" @click="openCompare(record.ablationGroup)">对比</a-button>
          <a-button type="link" size="small" @click="exportVersions([record.id])">导出</a-button>
        </a-space>
      </template>
    </a-table-column>

    <template #extra>
      <FormModal v-model:open="modalOpen" title="注册模型版本" :confirm-loading="submitting" :width="680" @ok="submitForm">
        <a-form layout="vertical">
          <a-alert
            type="info"
            show-icon
            message="ID 与版本号可留空，由后端自动生成唯一版本标识；填写本地权重路径后会自动归档并记录 SHA256。"
            style="margin-bottom: var(--space-3)"
          />
          <a-row :gutter="12">
            <a-col :span="12"><a-form-item label="模型名" required><a-input v-model:value="form.modelName" placeholder="如 gpr-net" /></a-form-item></a-col>
            <a-col :span="12"><a-form-item label="版本号（留空自动生成 vN）"><a-input v-model:value="form.version" placeholder="自动" /></a-form-item></a-col>
          </a-row>
          <a-row :gutter="12">
            <a-col :span="8"><a-form-item label="版本 ID（可选）"><a-input v-model:value="form.id" placeholder="自动" /></a-form-item></a-col>
            <a-col :span="8"><a-form-item label="消融实验组"><a-input v-model:value="form.ablationGroup" placeholder="如 lr-ablation" /></a-form-item></a-col>
            <a-col :span="8"><a-form-item label="实验人"><a-input v-model:value="form.experimenter" /></a-form-item></a-col>
          </a-row>
          <a-row :gutter="12">
            <a-col :span="8"><a-form-item label="实验批次"><a-input v-model:value="form.experimentBatch" placeholder="如 batch-1227" /></a-form-item></a-col>
            <a-col :span="8"><a-form-item label="迭代次数"><a-input-number v-model:value="form.iteration" :min="0" style="width: 100%" /></a-form-item></a-col>
            <a-col :span="8"><a-form-item label="关联训练任务 ID"><a-input v-model:value="form.trainingJobId" /></a-form-item></a-col>
          </a-row>
          <a-form-item label="权重路径（本地文件自动归档；s3:// 记录外部引用）"><a-input v-model:value="form.weightPath" placeholder="/data/checkpoints/model.pt 或 s3://bucket/model.pt" /></a-form-item>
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