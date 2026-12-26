<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { useList, withSubmit } from '@/composables/useCrud'
import { genId } from '@/utils/id'
import { parseJsonField } from '@/utils/json'

const { loading, data, reload } = useList(apiGet.modelVersions)

// 对齐后端 types.CreateModelVersionReq：id(必填幂等键) / modelName / version / trainingJobId / weightPath / metrics / hyperparams / ablationGroup / ablationVars / experimenter / description
const modalOpen = ref(false)
const submitting = ref(false)
const form = reactive({
  id: '', modelName: '', version: '', trainingJobId: '', weightPath: '',
  metrics: '', hyperparams: '', ablationGroup: '', ablationVars: '', experimenter: '', description: '',
})

onMounted(reload)

function openModal() {
  Object.assign(form, {
    id: '', modelName: '', version: '', trainingJobId: '', weightPath: '',
    metrics: '', hyperparams: '', ablationGroup: '', ablationVars: '', experimenter: '', description: '',
  })
  modalOpen.value = true
}

async function submit() {
  await withSubmit(submitting, async () => {
    await apiPost.createModelVersion({
      id: form.id || genId('mv'),
      modelName: form.modelName,
      version: form.version,
      trainingJobId: form.trainingJobId,
      weightPath: form.weightPath,
      metrics: parseJsonField(form.metrics) as Record<string, unknown>,
      hyperparams: parseJsonField(form.hyperparams) as Record<string, unknown>,
      ablationGroup: form.ablationGroup,
      ablationVars: parseJsonField(form.ablationVars, null) as Record<string, unknown> | string,
      experimenter: form.experimenter,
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
      <a-button type="primary" @click="openModal">注册版本</a-button>
      <a-button @click="reload">刷新</a-button>
    </div>
    <a-table :data-source="data" :loading="loading" :pagination="{ pageSize: 20 }" size="small" row-key="id">
      <a-table-column key="modelName" title="模型" data-index="modelName" :width="140" />
      <a-table-column key="version" title="版本" data-index="version" :width="90" />
      <a-table-column key="ablationGroup" title="消融组" data-index="ablationGroup" :width="110" />
      <a-table-column key="weightPath" title="权重路径" data-index="weightPath" ellipsis />
      <a-table-column key="experimenter" title="实验人" data-index="experimenter" :width="100" />
      <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="180" />
    </a-table>

    <a-modal v-model:open="modalOpen" title="注册模型版本" :confirm-loading="submitting" @ok="submit" width="600px">
      <a-form layout="vertical">
        <a-form-item label="版本 ID（可选，留空自动生成）"><a-input v-model:value="form.id" placeholder="auto" /></a-form-item>
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="模型名" required><a-input v-model:value="form.modelName" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="版本号" required><a-input v-model:value="form.version" /></a-form-item></a-col>
        </a-row>
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="关联训练任务 ID"><a-input v-model:value="form.trainingJobId" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="权重路径"><a-input v-model:value="form.weightPath" /></a-form-item></a-col>
        </a-row>
        <a-form-item label="指标（JSON）"><a-textarea v-model:value="form.metrics" :rows="2" placeholder='{"acc":0.9}' /></a-form-item>
        <a-form-item label="超参数（JSON）"><a-textarea v-model:value="form.hyperparams" :rows="2" /></a-form-item>
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="消融组"><a-input v-model:value="form.ablationGroup" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="实验人"><a-input v-model:value="form.experimenter" /></a-form-item></a-col>
        </a-row>
        <a-form-item label="消融变量差异（JSON）"><a-textarea v-model:value="form.ablationVars" :rows="2" /></a-form-item>
        <a-form-item label="版本说明"><a-input v-model:value="form.description" /></a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
