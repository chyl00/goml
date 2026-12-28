<script setup lang="ts">
import { getErrorMessage } from '@/shared/utils/error'
import { reactive, ref } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import message from '@/shared/utils/message'
import type { FormInstance, Rule } from 'ant-design-vue/es/form'
import { apiPost } from '@/shared/api/endpoints'
import {
  GENDER_OPTIONS,
  ageRules,
  confirmPasswordRules,
  emailRules,
  genderRules,
  passwordRules,
  phoneRules,
  usernameRules,
} from '@/shared/utils/validation/user'

const router = useRouter()
const formRef = ref<FormInstance>()
const submitting = ref(false)
const form = reactive({
  username: '',
  password: '',
  confirm: '',
  email: '',
  phone: '',
  age: undefined as number | undefined,
  gender: 'unknown' as string,
})

const rules: Record<string, Rule[]> = {
  username: usernameRules(),
  email: emailRules(),
  phone: phoneRules(),
  age: ageRules(),
  gender: genderRules(),
  password: passwordRules(),
  confirm: confirmPasswordRules(() => form.password),
}

async function onSubmit() {
  try {
    await formRef.value?.validate()
  } catch {
    return
  }
  submitting.value = true
  try {
    await apiPost.register({
      username: form.username.trim(),
      password: form.password,
      email: form.email.trim() || undefined,
      phone: form.phone.trim() || undefined,
      age: form.age ?? undefined,
      gender: form.gender as 'male' | 'female' | 'other' | 'unknown',
    })
    message.success('注册成功，请使用新账号登录')
    router.push({ path: '/login', query: { username: form.username.trim() } })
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
      <a-input v-model:value="form.username" size="large" placeholder="4-20 位，字母/数字/下划线，不能纯数字" autocomplete="username" :maxlength="20" />
    </a-form-item>
    <a-form-item label="邮箱（可选）" name="email">
      <a-input v-model:value="form.email" size="large" placeholder="用于找回密码和通知" autocomplete="email" />
    </a-form-item>
    <a-form-item label="手机号（可选）" name="phone">
      <a-input v-model:value="form.phone" size="large" placeholder="11 位大陆手机号" autocomplete="tel" :maxlength="11" />
    </a-form-item>
    <div class="auth-form-grid">
      <a-form-item label="年龄（可选）" name="age">
        <a-input-number v-model:value="form.age" size="large" :min="0" :max="150" :precision="0" placeholder="0-150" style="width: 100%" />
      </a-form-item>
      <a-form-item label="性别" name="gender">
        <a-select v-model:value="form.gender" size="large" :options="GENDER_OPTIONS" placeholder="请选择性别" />
      </a-form-item>
    </div>
    <a-form-item label="密码" name="password">
      <a-input-password v-model:value="form.password" size="large" placeholder="6-30 位密码" autocomplete="new-password" :maxlength="30" />
    </a-form-item>
    <a-form-item label="确认密码" name="confirm">
      <a-input-password v-model:value="form.confirm" size="large" placeholder="再次输入密码" autocomplete="new-password" :maxlength="30" />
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

<style scoped>
.auth-form-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}
@media (max-width: 520px) {
  .auth-form-grid {
    grid-template-columns: 1fr;
    gap: 0;
  }
}
</style>