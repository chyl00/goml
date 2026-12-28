<script lang="ts">
export default {
  inheritAttrs: false,
}
</script>

<script setup lang="ts">
// 通用列表页骨架：统一页面容器 + 工具栏插槽 + 错误重试条 + 空态引导 + 响应式 a-table。
// 四态：loading（延迟 100ms 触发防闪烁）、error（错误条 + 重试）、empty（引导文案 + 操作）、success（表格）。
import { onUnmounted, ref, watch } from 'vue'
import type { TablePaginationConfig, TableProps } from 'ant-design-vue'

const props = withDefaults(defineProps<{
  dataSource: object[]
  loading?: boolean
  rowKey?: string
  pagination?: false | TablePaginationConfig
  error?: string
  scroll?: TableProps['scroll']
  emptyText?: string
  emptyHint?: string
  emptyActionText?: string
  loadingDelayMs?: number
}>(), {
  rowKey: 'id',
  pagination: undefined,
  error: '',
  scroll: () => ({ x: 'max-content' }),
  emptyText: '暂无数据',
  emptyHint: '',
  emptyActionText: '',
  loadingDelayMs: 100,
})

const emit = defineEmits<{
  (e: 'retry'): void
  (e: 'empty-action'): void
}>()

// 加载态延迟触发：快请求不闪烁 Spin，超过阈值（默认 100ms，不超过 100ms）立即展示。
const showLoading = ref(false)
let loadingTimer: ReturnType<typeof setTimeout> | null = null

function clearLoadingTimer() {
  if (loadingTimer) {
    clearTimeout(loadingTimer)
    loadingTimer = null
  }
}

watch(
  () => props.loading,
  (value) => {
    clearLoadingTimer()
    if (!value) {
      showLoading.value = false
      return
    }
    const delay = Math.max(0, Math.min(props.loadingDelayMs, 100))
    if (delay === 0) {
      showLoading.value = true
      return
    }
    loadingTimer = setTimeout(() => {
      loadingTimer = null
      if (props.loading) showLoading.value = true
    }, delay)
  },
  { immediate: true },
)
onUnmounted(clearLoadingTimer)
</script>

<template>
  <section class="page list-page" role="region" aria-label="数据列表" :aria-busy="showLoading ? 'true' : 'false'">
    <div v-if="$slots.toolbar" class="toolbar"><slot name="toolbar" /></div>
    <a-alert v-if="error" type="error" show-icon role="alert" class="list-error" :message="error">
      <template #action>
        <a-button size="small" :loading="showLoading" @click="emit('retry')">重试</a-button>
      </template>
    </a-alert>
    <slot name="before-table" />
    <a-table
      v-bind="$attrs"
      :data-source="dataSource"
      :loading="showLoading"
      :row-key="rowKey"
      :pagination="pagination ?? { pageSize: 20, showSizeChanger: false, responsive: true }"
      :scroll="scroll"
      size="small"
    >
      <template #emptyText>
        <slot name="empty">
          <div class="list-empty" role="status">
            <p class="list-empty-title">{{ emptyText }}</p>
            <p v-if="emptyHint" class="list-empty-hint">{{ emptyHint }}</p>
            <a-button
              v-if="emptyActionText && !error"
              type="primary"
              size="small"
              @click="emit('empty-action')"
            >
              {{ emptyActionText }}
            </a-button>
          </div>
        </slot>
      </template>
      <slot />
    </a-table>
    <slot name="extra" />
  </section>
</template>

<style scoped>
.toolbar {
  margin-bottom: var(--space-3);
  display: flex;
  gap: var(--space-2);
  align-items: center;
  flex-wrap: wrap;
}
.list-error {
  margin-bottom: var(--space-3);
}
.list-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-5) var(--space-3);
  color: var(--mcp-text-muted);
}
.list-empty-title {
  margin: 0;
  color: var(--mcp-text-secondary);
  font-size: var(--font-size-base);
  font-weight: 600;
}
.list-empty-hint {
  margin: 0;
  color: var(--mcp-text-muted);
  font-size: var(--font-size-xs);
}
</style>