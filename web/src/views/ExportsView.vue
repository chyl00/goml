<script setup lang="ts">
import { onMounted, ref } from 'vue'
import message from '@/shared/utils/message'
import { apiGet, apiPost } from '@/shared/api/endpoints'
import { useAutoRefresh } from '@/shared/composables/useAutoRefresh'
import { useList } from '@/shared/composables/useCrud'
import { notifyOk, useFormModal } from '@/shared/composables/useFormModal'
import { joinList } from '@/shared/utils/format'
import { getErrorMessage } from '@/shared/utils/error'
import type { ExportJob } from '@/shared/types'
import ListPage from '@/shared/components/ListPage.vue'
import FormModal from '@/shared/components/FormModal.vue'
import StatusTag from '@/shared/components/StatusTag.vue'

const { loading, data, error, reload } = useList<ExportJob>((limit = 50) => apiGet.exports(limit))

// 有 pending/running 导出任务时静默轮询刷新，全部完成后自动停止。
useAutoRefresh(
  data,
  () => data.value.some((job) => job.status === 'pending' || job.status === 'running'),
  () => reload({ limit: 50, silent: true }),
  3000,
)

const typeLabels: Record<string, string> = {
  model_version: '模型版本',
  experiment_data: '实验数据',
  batch: '批量混合',
}

// 创建导出：ID 可留空由后端生成；targetIds 支持逗号或换行分隔。
const { modalOpen, submitting, form, open, submit: submitForm } = useFormModal(
  () => ({ id: '', type: 'model_version', targetIds: '', format: 'zip', destPath: '' }),
  async (f) => {
    const ids = f.targetIds.split(/[\s,，]+/).map((s) => s.trim()).filter(Boolean)
    const job = await apiPost.createExport({
      id: f.id.trim() || undefined,
      type: f.type,
      targetIds: ids,
      format: f.format,
      destPath: f.destPath.trim() || undefined,
    })
    notifyOk(`已创建导出任务 ${job.id}，正在后台打包`)
    await reload({ limit: 50, silent: true })
  },
)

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

onMounted(() => reload({ limit: 50 }))
</script>

<template>
  <ListPage
    :data-source="data"
    :loading="loading"
    :error="error"
    :pagination="{ pageSize: 20, showSizeChanger: true }"
    row-key="id"
    empty-text="暂无导出任务"
    empty-hint="创建第一个导出任务，打包模型元数据与产物"
    empty-action-text="创建导出"
    @retry="reload({ limit: 50 })"
    @empty-action="open()"
  >
    <template #toolbar>
      <a-button type="primary" @click="open()">创建导出</a-button>
      <a-button @click="reload({ limit: 50 })">刷新</a-button>
      <span class="muted">导出包包含 metadata.json、relation_map.json、权重文件与超参数/环境说明；任务运行中自动刷新。</span>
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
    <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="170" />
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
            message="模型版本/实验数据页面勾选后可一键导出；此处也支持手动粘贴 ID 批量导出。导出完成后在列表点击「下载归档」。"
            style="margin-bottom: var(--space-3)"
          />
          <a-form-item label="导出 ID（可选，留空自动生成）"><a-input v-model:value="form.id" placeholder="自动" /></a-form-item>
          <a-form-item label="导出类型" required>
            <a-select v-model:value="form.type">
              <a-select-option value="model_version">模型版本（单独或批量权重 + 元数据）</a-select-option>
              <a-select-option value="experiment_data">实验数据（数据版本 + 关联模型 + 关系映射）</a-select-option>
              <a-select-option value="batch">批量混合（模型版本 ID + 实验数据 ID）</a-select-option>
            </a-select>
          </a-form-item>
          <a-form-item label="目标 ID（逗号或换行分隔）" required>
            <a-textarea v-model:value="form.targetIds" :rows="2" placeholder="mv-1, mv-2 或 ed-1, ed-2" />
          </a-form-item>
          <a-row :gutter="12">
            <a-col :span="12">
              <a-form-item label="归档格式">
                <a-select v-model:value="form.format">
                  <a-select-option value="zip">zip</a-select-option>
                  <a-select-option value="tar">tar</a-select-option>
                  <a-select-option value="tar.gz">tar.gz</a-select-option>
                </a-select>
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