<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { useList, withSubmit } from '@/composables/useCrud'

const { loading, data, reload } = useList(apiGet.experimentData)

const modalOpen = ref(false)
const submitting = ref(false)
const form = reactive({
  name: '', dataset: '', modelVersion: '', weightPath: '', hyperParams: '',
  environment: '', owner: '',
})

onMounted(reload)

function openModal() {
  Object.assign(form, { name: '', dataset: '', modelVersion: '', weightPath: '', hyperParams: '', environment: '', owner: '' })
  modalOpen.value = true
}

async function submit() {
  await withSubmit(submitting, async () => {
    await apiPost.createExperimentData({
      name: form.name,
      dataset: form.dataset,
      modelVersion: form.modelVersion || null,
      weightPath: form.weightPath || null,
      hyperParams: form.hyperParams ? JSON.parse(form.hyperParams) : {},
      environment: form.environment,
      owner: form.owner,
    })
    modalOpen.value = false
    reload()
  })
}
</script>

<template>
  <div class="page">
    <div class="toolbar">
      <a-button type="primary" @click="openModal">创建实验数据</a-button>
      <a-button @click="reload">刷新</a-button>
    </div>
    <a-table :data-source="data" :loading="loading" :pagination="{ pageSize: 20 }" size="small" row-key="id">
      <a-table-column key="name" title="名称" data-index="name" :width="180" />
      <a-table-column key="dataset" title="数据集" data-index="dataset" :width="140" />
      <a-table-column key="modelVersion" title="模型版本" data-index="modelVersion" :width="110" />
      <a-table-column key="owner" title="负责人" data-index="owner" :width="100" />
      <a-table-column key="environment" title="环境" data-index="environment" :width="110" />
      <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="180" />
    </a-table>

    <a-modal v-model:open="modalOpen" title="创建实验数据" :confirm-loading="submitting" @ok="submit" width="600px">
      <a-form layout="vertical">
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="名称" required><a-input v-model:value="form.name" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="数据集" required><a-input v-model:value="form.dataset" /></a-form-item></a-col>
        </a-row>
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="模型版本"><a-input v-model:value="form.modelVersion" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="负责人"><a-input v-model:value="form.owner" /></a-form-item></a-col>
        </a-row>
        <a-form-item label="权重路径"><a-input v-model:value="form.weightPath" /></a-form-item>
        <a-form-item label="超参数（JSON）"><a-textarea v-model:value="form.hyperParams" :rows="2" /></a-form-item>
        <a-form-item label="环境"><a-input v-model:value="form.environment" placeholder="如 prod / staging" /></a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
