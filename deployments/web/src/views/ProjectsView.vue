<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { useList, useConfirm, withSubmit } from '@/composables/useCrud'

const { loading, data, reload } = useList(apiGet.projects)
const confirm = useConfirm()

const modalOpen = ref(false)
const submitting = ref(false)
const form = reactive({ name: '', description: '', owner: 'dev' })

onMounted(reload)

function openModal() {
  Object.assign(form, { name: '', description: '', owner: 'dev' })
  modalOpen.value = true
}

async function submit() {
  await withSubmit(submitting, async () => {
    await apiPost.createProject({ name: form.name, description: form.description, owner: form.owner })
    modalOpen.value = false
    reload()
  })
}

async function remove(id: number) {
  await confirm('删除项目', `确定删除项目 #${id} 吗？该操作不可恢复。`, async () => {
    await apiPost.deleteProject(id)
    reload()
  })
}
</script>

<template>
  <div class="page">
    <div class="toolbar">
      <a-button type="primary" @click="openModal">创建项目</a-button>
      <a-button @click="reload">刷新</a-button>
    </div>
    <a-table :data-source="data" :loading="loading" :pagination="false" size="small" row-key="id">
      <a-table-column key="id" title="ID" data-index="id" :width="70" />
      <a-table-column key="name" title="名称" data-index="name" />
      <a-table-column key="description" title="描述" data-index="description" ellipsis />
      <a-table-column key="owner" title="负责人" data-index="owner" :width="100" />
      <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="180" />
      <a-table-column key="op" title="操作" :width="80" fixed="right">
        <template #default="{ record }">
          <a-button size="small" danger @click="remove(record.id)">删除</a-button>
        </template>
      </a-table-column>
    </a-table>

    <a-modal v-model:open="modalOpen" title="创建项目" :confirm-loading="submitting" @ok="submit" width="480px">
      <a-form layout="vertical">
        <a-form-item label="名称" required><a-input v-model:value="form.name" /></a-form-item>
        <a-form-item label="描述"><a-textarea v-model:value="form.description" :rows="2" /></a-form-item>
        <a-form-item label="负责人"><a-input v-model:value="form.owner" /></a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
