<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { apiDel, apiGet, apiPost } from '@/shared/api/endpoints'
import { useList, useConfirm } from '@/shared/composables/useCrud'
import { useFormModal } from '@/shared/composables/useFormModal'
import { joinList } from '@/shared/utils/format'
import message from '@/shared/utils/message'
import ListPage from '@/shared/components/ListPage.vue'
import FormModal from '@/shared/components/FormModal.vue'

const { loading, data, error, reload } = useList(apiGet.apiKeys)
const confirm = useConfirm()
const createdKey = ref<{ key: string; name: string } | null>(null)

// 对齐后端 types.CreateInferenceAPIKeyReq：name / project / scopes[] / allowedModels[] / ...
const { modalOpen, submitting, form, open, close, submit: submitForm } = useFormModal(
  () => ({ name: '', project: 'default', scopes: 'inference:invoke,models:list' }),
  async (f) => {
    const res = await apiPost.createApiKey({
      name: f.name,
      project: f.project,
      scopes: f.scopes.split(',').map((s) => s.trim()).filter(Boolean),
    })
    // 后端响应字段为 apiKey（明文仅返回一次）
    createdKey.value = { key: res?.apiKey ?? '', name: f.name }
    await reload()
  },
  { closeOnSuccess: false },
)

onMounted(reload)

function openModal() {
  createdKey.value = null
  open()
}

function onOk() {
  if (createdKey.value) {
    close()
    return
  }
  submitForm()
}

async function revoke(id: string) {
  await confirm('吊销 API Key', `确定吊销 API Key ${id} 吗？吊销后该 Key 立即失效，不可恢复。`, async () => {
    await apiDel.revokeApiKey(id)
    reload()
  })
}

function copyKey() {
  if (!createdKey.value?.key) return
  navigator.clipboard?.writeText(createdKey.value.key)
  message.success('已复制到剪贴板')
}

// ---- API Key 轮转：生成同权限新 Key，旧 Key 立即吊销或进入截止宽限期 ----
const rotateOpen = ref(false)
const rotateSubmitting = ref(false)
const rotatingKey = ref<{ id: string; name: string } | null>(null)
const rotateGrace = ref(0)
const graceOptions = [
  { label: '立即吊销旧 Key（推荐）', value: 0 },
  { label: '保留旧 Key 1 小时', value: 3600 },
  { label: '保留旧 Key 1 天', value: 86400 },
  { label: '保留旧 Key 7 天', value: 604800 },
]

function openRotate(record: { id: string; name?: string }) {
  rotatingKey.value = { id: record.id, name: record.name || record.id }
  rotateGrace.value = 0
  rotateOpen.value = true
}

async function submitRotate() {
  if (!rotatingKey.value) return
  rotateSubmitting.value = true
  try {
    const res = await apiPost.rotateApiKey(rotatingKey.value.id, { graceSeconds: rotateGrace.value })
    rotateOpen.value = false
    createdKey.value = { key: res?.apiKey ?? '', name: `${rotatingKey.value.name}（轮转）` }
    modalOpen.value = true
    message.success('API Key 已轮转，旧 Key 已按策略处理')
    await reload()
  } catch (e) {
    message.error(e instanceof Error ? e.message : 'API Key 轮转失败')
  } finally {
    rotateSubmitting.value = false
  }
}

function formatExpiry(value?: string) {
  if (!value) return '永不过期'
  return value.replace('T', ' ').slice(0, 16)
}
</script>

<template>
  <ListPage
    :data-source="data"
    :loading="loading"
    :error="error"
    :pagination="false"
    row-key="id"
    empty-text="暂无 API Key"
    empty-hint="创建第一个推理 API Key，用于调用平台推理网关"
    empty-action-text="创建 API Key"
    @retry="reload()"
    @empty-action="openModal"
  >
    <template #toolbar>
      <a-button type="primary" @click="openModal">创建 API Key</a-button>
      <a-button @click="reload()">刷新</a-button>
    </template>
    <template #before-table>
      <a-alert
        v-if="createdKey"
        type="success"
        show-icon
        style="margin-bottom: var(--space-3)"
        :message="`API Key「${createdKey.name}」创建成功`"
        description="明文仅显示一次，请立即复制保存。"
      />
    </template>
    <a-table-column key="id" title="ID" data-index="id" :width="180" ellipsis>
      <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
    </a-table-column>
    <a-table-column key="name" title="名称" data-index="name" />
    <a-table-column key="project" title="项目" data-index="project" :width="100" />
    <a-table-column key="keyPrefix" title="前缀" data-index="keyPrefix" :width="120" />
    <a-table-column key="scopes" title="权限" data-index="scopes" ellipsis>
      <template #default="{ record }">{{ joinList(record.scopes) }}</template>
    </a-table-column>
    <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="180" />
    <a-table-column key="expiresAt" title="过期时间" data-index="expiresAt" :width="150">
      <template #default="{ record }">{{ formatExpiry(record.expiresAt) }}</template>
    </a-table-column>
    <a-table-column key="op" title="操作" :width="150" fixed="right">
      <template #default="{ record }">
        <a-space>
          <a-button size="small" :disabled="record.enabled === false" @click="openRotate(record)">轮转</a-button>
          <a-button size="small" danger @click="revoke(record.id)">吊销</a-button>
        </a-space>
      </template>
    </a-table-column>

    <template #extra>
      <FormModal
        v-model:open="modalOpen"
        title="创建 API Key"
        :confirm-loading="submitting"
        :width="480"
        :ok-text="createdKey ? '完成' : '创建'"
        @ok="onOk"
      >
        <template v-if="createdKey">
          <a-alert type="warning" show-icon style="margin-bottom: var(--space-3)" message="请立即复制保存，此明文不会再次显示。" />
          <a-typography-paragraph copyable :content="createdKey.key" style="word-break: break-all; font-family: monospace" />
          <a-button type="primary" block @click="copyKey">复制 Key</a-button>
        </template>
        <a-form v-else layout="vertical">
          <a-form-item label="名称" required><a-input v-model:value="form.name" /></a-form-item>
          <a-form-item label="所属项目"><a-input v-model:value="form.project" placeholder="default" /></a-form-item>
          <a-form-item label="权限范围（逗号分隔）"><a-input v-model:value="form.scopes" placeholder="inference:invoke,models:list" /></a-form-item>
        </a-form>
      </FormModal>
      <FormModal
        v-model:open="rotateOpen"
        title="轮转 API Key"
        :confirm-loading="rotateSubmitting"
        :width="480"
        ok-text="生成新 Key 并轮转"
        @ok="submitRotate"
      >
        <a-alert
          type="warning"
          show-icon
          style="margin-bottom: var(--space-3)"
          message="轮转将生成同权限/配额的新 Key，旧 Key 按下方策略失效"
          description="新 Key 明文仅本次显示；如客户端正在使用旧 Key，请选择宽限期并在截止前完成替换。"
        />
        <a-form layout="vertical">
          <a-form-item label="待轮转 Key">
            <code>{{ rotatingKey?.name }}（{{ rotatingKey?.id }}）</code>
          </a-form-item>
          <a-form-item label="旧 Key 处置策略">
            <a-select v-model:value="rotateGrace" :options="graceOptions" />
          </a-form-item>
        </a-form>
      </FormModal>
    </template>
  </ListPage>
</template>