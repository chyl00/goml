<script setup lang="ts">
// 应用根组件：路由已按路径分配合适的 Layout（AuthLayout / MainLayout），
// 此处不包裹 MainLayout，避免双层嵌套导致侧边栏/顶栏渲染两次。
</script>

<template>
  <router-view />
</template>
