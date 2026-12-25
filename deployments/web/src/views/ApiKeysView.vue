<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { useList, useConfirm, withSubmit } from '@/composables/useCrud'
import { message } from 'ant-design-vue'

const { loading, data, reload } = useList(apiGet.apiKeys)
const confirm = useConfirm()

const modalOpen = ref(false)
const submitting = ref(false)
const form = reactive({ name: '', scopes: 'inference:read' })
const createdKey = ref<{ key: string; name: string } | null>(null)

onMounted(reload)

function openModal() {
  Object.assign(form, { name: '', scopes: 'inference:read' })
  createdKey.value = null
  modalOpen.value = true
}

async function submit() {
  await withSubmit(submitting, async () => {
    const res = await apiPost.createApiKey({ name: form.name, scopes: form.scopes })
    createdKey.value = { key: (res as any)?.key ?? '', name: form.name }
    reload()
  })
}

async function revoke(id: number) {
  await confirm('吊销 API Key', `确定吊销 API Key #${id} 吗？吊销后该 Key 立即失效，不可恢复。`, async () => {
    await apiPost.revokeApiKey(id)
    reload()
  })
}

function copyKey() {
  if (!createdKey.value?.key) return
  navigator.clipboard?.writeText(createdKey.value.key)
  message.success('已复制到剪贴板')
}
</script>

<template>
  <div class="page">
    <div class="toolbar">
      <a-button type="primary" @click="openModal">创建 API Key</a-button>
      <a-button @click="reload">刷新</a-button>
    </div>
    <a-alert
      v-if="createdKey"
      type="success"
      show-icon
      style="margin-bottom: 12px"
      :message="`API Key「${createdKey.name}」创建成功`"
      description="明文仅显示一次，请立即复制保存。"
    />
    <a-table :data-source="data" :loading="loading" :pagination="false" size="small" row-key="id">
      <a-table-column key="id" title="ID" data-index="id" :width="70" />
      <a-table-column key="name" title="名称" data-index="name" />
      <a-table-column key="scopes" title="权限" data-index="scopes" ellipsis />
      <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="180" />
      <a-table-column key="op" title="操作" :width="80" fixed="right">
        <template #default="{ record }">
          <a-button size="small" danger @click="revoke(record.id)">吊销</a-button>
        </template>
      </a-table-column>
    </a-table>

    <a-modal v-model:open="modalOpen" title="创建 API Key" :confirm-loading="submitting" @ok="submit" width="480px">
      <template v-if="createdKey">
        <a-alert type="warning" show-icon style="margin-bottom: 12px" message="请立即复制保存，此明文不会再次显示。" />
        <a-typography-paragraph copyable :content="createdKey.key" style="word-break: break-all; font-family: monospace" />
        <a-button type="primary" block @click="copyKey">复制 Key</a-button>
      </template>
      <a-form v-else layout="vertical">
        <a-form-item label="名称" required><a-input v-model:value="form.name" /></a-form-item>
        <a-form-item label="权限范围"><a-input v-model:value="form.scopes" placeholder="inference:read,inference:write" /></a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.toolbar { margin-bottom: 12px; display: flex; gap: 8px; }
</style>
