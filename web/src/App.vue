<script setup lang="ts">
// 应用根组件：MainLayout 包裹主应用路由（登录等公开页走 AuthLayout，不套 MainLayout）
import MainLayout from '@/layouts/MainLayout.vue'
</script>

<template>
  <MainLayout>
    <router-view />
  </MainLayout>
</template>
