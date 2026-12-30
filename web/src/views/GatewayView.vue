<script setup lang="ts">
import { formatCost } from '@/shared/utils/display'
import { computed, onMounted } from 'vue'
import { ApiOutlined, ClockCircleOutlined, CheckCircleOutlined, DatabaseOutlined, ReloadOutlined } from '@ant-design/icons-vue'
import { apiGet } from '@/shared/api/endpoints'
import type { UsageRecord, InferenceModelSnapshot } from '@/shared/types'
import { useAsyncData } from '@/shared/composables/useAsyncData'
import { formatDateTime } from '@/shared/utils/format'
import StatCards, { type StatCardItem } from '@/shared/components/StatCards.vue'

interface ModelSnapshotRow extends InferenceModelSnapshot {
  model: string
}

interface GatewayData {
  usage: UsageRecord[]
  stats: { models: Record<string, InferenceModelSnapshot> }
}

const { data, loading, error, reload } = useAsyncData<GatewayData>(
  async () => {
    const [u, s] = await Promise.all([apiGet.inferenceUsage(20), apiGet.inferenceStats()])
    return {
      usage: (u ?? []) as UsageRecord[],
      stats: (s ?? { models: {} }) as { models: Record<string, InferenceModelSnapshot> },
    }
  },
  { usage: [] as UsageRecord[], stats: { models: {} } as { models: Record<string, InferenceModelSnapshot> } },
  { notify: false },
)

const usage = computed(() => data.value.usage)
const stats = computed(() => data.value.stats)

function usageSourceLabel(source?: string): string {
  if (source === 'ai-assist') return 'AI 助手'
  if (source === 'playground') return 'Playground'
  if (source === 'batch') return '批量推理'
  if (source === 'evaluation') return '模型评测'
  if (source === 'gateway') return 'API 调用'
  return source || 'API 调用'
}

function usageSourceColor(source?: string): string {
  if (source === 'ai-assist') return 'purple'
  if (source === 'playground') return 'blue'
  if (source === 'batch') return 'orange'
  if (source === 'evaluation') return 'cyan'
  return 'green'
}

// 后端快照以 alias 作为标识，统一映射为 model 字段供表格展示，避免列与行 key 错位。
const modelRows = computed<ModelSnapshotRow[]>(() =>
  Object.entries(stats.value.models ?? {}).map(([key, m]) => ({
    ...m,
    alias: m.alias || key,
    model: m.alias || key,
  })),
)

const cards = computed<StatCardItem[]>(() => {
  const rows = modelRows.value
  const totalReq = rows.reduce((a, r) => a + (r.requests ?? 0), 0)
  const totalErr = rows.reduce((a, r) => a + (r.errors ?? 0), 0)
  const totalTokens = rows.reduce((a, r) => a + (r.tokens ?? 0), 0)
  const successRate = totalReq > 0 ? ((totalReq - totalErr) / totalReq) * 100 : null
  const avgLatency = usage.value.length
    ? usage.value.reduce((a, u) => a + (u.latencyMs ?? 0), 0) / usage.value.length
    : null
  return [
    {
      title: '请求总数',
      value: totalReq,
      hint: `失败 ${totalErr} 次 · 网关内存快照（重启归零；落库流水 ${usage.value.length} 条）`,
      tone: 'blue',
      icon: ApiOutlined,
    },
    {
      title: '平均延迟',
      value: avgLatency != null ? `${avgLatency.toFixed(1)} ms` : '—',
      hint: avgLatency != null ? `基于最近 ${usage.value.length} 条落库流水（含 API / AI 助手 / Playground）` : '暂无延迟样本',
      tone: 'violet',
      icon: ClockCircleOutlined,
    },
    {
      title: '成功率',
      value: successRate != null ? `${successRate.toFixed(1)}%` : '—',
      hint: totalReq > 0 ? `${totalReq - totalErr} / ${totalReq} 成功` : '暂无请求',
      tone: 'green',
      icon: CheckCircleOutlined,
    },
    {
      title: 'Token 总量',
      value: totalTokens,
      hint: `${modelRows.value.length} 个模型快照`,
      tone: 'amber',
      icon: DatabaseOutlined,
    },
  ]
})

onMounted(() => reload())
</script>

<template>
  <div class="page gateway-page">
    <header class="pg-header">
      <div>
        <h1 class="pg-title">调用与用量</h1>
        <p class="pg-sub">统一查看 API Key 推理、批量推理、IDE AI 助手与 Playground 的调用流量、延迟、成功率与 Token 成本；网关内存快照重启归零，用量流水持久化落库不丢失。</p>
      </div>
      <a-button :loading="loading" @click="reload()">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
    </header>

    <a-alert v-if="error" type="error" show-icon :message="error" class="gw-error">
      <template #action>
        <a-button size="small" danger @click="reload()">重试</a-button>
      </template>
    </a-alert>

    <StatCards :cards="cards" />

    <div class="gw-grid">
      <section class="gw-panel" aria-labelledby="gw-models-title">
        <div class="panel-head">
          <div>
            <h2 id="gw-models-title" class="panel-title">模型流量快照</h2>
            <p class="panel-sub">按模型别名聚合的网关进程内快照：API Key 推理、IDE AI 助手（平台模型）与 Playground 平台模型调用均计入，服务重启归零</p>
          </div>
        </div>
        <a-table
          :data-source="modelRows"
          :loading="loading"
          :pagination="false"
          :scroll="{ x: 'max-content' }"
          size="small"
          row-key="model"
        >
          <template #emptyText>
            <a-empty description="暂无模型流量快照，完成一次模型调用后即可查看" />
          </template>
          <a-table-column key="model" title="模型" data-index="model" :width="170">
            <template #default="{ record }"><code class="mono">{{ record.model }}</code></template>
          </a-table-column>
          <a-table-column key="requests" title="请求数" data-index="requests" :width="90" />
          <a-table-column key="errors" title="错误数" data-index="errors" :width="90" />
          <a-table-column key="tokens" title="Tokens" data-index="tokens" :width="110" />
          <a-table-column key="contextWindow" title="上下文" :width="100">
            <template #default="{ record }">{{ record.contextWindow ? `${record.contextWindow}` : '—' }}</template>
          </a-table-column>
          <a-table-column key="price" title="输入 / 输出单价（每百万）" :width="190">
            <template #default="{ record }">
              {{ record.priceInputPerMillion ?? 0 }} / {{ record.priceOutputPerMillion ?? 0 }}
            </template>
          </a-table-column>
        </a-table>
      </section>

      <section class="gw-panel" aria-labelledby="gw-usage-title">
        <div class="panel-head">
          <div>
            <h2 id="gw-usage-title" class="panel-title">用量流水</h2>
            <p class="panel-sub">最近 20 条落库用量记录（API 调用 / 批量推理 / AI 助手 / Playground，包含自定义 API 模型；不随服务重启丢失）</p>
          </div>
        </div>
        <a-table
          :data-source="usage"
          :loading="loading"
          :pagination="{ pageSize: 20, responsive: true, showSizeChanger: false }"
          :scroll="{ x: 'max-content' }"
          size="small"
          row-key="id"
        >
          <template #emptyText>
            <a-empty description="暂无用量流水，通过 API Key 调用推理、在代码编辑器使用 AI 助手或调用 Playground 后即可查看">
              <a-button size="small" :loading="loading" @click="reload()">刷新数据</a-button>
            </a-empty>
          </template>
          <a-table-column key="requestId" title="请求 ID" data-index="requestId" :width="220" ellipsis>
            <template #default="{ record }"><code class="mono">{{ record.requestId || '—' }}</code></template>
          </a-table-column>
          <a-table-column key="source" title="来源" :width="104">
            <template #default="{ record }">
              <a-tag :color="usageSourceColor(record.source)">{{ usageSourceLabel(record.source) }}</a-tag>
            </template>
          </a-table-column>
          <a-table-column key="owner" title="调用者" :width="120" ellipsis>
            <template #default="{ record }">{{ record.owner || record.project || '—' }}</template>
          </a-table-column>
          <a-table-column key="provider" title="Provider" data-index="provider" :width="110" />
          <a-table-column key="model" title="模型" data-index="model" :width="140" />
          <a-table-column key="promptTokens" title="输入 Tokens" data-index="promptTokens" :width="110" />
          <a-table-column key="completionTokens" title="输出 Tokens" data-index="completionTokens" :width="110" />
          <a-table-column key="totalCost" title="成本" :width="120">
            <template #default="{ record }">{{ formatCost(record.totalCost) }}</template>
          </a-table-column>
          <a-table-column key="latencyMs" title="延迟(ms)" data-index="latencyMs" :width="100" />
          <a-table-column key="createdAt" title="时间" data-index="createdAt" :width="180">
            <template #default="{ record }">
              <span :title="record.createdAt">{{ formatDateTime(record.createdAt) }}</span>
            </template>
          </a-table-column>
        </a-table>
      </section>
    </div>
  </div>
</template>

<style scoped>
.gateway-page { display: flex; flex-direction: column; gap: var(--space-4); }
.pg-header { display: flex; justify-content: space-between; align-items: flex-start; gap: var(--space-4); flex-wrap: wrap; }
.pg-title { margin: 0; font-size: var(--font-size-3xl); font-weight: 700; color: var(--mcp-text-strong); letter-spacing: -0.01em; }
.pg-sub { margin: var(--space-1-5) 0 0; font-size: var(--font-size-base); color: var(--mcp-text-soft); }
.gw-error { margin: 0; }
.gw-grid { display: flex; flex-direction: column; gap: var(--space-4); }
.gw-panel {
  background: var(--mcp-surface);
  border: 1px solid var(--mcp-border);
  border-radius: var(--mcp-radius-xl);
  padding: var(--space-4) var(--space-5);
  box-shadow: var(--mcp-shadow-card);
  min-width: 0;
}
.panel-head { margin-bottom: var(--space-3); }
.panel-title { margin: 0; font-size: var(--font-size-md-plus); font-weight: 650; color: var(--mcp-text-strong); }
.panel-sub { margin: var(--space-0-5) 0 0; font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }
@media (max-width: 768px) {
  .gateway-page { gap: var(--space-3); }
  .pg-title { font-size: var(--font-size-26); }
  .gw-panel { padding: var(--space-3-5); }
}
</style>