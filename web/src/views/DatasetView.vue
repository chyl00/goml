<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import message from '@/shared/utils/message'
import { apiGet, apiPost, apiDel } from '@/shared/api/endpoints'
import { useList } from '@/shared/composables/useCrud'
import { notifyOk, useFormModal } from '@/shared/composables/useFormModal'
import { getErrorMessage } from '@/shared/utils/error'
import type { Dataset, DatasetVersion, DatasetPreview } from '@/shared/types'
import ListPage from '@/shared/components/ListPage.vue'
import FormModal from '@/shared/components/FormModal.vue'
import StatusTag from '@/shared/components/StatusTag.vue'

const { loading, data, error, reload } = useList<Dataset>((limit = 50) => apiGet.datasets(limit))

const formatLabels: Record<string, string> = {
  jsonl: 'JSONL',
  csv: 'CSV',
  parquet: 'Parquet',
}

// 注册数据集：名称必填；项目 ID 留空 = 未绑定项目（仅创建者/管理员可见）。
const { modalOpen, submitting, form, open, submit: submitForm } = useFormModal(
  () => ({ name: '', projectId: '', description: '' }),
  async (f) => {
    const ds = await apiPost.createDataset({
      name: f.name.trim(),
      projectId: f.projectId.trim() || undefined,
      description: f.description.trim() || undefined,
    })
    notifyOk(`已注册数据集 ${ds.name}（ID: ${ds.id}）`)
    await reload({ limit: 50, silent: true })
  },
)

// ---- 上传新版本 ----
const uploadOpen = ref(false)
const uploadTarget = ref<Dataset | null>(null)
const uploadFile = ref<File | null>(null)
const uploadSummary = ref('')
const uploading = ref(false)

function openUpload(ds: Dataset) {
  uploadTarget.value = ds
  uploadFile.value = null
  uploadSummary.value = ''
  uploadOpen.value = true
}

async function submitUpload() {
  const ds = uploadTarget.value
  if (!ds || !uploadFile.value) {
    message.warning('请选择数据文件（.jsonl / .csv）')
    return
  }
  uploading.value = true
  try {
    const v = await apiPost.uploadDatasetVersion(ds.id, uploadFile.value, uploadSummary.value.trim() || undefined)
    notifyOk(`已上传版本 ${v.version}：${v.rowCount} 行${v.status === 'failed' ? '（解析失败，见错误信息）' : ''}`)
    uploadOpen.value = false
    await reload({ limit: 50, silent: true })
  } catch (e) {
    message.error(getErrorMessage(e, '上传失败'))
  } finally {
    uploading.value = false
  }
}

// ---- 删除 ----
const deletingId = ref('')
async function remove(ds: Dataset) {
  deletingId.value = ds.id
  try {
    await apiDel.deleteDataset(ds.id)
    notifyOk(`已删除数据集 ${ds.name}`)
    await reload({ limit: 50, silent: true })
  } catch (e) {
    message.error(getErrorMessage(e, '删除失败'))
  } finally {
    deletingId.value = ''
  }
}

// ---- 版本抽屉 + 样本预览 ----
const versionsOpen = ref(false)
const versionsTarget = ref<Dataset | null>(null)
const versions = ref<DatasetVersion[]>([])
const versionsLoading = ref(false)
const selectedVersion = ref<DatasetVersion | null>(null)
const preview = ref<DatasetPreview | null>(null)
const previewLoading = ref(false)
const previewOffset = ref(0)
const previewPageSize = 20

const previewColumns = computed(() =>
  (preview.value?.columns ?? []).map((c) => ({ title: c.name, dataIndex: c.name, ellipsis: true })),
)

async function openVersions(ds: Dataset) {
  versionsTarget.value = ds
  selectedVersion.value = null
  preview.value = null
  previewOffset.value = 0
  versionsOpen.value = true
  versionsLoading.value = true
  try {
    versions.value = await apiGet.datasetVersions(ds.id, 50)
    if (versions.value.length > 0) selectVersion(versions.value[0])
  } catch (e) {
    message.error(getErrorMessage(e, '加载版本失败'))
  } finally {
    versionsLoading.value = false
  }
}

async function selectVersion(v: DatasetVersion) {
  selectedVersion.value = v
  previewOffset.value = 0
  previewLoading.value = true
  try {
    preview.value = await apiGet.datasetPreview(v.datasetId, v.version, 0, previewPageSize)
  } catch (e) {
    message.error(getErrorMessage(e, '加载预览失败'))
  } finally {
    previewLoading.value = false
  }
}

async function gotoPreviewPage(offset: number) {
  const v = selectedVersion.value
  if (!v) return
  previewOffset.value = offset
  previewLoading.value = true
  try {
    preview.value = await apiGet.datasetPreview(v.datasetId, v.version, offset, previewPageSize)
  } catch (e) {
    message.error(getErrorMessage(e, '加载预览失败'))
  } finally {
    previewLoading.value = false
  }
}

const previewTotalPages = computed(() => Math.max(1, Math.ceil((preview.value?.total ?? 0) / previewPageSize)))

onMounted(() => reload({ limit: 50 }))
</script>

<template>
  <ListPage
    :data-source="data"
    :loading="loading"
    :error="error"
    :pagination="{ pageSize: 20, showSizeChanger: true }"
    row-key="id"
    empty-text="暂无数据集"
    empty-hint="注册训练数据集，上传 JSONL/CSV 版本后即可在训练任务中引用"
    empty-action-text="注册数据集"
    @retry="reload({ limit: 50 })"
    @empty-action="open()"
  >
    <template #toolbar>
      <a-button type="primary" @click="open()">注册数据集</a-button>
      <a-button @click="reload({ limit: 50 })">刷新</a-button>
      <span class="muted">内容存 MinIO datasets bucket；上传后自动解析 Schema、行数、标签分布与坏行样本。</span>
    </template>
    <a-table-column key="name" title="数据集名称" data-index="name" :width="180" ellipsis />
    <a-table-column key="format" title="格式" data-index="format" :width="90">
      <template #default="{ record }">{{ formatLabels[record.format] || record.format || '待上传' }}</template>
    </a-table-column>
    <a-table-column key="latestVersion" title="最新版本" data-index="latestVersion" :width="100" />
    <a-table-column key="rowCount" title="行数" data-index="rowCount" :width="90" />
    <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="170" />
    <a-table-column key="actions" title="操作" :width="230" fixed="right">
      <template #default="{ record }">
        <a-button type="link" size="small" @click="openUpload(record)">上传版本</a-button>
        <a-button type="link" size="small" @click="openVersions(record)">版本</a-button>
        <a-button
          type="link"
          size="small"
          danger
          :loading="deletingId === record.id"
          @click="remove(record)"
        >删除</a-button>
      </template>
    </a-table-column>

    <FormModal
      v-model:open="modalOpen"
      title="注册数据集"
      :confirm-loading="submitting"
      @ok="submitForm"
    >
      <a-form-item label="名称" required>
        <a-input v-model:value="form.name" placeholder="如：squad-train" />
      </a-form-item>
      <a-form-item label="项目 ID">
        <a-input v-model:value="form.projectId" placeholder="留空 = 未绑定项目（仅创建者/管理员可见）" />
      </a-form-item>
      <a-form-item label="说明">
        <a-textarea v-model:value="form.description" :rows="2" placeholder="数据集用途、来源、许可协议等" />
      </a-form-item>
    </FormModal>

    <a-modal v-model:open="uploadOpen" :title="`上传版本 · ${uploadTarget?.name ?? ''}`" :confirm-loading="uploading" @ok="submitUpload">
      <a-form layout="vertical">
        <a-form-item label="数据文件（.jsonl / .csv，最大 256MB）" required>
          <a-upload
            :max-count="1"
            :before-upload="(file: File) => { uploadFile = file; return false }"
            :file-list="uploadFile ? [{ uid: '-1', name: uploadFile.name, status: 'done' }] : []"
          >
            <a-button>选择文件</a-button>
          </a-upload>
        </a-form-item>
        <a-form-item label="变更说明">
          <a-input v-model:value="uploadSummary" placeholder="如：补充 12 月新增样本" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-drawer v-model:open="versionsOpen" :title="`版本 · ${versionsTarget?.name ?? ''}`" width="720">
      <a-spin :spinning="versionsLoading">
        <a-table
          :data-source="versions"
          :pagination="false"
          row-key="version"
          size="small"
          :row-class-name="(r: DatasetVersion) => (selectedVersion?.version === r.version ? 'ant-table-row-selected' : '')"
          @row-click="(r: DatasetVersion) => selectVersion(r)"
        >
          <a-table-column key="version" title="版本" data-index="version" :width="80" />
          <a-table-column key="format" title="格式" data-index="format" :width="80" />
          <a-table-column key="rowCount" title="行数" data-index="rowCount" :width="80" />
          <a-table-column key="size" title="大小" :width="100">
            <template #default="{ record }">{{ (record.sizeBytes / 1024).toFixed(1) }} KB</template>
          </a-table-column>
          <a-table-column key="status" title="状态" data-index="status" :width="80">
            <template #default="{ record }">
              <StatusTag :phase="record.status === 'ready' ? 'completed' : 'failed'" />
            </template>
          </a-table-column>
          <a-table-column key="createdAt" title="上传时间" data-index="createdAt" />
        </a-table>
      </a-spin>

      <a-divider v-if="selectedVersion" />
      <div v-if="selectedVersion" class="preview-head">
        <strong>样本预览</strong>
        <span class="muted">共 {{ preview?.total ?? selectedVersion.rowCount }} 行</span>
        <span v-if="selectedVersion.stats.invalidRows?.length" class="error-text">
          坏行样本：{{ selectedVersion.stats.invalidRows.map((r) => `第${r.line}行`).join('、') }}
        </span>
      </div>
      <a-spin :spinning="previewLoading">
        <a-table
          v-if="preview"
          :data-source="preview.rows"
          :columns="previewColumns"
          :pagination="false"
          row-key="label"
          size="small"
        />
        <a-empty v-else-if="!previewLoading" description="该版本无预览数据" />
      </a-spin>
      <div v-if="preview && preview.total > previewPageSize" class="preview-pager">
        <a-pagination
          :current="previewOffset / previewPageSize + 1"
          :total="preview.total"
          :page-size="previewPageSize"
          size="small"
          @change="(p: number) => gotoPreviewPage((p - 1) * previewPageSize)"
        />
      </div>
    </a-drawer>
  </ListPage>
</template>

<style scoped>
.preview-head {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 8px;
}
.error-text {
  color: #ff7875;
  font-size: 12px;
}
.preview-pager {
  margin-top: 12px;
  text-align: right;
}
.muted {
  color: rgba(0, 0, 0, 0.45);
  font-size: 12px;
}
</style>
