<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { apiGet } from '@/api/endpoints'
import { ApiError } from '@/api/client'
import type { UsageRecord, InferenceModelSnapshot } from '@/types'
import StatCards from '@/components/StatCards.vue'

const loading = ref(false)
const error = ref('')
const usage = ref<UsageRecord[]>([])
// 后端 GET /inference/stats 返回 { models: Record<model, Snapshot> }
const stats = ref<{ models: Record<string, InferenceModelSnapshot> }>({ models: {} })

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [u, s] = await Promise.all([apiGet.inferenceUsage(20), apiGet.inferenceStats()])
    usage.value = u ?? []
    stats.value = s ?? { models: {} }
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : '加载失败'
  } finally {
    loading.value = false
  }
}
onMounted(load)

const modelRows = computed(() =>
  Object.values(stats.value.models ?? {}).map((m: InferenceModelSnapshot) => ({ ...m })),
)

// 汇总卡片：由 models 快照聚合（无快照时回退 usage 流水）
const cards = computed(() => {
  const rows = modelRows.value
  const totalReq = rows.reduce((a, r) => a + (r.requests ?? 0), 0)
  const totalErr = rows.reduce((a, r) => a + (r.errors ?? 0), 0)
  const totalTokens = rows.reduce((a, r) => a + (r.tokens ?? 0), 0)
  const successRate = totalReq > 0 ? ((totalReq - totalErr) / totalReq) * 100 : null
  const avgLatency = usage.value.length
    ? usage.value.reduce((a, u) => a + (u.latencyMs ?? 0), 0) / usage.value.length
    : null
  return [
    { title: '请求总数', value: totalReq || usage.value.length },
    { title: '平均延迟', value: avgLatency != null ? avgLatency.toFixed(1) + 'ms' : '-' },
    { title: '成功率', value: successRate != null ? successRate.toFixed(1) + '%' : '-' },
    { title: 'Token 总量', value: totalTokens },
  ]
})
</script>

<template>
  <div class="page">
    <a-alert v-if="error" type="error" show-icon style="margin-bottom: 16px" :message="error">
      <a-button size="small" @click="load">重试</a-button>
    </a-alert>
    <StatCards :cards="cards" />

    <a-card title="模型流量快照" style="margin-top: 16px">
      <a-table :data-source="modelRows" :loading="loading" :pagination="false" size="small" row-key="model">
        <a-table-column key="model" title="模型" data-index="model" :width="160" />
        <a-table-column key="requests" title="请求数" data-index="requests" :width="100" />
        <a-table-column key="errors" title="错误数" data-index="errors" :width="100" />
        <a-table-column key="tokens" title="Tokens" data-index="tokens" :width="110" />
        <a-table-column key="p95LatencyMs" title="P95 延迟(ms)" data-index="p95LatencyMs" :width="130" />
        <a-table-column key="inflight" title="在途" data-index="inflight" :width="80" />
      </a-table>
    </a-card>

    <a-card title="用量流水" style="margin-top: 16px">
      <a-table :data-source="usage" :loading="loading" :pagination="{ pageSize: 20 }" size="small" row-key="id">
        <a-table-column key="requestId" title="请求 ID" data-index="requestId" :width="220" ellipsis>
          <template #default="{ record }"><code class="mono">{{ record.requestId }}</code></template>
        </a-table-column>
        <a-table-column key="model" title="模型" data-index="model" :width="140" />
        <a-table-column key="promptTokens" title="输入 Tokens" data-index="promptTokens" :width="120" />
        <a-table-column key="completionTokens" title="输出 Tokens" data-index="completionTokens" :width="120" />
        <a-table-column key="totalCost" title="成本(USD)" data-index="totalCost" :width="110" />
        <a-table-column key="latencyMs" title="延迟(ms)" data-index="latencyMs" :width="110" />
        <a-table-column key="createdAt" title="时间" data-index="createdAt" :width="180" />
      </a-table>
    </a-card>
  </div>
</template>
