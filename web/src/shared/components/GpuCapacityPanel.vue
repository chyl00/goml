<script setup lang="ts">
import { computed } from 'vue'
import type { ClusterGPUCapacity } from '@/shared/types'
import { formatRelativeTime } from '@/shared/utils/format'

const props = defineProps<{
  capacity: ClusterGPUCapacity | null
  loading: boolean
  error: string
  supported: boolean
}>()

defineEmits<{
  (e: 'refresh'): void
}>()

const sourceLabel = computed(() => {
  const source = props.capacity?.source
  if (source === 'node-agent') {
    const nodes = props.capacity?.nodeCount ? ` · 在线节点 ${props.capacity.nodeCount}` : ''
    return `节点采集器实时上报${nodes}`
  }
  if (source === 'kubernetes') return 'Kubernetes 调度资源'
  return '集群实时状态'
})

const updatedLabel = computed(() => (
  props.capacity?.updatedAt ? `更新于 ${formatRelativeTime(props.capacity.updatedAt)}` : ''
))
</script>

<template>
  <div class="gpu-panel" :class="{ 'is-unavailable': !supported }">
    <div class="gpu-panel-head">
      <div class="gpu-panel-heading">
        <span class="gpu-panel-title">集群 GPU 算力与配额</span>
        <span v-if="capacity?.gpuModel" class="gpu-model">{{ capacity.gpuModel }}</span>
      </div>
      <a-button type="link" size="small" :loading="loading" @click="$emit('refresh')">刷新</a-button>
    </div>
    <a-spin v-if="loading && !capacity" size="small" />
    <template v-else-if="supported && capacity">
      <div class="gpu-stats">
        <div class="gpu-stat">
          <label>集群总 GPU</label>
          <strong>{{ capacity.totalGpus }}</strong>
        </div>
        <div class="gpu-stat">
          <label>已占用</label>
          <strong>{{ capacity.usedGpus }}</strong>
        </div>
        <div class="gpu-stat">
          <label>空闲</label>
          <strong>{{ capacity.availableGpus }}</strong>
        </div>
        <div class="gpu-stat is-highlight">
          <label>我的可用</label>
          <strong>{{ capacity.myRemainingGpus }}</strong>
        </div>
        <div v-if="capacity.namespaceQuotaGpus > 0" class="gpu-stat">
          <label>命名空间配额</label>
          <strong>{{ capacity.namespaceUsedGpus }} / {{ capacity.namespaceQuotaGpus }}</strong>
        </div>
      </div>
      <div class="gpu-panel-meta">
        <span>{{ sourceLabel }}</span>
        <span v-if="updatedLabel">· {{ updatedLabel }}</span>
        <span v-if="capacity.reason" class="gpu-panel-warn">· {{ capacity.reason }}</span>
      </div>
    </template>
    <div v-else class="gpu-panel-hint">
      {{ error || capacity?.reason || '当前未启用 Kubernetes 集群或 GPU 节点采集器；GPU 按 0–8 卡提供选择，提交时由平台校验。' }}
    </div>
  </div>
</template>

<style scoped>
.gpu-panel {
  padding: 9px 10px;
  margin-bottom: 10px;
  border-radius: 8px;
  border: 1px solid var(--mcp-primary-bg);
  background: var(--mcp-primary-soft);
}
.gpu-panel.is-unavailable {
  border-color: var(--mcp-border-soft);
  background: var(--mcp-surface-muted);
}
.gpu-panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.gpu-panel-heading {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  min-width: 0;
}
.gpu-panel-title {
  font-size: var(--font-size-xs);
  font-weight: 700;
  color: var(--mcp-text-strong);
}
.gpu-model {
  font-size: var(--font-size-2xs);
  color: var(--mcp-text-muted);
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--mcp-white);
  border: 1px solid var(--mcp-border-soft);
}
.gpu-stats {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(104px, 1fr));
  gap: 8px;
  margin-top: 6px;
}
.gpu-stat {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 6px 8px;
  border-radius: 6px;
  background: var(--mcp-white);
  border: 1px solid var(--mcp-border-soft);
}
.gpu-stat label {
  font-size: var(--font-size-2xs);
  color: var(--mcp-text-muted);
}
.gpu-stat strong {
  font-size: var(--font-size-lg);
  color: var(--mcp-text-strong);
  line-height: 1.2;
}
.gpu-stat.is-highlight strong {
  color: var(--mcp-primary-hover);
}
.gpu-panel-meta {
  margin-top: 4px;
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  font-size: var(--font-size-xs);
  color: var(--mcp-text-muted);
  line-height: 1.5;
}
.gpu-panel-warn {
  color: var(--mcp-warning, #b45309);
}
.gpu-panel-hint {
  margin-top: 4px;
  font-size: var(--font-size-xs);
  color: var(--mcp-text-muted);
  line-height: 1.5;
}
</style>