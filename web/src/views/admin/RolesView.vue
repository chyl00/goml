<script setup lang="ts">
// 角色权限管理（roles:view）：角色 CRUD + 权限目录分组分配（写操作需 roles:write）
import { computed, onMounted, reactive, ref } from 'vue'
import { PlusOutlined, SearchOutlined } from '@ant-design/icons-vue'
import message from '@/shared/utils/message'
import { getErrorMessage } from '@/shared/utils/error'
import { matchesKeyword } from '@/shared/utils/display'
import PageContainer from '@/shared/components/PageContainer.vue'
import FormModal from '@/shared/components/FormModal.vue'
import { apiDel, apiGet, apiPost, apiPut } from '@/shared/api/endpoints'
import type { PermissionDef, RoleDef } from '@/shared/types'
import type { FormInstance, Rule } from 'ant-design-vue/es/form'
import { useAuthStore } from '@/stores/auth'

const auth = useAuthStore()
const canWrite = computed(() => auth.hasPermission('roles:write'))

const roles = ref<RoleDef[]>([])
const permissions = ref<PermissionDef[]>([])
const loading = ref(false)
const loadError = ref<string | null>(null)

async function load() {
  loading.value = true
  loadError.value = null
  try {
    const [r, p] = await Promise.all([apiGet.roles(), apiGet.permissions()])
    roles.value = r
    permissions.value = p
  } catch (e) {
    loadError.value = getErrorMessage(e, '加载角色与权限失败')
  } finally {
    loading.value = false
  }
}

onMounted(load)

// 权限目录按 group 分组（保持后端返回顺序）
const groupedPermissions = computed(() => {
  const map = new Map<string, PermissionDef[]>()
  for (const p of permissions.value) {
    const g = p.group || '其他'
    if (!map.has(g)) map.set(g, [])
    map.get(g)!.push(p)
  }
  return Array.from(map, ([group, items]) => ({ group, items }))
})

function rolePermCount(r: RoleDef): number {
  if (Array.isArray(r.permissions)) return r.permissions.length
  return r.name === 'admin' ? permissions.value.length : 0
}

const keyword = ref('')
const visibleRoles = computed(() => roles.value.filter((r) => matchesKeyword(
  keyword.value, r.name, r.description, r.builtin ? '内置' : '自定义',
)))

// ---- 新建 / 编辑角色 ----
type Mode = 'create' | 'edit'
const modalOpen = ref(false)
const mode = ref<Mode>('create')
const editingName = ref('')
const submitting = ref(false)
const formRef = ref<FormInstance>()
const form = reactive({ name: '', description: '', permissions: [] as string[] })

const isAdminRole = computed(() => mode.value === 'edit' && editingName.value === 'admin')
const modalTitle = computed(() => (mode.value === 'create' ? '新建角色' : `编辑角色：${editingName.value}`))
const allPermissionKeys = computed(() => permissions.value.map((p) => p.key))

const nameRules: Rule[] = [
  { required: true, message: '请输入角色名称', trigger: 'blur' },
  { pattern: /^[a-z][a-z0-9_-]{1,31}$/, message: '2-32 位，小写字母开头，仅小写字母/数字/_/-', trigger: 'blur' },
  {
    validator: (_rule: unknown, value: string) =>
      mode.value === 'create' && roles.value.some((r) => r.name === value)
        ? Promise.reject(new Error('角色名称已存在'))
        : Promise.resolve(),
    trigger: 'blur',
  },
]
const formRules: Record<string, Rule[]> = {
  name: nameRules,
  description: [{ max: 200, message: '描述不超过 200 个字符', trigger: 'blur' }],
}

function openCreate() {
  mode.value = 'create'
  editingName.value = ''
  form.name = ''
  form.description = ''
  form.permissions = []
  modalOpen.value = true
  formRef.value?.clearValidate()
}

function openEdit(r: RoleDef) {
  mode.value = 'edit'
  editingName.value = r.name
  form.name = r.name
  form.description = r.description ?? ''
  form.permissions = r.name === 'admin' && (!r.permissions || r.permissions.length === 0)
    ? [...allPermissionKeys.value]
    : [...(r.permissions ?? [])]
  modalOpen.value = true
  formRef.value?.clearValidate()
}

function selectedInGroup(items: PermissionDef[]): number {
  return items.filter((p) => form.permissions.includes(p.key)).length
}
function groupAll(items: PermissionDef[]): boolean {
  return items.length > 0 && selectedInGroup(items) === items.length
}
function groupSome(items: PermissionDef[]): boolean {
  const n = selectedInGroup(items)
  return n > 0 && n < items.length
}
function toggleGroup(items: PermissionDef[], checked: boolean) {
  if (isAdminRole.value) return
  const keys = items.map((p) => p.key)
  if (checked) {
    form.permissions = Array.from(new Set([...form.permissions, ...keys]))
  } else {
    form.permissions = form.permissions.filter((k) => !keys.includes(k))
  }
}
function onGroupToggle(items: PermissionDef[], e: { target?: { checked?: boolean } }) {
  toggleGroup(items, !!e?.target?.checked)
}

async function onSubmit() {
  try {
    await formRef.value?.validate()
  } catch {
    return
  }
  submitting.value = true
  try {
    const desc = form.description.trim()
    if (mode.value === 'create') {
      await apiPost.createRole({ name: form.name.trim(), description: desc, permissions: form.permissions })
      message.success('角色已创建')
    } else {
      const target = editingName.value
      if (isAdminRole.value) {
        await apiPut.updateRole(target, { description: desc })
      } else {
        await apiPut.updateRole(target, { description: desc, permissions: form.permissions })
      }
      message.success('角色已更新')
    }
    modalOpen.value = false
    await load()
    // 当前账号拥有被修改的角色时，刷新权限以即时更新菜单与页面能力
    const affected = mode.value === 'create'
      ? false
      : (auth.user?.roles ?? []).includes(editingName.value)
    if (affected) {
      try {
        await auth.fetchMe()
      } catch {
        message.warning('角色已保存，但刷新当前用户权限失败，请重新登录')
      }
    }
  } catch (e) {
    message.error(getErrorMessage(e, mode.value === 'create' ? '创建失败' : '更新失败'))
  } finally {
    submitting.value = false
  }
}

async function onDelete(r: RoleDef) {
  try {
    await apiDel.deleteRole(r.name)
    message.success(`角色 ${r.name} 已删除`)
    await load()
  } catch (e) {
    message.error(getErrorMessage(e, '删除失败'))
  }
}
</script>

<template>
  <PageContainer :loading="loading">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title">角色权限</h1>
        <p class="page-sub">按角色配置功能权限，变更后即时影响动态菜单与接口访问控制</p>
      </div>
      <div v-if="canWrite" class="page-actions">
        <a-button type="primary" @click="openCreate">
          <PlusOutlined aria-hidden="true" /> 新建角色
        </a-button>
      </div>
    </div>

    <a-alert v-if="loadError" type="error" show-icon :message="loadError" class="mb-4">
      <template #action>
        <a-button size="small" @click="load">重试</a-button>
      </template>
    </a-alert>

    <div class="table-card">
    <div class="table-toolbar">
      <a-input v-model:value="keyword" allow-clear placeholder="搜索角色名称或描述" class="filter-input" aria-label="搜索角色">
        <template #prefix><SearchOutlined aria-hidden="true" /></template>
      </a-input>
    </div>
    <a-table :data-source="visibleRoles" :pagination="false" :scroll="{ x: 'max-content' }" row-key="name" :locale="{ emptyText: keyword.trim() ? '没有匹配的角色' : '暂无角色' }">
      <a-table-column key="name" title="角色" :width="180">
        <template #default="{ record }">
          <a-tag :color="record.name === 'admin' ? 'red' : 'blue'">{{ record.name }}</a-tag>
        </template>
      </a-table-column>
      <a-table-column key="builtin" title="类型" :width="100">
        <template #default="{ record }">
          <a-tag v-if="record.builtin" color="gold">内置</a-tag>
          <span v-else class="text-muted">自定义</span>
        </template>
      </a-table-column>
      <a-table-column key="description" title="描述" data-index="description">
        <template #default="{ record }">{{ record.description || '—' }}</template>
      </a-table-column>
      <a-table-column key="permissions" title="权限数" :width="100">
        <template #default="{ record }">{{ rolePermCount(record) }}</template>
      </a-table-column>
      <a-table-column v-if="canWrite" key="action" title="操作" :width="180">
        <template #default="{ record }">
          <a-space>
            <a-button size="small" @click="openEdit(record)">编辑</a-button>
            <a-popconfirm
              v-if="!record.builtin"
              :title="`确认删除角色 ${record.name}？`"
              :description="`已分配该角色的用户仍会保留角色名，但将失去对应的功能访问权限。`"
              ok-text="删除"
              cancel-text="取消"
              @confirm="onDelete(record)"
            >
              <a-button size="small" danger>删除</a-button>
            </a-popconfirm>
          </a-space>
        </template>
      </a-table-column>
    </a-table>
    </div>

    <FormModal
      v-model:open="modalOpen"
      :title="modalTitle"
      :confirm-loading="submitting"
      :width="720"
      :ok-text="mode === 'create' ? '创建' : '保存'"
      @ok="onSubmit"
    >
      <a-form ref="formRef" :model="form" :rules="formRules" layout="vertical">
        <a-form-item label="角色名称" name="name">
          <a-input v-model:value="form.name" :disabled="mode === 'edit'" placeholder="如 data_scientist" />
        </a-form-item>
        <a-form-item label="描述" name="description">
          <a-input v-model:value="form.description" placeholder="说明该角色的适用人群与职责" />
        </a-form-item>
        <a-form-item label="功能权限" name="permissions">
          <a-alert
            v-if="isAdminRole"
            type="info"
            show-icon
            message="admin 内置角色始终拥有全部权限，此处不可修改。"
            class="mb-4"
          />
          <a-checkbox-group v-model:value="form.permissions" class="perm-wrap">
            <div v-for="g in groupedPermissions" :key="g.group" class="perm-group">
              <a-checkbox
                class="perm-group-head"
                :checked="groupAll(g.items)"
                :indeterminate="groupSome(g.items)"
                :disabled="isAdminRole || !canWrite"
                @change="onGroupToggle(g.items, $event)"
              >
                <strong>{{ g.group }}</strong>
                <span class="perm-count">{{ selectedInGroup(g.items) }}/{{ g.items.length }}</span>
              </a-checkbox>
              <div class="perm-items">
                <a-checkbox
                  v-for="p in g.items"
                  :key="p.key"
                  :value="p.key"
                  :disabled="isAdminRole || !canWrite"
                  :title="p.description || p.label"
                >
                  <span>{{ p.label }}</span>
                  <code class="perm-key">{{ p.key }}</code>
                </a-checkbox>
              </div>
            </div>
          </a-checkbox-group>
        </a-form-item>
      </a-form>
    </FormModal>
  </PageContainer>
</template>

<style scoped>
.text-muted {
  color: var(--mcp-text-muted);
}
.table-toolbar {
  margin-bottom: var(--space-3);
  max-width: 320px;
}
.perm-wrap {
  display: block;
  width: 100%;
}
.perm-group {
  border: 1px solid var(--mcp-border);
  border-radius: var(--mcp-radius, 8px);
  padding: var(--space-3) var(--space-4);
  margin-bottom: var(--space-3);
  background: var(--mcp-surface, var(--mcp-white));
}
.perm-group:last-child {
  margin-bottom: 0;
}
.perm-group-head {
  font-size: var(--font-size-base);
  margin-bottom: var(--space-2);
}
.perm-count {
  margin-left: var(--space-2);
  font-size: var(--font-size-xs);
  color: var(--mcp-text-muted);
  font-weight: 400;
}
.perm-items {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
  gap: var(--space-2) var(--space-4);
  padding-left: var(--space-6);
}
.perm-key {
  margin-left: var(--space-1-5);
  font-size: var(--font-size-2xs);
  color: var(--mcp-text-muted);
  background: var(--mcp-code-bg, var(--mcp-surface-hover));
  padding: var(--space-px) var(--space-1-25);
  border-radius: 4px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
}
@media (max-width: 576px) {
  .perm-items {
    grid-template-columns: 1fr;
    padding-left: 0;
  }
}
</style>