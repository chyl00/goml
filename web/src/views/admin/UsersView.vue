<script setup lang="ts">
// 用户管理（users:view）：分页用户列表 + 新建用户 + 角色分配（写操作需 users:write）
import { computed, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import message from '@/shared/utils/message'
import { getErrorMessage } from '@/shared/utils/error'
import PageContainer from '@/shared/components/PageContainer.vue'
import FormModal from '@/shared/components/FormModal.vue'
import { apiGet, apiPost, apiPut } from '@/shared/api/endpoints'
import type { User } from '@/shared/types'
import type { FormInstance, Rule } from 'ant-design-vue/es/form'
import { useAuthStore } from '@/stores/auth'

const auth = useAuthStore()
const router = useRouter()
const canWrite = computed(() => auth.hasPermission('users:write'))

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
const createForm = reactive({ username: '', password: '', email: '', roles: ['viewer'] as string[] })

const createRules: Record<string, Rule[]> = {
  username: [
    { required: true, message: '请输入用户名', trigger: 'blur' },
    { pattern: /^[a-zA-Z0-9_]{3,32}$/, message: '用户名 3-32 位，仅字母、数字、下划线', trigger: 'blur' },
  ],
  password: [
    { required: true, message: '请输入密码', trigger: 'blur' },
    { min: 8, message: '密码至少 8 位', trigger: 'blur' },
  ],
  email: [
    { type: 'email', message: '邮箱格式不正确', trigger: 'blur' },
  ],
  roles: [
    { required: true, type: 'array', min: 1, message: '至少选择一个角色', trigger: 'change' },
  ],
}

function openCreate() {
  createForm.username = ''
  createForm.password = ''
  createForm.email = ''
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
    await apiPost.createUser({
      username: createForm.username,
      password: createForm.password,
      email: createForm.email || undefined,
      roles: createForm.roles,
    })
    message.success('用户已创建')
    createVisible.value = false
    await load()
  } catch (e) {
    message.error(getErrorMessage(e, '创建失败'))
  } finally {
    createSubmitting.value = false
  }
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
    <div class="toolbar toolbar-spread">
      <div>
        <h2 class="page-title">用户管理</h2>
        <p class="page-sub">平台账号与角色分配</p>
      </div>
      <a-button v-if="canWrite" type="primary" @click="openCreate">新建用户</a-button>
    </div>

    <a-alert v-if="loadError" type="error" show-icon :message="loadError" class="mb-4">
      <template #action>
        <a-button size="small" @click="load">重试</a-button>
      </template>
    </a-alert>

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
      <a-table-column key="roles" title="角色" :width="220">
        <template #default="{ record }">
          <a-tag v-for="r in record.roles" :key="r" color="blue">{{ r }}</a-tag>
        </template>
      </a-table-column>
      <a-table-column key="createdAt" title="注册时间" data-index="createdAt" :width="190" />
      <a-table-column v-if="canWrite" key="action" title="操作" :width="120">
        <template #default="{ record }">
          <a-button size="small" @click="openRoles(record)">分配角色</a-button>
        </template>
      </a-table-column>
    </a-table>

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
          <a-input v-model:value="createForm.username" placeholder="3-32 位，字母/数字/下划线" autocomplete="off" />
        </a-form-item>
        <a-form-item label="密码" name="password">
          <a-input-password v-model:value="createForm.password" placeholder="至少 8 位" autocomplete="new-password" />
        </a-form-item>
        <a-form-item label="邮箱（可选）" name="email">
          <a-input v-model:value="createForm.email" placeholder="用于找回密码" autocomplete="off" />
        </a-form-item>
        <a-form-item label="角色" name="roles">
          <a-checkbox-group v-model:value="createForm.roles">
            <a-checkbox v-for="r in roles" :key="r" :value="r">{{ r }}</a-checkbox>
          </a-checkbox-group>
        </a-form-item>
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