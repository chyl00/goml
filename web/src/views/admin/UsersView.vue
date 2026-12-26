<script setup lang="ts">
// 用户管理（admin 专属）：用户列表 + 新建用户 + 角色分配
import { ref, onMounted } from 'vue'
import { message } from 'ant-design-vue'
import PageContainer from '@/components/PageContainer.vue'
import { apiGet, apiPost, apiPut } from '@/api/endpoints'
import { ApiError } from '@/api/client'
import type { User } from '@/types'

const users = ref<User[]>([])
const loading = ref(false)
const roles = ref<string[]>([])

async function load() {
  loading.value = true
  try {
    const [u, r] = await Promise.all([apiGet.users(50, 0), apiGet.roles()])
    users.value = u.items as User[]
    roles.value = r.map((x) => x.name)
  } catch (e) {
    message.error(e instanceof ApiError ? e.message : '加载失败')
  } finally {
    loading.value = false
  }
}

onMounted(load)

// ---- 新建用户 ----
const createVisible = ref(false)
const createForm = ref({ username: '', password: '', email: '', roles: ['viewer'] as string[] })
const createSubmitting = ref(false)

async function onCreate() {
  if (!createForm.value.username || createForm.value.password.length < 8) {
    message.warning('用户名必填，密码至少 8 位')
    return
  }
  createSubmitting.value = true
  try {
    await apiPost.createUser({
      username: createForm.value.username,
      password: createForm.value.password,
      email: createForm.value.email || undefined,
      roles: createForm.value.roles,
    })
    message.success('用户已创建')
    createVisible.value = false
    createForm.value = { username: '', password: '', email: '', roles: ['viewer'] }
    load()
  } catch (e) {
    message.error(e instanceof ApiError ? e.message : '创建失败')
  } finally {
    createSubmitting.value = false
  }
}

// ---- 角色分配 ----
const roleTarget = ref<User | null>(null)
const roleForm = ref<string[]>([])

function openRoles(u: User) {
  roleTarget.value = u
  roleForm.value = [...u.roles]
}

async function onSaveRoles() {
  if (!roleTarget.value) return
  try {
    await apiPut.updateUserRoles(roleTarget.value.id, roleForm.value)
    message.success('角色已更新')
    roleTarget.value = null
    load()
  } catch (e) {
    message.error(e instanceof ApiError ? e.message : '更新失败')
  }
}

const roleModalTitle = () => `分配角色：${roleTarget.value?.username ?? ''}`
</script>

<template>
  <PageContainer :loading="loading">
    <div class="toolbar">
      <div>
        <h2 class="page-title">用户管理</h2>
        <p class="page-sub">平台账号与角色分配（仅管理员可见）</p>
      </div>
      <a-button type="primary" @click="createVisible = true">新建用户</a-button>
    </div>

    <a-table :data-source="users" :pagination="false" row-key="id">
      <a-table-column key="id" title="ID" data-index="id" :width="60" />
      <a-table-column key="username" title="用户名" data-index="username" />
      <a-table-column key="email" title="邮箱" data-index="email" />
      <a-table-column key="roles" title="角色" :width="220">
        <template #default="{ record }">
          <a-tag v-for="r in record.roles" :key="r" color="blue">{{ r }}</a-tag>
        </template>
      </a-table-column>
      <a-table-column key="createdAt" title="注册时间" data-index="createdAt" :width="180" />
      <a-table-column key="action" title="操作" :width="120">
        <template #default="{ record }">
          <a-button size="small" @click="openRoles(record)">分配角色</a-button>
        </template>
      </a-table-column>
    </a-table>

    <!-- 新建用户 -->
    <a-modal v-model:open="createVisible" title="新建用户" :confirm-loading="createSubmitting" @ok="onCreate">
      <a-form layout="vertical">
        <a-form-item label="用户名" required>
          <a-input v-model:value="createForm.username" placeholder="3-32 位，字母/数字/下划线" />
        </a-form-item>
        <a-form-item label="密码" required>
          <a-input-password v-model:value="createForm.password" placeholder="至少 8 位" />
        </a-form-item>
        <a-form-item label="邮箱（可选）">
          <a-input v-model:value="createForm.email" placeholder="用于找回密码" />
        </a-form-item>
        <a-form-item label="角色">
          <a-checkbox-group v-model:value="createForm.roles">
            <a-checkbox v-for="r in roles" :key="r" :value="r">{{ r }}</a-checkbox>
          </a-checkbox-group>
        </a-form-item>
      </a-form>
    </a-modal>

    <!-- 分配角色 -->
    <a-modal :open="!!roleTarget" :title="roleModalTitle()" @ok="onSaveRoles" @cancel="roleTarget = null">
      <a-checkbox-group v-if="roleTarget" v-model:value="roleForm">
        <a-checkbox v-for="r in roles" :key="r" :value="r">{{ r }}</a-checkbox>
      </a-checkbox-group>
    </a-modal>
  </PageContainer>
</template>

<style scoped>
.toolbar {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  margin-bottom: var(--space-4);
}
.page-title {
  font-size: 18px;
  font-weight: 600;
  margin: 0;
}
.page-sub {
  font-size: 13px;
  color: var(--mcp-text-muted);
  margin: var(--space-1) 0 0;
}

@media (max-width: 768px) {
  .toolbar {
    flex-direction: column;
    gap: var(--space-3);
  }
}
</style>
