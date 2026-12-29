<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { PlusOutlined, ReloadOutlined } from '@ant-design/icons-vue'
import { apiDel, apiGet, apiPost } from '@/shared/api/endpoints'
import { useList, useConfirm } from '@/shared/composables/useCrud'
import { useFormModal } from '@/shared/composables/useFormModal'
import { useAuthStore } from '@/stores/auth'
import { stringOptions } from '@/shared/composables/formOptions'
import { genId } from '@/shared/utils/id'
import { formatDateTime } from '@/shared/utils/format'
import { recordLabel } from '@/shared/utils/display'
import message from '@/shared/utils/message'
import ListPage from '@/shared/components/ListPage.vue'
import FormModal from '@/shared/components/FormModal.vue'
import ResourceSelect from '@/shared/components/ResourceSelect.vue'

const { loading, data, error, reload } = useList(apiGet.projects)
const confirm = useConfirm()
const auth = useAuthStore()
const canWrite = computed(() => auth.hasPermission('projects:write'))
const canListUsers = computed(() => auth.hasPermission('users:view'))

// 负责人候选：具备 users:view 权限可列出用户；其余用户只能选择本人（与后端项目归属权限对齐）。
const owners = ref<string[]>([])
const ownerOptions = computed(() => stringOptions([auth.user?.username, ...owners.value]))

async function loadOwners() {
  const candidates = new Set<string>()
  if (auth.user?.username) candidates.add(auth.user.username)
  if (canListUsers.value) {
    try {
      const res = await apiGet.users(200, 0)
      for (const u of res.items ?? []) candidates.add(u.username)
    } catch {
      message.warning('用户列表加载失败，仅保留当前用户候选')
    }
  }
  owners.value = Array.from(candidates)
}

// 对齐后端 types.CreateProjectReq：id 由前端自动生成幂等键 / name / namespace / owner / tokenBudgetDaily / tpmLimit
const { modalOpen, submitting, form, open, submit: submitForm } = useFormModal(
  () => ({ name: '', namespace: '', owner: auth.user?.username || '', tokenBudgetDaily: 0, tpmLimit: 0 }),
  async (f) => {
    const name = f.name.trim()
    if (!name) throw new Error('请输入项目名称')
    const namespace = f.namespace.trim() || name
    if (['default', 'kube-system', 'kube-public', 'kube-node-lease'].includes(namespace)) {
      throw new Error(`namespace “${namespace}” 为系统保留名，请更换`)
    }
    if (!/^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/.test(namespace)) {
      throw new Error('namespace 必须为合法 DNS-1123 标签（小写字母/数字/-，最长 63 字符，首尾非 -）')
    }
    if (!f.owner.trim()) throw new Error('请选择项目负责人')
    await apiPost.createProject({
      id: genId('proj'),
      name,
      namespace,
      owner: f.owner.trim(),
      tokenBudgetDaily: f.tokenBudgetDaily,
      tpmLimit: f.tpmLimit,
    })
    reload()
  },
)

function openProject() {
  if (!canWrite.value) return
  open()
  if (!form.owner) form.owner = auth.user?.username || ''
}

onMounted(() => {
  reload()
  loadOwners()
})

async function remove(record: { id: string; name?: string }) {
  if (!canWrite.value) return
  const label = recordLabel(record.name, record.id)
  await confirm('删除项目', `确定删除项目 ${label} 吗？该操作不可恢复。`, async () => {
    await apiDel.deleteProject(record.id)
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
    description="按项目隔离命名空间与 Token 配额，统一管理负责人和资源预算。"
    empty-text="暂无项目"
    empty-hint="创建第一个项目以隔离命名空间与 Token 配额"
    :empty-action-text="canWrite ? '创建项目' : ''"
    @retry="reload()"
    @empty-action="openProject"
  >
    <template #toolbar>
      <span class="toolbar-spacer" />
      <a-button :loading="loading" @click="reload()">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
      <a-button type="primary" :disabled="!canWrite" title="需要 projects:write 权限" @click="openProject">
        <PlusOutlined aria-hidden="true" /> 创建项目
      </a-button>
    </template>
    <a-table-column key="id" title="ID" data-index="id" :width="160" ellipsis>
      <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
    </a-table-column>
    <a-table-column key="name" title="名称" data-index="name" />
    <a-table-column key="namespace" title="Namespace" data-index="namespace" :width="140" />
    <a-table-column key="owner" title="负责人" data-index="owner" :width="100" />
    <a-table-column key="tokenBudgetDaily" title="日 Token 预算" data-index="tokenBudgetDaily" :width="120" />
    <a-table-column key="tpmLimit" title="TPM 限制" data-index="tpmLimit" :width="100" />
    <a-table-column key="createdAt" title="创建时间" data-index="createdAt" :width="170">
      <template #default="{ record }">
        <span :title="record.createdAt">{{ formatDateTime(record.createdAt) }}</span>
      </template>
    </a-table-column>
    <a-table-column v-if="canWrite" key="op" title="操作" :width="80" fixed="right">
      <template #default="{ record }">
        <a-button size="small" danger @click="remove(record)">删除</a-button>
      </template>
    </a-table-column>

    <template #extra>
      <FormModal v-model:open="modalOpen" title="创建项目" :confirm-loading="submitting" :width="480" @ok="submitForm">
        <a-form layout="vertical">
          <a-form-item label="名称" required><a-input v-model:value="form.name" /></a-form-item>
          <a-form-item label="K8s Namespace（可选，空则用名称）"><a-input v-model:value="form.namespace" /></a-form-item>
          <a-form-item label="负责人" required>
            <ResourceSelect v-model:value="form.owner" :options="ownerOptions" placeholder="选择项目负责人" :allow-clear="false" />
          </a-form-item>
          <a-row :gutter="12">
            <a-col :span="12"><a-form-item label="日 Token 预算"><a-input-number v-model:value="form.tokenBudgetDaily" :min="0" style="width: 100%" /></a-form-item></a-col>
            <a-col :span="12"><a-form-item label="TPM 限制"><a-input-number v-model:value="form.tpmLimit" :min="0" style="width: 100%" /></a-form-item></a-col>
          </a-row>
        </a-form>
      </FormModal>
    </template>
  </ListPage>
</template>