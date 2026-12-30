<script setup lang="ts">
// 用户管理（users:view）：分页用户列表 + 新建用户 + 角色分配 + 软删除（写操作需 users:write）
import { computed, onMounted, reactive, ref } from 'vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import { useRouter } from 'vue-router'
import message from '@/shared/utils/message'
import { getErrorMessage } from '@/shared/utils/error'
import { formatDateTime } from '@/shared/utils/format'
import PageContainer from '@/shared/components/PageContainer.vue'
import FormModal from '@/shared/components/FormModal.vue'
import { apiDel, apiGet, apiPost, apiPut } from '@/shared/api/endpoints'
import { useConfirm } from '@/shared/composables/useCrud'
import type { CreateUserReq, UpdateUserReq, User } from '@/shared/types'
import type { FormInstance, Rule } from 'ant-design-vue/es/form'
import { useAuthStore } from '@/stores/auth'
import {
  GENDER_OPTIONS,
  USER_STATUS_OPTIONS,
  ageRules,
  emailRules,
  genderLabel,
  genderRules,
  passwordRules,
  phoneRules,
  userStatusLabel,
  userStatusRules,
  usernameRules,
} from '@/shared/utils/validation/user'

const auth = useAuthStore()
const router = useRouter()
const canWrite = computed(() => auth.hasPermission('users:write'))
const confirm = useConfirm()

const users = ref<User[]>([])
const loading = ref(false)
const loadError = ref<string | null>(null)
const roles = ref<string[]>([])
const page = ref(1)
const pageSize = ref(10)
const total = ref(0)

const pagination = computed(() => ({
  current: page.value,
  pageSize: pageSize.value,
  total: total.value,
  showSizeChanger: true,
  pageSizeOptions: ['10', '20', '50'],
  showTotal: (t: number) => `共 ${t} 条`,
}))

async function load() {
  loading.value = true
  loadError.value = null
  try {
    const [u, r] = await Promise.all([
      apiGet.users(pageSize.value, (page.value - 1) * pageSize.value),
      apiGet.roles(),
    ])
    users.value = (u.items ?? []) as User[]
    total.value = u.total ?? users.value.length
    roles.value = r.map((x) => x.name)
  } catch (e) {
    loadError.value = getErrorMessage(e, '加载用户列表失败')
  } finally {
    loading.value = false
  }
}

onMounted(load)

function onTableChange(p: { current?: number; pageSize?: number }) {
  const nextSize = p.pageSize ?? pageSize.value
  if (nextSize !== pageSize.value) {
    pageSize.value = nextSize
    page.value = 1
  } else {
    page.value = p.current ?? 1
  }
  load()
}

// ---- 新建用户 ----
const createVisible = ref(false)
const createSubmitting = ref(false)
const createFormRef = ref<FormInstance>()
const createForm = reactive({
  username: '',
  password: '',
  email: '',
  phone: '',
  age: undefined as number | undefined,
  gender: 'unknown',
  status: 'active',
  roles: ['viewer'] as string[],
})

const createRules: Record<string, Rule[]> = {
  username: usernameRules(),
  password: passwordRules(),
  email: emailRules(),
  phone: phoneRules(),
  age: ageRules(),
  gender: genderRules(),
  status: userStatusRules(),
  roles: [
    { required: true, type: 'array', min: 1, message: '至少选择一个角色', trigger: 'change' },
  ],
}

function openCreate() {
  createForm.username = ''
  createForm.password = ''
  createForm.email = ''
  createForm.phone = ''
  createForm.age = undefined
  createForm.gender = 'unknown'
  createForm.status = 'active'
  createForm.roles = roles.value.includes('viewer') ? ['viewer'] : (roles.value[0] ? [roles.value[0]] : [])
  createVisible.value = true
  createFormRef.value?.clearValidate()
}

async function onCreate() {
  try {
    await createFormRef.value?.validate()
  } catch {
    return
  }
  createSubmitting.value = true
  try {
    const payload: CreateUserReq = {
      username: createForm.username.trim(),
      password: createForm.password,
      email: createForm.email.trim() || undefined,
      phone: createForm.phone.trim() || undefined,
      age: createForm.age ?? undefined,
      gender: createForm.gender as CreateUserReq['gender'],
      status: createForm.status as CreateUserReq['status'],
      roles: createForm.roles,
    }
    await apiPost.createUser(payload)
    message.success('用户已创建')
    createVisible.value = false
    await load()
  } catch (e) {
    message.error(getErrorMessage(e, '创建失败'))
  } finally {
    createSubmitting.value = false
  }
}

// ---- 编辑资料 / 状态 ----
const editVisible = ref(false)
const editSubmitting = ref(false)
const editTarget = ref<User | null>(null)
const editFormRef = ref<FormInstance>()
const editForm = reactive({
  email: '',
  phone: '',
  age: undefined as number | undefined,
  gender: 'unknown',
  status: 'active',
})
const editRules: Record<string, Rule[]> = {
  email: emailRules(),
  phone: phoneRules(),
  age: ageRules(),
  gender: genderRules(),
  status: userStatusRules(),
}

function openEdit(u: User) {
  editTarget.value = u
  editForm.email = u.email ?? ''
  editForm.phone = u.phone ?? ''
  editForm.age = u.age ?? undefined
  editForm.gender = u.gender ?? 'unknown'
  editForm.status = u.status ?? 'active'
  editVisible.value = true
  editFormRef.value?.clearValidate()
}

function onEditModalOpen(v: boolean) {
  if (!v) editTarget.value = null
}

async function onSaveEdit() {
  if (!editTarget.value) return
  try {
    await editFormRef.value?.validate()
  } catch {
    return
  }
  editSubmitting.value = true
  try {
    const payload: UpdateUserReq = {
      email: editForm.email.trim(),
      phone: editForm.phone.trim(),
      age: editForm.age ?? undefined,
      gender: editForm.gender as UpdateUserReq['gender'],
      status: editForm.status as UpdateUserReq['status'],
    }
    await apiPut.updateUser(editTarget.value.id, payload)
    message.success('用户资料已更新')
    editVisible.value = false
    editTarget.value = null
    await load()
  } catch (e) {
    message.error(getErrorMessage(e, '更新失败'))
  } finally {
    editSubmitting.value = false
  }
}

// ---- 软删除 ----
async function remove(u: User) {
  await confirm(
    '删除用户',
    `确定删除用户「${u.username}」吗？删除后该账号将无法登录并从用户列表中隐藏；用户名、邮箱和手机号仍保留占位，审计与历史归属记录会保留。`,
    async () => {
      try {
        await apiDel.deleteUser(u.id)
        if (users.value.length === 1 && page.value > 1) page.value -= 1
        await load()
      } catch (e) {
        message.error(getErrorMessage(e, '删除失败'))
        throw e
      }
    },
    { okText: '删除', successMessage: `用户 ${u.username} 已删除` },
  )
}

// ---- 角色分配 ----
const roleTarget = ref<User | null>(null)
const roleSubmitting = ref(false)
const roleFormRef = ref<FormInstance>()
const roleForm = reactive({ roles: [] as string[] })
const roleRules: Record<string, Rule[]> = {
  roles: [{ required: true, type: 'array', min: 1, message: '至少选择一个角色', trigger: 'change' }],
}

function openRoles(u: User) {
  roleTarget.value = u
  roleForm.roles = [...(u.roles ?? [])]
  roleFormRef.value?.clearValidate()
}

function onRoleModalOpen(v: boolean) {
  if (!v) roleTarget.value = null
}

const roleModalTitle = computed(() => `分配角色：${roleTarget.value?.username ?? ''}`)

async function onSaveRoles() {
  if (!roleTarget.value) return
  try {
    await roleFormRef.value?.validate()
  } catch {
    return
  }
  const u = roleTarget.value
  const changed = roleForm.roles.length !== u.roles.length || roleForm.roles.some((r) => !u.roles.includes(r))
  roleSubmitting.value = true
  try {
    await apiPut.updateUserRoles(u.id, roleForm.roles)
    message.success('角色已更新')
    roleTarget.value = null
    // 修改当前登录账号的角色会使 token 失效，需强制重新登录
    if (changed && u.username === auth.user?.username) {
      message.info('当前账号角色已变更，请重新登录')
      await auth.logout()
      router.replace('/login')
      return
    }
    await load()
  } catch (e) {
    message.error(getErrorMessage(e, '更新失败'))
  } finally {
    roleSubmitting.value = false
  }
}
</script>

<template>
  <PageContainer :loading="loading">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title">用户管理</h1>
        <p class="page-sub">平台账号、角色分配与访问权限管理</p>
      </div>
      <div v-if="canWrite" class="page-actions">
        <a-button type="primary" @click="openCreate">
          <PlusOutlined aria-hidden="true" /> 新建用户
        </a-button>
      </div>
    </div>

    <a-alert v-if="loadError" type="error" show-icon :message="loadError" class="mb-4">
      <template #action>
        <a-button size="small" @click="load">重试</a-button>
      </template>
    </a-alert>

    <div class="table-card">
    <a-table
      :data-source="users"
      :pagination="pagination"
      :scroll="{ x: 'max-content' }"
      row-key="id"
      @change="onTableChange"
    >
      <a-table-column key="id" title="ID" data-index="id" :width="70" />
      <a-table-column key="username" title="用户名" data-index="username" />
      <a-table-column key="email" title="邮箱" data-index="email">
        <template #default="{ record }">{{ record.email || '—' }}</template>
      </a-table-column>
      <a-table-column key="phone" title="手机号" data-index="phone">
        <template #default="{ record }">{{ record.phone || '—' }}</template>
      </a-table-column>
      <a-table-column key="age" title="年龄" data-index="age" :width="80">
        <template #default="{ record }">{{ record.age ?? '—' }}</template>
      </a-table-column>
      <a-table-column key="gender" title="性别" data-index="gender" :width="80">
        <template #default="{ record }">{{ genderLabel(record.gender) }}</template>
      </a-table-column>
      <a-table-column key="status" title="状态" data-index="status" :width="90">
        <template #default="{ record }">
          <a-tag :color="record.status === 'disabled' ? 'red' : 'green'">{{ userStatusLabel(record.status) }}</a-tag>
        </template>
      </a-table-column>
      <a-table-column key="roles" title="角色" :width="220">
        <template #default="{ record }">
          <div class="role-tags">
            <a-tag v-for="r in record.roles" :key="r" color="blue">{{ r }}</a-tag>
          </div>
        </template>
      </a-table-column>
      <a-table-column key="createdAt" title="注册时间" data-index="createdAt" :width="180">
        <template #default="{ record }">
          <span :title="record.createdAt">{{ formatDateTime(record.createdAt) }}</span>
        </template>
      </a-table-column>
      <a-table-column v-if="canWrite" key="action" title="操作" :width="260">
        <template #default="{ record }">
          <a-space>
            <a-button size="small" @click="openEdit(record)">编辑</a-button>
            <a-button size="small" @click="openRoles(record)">分配角色</a-button>
            <a-tooltip v-if="record.username === auth.user?.username" title="不能删除当前登录账号">
              <span><a-button size="small" danger disabled>删除</a-button></span>
            </a-tooltip>
            <a-button v-else size="small" danger @click="remove(record)">删除</a-button>
          </a-space>
        </template>
      </a-table-column>
    </a-table>
    </div>

    <!-- 新建用户 -->
    <FormModal
      v-model:open="createVisible"
      title="新建用户"
      :confirm-loading="createSubmitting"
      ok-text="创建"
      @ok="onCreate"
    >
      <a-form ref="createFormRef" :model="createForm" :rules="createRules" layout="vertical">
        <a-form-item label="用户名" name="username">
          <a-input v-model:value="createForm.username" placeholder="4-20 位，字母/数字/下划线，不能纯数字" autocomplete="off" :maxlength="20" />
        </a-form-item>
        <a-form-item label="密码" name="password">
          <a-input-password v-model:value="createForm.password" placeholder="6-30 位密码" autocomplete="new-password" :maxlength="30" />
        </a-form-item>
        <a-form-item label="邮箱（可选）" name="email">
          <a-input v-model:value="createForm.email" placeholder="用于找回密码" autocomplete="off" />
        </a-form-item>
        <a-form-item label="手机号（可选）" name="phone">
          <a-input v-model:value="createForm.phone" placeholder="11 位大陆手机号" autocomplete="off" :maxlength="11" />
        </a-form-item>
        <div class="user-form-grid">
          <a-form-item label="年龄（可选）" name="age">
            <a-input-number v-model:value="createForm.age" :min="0" :max="150" :precision="0" placeholder="0-150" style="width: 100%" />
          </a-form-item>
          <a-form-item label="性别" name="gender">
            <a-select v-model:value="createForm.gender" :options="GENDER_OPTIONS" />
          </a-form-item>
          <a-form-item label="状态" name="status">
            <a-select v-model:value="createForm.status" :options="USER_STATUS_OPTIONS" />
          </a-form-item>
        </div>
        <a-form-item label="角色" name="roles">
          <a-checkbox-group v-model:value="createForm.roles">
            <a-checkbox v-for="r in roles" :key="r" :value="r">{{ r }}</a-checkbox>
          </a-checkbox-group>
        </a-form-item>
      </a-form>
    </FormModal>

    <!-- 编辑用户资料/状态 -->
    <FormModal
      v-model:open="editVisible"
      :title="`编辑用户：${editTarget?.username ?? ''}`"
      :confirm-loading="editSubmitting"
      ok-text="保存"
      @update:open="onEditModalOpen"
      @ok="onSaveEdit"
    >
      <a-form ref="editFormRef" :model="editForm" :rules="editRules" layout="vertical">
        <a-form-item label="邮箱（可选）" name="email">
          <a-input v-model:value="editForm.email" placeholder="留空表示清空邮箱" autocomplete="off" />
        </a-form-item>
        <a-form-item label="手机号（可选）" name="phone">
          <a-input v-model:value="editForm.phone" placeholder="留空表示清空手机号" autocomplete="off" :maxlength="11" />
        </a-form-item>
        <div class="user-form-grid">
          <a-form-item label="年龄（可选）" name="age">
            <a-input-number v-model:value="editForm.age" :min="0" :max="150" :precision="0" placeholder="0-150" style="width: 100%" />
          </a-form-item>
          <a-form-item label="性别" name="gender">
            <a-select v-model:value="editForm.gender" :options="GENDER_OPTIONS" />
          </a-form-item>
          <a-form-item label="状态" name="status">
            <a-select v-model:value="editForm.status" :options="USER_STATUS_OPTIONS" />
          </a-form-item>
        </div>
      </a-form>
    </FormModal>

    <!-- 分配角色 -->
    <FormModal
      :open="!!roleTarget"
      :title="roleModalTitle"
      :confirm-loading="roleSubmitting"
      ok-text="保存"
      @update:open="onRoleModalOpen"
      @ok="onSaveRoles"
    >
      <a-form v-if="roleTarget" ref="roleFormRef" :model="roleForm" :rules="roleRules" layout="vertical">
        <a-alert
          v-if="roleTarget.username === auth.user?.username"
          type="warning"
          show-icon
          message="修改当前登录账号的角色后，登录会话将失效，需要重新登录。"
          class="mb-4"
        />
        <a-form-item label="角色" name="roles">
          <a-checkbox-group v-model:value="roleForm.roles">
            <a-checkbox v-for="r in roles" :key="r" :value="r">{{ r }}</a-checkbox>
          </a-checkbox-group>
        </a-form-item>
      </a-form>
    </FormModal>
  </PageContainer>
</template>

<style scoped>
.role-tags { display: flex; flex-wrap: wrap; gap: 6px; }
.user-form-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
}
@media (max-width: 560px) {
  .user-form-grid { grid-template-columns: 1fr; gap: 0; }
}
</style>