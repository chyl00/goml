<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { PlusOutlined, ReloadOutlined } from '@ant-design/icons-vue'
import { apiDel, apiGet, apiPost } from '@/shared/api/endpoints'
import { useList, useConfirm } from '@/shared/composables/useCrud'
import { useFormModal } from '@/shared/composables/useFormModal'
import { useAuthStore } from '@/stores/auth'
import { formatDateTime, joinList } from '@/shared/utils/format'
import { mergeOptions, stringOptions, useFormOptions } from '@/shared/composables/formOptions'
import { copyToClipboard } from '@/shared/utils/clipboard'
import type { LLMModel, Project } from '@/shared/types'
import message from '@/shared/utils/message'
import ListPage from '@/shared/components/ListPage.vue'
import FormModal from '@/shared/components/FormModal.vue'
import ResourceSelect from '@/shared/components/ResourceSelect.vue'

const projectFilter = ref('')
const { loading, data, error, reload } = useList((limit) => apiGet.apiKeys(limit, projectFilter.value))
const confirm = useConfirm()
const auth = useAuthStore()
const { options: formOptions, loading: optionsLoading } = useFormOptions()
const createdKey = ref<{ key: string; name: string } | null>(null)

// 项目/模型候选来自后端已有资源；Scope 来自后端 API Key Scope 目录（单一事实源）。
const projects = ref<Project[]>([])
const llmModels = ref<LLMModel[]>([])
const projectNames = computed(() => Array.from(new Set(projects.value.map((p) => p.name || p.id).filter(Boolean))))
const defaultProject = computed(() => {
  if (auth.isAdmin) return 'default'
  return projectNames.value[0] || ''
})
const projectNameOptions = computed(() => stringOptions(
  auth.isAdmin ? ['default', ...projectNames.value] : projectNames.value,
))
const projectFilterOptions = computed(() => [
  { value: '', label: auth.isAdmin ? '全部项目' : '全部可访问项目' },
  ...projectNameOptions.value,
])
function onProjectFilterChange() {
  reload()
}
const projectValueOptions = computed(() => {
  const opts = projects.value.map((p) => ({ value: p.name || p.id, label: `${p.name || p.id}（${p.namespace || p.id}）` }))
  // default 是历史保留项目：仅管理员可绑定；普通用户必须选择自己拥有且有写权限的实际项目。
  return auth.isAdmin
    ? mergeOptions([{ value: 'default', label: 'default（默认项目）' }], opts)
    : mergeOptions(opts)
})
const scopeOptions = computed(() => stringOptions(formOptions.apiKeyScopes, (v) => ({
  'inference:invoke': 'inference:invoke（调用推理接口）',
  'models:list': 'models:list（查询模型目录）',
}[v] || v)))
const allowedModelOptions = computed(() => stringOptions([
  ...llmModels.value.map((m) => m.id),
  ...formOptions.modelNames,
]))
const allowedProjectOptions = computed(() => projectNameOptions.value)

async function loadCandidates() {
  const [pRes, mRes] = await Promise.allSettled([apiGet.projects(200), apiGet.llmModels()])
  if (pRes.status === 'fulfilled') projects.value = pRes.value
  if (mRes.status === 'fulfilled') llmModels.value = mRes.value
}

// 对齐后端 types.CreateInferenceAPIKeyReq：project 使用项目名称（后端按 name 查项目），scopes/allowed* 均为数组。
const { modalOpen, submitting, form, open, close, submit: submitForm } = useFormModal(
  () => ({ name: '', project: 'default', scopes: ['inference:invoke', 'models:list'] as string[], allowedModels: [] as string[], allowedProjects: [] as string[] }),
  async (f) => {
    const project = (f.project || 'default').trim()
    const allowedProjects = f.allowedProjects.length > 0 && !f.allowedProjects.includes(project)
      ? [project, ...f.allowedProjects]
      : f.allowedProjects
    const res = await apiPost.createApiKey({
      name: f.name,
      project,
      scopes: f.scopes,
      ...(f.allowedModels.length ? { allowedModels: f.allowedModels } : {}),
      ...(allowedProjects.length ? { allowedProjects } : {}),
    })
    // 后端响应字段为 apiKey（明文仅返回一次）
    createdKey.value = { key: res?.apiKey ?? '', name: f.name }
    if (projectFilter.value && projectFilter.value !== project) projectFilter.value = project
    await reload()
  },
  { closeOnSuccess: false },
)

function openApiKey() {
  open()
  form.project = defaultProject.value
  if (!form.scopes.length) form.scopes = [...formOptions.apiKeyScopes]
}

onMounted(() => {
  reload()
  loadCandidates()
})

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

async function copyKey() {
  if (!createdKey.value?.key) return
  const ok = await copyToClipboard(createdKey.value.key)
  if (ok) {
    message.success('已复制到剪贴板')
  } else {
    message.warning('复制失败，请手动复制')
  }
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
  return formatDateTime(value)
}
</script>

<template>
  <ListPage
    :data-source="data"
    :loading="loading"
    :error="error"
    :pagination="false"
    row-key="id"
    description="管理推理 API Key、权限范围与轮转策略；明文仅创建或轮转时展示一次。"
    empty-text="暂无 API Key"
    empty-hint="创建第一个推理 API Key，用于调用平台推理网关"
    empty-action-text="创建 API Key"
    @retry="reload()"
    @empty-action="openApiKey"
  >
    <template #toolbar>
      <a-select
        v-model:value="projectFilter"
        :options="projectFilterOptions"
        :aria-label="auth.isAdmin ? '按项目筛选 API Key' : '按可访问项目筛选 API Key'"
        style="width: 170px"
        @change="onProjectFilterChange"
      />
      <span class="toolbar-spacer" />
      <a-button :loading="loading" @click="reload()">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
      <a-button type="primary" @click="openApiKey">
        <PlusOutlined aria-hidden="true" /> 创建 API Key
      </a-button>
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
    <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="170">
      <template #default="{ record }">
        <span :title="record.createdAt">{{ formatDateTime(record.createdAt) }}</span>
      </template>
    </a-table-column>
    <a-table-column key="expiresAt" title="过期时间" data-index="expiresAt" :width="170">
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
        :width="560"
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
          <a-form-item label="所属项目" required>
            <ResourceSelect
              v-model:value="form.project"
              :options="projectValueOptions"
              placeholder="选择项目（默认 default）"
              :allow-clear="false"
            />
            <div class="muted" style="margin-top: 4px">选择实际项目后，只有该项目 owner/成员（且具备写权限）可使用此 Key。</div>
          </a-form-item>
          <a-form-item label="权限范围（Scope）" required>
            <ResourceSelect
              v-model:value="form.scopes"
              mode="multiple"
              :options="scopeOptions"
              :loading="optionsLoading"
              :allow-clear="false"
              placeholder="选择允许的 API 能力"
            />
          </a-form-item>
          <a-form-item label="允许访问的模型（可选）">
            <ResourceSelect
              v-model:value="form.allowedModels"
              mode="multiple"
              :options="allowedModelOptions"
              placeholder="留空 = 不限制模型，可搜索选择"
            />
          </a-form-item>
          <a-form-item label="允许访问的项目（可选）">
            <ResourceSelect
              v-model:value="form.allowedProjects"
              mode="multiple"
              :options="allowedProjectOptions"
              placeholder="留空 = 不限制项目；选择后将自动包含所属项目"
            />
          </a-form-item>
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