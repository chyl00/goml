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
    colorText: '#1e293b',
    colorTextSecondary: '#475569',
    colorTextTertiary: '#64748b',
    colorTextDescription: '#64748b',
    colorTextPlaceholder: '#94a3b8',
    colorBorder: '#e5eaf2',
    colorBorderSecondary: '#edf1f7',
    colorBgLayout: '#f3f5fa',
    colorBgContainer: '#ffffff',
    colorBgElevated: '#ffffff',
    borderRadius: 8,
    borderRadiusLG: 12,
    borderRadiusSM: 6,
    controlHeight: 36,
    controlHeightLG: 42,
    controlHeightSM: 28,
    fontFamily: "'Noto Sans SC', 'HarmonyOS Sans SC', 'MiSans', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei UI', 'Microsoft YaHei', 'Segoe UI', system-ui, sans-serif",
    fontSize: 14,
    lineHeight: 1.6,
    wireframe: false,
  },
}
</script>

<template>
  <a-config-provider :theme="theme" :locale="zhCN">
    <router-view />
  </a-config-provider>
</template>