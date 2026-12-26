<script setup lang="ts">
// 面包屑：首页 / 分组 / 当前页面
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { MENU } from '@/utils/permission'

const route = useRoute()
const router = useRouter()

const title = computed(() => route.meta.title || '页面')

const groupLabel = computed(() => {
  const flat = MENU.flatMap((m) => (m.children ? m.children : [m]))
  const item = flat.find((f) => f.key === route.path.slice(1))
  return item?.groupLabel
})
</script>

<template>
  <div class="breadcrumb">
    <a @click="router.push('/dashboard')">首页</a>
    <template v-if="groupLabel && groupLabel !== title">
      <span class="sep">/</span>
      <span>{{ groupLabel }}</span>
      <span class="sep">/</span>
      <span class="current">{{ title }}</span>
    </template>
    <span v-else class="current">{{ title }}</span>
  </div>
</template>

<style scoped>
.breadcrumb {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-size: 13px;
  color: var(--mcp-text-muted);
  padding: var(--space-3) var(--space-6) 0;
  min-height: 40px;
}
.breadcrumb a {
  color: var(--mcp-text-secondary);
  cursor: pointer;
}
.breadcrumb a:hover {
  color: var(--mcp-primary);
}
.sep {
  color: var(--mcp-text-faint);
}
.current {
  color: var(--mcp-sidebar-hover);
  font-weight: 500;
}

@media (max-width: 768px) {
  .breadcrumb {
    padding: var(--space-2) var(--space-3) 0;
  }
}
</style>
