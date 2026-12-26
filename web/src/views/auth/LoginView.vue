<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { message } from 'ant-design-vue'
import type { FormInstance, Rule } from 'ant-design-vue/es/form'
import { useAuthStore } from '@/stores/auth'
import { ApiError } from '@/api/client'

const auth = useAuthStore()
const router = useRouter()
const route = useRoute()

const formRef = ref<FormInstance>()
const submitting = ref(false)
const form = reactive({ username: '', password: '' })

// 表单校验规则
const rules: Record<string, Rule[]> = {
  username: [
    { required: true, message: '请输入用户名', trigger: 'blur' },
    { min: 3, max: 32, message: '用户名 3-32 位', trigger: 'blur' },
  ],
  password: [
    { required: true, message: '请输入密码', trigger: 'blur' },
    { min: 8, message: '密码至少 8 位', trigger: 'blur' },
  ],
}

async function onSubmit() {
  try {
    await formRef.value?.validate()
  } catch {
    return // 校验未通过
  }
  submitting.value = true
  try {
    await auth.login(form.username, form.password)
    message.success(`欢迎回来，${auth.user?.username}`)
    const redirect = (route.query.redirect as string) || '/dashboard'
    router.push(redirect)
  } catch (e) {
    const msg = e instanceof ApiError ? e.message : '登录失败'
    message.error(msg)
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <a-form ref="formRef" :model="form" :rules="rules" layout="vertical" @finish="onSubmit">
    <a-form-item label="用户名" name="username">
      <a-input v-model:value="form.username" size="large" placeholder="请输入用户名" autocomplete="username" />
    </a-form-item>
    <a-form-item label="密码" name="password">
      <a-input-password v-model:value="form.password" size="large" placeholder="请输入密码" autocomplete="current-password" @press-enter="onSubmit" />
    </a-form-item>
    <a-form-item>
      <a-button type="primary" size="large" block :loading="submitting" @click="onSubmit">登 录</a-button>
    </a-form-item>
    <div class="auth-links">
      <a @click="router.push('/forgot-password')">忘记密码？</a>
      <a @click="router.push('/register')">没有账号？立即注册</a>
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
