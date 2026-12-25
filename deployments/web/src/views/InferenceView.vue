<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { useList, useConfirm, withSubmit } from '@/composables/useCrud'

const { loading, data, reload } = useList(apiGet.inferenceServices)
const confirm = useConfirm()
const submitting = ref(false)

const modalOpen = ref(false)
const form = reactive({ name: '', modelVersion: 'v1', replicas: 1, env: '' })

const statusColor: Record<string, string> = { Ready: 'success', Creating: 'processing', Failed: 'error', Pending: 'default' }

onMounted(reload)

function openModal() {
  Object.assign(form, { name: '', modelVersion: 'v1', replicas: 1, env: '' })
  modalOpen.value = true
}

async function submit() {
  await withSubmit(submitting, async () => {
    await apiPost.createInference({ ...form, env: form.env ? JSON.parse(form.env) : {} })
    modalOpen.value = false
    reload()
  })
}

async function release(name: string) {
  await confirm('发布服务', `确定发布推理服务 ${name} 吗？`, async () => {
    await withSubmit(submitting, async () => { await apiPost.releaseInference(name); reload() })
  })
}

async function rollback(name: string) {
  await confirm('回滚服务', `确定回滚推理服务 ${name} 吗？`, async () => {
    await withSubmit(submitting, async () => { await apiPost.rollbackInference(name); reload() })
  })
}
</script>

<template>
  <div class="page">
    <div class="toolbar">
      <a-button type="primary" @click="openModal">创建推理服务</a-button>
      <a-button @click="reload">刷新</a-button>
    </div>
    <a-table :data-source="data" :loading="loading" :pagination="{ pageSize: 20 }" size="small" row-key="name">
      <a-table-column key="name" title="服务名" data-index="name" :width="160" />
      <a-table-column key="modelVersion" title="模型版本" data-index="modelVersion" :width="100" />
      <a-table-column key="status" title="状态" data-index="status" :width="100">
        <template #default="{ record }"><a-tag :color="statusColor[record.status]">{{ record.status }}</a-tag></template>
      </a-table-column>
      <a-table-column key="replicas" title="副本" data-index="replicas" :width="70" />
      <a-table-column key="op" title="操作" :width="160" fixed="right">
        <template #default="{ record }">
          <a-button size="small" @click="release(record.name)">发布</a-button>
          <a-button size="small" @click="rollback(record.name)">回滚</a-button>
        </template>
      </a-table-column>
    </a-table>

    <a-modal v-model:open="modalOpen" title="创建推理服务" :confirm-loading="submitting" @ok="submit" width="520px">
      <a-form layout="vertical">
        <a-form-item label="服务名" required><a-input v-model:value="form.name" /></a-form-item>
        <a-form-item label="模型版本" required><a-input v-model:value="form.modelVersion" /></a-form-item>
        <a-form-item label="副本数"><a-input-number v-model:value="form.replicas" :min="1" style="width: 100%" /></a-form-item>
        <a-form-item label="环境变量（JSON）"><a-textarea v-model:value="form.env" :rows="3" placeholder='{"KEY":"value"}' /></a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
