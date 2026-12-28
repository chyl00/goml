<script setup lang="ts">
import { getErrorMessage } from '@/shared/utils/error'
import { onMounted, reactive, ref } from 'vue'
import { RouterLink, useRouter, useRoute } from 'vue-router'
import message from '@/shared/utils/message'
import type { FormInstance, Rule } from 'ant-design-vue/es/form'
import { apiPost } from '@/shared/api/endpoints'
import { confirmPasswordRules, passwordRules } from '@/shared/utils/validation/user'

const router = useRouter()
const route = useRoute()
const formRef = ref<FormInstance>()
const submitting = ref(false)
const form = reactive({ token: '', password: '', confirm: '' })

const rules: Record<string, Rule[]> = {
  token: [{ required: true, message: '请输入重置令牌', trigger: 'blur' }],
  password: passwordRules(),
  confirm: confirmPasswordRules(() => form.password),
}

onMounted(() => {
  const t = route.query.token
  if (typeof t === 'string' && t) form.token = t
})

async function onSubmit() {
  try {
    await formRef.value?.validate()
  } catch {
    return
  }
  submitting.value = true
  try {
    await apiPost.resetPassword(form.token, form.password)
    message.success('密码已重置，请使用新密码登录')
    router.push('/login')
  } catch (e) {
    const msg = getErrorMessage(e, '重置失败')
    message.error(msg)
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div class="auth-heading">
    <h2>重置密码</h2>
    <p>设置一个新的登录密码，提交后原登录会话将自动失效</p>
  </div>
  <a-form ref="formRef" :model="form" :rules="rules" layout="vertical" @finish="onSubmit">
    <a-form-item label="重置令牌" name="token">
      <a-input v-model:value="form.token" size="large" placeholder="请输入找回页获得的令牌" autocomplete="one-time-code" />
    </a-form-item>
    <a-form-item label="新密码" name="password">
      <a-input-password v-model:value="form.password" size="large" placeholder="6-30 位新密码" autocomplete="new-password" />
    </a-form-item>
    <a-form-item label="确认新密码" name="confirm">
      <a-input-password v-model:value="form.confirm" size="large" placeholder="再次输入新密码" autocomplete="new-password" />
    </a-form-item>
    <a-form-item>
      <a-button type="primary" size="large" block html-type="submit" :loading="submitting">重置密码</a-button>
    </a-form-item>
    <div class="auth-links">
      <RouterLink to="/forgot-password">重新获取令牌</RouterLink>
      <RouterLink to="/login">返回登录</RouterLink>
    </div>
  </a-form>
</template>