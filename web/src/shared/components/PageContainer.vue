<script setup lang="ts">
// 页面容器：统一加载态与内容区留白（面包屑已由 MainLayout 全局渲染，避免重复）。
defineProps<{
  loading?: boolean
}>()
</script>

<template>
  <div class="page-container">
    <div class="page-body" :aria-busy="loading ? 'true' : 'false'">
      <a-skeleton v-if="loading" active :paragraph="{ rows: 6 }" />
      <slot v-else />
    </div>
  </div>
</template>

<style scoped>
.page-container {
  display: flex;
  flex-direction: column;
  min-height: 100%;
}
.page-body {
  flex: 1;
  padding: var(--space-4) var(--space-6) var(--space-6);
  min-height: 0;
  width: 100%;
  max-width: 1600px;
  margin: 0 auto;
}

@media (max-width: 1024px) {
  .page-body { padding: var(--space-4) var(--space-5) var(--space-6); }
}
@media (max-width: 768px) {
  .page-body { padding: var(--space-3); }
}
</style>