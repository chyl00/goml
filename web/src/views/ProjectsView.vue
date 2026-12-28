<script setup lang="ts">
import { onMounted } from 'vue'
import { apiDel, apiGet, apiPost } from '@/shared/api/endpoints'
import { useList, useConfirm } from '@/shared/composables/useCrud'
import { useFormModal } from '@/shared/composables/useFormModal'
import { genId } from '@/shared/utils/id'
import ListPage from '@/shared/components/ListPage.vue'
import FormModal from '@/shared/components/FormModal.vue'

const { loading, data, error, reload } = useList(apiGet.projects)
const confirm = useConfirm()

// 对齐后端 types.CreateProjectReq：id(幂等键) / name / namespace / owner / tokenBudgetDaily / tpmLimit
const { modalOpen, submitting, form, open, submit: submitForm } = useFormModal(
  () => ({ id: '', name: '', namespace: '', owner: 'dev', tokenBudgetDaily: 0, tpmLimit: 0 }),
  async (f) => {
    await apiPost.createProject({
      id: f.id || genId('proj'),
      name: f.name,
      namespace: f.namespace,
      owner: f.owner,
      tokenBudgetDaily: f.tokenBudgetDaily,
      tpmLimit: f.tpmLimit,
    })
    reload()
  },
)

onMounted(reload)

async function remove(id: string) {
  await confirm('删除项目', `确定删除项目 ${id} 吗？该操作不可恢复。`, async () => {
    await apiDel.deleteProject(id)
    reload()
  })
}
</script>

<template>
  <ListPage
    :data-source="data"
    :loading="loading"
    :error="error"
    :pagination="false"
    row-key="id"
    empty-text="暂无项目"
    empty-hint="创建第一个项目以隔离命名空间与 Token 配额"
    empty-action-text="创建项目"
    @retry="reload()"
    @empty-action="open()"
  >
    <template #toolbar>
      <a-button type="primary" @click="open()">创建项目</a-button>
      <a-button @click="reload()">刷新</a-button>
    </template>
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

    <template #extra>
      <FormModal v-model:open="modalOpen" title="创建项目" :confirm-loading="submitting" :width="480" @ok="submitForm">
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
      </FormModal>
    </template>
  </ListPage>
</template>