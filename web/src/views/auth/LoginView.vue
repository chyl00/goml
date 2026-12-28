<script setup lang="ts">
import { getErrorMessage } from '@/shared/utils/error'
import { onMounted, reactive, ref } from 'vue'
import { RouterLink, useRouter, useRoute } from 'vue-router'
import message from '@/shared/utils/message'
import type { FormInstance, Rule } from 'ant-design-vue/es/form'
import { useAuthStore } from '@/stores/auth'
import { MENU, firstAccessiblePath } from '@/shared/auth/permission'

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

onMounted(() => {
  const u = route.query.username
  if (typeof u === 'string' && u) form.username = u
})

// 只允许站内路径回跳，防止开放重定向；无权限时回到首个可访问页面或 403。
function resolveLandingPath(): string {
  const first = firstAccessiblePath(MENU, auth.hasPermission)
  const raw = route.query.redirect
  if (typeof raw === 'string' && raw.startsWith('/') && !raw.startsWith('//') && !raw.startsWith('/login')) {
    return raw
  }
  return first || '/403'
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
    router.push(resolveLandingPath())
  } catch (e) {
    const msg = getErrorMessage(e, '登录失败')
    message.error(msg)
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div class="auth-heading">
    <h2>欢迎回来</h2>
    <p>登录后继续管理算力任务、推理服务与模型版本</p>
  </div>
  <a-form ref="formRef" :model="form" :rules="rules" layout="vertical" @finish="onSubmit">
    <a-form-item label="用户名" name="username">
      <a-input v-model:value="form.username" size="large" placeholder="请输入用户名" autocomplete="username" />
    </a-form-item>
    <a-form-item label="密码" name="password">
      <a-input-password v-model:value="form.password" size="large" placeholder="请输入密码" autocomplete="current-password" />
    </a-form-item>
    <a-form-item>
      <a-button type="primary" size="large" block html-type="submit" :loading="submitting">登 录</a-button>
    </a-form-item>
    <div class="auth-links">
      <RouterLink to="/forgot-password">忘记密码？</RouterLink>
      <RouterLink to="/register">没有账号？立即注册</RouterLink>
    </div>
  </a-form>
</template>