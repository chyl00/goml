<script setup lang="ts">
// 面包屑：首页 / 分组 / 当前页面（语义化 nav + ol，支持键盘与屏幕阅读器）
// 渲染在顶栏左侧；移动端仅保留当前页标题，避免挤压顶栏操作区。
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
      <li class="crumb-home"><RouterLink to="/dashboard">首页</RouterLink></li>
      <template v-if="groupLabel && groupLabel !== title">
        <li class="sep sep-home" aria-hidden="true">/</li>
        <li class="crumb-group">{{ groupLabel }}</li>
        <li class="sep sep-group" aria-hidden="true">/</li>
      </template>
      <template v-else>
        <li class="sep sep-home" aria-hidden="true">/</li>
      </template>
      <li class="crumb-current"><span class="current" aria-current="page">{{ title }}</span></li>
    </ol>
  </nav>
</template>

<style scoped>
.breadcrumb {
  display: flex;
  align-items: center;
  min-width: 0;
  color: var(--mcp-text-muted);
}
.crumb-list {
  list-style: none;
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 8px;
  margin: 0;
  padding: 0;
  min-width: 0;
  font-size: 13px;
  line-height: 1.5;
}
.crumb-list li { flex-shrink: 0; }
.crumb-list a {
  color: var(--mcp-text-muted);
  text-decoration: none;
  transition: color 0.15s ease;
}
.crumb-list a:hover { color: var(--mcp-primary); }
.sep { color: #cbd5e1; font-size: 12px; }
.crumb-group { color: var(--mcp-text-secondary); }
.crumb-current { min-width: 0; flex-shrink: 1; }
.current {
  display: block;
  color: var(--mcp-text-strong);
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 320px;
}

@media (max-width: 768px) {
  .crumb-list { font-size: 14px; gap: 6px; }
  .crumb-home,
  .crumb-group,
  .sep { display: none; }
  .current { font-weight: 600; max-width: 42vw; }
}
</style>