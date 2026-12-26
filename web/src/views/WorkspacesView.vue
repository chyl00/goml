<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { useList, useConfirm, withSubmit } from '@/composables/useCrud'
import { genId } from '@/utils/id'
import { parseJsonField } from '@/utils/json'

const { loading, data, reload } = useList(apiGet.workspaces)
const confirm = useConfirm()
const submitting = ref(false)

// 对齐后端 types.CreateWorkspaceReq：id(必填幂等键) / name / description / config(JSON)
const modalOpen = ref(false)
const form = reactive({ id: '', name: '', description: '', config: '' })

onMounted(reload)

function openModal() {
  Object.assign(form, { id: '', name: '', description: '', config: '' })
  modalOpen.value = true
}

async function submit() {
  await withSubmit(submitting, async () => {
    await apiPost.createWorkspace({
      id: form.id || genId('ws'),
      name: form.name,
      description: form.description,
      config: parseJsonField(form.config) as Record<string, unknown>,
    })
    modalOpen.value = false
    reload()
  })
}

async function remove(id: string) {
  await confirm('删除工作空间', `确定删除工作空间 ${id} 吗？其下仓库与文件将一并删除。`, async () => {
    await apiPost.deleteWorkspace(id)
    reload()
  })
}
</script>

<template>
  <div class="page">
    <div class="toolbar">
      <a-button type="primary" @click="openModal">创建工作空间</a-button>
      <a-button @click="reload">刷新</a-button>
    </div>
    <a-table :data-source="data" :loading="loading" :pagination="false" size="small" row-key="id">
      <a-table-column key="id" title="ID" data-index="id" :width="180" ellipsis>
        <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
      </a-table-column>
      <a-table-column key="name" title="名称" data-index="name" />
      <a-table-column key="description" title="描述" data-index="description" ellipsis />
      <a-table-column key="config" title="配置" data-index="config" :width="180" ellipsis>
        <template #default="{ record }">{{ record.config ? JSON.stringify(record.config) : '' }}</template>
      </a-table-column>
      <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="180" />
      <a-table-column key="op" title="操作" :width="80" fixed="right">
        <template #default="{ record }">
          <a-button size="small" danger @click="remove(record.id)">删除</a-button>
        </template>
      </a-table-column>
    </a-table>

    <a-modal v-model:open="modalOpen" title="创建工作空间" :confirm-loading="submitting" @ok="submit" width="520px">
      <a-form layout="vertical">
        <a-form-item label="工作空间 ID（可选，留空自动生成）"><a-input v-model:value="form.id" placeholder="auto" /></a-form-item>
        <a-form-item label="名称" required><a-input v-model:value="form.name" /></a-form-item>
        <a-form-item label="描述"><a-textarea v-model:value="form.description" :rows="2" /></a-form-item>
        <a-form-item label="环境配置（JSON）"><a-textarea v-model:value="form.config" :rows="2" placeholder='{"CUDA":"12.1"}' /></a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
