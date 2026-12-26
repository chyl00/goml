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
const sent = ref(false)
const form = reactive({ username: '' })

const rules: Record<string, Rule[]> = {
  username: [{ required: true, message: '请输入用户名', trigger: 'blur' }],
}

async function onSubmit() {
  try {
    await formRef.value?.validate()
  } catch {
    return
  }
  submitting.value = true
  try {
    // dev 模式后端直接回传令牌（展示在页面上便于演示；生产走邮件）
    const data = await apiPost.forgotPassword(form.username)
    if (data.token) {
      sent.value = true
      resetToken.value = data.token
    } else {
      message.success('重置令牌已发送至注册邮箱（若用户存在）')
      router.push('/reset-password')
    }
  } catch (e) {
    const msg = e instanceof ApiError ? e.message : '请求失败'
    message.error(msg)
  } finally {
    submitting.value = false
  }
}

// dev 模式回传的令牌（输入到重置页）
const resetToken = ref('')
</script>

<template>
  <a-form v-if="!sent" ref="formRef" :model="form" :rules="rules" layout="vertical" @finish="onSubmit">
    <a-form-item label="用户名" name="username">
      <a-input v-model:value="form.username" size="large" placeholder="请输入注册时的用户名" />
    </a-form-item>
    <a-form-item>
      <a-button type="primary" size="large" block :loading="submitting" @click="onSubmit">发送重置令牌</a-button>
    </a-form-item>
    <div class="auth-links">
      <a @click="router.push('/login')">返回登录</a>
      <a @click="router.push('/register')">注册新账号</a>
    </div>
  </a-form>

  <a-result v-else status="success" title="重置令牌已生成" sub-title="dev 模式直接展示令牌，请复制并在重置页输入（生产模式走邮件）">
    <template #extra>
      <a-typography-paragraph copyable :content="resetToken" />
      <a-button type="primary" @click="router.push({ path: '/reset-password', query: { token: resetToken } })">去重置密码</a-button>
    </template>
  </a-result>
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
