<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { useList, withSubmit } from '@/composables/useCrud'

const { loading, data, reload } = useList(apiGet.modelVersions)

const modalOpen = ref(false)
const submitting = ref(false)
const form = reactive({
  modelName: '', version: '', weightPath: '', metrics: '', hyperParams: '',
  ablationGroup: '', variablesDiff: '',
})

onMounted(reload)

function openModal() {
  Object.assign(form, { modelName: '', version: '', weightPath: '', metrics: '', hyperParams: '', ablationGroup: '', variablesDiff: '' })
  modalOpen.value = true
}

async function submit() {
  await withSubmit(submitting, async () => {
    await apiPost.createModelVersion({
      modelName: form.modelName,
      version: form.version,
      weightPath: form.weightPath,
      metrics: form.metrics ? JSON.parse(form.metrics) : {},
      hyperParams: form.hyperParams ? JSON.parse(form.hyperParams) : {},
      ablationGroup: form.ablationGroup || null,
      variablesDiff: form.variablesDiff ? JSON.parse(form.variablesDiff) : null,
    })
    modalOpen.value = false
    reload()
  })
}
</script>

<template>
  <div class="page">
    <div class="toolbar">
      <a-button type="primary" @click="openModal">注册版本</a-button>
      <a-button @click="reload">刷新</a-button>
    </div>
    <a-table :data-source="data" :loading="loading" :pagination="{ pageSize: 20 }" size="small" row-key="id">
      <a-table-column key="modelName" title="模型" data-index="modelName" :width="140" />
      <a-table-column key="version" title="版本" data-index="version" :width="90" />
      <a-table-column key="ablationGroup" title="消融组" data-index="ablationGroup" :width="110" />
      <a-table-column key="weightPath" title="权重路径" data-index="weightPath" ellipsis />
      <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="180" />
    </a-table>

    <a-modal v-model:open="modalOpen" title="注册模型版本" :confirm-loading="submitting" @ok="submit" width="600px">
      <a-form layout="vertical">
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="模型名" required><a-input v-model:value="form.modelName" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="版本号" required><a-input v-model:value="form.version" /></a-form-item></a-col>
        </a-row>
        <a-form-item label="权重路径"><a-input v-model:value="form.weightPath" /></a-form-item>
        <a-form-item label="指标（JSON）"><a-textarea v-model:value="form.metrics" :rows="2" placeholder='{"acc":0.9}' /></a-form-item>
        <a-form-item label="超参数（JSON）"><a-textarea v-model:value="form.hyperParams" :rows="2" /></a-form-item>
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="消融组"><a-input v-model:value="form.ablationGroup" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="变量差异（JSON）"><a-input v-model:value="form.variablesDiff" /></a-form-item></a-col>
        </a-row>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
