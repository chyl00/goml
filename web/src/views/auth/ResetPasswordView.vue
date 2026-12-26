<script setup lang="ts">
import { reactive, ref, onMounted } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { message } from 'ant-design-vue'
import type { FormInstance, Rule } from 'ant-design-vue/es/form'
import { apiPost } from '@/api/endpoints'
import { ApiError } from '@/api/client'

const router = useRouter()
const route = useRoute()
const formRef = ref<FormInstance>()
const submitting = ref(false)
const form = reactive({ token: '', password: '' })

const rules: Record<string, Rule[]> = {
  token: [{ required: true, message: '请输入重置令牌', trigger: 'blur' }],
  password: [
    { required: true, message: '请输入新密码', trigger: 'blur' },
    { min: 8, message: '密码至少 8 位', trigger: 'blur' },
  ],
}

onMounted(() => {
  const t = route.query.token as string
  if (t) form.token = t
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
    const msg = e instanceof ApiError ? e.message : '重置失败'
    message.error(msg)
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <a-form ref="formRef" :model="form" :rules="rules" layout="vertical" @finish="onSubmit">
    <a-form-item label="重置令牌" name="token">
      <a-input v-model:value="form.token" size="large" placeholder="请输入找回页获得的令牌" />
    </a-form-item>
    <a-form-item label="新密码" name="password">
      <a-input-password v-model:value="form.password" size="large" placeholder="至少 8 位" autocomplete="new-password" />
    </a-form-item>
    <a-form-item>
      <a-button type="primary" size="large" block :loading="submitting" @click="onSubmit">重置密码</a-button>
    </a-form-item>
    <div class="auth-links">
      <a @click="router.push('/login')">返回登录</a>
    </div>
  </a-form>
</template>

<style scoped>
.auth-links {
  text-align: center;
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
