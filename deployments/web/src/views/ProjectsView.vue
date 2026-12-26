<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { useList, useConfirm, withSubmit } from '@/composables/useCrud'
import { genId } from '@/utils/id'

const { loading, data, reload } = useList(apiGet.projects)
const confirm = useConfirm()

const modalOpen = ref(false)
const submitting = ref(false)
// 对齐后端 types.CreateProjectReq：id(幂等键) / name / namespace / owner / tokenBudgetDaily / tpmLimit
const form = reactive({ id: '', name: '', namespace: '', owner: 'dev', tokenBudgetDaily: 0, tpmLimit: 0 })

onMounted(reload)

function openModal() {
  Object.assign(form, { id: '', name: '', namespace: '', owner: 'dev', tokenBudgetDaily: 0, tpmLimit: 0 })
  modalOpen.value = true
}

async function submit() {
  await withSubmit(submitting, async () => {
    await apiPost.createProject({
      id: form.id || genId('proj'),
      name: form.name,
      namespace: form.namespace,
      owner: form.owner,
      tokenBudgetDaily: form.tokenBudgetDaily,
      tpmLimit: form.tpmLimit,
    })
    modalOpen.value = false
    reload()
  })
}

async function remove(id: string) {
  await confirm('删除项目', `确定删除项目 ${id} 吗？该操作不可恢复。`, async () => {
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
      <a-table-column key="id" title="ID" data-index="id" :width="160" ellipsis>
        <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
      </a-table-column>
      <a-table-column key="name" title="名称" data-index="name" />
      <a-table-column key="namespace" title="Namespace" data-index="namespace" :width="140" />
      <a-table-column key="owner" title="负责人" data-index="owner" :width="100" />
      <a-table-column key="tokenBudgetDaily" title="日 Token 预算" data-index="tokenBudgetDaily" :width="120" />
      <a-table-column key="tpmLimit" title="TPM 限制" data-index="tpmLimit" :width="100" />
      <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="180" />
      <a-table-column key="op" title="操作" :width="80" fixed="right">
        <template #default="{ record }">
          <a-button size="small" danger @click="remove(record.id)">删除</a-button>
        </template>
      </a-table-column>
    </a-table>

    <a-modal v-model:open="modalOpen" title="创建项目" :confirm-loading="submitting" @ok="submit" width="480px">
      <a-form layout="vertical">
        <a-form-item label="项目 ID（可选，留空自动生成）"><a-input v-model:value="form.id" placeholder="auto" /></a-form-item>
        <a-form-item label="名称" required><a-input v-model:value="form.name" /></a-form-item>
        <a-form-item label="K8s Namespace（可选，空则用名称）"><a-input v-model:value="form.namespace" /></a-form-item>
        <a-form-item label="负责人"><a-input v-model:value="form.owner" /></a-form-item>
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="日 Token 预算"><a-input-number v-model:value="form.tokenBudgetDaily" :min="0" style="width: 100%" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="TPM 限制"><a-input-number v-model:value="form.tpmLimit" :min="0" style="width: 100%" /></a-form-item></a-col>
        </a-row>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
