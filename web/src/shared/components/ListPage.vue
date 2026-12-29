<script lang="ts">
export default {
  inheritAttrs: false,
}
</script>

<script setup lang="ts">
// 通用列表页骨架：统一标题区 + 工具栏插槽 + 错误重试条 + 空态引导 + 卡片化响应式 a-table。
// 四态：loading（延迟 100ms 触发防闪烁）、error（错误条 + 重试）、empty（引导文案 + 操作）、success（表格）。
import { computed, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import type { TablePaginationConfig, TableProps } from 'ant-design-vue'
import { showTotalText } from '@/shared/utils/display'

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
  /** 页面副标题，用于解释当前列表的业务范围 */
  description?: string
  /** 是否渲染自动标题区（嵌套在其他带标题页面中时可关闭） */
  showHeader?: boolean
}>(), {
  rowKey: 'id',
  pagination: undefined,
  error: '',
  scroll: () => ({ x: 'max-content' }),
  emptyText: '暂无数据',
  emptyHint: '',
  emptyActionText: '',
  loadingDelayMs: 100,
  description: '',
  showHeader: true,
})

const emit = defineEmits<{
  (e: 'retry'): void
  (e: 'empty-action'): void
}>()

const route = useRoute()
const pageTitle = computed(() => String(route.meta.title || '数据列表'))

// 统一分页口径：默认每页 20 条、展示总数；调用方只覆盖 pageSize 等局部字段即可。
const resolvedPagination = computed<false | TablePaginationConfig>(() => {
  if (props.pagination === false) return false
  return {
    pageSize: 20,
    showSizeChanger: false,
    responsive: true,
    showTotal: showTotalText,
    ...(props.pagination ?? {}),
  }
})

// 加载态延迟触发：快请求不闪烁 Spin，超过阈值（默认 100ms）立即展示。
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
  <section class="page list-page" :class="{ embedded: !showHeader }" role="region" aria-label="数据列表" :aria-busy="showLoading ? 'true' : 'false'">
    <header v-if="showHeader" class="page-header list-head">
      <div class="page-heading">
        <h1 class="page-title">{{ pageTitle }}</h1>
        <p v-if="description" class="page-sub">{{ description }}</p>
      </div>
    </header>
    <div v-if="$slots.toolbar" class="toolbar list-toolbar"><slot name="toolbar" /></div>
    <a-alert v-if="error" type="error" show-icon role="alert" class="list-error" :message="error">
      <template #action>
        <a-button size="small" :loading="showLoading" @click="emit('retry')">重试</a-button>
      </template>
    </a-alert>
    <slot name="before-table" />
    <div class="table-card list-table-card">
      <a-table
        v-bind="$attrs"
        :data-source="dataSource"
        :loading="showLoading"
        :row-key="rowKey"
        :pagination="resolvedPagination"
        :scroll="scroll"
        size="small"
      >
        <template #emptyText>
          <slot name="empty">
            <div class="list-empty" role="status">
              <span class="list-empty-visual" aria-hidden="true">
                <svg viewBox="0 0 24 24" width="24" height="24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
                  <path d="M4 13h4l1.5 3h5L16 13h4" />
                  <path d="M5.5 5h13l1.5 8v4a2 2 0 0 1-2 2h-12a2 2 0 0 1-2-2v-4z" />
                </svg>
              </span>
              <p class="list-empty-title">{{ emptyText }}</p>
              <p v-if="emptyHint" class="list-empty-hint">{{ emptyHint }}</p>
              <a-button
                v-if="emptyActionText && !error"
                type="primary"
                class="list-empty-action"
                @click="emit('empty-action')"
              >
                {{ emptyActionText }}
              </a-button>
            </div>
          </slot>
        </template>
        <slot />
      </a-table>
    </div>
    <slot name="extra" />
  </section>
</template>

<style scoped>
.list-page.embedded {
  padding: 0;
  max-width: none;
  margin: 0;
}
.list-head {
  margin-bottom: var(--space-3);
}
.list-head .page-sub {
  margin-top: var(--space-1);
}
.list-toolbar {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  flex-wrap: wrap;
  padding: 10px 12px;
  margin-bottom: var(--space-3);
  background: var(--mcp-surface);
  border: 1px solid var(--mcp-border);
  border-radius: var(--mcp-radius-lg);
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.03);
}
.list-toolbar .toolbar-spacer {
  flex: 1 1 12px;
}
.list-toolbar :deep(.ant-btn) {
  flex: 0 0 auto;
}
.list-toolbar .filter-input {
  flex: 0 1 260px;
  width: 260px;
  max-width: 100%;
}
/* 无筛选项、仅承载操作按钮的工具栏：不再画一整条空白卡片，直接作为页头右侧操作区 */
.list-toolbar:has(> .toolbar-spacer:first-child) {
  justify-content: flex-end;
  padding: 0;
  background: transparent;
  border-color: transparent;
  box-shadow: none;
}
.list-error {
  margin-bottom: var(--space-4);
}
.list-table-card {
  min-width: 0;
}
.list-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-2);
  padding: 44px 16px 48px;
  color: var(--mcp-text-muted);
}
.list-empty-visual {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 52px;
  height: 52px;
  margin-bottom: var(--space-1);
  border-radius: 16px;
  color: var(--mcp-primary);
  background: linear-gradient(180deg, #f8fbff 0%, #eef5ff 100%);
  border: 1px solid var(--mcp-primary-border-soft);
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.9);
}
.list-empty-title {
  margin: 0;
  color: var(--mcp-text-strong);
  font-size: 15px;
  font-weight: 600;
  line-height: 1.5;
}
.list-empty-hint {
  margin: 0;
  color: var(--mcp-text-muted);
  font-size: var(--font-size-sm);
  max-width: 520px;
  line-height: 1.65;
}
.list-empty-action {
  margin-top: var(--space-2);
  min-width: 112px;
}
@media (max-width: 640px) {
  .list-toolbar {
    padding: 8px;
    gap: var(--space-2);
  }
  .list-toolbar .toolbar-spacer {
    display: none;
  }
  .list-toolbar :deep(.ant-btn) {
    flex: 1 1 auto;
  }
  .list-toolbar .filter-input {
    flex: 1 1 100%;
    width: 100%;
  }
  .list-toolbar:has(> .toolbar-spacer:first-child) {
    padding: 0;
  }
  .list-empty {
    padding: 32px 12px 36px;
  }
}
</style>