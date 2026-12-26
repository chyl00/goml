<script setup lang="ts">
import { useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
const router = useRouter()
const auth = useAuthStore()
</script>

<template>
  <div class="error-page">
    <a-result status="403" title="403" sub-title="抱歉，您没有权限访问该页面。">
      <template #extra>
        <a-button v-if="auth.isAuthed()" @click="router.push('/dashboard')">返回仪表盘</a-button>
        <a-button v-else type="primary" @click="router.push('/login')">去登录</a-button>
      </template>
    </a-result>
  </div>
</template>

<style scoped>
.error-page {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  background: var(--mcp-bg);
}
</style>
