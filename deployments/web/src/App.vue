<script setup lang="ts">
import { onMounted } from 'vue'
import { useRouter } from 'vue-router'
import MainLayout from '@/layouts/MainLayout.vue'
import { useAuthStore } from '@/stores/auth'

const auth = useAuthStore()
const router = useRouter()

// dev 模式（auth.secret 为空）下后端直接签发 token；真实模式未登录跳登录页
onMounted(() => {
  if (!auth.isAuthed()) router.push('/dashboard')
})
</script>

<template>
  <MainLayout>
    <router-view />
  </MainLayout>
</template>
