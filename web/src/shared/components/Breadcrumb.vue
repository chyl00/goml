<script setup lang="ts">
// 面包屑：首页 / 分组 / 当前页面（语义化 nav + ol，支持键盘与屏幕阅读器）
import { computed } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import { MENU } from '@/shared/auth/permission'

const route = useRoute()
const title = computed(() => route.meta.title || '页面')

const groupLabel = computed(() => {
  const key = route.path.split('/')[1] ?? ''
  for (const item of MENU) {
    if (item.children?.some((child) => child.key === key)) {
      return item.groupLabel ?? item.label
    }
  }
  return ''
})
</script>

<template>
  <nav class="breadcrumb" aria-label="面包屑导航">
    <ol class="crumb-list">
      <li><RouterLink to="/dashboard">首页</RouterLink></li>
      <template v-if="groupLabel && groupLabel !== title">
        <li class="sep" aria-hidden="true">/</li>
        <li class="crumb-group">{{ groupLabel }}</li>
      </template>
      <li class="sep" aria-hidden="true">/</li>
      <li><span class="current" aria-current="page">{{ title }}</span></li>
    </ol>
  </nav>
</template>

<style scoped>
.breadcrumb {
  display: flex;
  align-items: center;
  width: 100%;
  max-width: 1600px;
  margin: 0 auto;
  padding: var(--space-3) var(--space-6) 0;
  min-height: 40px;
  font-size: var(--font-size-base);
  color: var(--mcp-text-muted);
}
.crumb-list {
  list-style: none;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
  margin: 0;
  padding: 0;
  min-width: 0;
}
.crumb-list a {
  color: var(--mcp-text-secondary);
  text-decoration: none;
}
.crumb-list a:hover { color: var(--mcp-primary); text-decoration: underline; }
.sep { color: var(--mcp-text-muted); }
.crumb-group { color: var(--mcp-text-secondary); }
.current { color: var(--mcp-text-strong); font-weight: 500; }

@media (max-width: 1024px) {
  .breadcrumb { padding: var(--space-3) var(--space-5) 0; }
}
@media (max-width: 768px) {
  .breadcrumb { padding: var(--space-2) var(--space-3) 0; font-size: var(--font-size-xs); }
  .crumb-group, .crumb-group + .sep { display: none; }
}
</style>