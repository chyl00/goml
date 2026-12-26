<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { useList, withSubmit } from '@/composables/useCrud'
import { genId } from '@/utils/id'

const { loading, data, reload } = useList(apiGet.trainings)

const modalOpen = ref(false)
const submitting = ref(false)
// 对齐后端 types.SubmitTrainingReq：id(必填幂等键) / name / modelName / image / workers / gpuPerWorker / config / timeoutSeconds
const form = reactive({
  id: '', name: '', modelName: '', image: 'mini-ml-trainer:latest',
  workers: 1, gpuPerWorker: 0, config: '', timeoutSeconds: 3600,
})

const phaseColor: Record<string, string> = {
  Pending: 'default', Queued: 'processing', Blocked: 'warning', Running: 'processing',
  Succeeded: 'success', Failed: 'error', Cancelled: 'default', TimedOut: 'error',
}

onMounted(reload)

function openModal() {
  Object.assign(form, {
    id: '', name: '', modelName: '', image: 'mini-ml-trainer:latest',
    workers: 1, gpuPerWorker: 0, config: '', timeoutSeconds: 3600,
  })
  modalOpen.value = true
}

async function submit() {
  await withSubmit(submitting, async () => {
    await apiPost.createTraining({ ...form, id: form.id || genId('train') })
    modalOpen.value = false
    reload()
  })
}

async function retry(id: string) {
  await withSubmit(submitting, async () => {
    await apiPost.retryTraining(id)
    reload()
  })
}
</script>

<template>
  <div class="page">
    <div class="toolbar">
      <a-button type="primary" @click="openModal">创建训练作业</a-button>
      <a-button @click="reload">刷新</a-button>
    </div>
    <a-table :data-source="data" :loading="loading" :pagination="{ pageSize: 20 }" size="small" row-key="id">
      <a-table-column key="id" title="作业 ID" data-index="id" :width="220" ellipsis>
        <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
      </a-table-column>
      <a-table-column key="phase" title="状态" data-index="phase" :width="110">
        <template #default="{ record }"><a-tag :color="phaseColor[record.phase]">{{ record.phase }}</a-tag></template>
      </a-table-column>
      <a-table-column key="modelName" title="模型" data-index="modelName" :width="140" ellipsis />
      <a-table-column key="image" title="镜像" data-index="image" ellipsis />
      <a-table-column key="workers" title="Worker" data-index="workers" :width="90" />
      <a-table-column key="op" title="操作" :width="100" fixed="right">
        <template #default="{ record }">
          <a-button size="small" :disabled="record.phase !== 'Failed'" @click="retry(record.id)">重试</a-button>
        </template>
      </a-table-column>
    </a-table>

    <a-modal v-model:open="modalOpen" title="创建训练作业" :confirm-loading="submitting" @ok="submit" width="640px">
      <a-form layout="vertical">
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="作业 ID（可选，留空自动生成）"><a-input v-model:value="form.id" placeholder="auto" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="作业名称" required><a-input v-model:value="form.name" /></a-form-item></a-col>
        </a-row>
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="模型名"><a-input v-model:value="form.modelName" placeholder="模型名" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="镜像"><a-input v-model:value="form.image" /></a-form-item></a-col>
        </a-row>
        <a-row :gutter="12">
          <a-col :span="8"><a-form-item label="Worker 数"><a-input-number v-model:value="form.workers" :min="1" style="width: 100%" /></a-form-item></a-col>
          <a-col :span="8"><a-form-item label="每 Worker GPU"><a-input-number v-model:value="form.gpuPerWorker" :min="0" style="width: 100%" /></a-form-item></a-col>
          <a-col :span="8"><a-form-item label="超时（秒）"><a-input-number v-model:value="form.timeoutSeconds" :min="1" style="width: 100%" /></a-form-item></a-col>
        </a-row>
        <a-form-item label="训练配置 YAML"><a-textarea v-model:value="form.config" :rows="5" placeholder="training config yaml" /></a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
