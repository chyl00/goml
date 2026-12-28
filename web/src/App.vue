<script setup lang="ts">
// 应用根组件：全局注入 Ant Design Vue 主题 token（与 global.css 设计变量同源）与中文语言包。
// 路由已按路径分配合适的 Layout（AuthLayout / MainLayout），此处不重复包裹布局。
import zhCN from 'ant-design-vue/es/locale/zh_CN'

const theme = {
  token: {
    colorPrimary: '#2563eb',
    colorInfo: '#2563eb',
    colorSuccess: '#16a34a',
    colorWarning: '#d97706',
    colorError: '#dc2626',
    colorText: '#1f2937',
    colorTextSecondary: '#475569',
    colorTextTertiary: '#64748b',
    colorTextDescription: '#64748b',
    colorTextPlaceholder: '#64748b',
    colorBorder: '#e5e7eb',
    colorBorderSecondary: '#eef2f7',
    colorBgLayout: '#f5f7fa',
    borderRadius: 6,
    borderRadiusLG: 10,
    fontFamily: "'Inter', -apple-system, BlinkMacSystemFont, 'PingFang SC', 'Microsoft YaHei', 'Segoe UI', sans-serif",
    fontSize: 13,
  },
}
</script>

<template>
  <a-config-provider :theme="theme" :locale="zhCN">
    <router-view />
  </a-config-provider>
</template>