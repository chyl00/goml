<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { apiGet } from '@/api/endpoints'
import { ApiError } from '@/api/client'

const loading = ref(false)
const usage = ref<any[]>([])
const stats = ref<any>({})

async function load() {
  loading.value = true
  try {
    const [u, s] = await Promise.all([apiGet.inferenceUsage(20), apiGet.inferenceStats()])
    usage.value = u ?? []
    stats.value = s ?? {}
  } catch (e) {
    console.error(e instanceof ApiError ? e.message : '加载失败')
  } finally {
    loading.value = false
  }
}
onMounted(load)
</script>

<template>
  <div class="page">
    <a-row :gutter="16">
      <a-col :xs="24" :sm="12" :md="6" v-for="card in [
        { title: '请求总数', value: stats.totalRequests ?? 0 },
        { title: '平均延迟', value: stats.avgLatencyMs ? stats.avgLatencyMs + 'ms' : '-' },
        { title: '成功率', value: stats.successRate != null ? (stats.successRate * 100).toFixed(1) + '%' : '-' },
        { title: 'Token 总量', value: stats.totalTokens ?? 0 },
      ]" :key="card.title">
        <a-card><a-statistic :title="card.title" :value="card.value" /></a-card>
      </a-col>
    </a-row>

    <a-card title="用量流水" style="margin-top: 16px">
      <a-table :data-source="usage" :loading="loading" :pagination="{ pageSize: 20 }" size="small" row-key="id">
        <a-table-column key="id" title="请求 ID" data-index="id" :width="220" ellipsis>
          <template #default="{ record }"><code class="mono">{{ record.id }}</code></template>
        </a-table-column>
        <a-table-column key="model" title="模型" data-index="model" :width="140" />
        <a-table-column key="tokens" title="Tokens" data-index="tokens" :width="100" />
        <a-table-column key="latencyMs" title="延迟(ms)" data-index="latencyMs" :width="110" />
        <a-table-column key="createdAt" title="时间" data-index="createdAt" :width="180" />
      </a-table>
    </a-card>
  </div>
</template>
