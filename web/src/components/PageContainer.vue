<script setup lang="ts">
// 页面容器：统一页面内边距 + 面包屑 + 加载骨架（所有业务页包裹一层）
import { ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import Breadcrumb from './Breadcrumb.vue'

defineProps<{
  loading?: boolean
}>()

const route = useRoute()
const showSkeleton = ref(false)

// 路由切换时短暂展示骨架屏（提升感知性能）
watch(() => route.path, () => {
  showSkeleton.value = true
  setTimeout(() => (showSkeleton.value = false), 200)
})
</script>

<template>
  <div class="page-container">
    <Breadcrumb />
    <div class="page-body">
      <a-skeleton v-if="showSkeleton || loading" active :paragraph="{ rows: 6 }" />
      <slot v-else />
    </div>
  </div>
</template>

<style scoped>
.page-container {
  display: flex;
  flex-direction: column;
  height: 100%;
}
.page-body {
  flex: 1;
  overflow-y: auto;
  padding: 16px 24px 24px;
  min-height: 0;
}

@media (max-width: 768px) {
  .page-body {
    padding: 12px;
  }
}
</style>
