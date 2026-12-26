<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { useList, withSubmit } from '@/composables/useCrud'
import { genId } from '@/utils/id'
import { parseJsonField } from '@/utils/json'

const { loading, data, reload } = useList(apiGet.experimentData)

// 对齐后端 types.CreateExperimentDataReq：id(必填幂等键) / dataVersion / sourceDataset / modelVersionId / weightPath / hyperparams / trainingEnv / experimenter / metrics / description
const modalOpen = ref(false)
const submitting = ref(false)
const form = reactive({
  id: '', dataVersion: '', sourceDataset: '', modelVersionId: '', weightPath: '',
  hyperparams: '', trainingEnv: '', experimenter: '', metrics: '', description: '',
})

onMounted(reload)

function openModal() {
  Object.assign(form, {
    id: '', dataVersion: '', sourceDataset: '', modelVersionId: '', weightPath: '',
    hyperparams: '', trainingEnv: '', experimenter: '', metrics: '', description: '',
  })
  modalOpen.value = true
}

async function submit() {
  await withSubmit(submitting, async () => {
    await apiPost.createExperimentData({
      id: form.id || genId('ed'),
      dataVersion: form.dataVersion,
      sourceDataset: form.sourceDataset,
      modelVersionId: form.modelVersionId,
      weightPath: form.weightPath,
      hyperparams: parseJsonField(form.hyperparams) as Record<string, unknown>,
      trainingEnv: parseJsonField(form.trainingEnv, null) as Record<string, unknown> | string,
      experimenter: form.experimenter,
      metrics: parseJsonField(form.metrics) as Record<string, unknown>,
      description: form.description,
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
      <a-table-column key="dataVersion" title="数据版本" data-index="dataVersion" :width="130" />
      <a-table-column key="sourceDataset" title="来源数据集" data-index="sourceDataset" :width="150" />
      <a-table-column key="modelVersionId" title="模型版本 ID" data-index="modelVersionId" :width="150" ellipsis />
      <a-table-column key="experimenter" title="实验人" data-index="experimenter" :width="100" />
      <a-table-column key="weightPath" title="权重路径" data-index="weightPath" ellipsis />
      <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="180" />
    </a-table>

    <a-modal v-model:open="modalOpen" title="创建实验数据" :confirm-loading="submitting" @ok="submit" width="600px">
      <a-form layout="vertical">
        <a-form-item label="数据 ID（可选，留空自动生成）"><a-input v-model:value="form.id" placeholder="auto" /></a-form-item>
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="数据版本" required><a-input v-model:value="form.dataVersion" placeholder="ds-v1" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="来源数据集"><a-input v-model:value="form.sourceDataset" /></a-form-item></a-col>
        </a-row>
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="模型版本 ID"><a-input v-model:value="form.modelVersionId" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="实验人"><a-input v-model:value="form.experimenter" /></a-form-item></a-col>
        </a-row>
        <a-form-item label="权重路径"><a-input v-model:value="form.weightPath" /></a-form-item>
        <a-form-item label="超参数（JSON）"><a-textarea v-model:value="form.hyperparams" :rows="2" /></a-form-item>
        <a-form-item label="实验指标（JSON）"><a-textarea v-model:value="form.metrics" :rows="2" placeholder='{"acc":0.9}' /></a-form-item>
        <a-form-item label="训练环境（JSON）"><a-textarea v-model:value="form.trainingEnv" :rows="2" placeholder='{"gpu":"A100"}' /></a-form-item>
        <a-form-item label="说明"><a-input v-model:value="form.description" /></a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
