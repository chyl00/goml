<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { useList, withSubmit } from '@/composables/useCrud'

const { loading, data, reload } = useList(apiGet.exports)

const modalOpen = ref(false)
const submitting = ref(false)
const form = reactive({ type: 'model', targets: '', format: 'tar', path: '' })

const statusColor: Record<string, string> = { pending: 'default', running: 'processing', done: 'success', failed: 'error' }

onMounted(reload)

function openModal() {
  Object.assign(form, { type: 'model', targets: '', format: 'tar', path: '' })
  modalOpen.value = true
}

async function submit() {
  await withSubmit(submitting, async () => {
    await apiPost.createExport({
      type: form.type,
      targets: form.targets ? form.targets.split(',').map((s) => s.trim()).filter(Boolean) : [],
      format: form.format,
      path: form.path || null,
    })
    modalOpen.value = false
    reload()
  })
}
</script>

<template>
  <div class="page">
    <div class="toolbar">
      <a-button type="primary" @click="openModal">创建导出</a-button>
      <a-button @click="reload">刷新</a-button>
    </div>
    <a-table :data-source="data" :loading="loading" :pagination="{ pageSize: 20 }" size="small" row-key="id">
      <a-table-column key="id" title="导出 ID" data-index="id" :width="200" ellipsis>
        <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
      </a-table-column>
      <a-table-column key="type" title="类型" data-index="type" :width="100" />
      <a-table-column key="targets" title="目标" data-index="targets" ellipsis />
      <a-table-column key="format" title="格式" data-index="format" :width="90" />
      <a-table-column key="status" title="状态" data-index="status" :width="100">
        <template #default="{ record }"><a-tag :color="statusColor[record.status]">{{ record.status }}</a-tag></template>
      </a-table-column>
      <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="180" />
    </a-table>

    <a-modal v-model:open="modalOpen" title="创建导出任务" :confirm-loading="submitting" @ok="submit" width="520px">
      <a-form layout="vertical">
        <a-form-item label="类型">
          <a-select v-model:value="form.type">
            <a-select-option value="model">模型权重</a-select-option>
            <a-select-option value="experiment">实验数据</a-select-option>
            <a-select-option value="both">两者</a-select-option>
          </a-select>
        </a-form-item>
        <a-form-item label="目标（逗号分隔）" required><a-input v-model:value="form.targets" placeholder="model-a, model-b" /></a-form-item>
        <a-form-item label="格式"><a-input v-model:value="form.format" /></a-form-item>
        <a-form-item label="输出路径（可选）"><a-input v-model:value="form.path" /></a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
