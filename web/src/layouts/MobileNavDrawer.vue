<script setup lang="ts">
// 移动端抽屉导航：由 MainLayout 异步按需加载，首次打开时才加载 ant-design-vue Drawer。
import AppNav from './AppNav.vue'

defineProps<{ open: boolean; width?: number }>()
const emit = defineEmits<{ (e: 'update:open', value: boolean): void }>()

function onUpdate(value: boolean) {
  emit('update:open', value)
}
</script>

<template>
  <a-drawer
    :open="open"
    placement="left"
    :width="width ?? 272"
    :closable="false"
    :header="false"
    :body-style="{ padding: 0, background: 'var(--mcp-sidebar)' }"
    root-class-name="app-nav-drawer"
    @update:open="onUpdate"
  >
    <AppNav :collapsed="false" show-close @navigate="emit('update:open', false)" @close="emit('update:open', false)" />
  </a-drawer>
</template>