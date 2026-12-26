<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { message } from 'ant-design-vue'
import type { FormInstance, Rule } from 'ant-design-vue/es/form'
import { apiPost } from '@/api/endpoints'
import { ApiError } from '@/api/client'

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
  password: [
    { required: true, message: '请输入密码', trigger: 'blur' },
    { min: 8, message: '密码至少 8 位', trigger: 'blur' },
  ],
  confirm: [
    { required: true, message: '请再次输入密码', trigger: 'blur' },
    {
      validator: (_rule: any, value: string) =>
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
    message.success('注册成功，请登录')
    router.push('/login')
  } catch (e) {
    const msg = e instanceof ApiError ? e.message : '注册失败'
    message.error(msg)
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <a-form ref="formRef" :model="form" :rules="rules" layout="vertical" @finish="onSubmit">
    <a-form-item label="用户名" name="username">
      <a-input v-model:value="form.username" size="large" placeholder="3-32 位，字母/数字/下划线" autocomplete="username" />
    </a-form-item>
    <a-form-item label="邮箱（可选）" name="email">
      <a-input v-model:value="form.email" size="large" placeholder="用于找回密码" />
    </a-form-item>
    <a-form-item label="密码" name="password">
      <a-input-password v-model:value="form.password" size="large" placeholder="至少 8 位" autocomplete="new-password" />
    </a-form-item>
    <a-form-item label="确认密码" name="confirm">
      <a-input-password v-model:value="form.confirm" size="large" placeholder="再次输入密码" autocomplete="new-password" />
    </a-form-item>
    <a-form-item>
      <a-button type="primary" size="large" block :loading="submitting" @click="onSubmit">注 册</a-button>
    </a-form-item>
    <div class="auth-links">
      <a @click="router.push('/forgot-password')">忘记密码？</a>
      <a @click="router.push('/login')">已有账号？返回登录</a>
    </div>
  </a-form>
</template>

<style scoped>
.auth-links {
  display: flex;
  justify-content: space-between;
  font-size: 13px;
}
a {
  color: var(--mcp-primary);
  cursor: pointer;
}
a:hover {
  text-decoration: underline;
}
</style>
