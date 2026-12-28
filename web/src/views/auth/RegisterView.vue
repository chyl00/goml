<script setup lang="ts">
import { getErrorMessage } from '@/shared/utils/error'
import { reactive, ref } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import message from '@/shared/utils/message'
import type { FormInstance, Rule } from 'ant-design-vue/es/form'
import { apiPost } from '@/shared/api/endpoints'

const router = useRouter()
const formRef = ref<FormInstance>()
const submitting = ref(false)
const form = reactive({ username: '', password: '', confirm: '', email: '' })

const rules: Record<string, Rule[]> = {
  username: [
    { required: true, message: '请输入用户名', trigger: 'blur' },
    { min: 3, max: 32, message: '用户名 3-32 位（字母/数字/下划线）', trigger: 'blur' },
    { pattern: /^[a-zA-Z0-9_]+$/, message: '仅允许字母、数字、下划线', trigger: 'blur' },
  ],
  email: [
    { required: false, type: 'email', message: '邮箱格式不正确', trigger: 'blur' },
  ],
  password: [
    { required: true, message: '请输入密码', trigger: 'blur' },
    { min: 8, message: '密码至少 8 位', trigger: 'blur' },
  ],
  confirm: [
    { required: true, message: '请再次输入密码', trigger: 'blur' },
    {
      validator: (_rule: unknown, value: string) =>
        value === form.password ? Promise.resolve() : Promise.reject(new Error('两次输入不一致')),
      trigger: 'blur',
    } as Rule,
  ],
}

async function onSubmit() {
  try {
    await formRef.value?.validate()
  } catch {
    return
  }
  submitting.value = true
  try {
    await apiPost.register(form.username, form.password, form.email || undefined)
    message.success('注册成功，请使用新账号登录')
    router.push({ path: '/login', query: { username: form.username } })
  } catch (e) {
    const msg = getErrorMessage(e, '注册失败')
    message.error(msg)
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div class="auth-heading">
    <h2>创建账号</h2>
    <p>注册后默认获得只读访客权限，可联系管理员调整角色</p>
  </div>
  <a-form ref="formRef" :model="form" :rules="rules" layout="vertical" @finish="onSubmit">
    <a-form-item label="用户名" name="username">
      <a-input v-model:value="form.username" size="large" placeholder="3-32 位，字母/数字/下划线" autocomplete="username" />
    </a-form-item>
    <a-form-item label="邮箱（可选）" name="email">
      <a-input v-model:value="form.email" size="large" placeholder="用于找回密码" autocomplete="email" />
    </a-form-item>
    <a-form-item label="密码" name="password">
      <a-input-password v-model:value="form.password" size="large" placeholder="至少 8 位" autocomplete="new-password" />
    </a-form-item>
    <a-form-item label="确认密码" name="confirm">
      <a-input-password v-model:value="form.confirm" size="large" placeholder="再次输入密码" autocomplete="new-password" />
    </a-form-item>
    <a-form-item>
      <a-button type="primary" size="large" block html-type="submit" :loading="submitting">注 册</a-button>
    </a-form-item>
    <div class="auth-links">
      <RouterLink to="/forgot-password">忘记密码？</RouterLink>
      <RouterLink to="/login">已有账号？返回登录</RouterLink>
    </div>
  </a-form>
</template>