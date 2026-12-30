<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { PlusOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons-vue'
import { apiDel, apiGet, apiPost } from '@/shared/api/endpoints'
import { useList, useConfirm, withSubmit } from '@/shared/composables/useCrud'
import { useFormModal } from '@/shared/composables/useFormModal'
import { useAuthStore } from '@/stores/auth'
import { formatDateTime, joinList } from '@/shared/utils/format'
import { mergeOptions, stringOptions, useFormOptions } from '@/shared/composables/formOptions'
import { copyToClipboard } from '@/shared/utils/clipboard'
import type { ApiKey, LLMModel, Project } from '@/shared/types'
import message from '@/shared/utils/message'
import { matchesKeyword, recordLabel } from '@/shared/utils/display'
import ListPage from '@/shared/components/ListPage.vue'
import ListLimitNotice from '@/shared/components/ListLimitNotice.vue'
import FormModal from '@/shared/components/FormModal.vue'
import ResourceSelect from '@/shared/components/ResourceSelect.vue'

const LIST_LIMIT = 200
const projectFilter = ref('')
const search = ref('')
const { loading, data, error, reload } = useList(
  (limit) => apiGet.apiKeys(limit, projectFilter.value),
  { defaultLimit: LIST_LIMIT },
)
const visibleData = computed(() => data.value.filter((k: ApiKey) => matchesKeyword(
  search.value, k.id, k.name, k.project, k.keyPrefix, (k.scopes || []).join(' '), k.enabled === false ? '已吊销' : '启用中',
)))
const confirm = useConfirm()
const auth = useAuthStore()
const { options: formOptions, loading: optionsLoading } = useFormOptions()
const createdKey = ref<{ key: string; name: string } | null>(null)

// 项目/模型候选来自后端已有资源；Scope 来自后端 API Key Scope 目录（单一事实源）。
const projects = ref<Project[]>([])
const llmModels = ref<LLMModel[]>([])
const projectNames = computed(() => Array.from(new Set(projects.value.map((p) => p.name || p.id).filter(Boolean))))
// 能力全部按动态 RBAC 权限码判断，不对 admin 角色做硬编码分支。
const canManageKeys = computed(() => auth.hasPermission('apikeys:write'))
const canAdminKeys = computed(() => auth.hasPermission('apikeys:admin'))
const defaultProject = computed(() => {
  if (canAdminKeys.value) return 'default'
  return projectNames.value[0] || ''
})
const projectNameOptions = computed(() => stringOptions(
  canAdminKeys.value ? ['default', ...projectNames.value] : projectNames.value,
))
const projectFilterOptions = computed(() => [
  { value: '', label: '全部可访问项目' },
  ...projectNameOptions.value,
])
function onProjectFilterChange() {
  reload()
}
const projectValueOptions = computed(() => {
  const opts = projects.value.map((p) => ({ value: p.name || p.id, label: `${p.name || p.id}（${p.namespace || p.id}）` }))
  // default 是历史保留项目：仅具备 apikeys:admin 的管理能力者可绑定。
  return canAdminKeys.value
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
  const failed: string[] = []
  if (pRes.status === 'fulfilled') projects.value = pRes.value
  else failed.push('项目')
  if (mRes.status === 'fulfilled') llmModels.value = mRes.value
  else failed.push('模型')
  if (failed.length) message.warning(`${failed.join('、')}候选项加载失败，可稍后刷新重试`)
}

// 对齐后端 types.CreateInferenceAPIKeyReq：project 使用项目名称（后端按 name 查项目），scopes/allowed* 均为数组。
const { modalOpen, submitting, form, open, close, submit: submitForm } = useFormModal(
  () => ({ name: '', project: 'default', scopes: ['inference:invoke', 'models:list'] as string[], allowedModels: [] as string[], allowedProjects: [] as string[] }),
  async (f) => {
    const name = f.name.trim()
    if (!name) throw new Error('请输入 API Key 名称')
    const project = (f.project || '').trim()
    if (!project) throw new Error('请选择所属项目')
    if (!f.scopes.length) throw new Error('请至少选择一个权限范围')
    const allowedProjects = f.allowedProjects.length > 0 && !f.allowedProjects.includes(project)
      ? [project, ...f.allowedProjects]
      : f.allowedProjects
    const res = await apiPost.createApiKey({
      name,
      project,
      scopes: f.scopes,
      ...(f.allowedModels.length ? { allowedModels: f.allowedModels } : {}),
      ...(allowedProjects.length ? { allowedProjects } : {}),
    })
    // 后端响应字段为 apiKey（明文仅返回一次）；空明文视为创建异常，避免展示空 Key
    if (!res?.apiKey) throw new Error('服务端未返回 API Key 明文，请刷新列表确认是否已创建')
    createdKey.value = { key: res.apiKey, name }
    if (projectFilter.value && projectFilter.value !== project) projectFilter.value = project
    await reload()
  },
  { closeOnSuccess: false },
)

function openApiKey() {
  // 每次打开都清掉上一次创建/轮转的明文，确保能连续创建新的 Key
  createdKey.value = null
  open()
  form.project = defaultProject.value
  if (!form.scopes.length) form.scopes = [...formOptions.apiKeyScopes]
}

onMounted(() => {
  reload()
  loadCandidates()
})

function onOk() {
  if (createdKey.value) {
    close()
    return
  }
  submitForm()
}

const revokingId = ref('')
async function revoke(record: ApiKey) {
  if (record.enabled === false) {
    message.info('该 API Key 已吊销，无需重复操作')
    return
  }
  // 权限前置：无权限时直接提示，不先弹确认框让用户白走一遍流程（按钮层同时保持禁用）
  if (!canAdminKeys.value) {
    message.warning('需要 apikeys:admin 权限才能吊销 API Key')
    return
  }
  const id = record.id
  const label = recordLabel(record.name, id)
  await confirm('吊销 API Key', `确定吊销 API Key ${label} 吗？吊销后该 Key 立即失效，不可恢复。`, async () => {
    const loading = { get value() { return revokingId.value === id }, set value(v: boolean) { revokingId.value = v ? id : '' } }
    const ok = await withSubmit(loading, async () => {
      await apiDel.revokeApiKey(id)
      await reload()
    })
    return ok
  }, { successMessage: 'API Key 已吊销，立即生效' })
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
  const target = rotatingKey.value
  await withSubmit(rotateSubmitting, async () => {
    const res = await apiPost.rotateApiKey(target.id, { graceSeconds: rotateGrace.value })
    if (!res?.apiKey) throw new Error('服务端未返回新 API Key 明文，请刷新列表确认轮转结果')
    rotateOpen.value = false
    createdKey.value = { key: res.apiKey, name: `${target.name}（轮转）` }
    modalOpen.value = true
    message.success('API Key 已轮转，旧 Key 已按策略处理')
    await reload()
  })
}

function formatExpiry(value?: string) {
  if (!value) return '永不过期'
  return formatDateTime(value)
}
</script>

<template>
  <ListPage
    :data-source="visibleData"
    :loading="loading"
    :error="error"
    :pagination="{ pageSize: 20 }"
    row-key="id"
    description="管理推理 API Key、权限范围与轮转策略；明文仅创建或轮转时展示一次。"
    :empty-text="search.trim() ? '没有匹配的 API Key' : '暂无 API Key'"
    :empty-hint="search.trim() ? '可尝试更换关键词或清空搜索' : '创建第一个推理 API Key，用于调用平台推理网关'"
    :empty-action-text="canManageKeys ? '创建 API Key' : ''"
    @retry="reload()"
    @empty-action="openApiKey"
  >
    <template #toolbar>
      <a-input v-model:value="search" allow-clear placeholder="搜索名称、ID、项目或权限" class="filter-input" aria-label="搜索 API Key">
        <template #prefix><SearchOutlined aria-hidden="true" /></template>
      </a-input>
      <a-select
        v-model:value="projectFilter"
        :options="projectFilterOptions"
        :aria-label="'按可访问项目筛选 API Key'"
        style="width: 170px"
        @change="onProjectFilterChange"
      />
      <span class="toolbar-spacer" />
      <a-button :loading="loading" @click="reload()">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
      <a-button type="primary" :disabled="!canManageKeys" title="需要 apikeys:write 权限" @click="openApiKey">
        <PlusOutlined aria-hidden="true" /> 创建 API Key
      </a-button>
    </template>
    <template #before-table>
      <ListLimitNotice :count="data.length" :limit="LIST_LIMIT" label=" API Key" />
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
    <a-table-column key="enabled" title="状态" :width="96">
      <template #default="{ record }">
        <a-tag :color="record.enabled === false ? 'default' : 'green'">{{ record.enabled === false ? '已吊销' : '启用中' }}</a-tag>
      </template>
    </a-table-column>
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
          <a-button size="small" :disabled="record.enabled === false || !canManageKeys" :title="record.enabled === false ? '该 API Key 已吊销' : '需要 apikeys:write 权限'" @click="openRotate(record)">轮转</a-button>
          <a-button size="small" danger :loading="revokingId === record.id" :disabled="record.enabled === false || !canAdminKeys" :title="record.enabled === false ? '该 API Key 已吊销' : '需要 apikeys:admin 权限'" @click="revoke(record)">吊销</a-button>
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