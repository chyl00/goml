<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { useList, useConfirm, withSubmit } from '@/composables/useCrud'
import { genId } from '@/utils/id'
import { parseJsonField } from '@/utils/json'

const { loading, data, reload } = useList(apiGet.inferenceServices)
const confirm = useConfirm()
const submitting = ref(false)

// 对齐后端 types.SubmitInferenceServiceReq：id(必填幂等键) / name / modelName(必填) / modelVersion / image(k8s 必填) / replicas / env
const modalOpen = ref(false)
const form = reactive({ id: '', name: '', modelName: '', modelVersion: 'v1', image: 'vllm/vllm-openai:latest', replicas: 1, env: '' })

const phaseColor: Record<string, string> = {
  Ready: 'success', Running: 'processing', Creating: 'processing', Pending: 'default', Failed: 'error',
}

onMounted(reload)

function openModal() {
  Object.assign(form, { id: '', name: '', modelName: '', modelVersion: 'v1', image: 'vllm/vllm-openai:latest', replicas: 1, env: '' })
  modalOpen.value = true
}

async function submit() {
  await withSubmit(submitting, async () => {
    await apiPost.createInference({
      ...form,
      id: form.id || genId('infer'),
      env: parseJsonField(form.env) as Record<string, string>,
    })
    modalOpen.value = false
    reload()
  })
}

async function release(id: string) {
  await confirm('发布服务', `确定发布推理服务 ${id} 吗？`, async () => {
    await withSubmit(submitting, async () => { await apiPost.releaseInference(id); reload() })
  })
}

async function rollback(id: string) {
  await confirm('回滚服务', `确定回滚推理服务 ${id} 吗？`, async () => {
    await withSubmit(submitting, async () => { await apiPost.rollbackInference(id); reload() })
  })
}
</script>

<template>
  <div class="page">
    <div class="toolbar">
      <a-button type="primary" @click="openModal">创建推理服务</a-button>
      <a-button @click="reload">刷新</a-button>
    </div>
    <a-table :data-source="data" :loading="loading" :pagination="{ pageSize: 20 }" size="small" row-key="id">
      <a-table-column key="id" title="ID" data-index="id" :width="180" ellipsis>
        <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
      </a-table-column>
      <a-table-column key="modelName" title="模型名" data-index="modelName" :width="140" ellipsis />
      <a-table-column key="modelVersion" title="版本" data-index="modelVersion" :width="80" />
      <a-table-column key="phase" title="状态" data-index="phase" :width="100">
        <template #default="{ record }"><a-tag :color="phaseColor[record.phase]">{{ record.phase }}</a-tag></template>
      </a-table-column>
      <a-table-column key="replicas" title="副本" data-index="replicas" :width="70" />
      <a-table-column key="op" title="操作" :width="160" fixed="right">
        <template #default="{ record }">
          <a-button size="small" @click="release(record.id)">发布</a-button>
          <a-button size="small" @click="rollback(record.id)">回滚</a-button>
        </template>
      </a-table-column>
    </a-table>

    <a-modal v-model:open="modalOpen" title="创建推理服务" :confirm-loading="submitting" @ok="submit" width="520px">
      <a-form layout="vertical">
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="服务 ID（可选，留空自动生成）"><a-input v-model:value="form.id" placeholder="auto" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="服务名"><a-input v-model:value="form.name" /></a-form-item></a-col>
        </a-row>
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="模型名" required><a-input v-model:value="form.modelName" placeholder="qwen-7b" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="模型版本"><a-input v-model:value="form.modelVersion" /></a-form-item></a-col>
        </a-row>
        <a-form-item label="镜像（k8s 后端必填）"><a-input v-model:value="form.image" /></a-form-item>
        <a-form-item label="副本数"><a-input-number v-model:value="form.replicas" :min="1" style="width: 100%" /></a-form-item>
        <a-form-item label="环境变量（JSON）"><a-textarea v-model:value="form.env" :rows="3" placeholder='{"KEY":"value"}' /></a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
