<script setup lang="ts">
import { getErrorMessage } from '@/shared/utils/error'
import { reactive, ref } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import message from '@/shared/utils/message'
import type { FormInstance, Rule } from 'ant-design-vue/es/form'
import { apiPost } from '@/shared/api/endpoints'
import { loginUsernameRules } from '@/shared/utils/validation/user'

const router = useRouter()
const formRef = ref<FormInstance>()
const submitting = ref(false)
const sent = ref(false)
const resetToken = ref('')
const form = reactive({ username: '' })

const rules: Record<string, Rule[]> = {
  username: loginUsernameRules(),
}

async function onSubmit() {
  try {
    await formRef.value?.validate()
  } catch {
    return
  }
  submitting.value = true
  try {
    // dev 模式后端直接回传令牌（展示在页面上便于演示；生产走 SMTP 邮件，不回传令牌）
    const data = await apiPost.forgotPassword(form.username)
    resetToken.value = data.token ?? ''
    sent.value = true
    if (!data.token) {
      message.success('如果该账号已注册并绑定邮箱，重置链接已发送，请查收邮件')
    }
  } catch (e) {
    const msg = getErrorMessage(e, '请求失败')
    message.error(msg)
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div v-if="!sent" class="auth-heading">
    <h2>找回密码</h2>
    <p>输入注册用户名，我们会向注册邮箱发送重置链接</p>
  </div>
  <a-form v-if="!sent" ref="formRef" :model="form" :rules="rules" layout="vertical" @finish="onSubmit">
    <a-form-item label="用户名" name="username">
      <a-input v-model:value="form.username" size="large" placeholder="请输入注册时的用户名" autocomplete="username" />
    </a-form-item>
    <a-form-item>
      <a-button type="primary" size="large" block html-type="submit" :loading="submitting">发送重置链接</a-button>
    </a-form-item>
    <div class="auth-links">
      <RouterLink to="/login">返回登录</RouterLink>
      <RouterLink to="/register">注册新账号</RouterLink>
    </div>
  </a-form>

  <a-result
    v-else
    status="success"
    :title="resetToken ? '重置令牌已生成' : '重置请求已提交'"
    :sub-title="resetToken
      ? '开发模式直接展示令牌，请复制并前往重置密码（生产模式通过邮件发送重置链接）'
      : '如果该用户名已注册并绑定邮箱，重置链接已发送至注册邮箱，请查收邮件并按提示在 30 分钟内完成密码重置。'"
  >
    <template #extra>
      <template v-if="resetToken">
        <a-typography-paragraph copyable :content="resetToken" class="reset-token" />
        <a-button type="primary" @click="router.push({ path: '/reset-password', query: { token: resetToken } })">去重置密码</a-button>
      </template>
      <a-button v-else type="primary" @click="router.push('/login')">返回登录</a-button>
      <div class="auth-links auth-links-center" style="margin-top: var(--space-3)">
        <RouterLink to="/login">返回登录</RouterLink>
      </div>
    </template>
  </a-result>
</template>

<style scoped>
.reset-token {
  word-break: break-all;
  margin-bottom: var(--space-4);
}
</style>