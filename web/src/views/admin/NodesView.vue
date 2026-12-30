<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { CloudServerOutlined, ReloadOutlined } from '@ant-design/icons-vue'
import { apiGet } from '@/shared/api/endpoints'
import { getErrorMessage } from '@/shared/utils/error'
import { formatDateTime, formatDateTimeTitle, formatRelativeTime } from '@/shared/utils/format'
import type { ClusterNodesResp, GPUDevice } from '@/shared/types'
import PageContainer from '@/shared/components/PageContainer.vue'

const loading = ref(false)
const loadError = ref('')
const data = ref<ClusterNodesResp | null>(null)
let timer: number | undefined
let inFlight = false

async function load(silent = false) {
  if (inFlight) return
  inFlight = true
  if (!silent) {
    loading.value = true
    loadError.value = ''
  }
  try {
    data.value = await apiGet.clusterNodes()
    loadError.value = ''
  } catch (e) {
    if (!silent) loadError.value = getErrorMessage(e, '加载节点算力状态失败')
  } finally {
    inFlight = false
    if (!silent) loading.value = false
  }
}

onMounted(() => {
  void load()
  timer = window.setInterval(() => {
    if (document.visibilityState === 'visible') void load(true)
  }, 5000)
})
onBeforeUnmount(() => {
  if (timer) window.clearInterval(timer)
})

const nodes = computed(() => data.value?.nodes ?? [])

function memoryPercent(g: GPUDevice): number {
  return Math.min(100, Math.max(0, Math.round((g.memoryUsedMb / Math.max(1, g.memoryTotalMb)) * 100)))
}

function gpuRowKey(record: GPUDevice): string {
  return record.uuid || String(record.index)
}

function memoryText(mb: number): string {
  if (mb >= 1024) return `${(mb / 1024).toFixed(1)} GB`
  return `${mb} MB`
}

function gpuStatusLabel(g: GPUDevice): string {
  return g.occupied ? '占用' : '空闲'
}

function gpuStatusColor(g: GPUDevice): string {
  return g.occupied ? 'orange' : 'green'
}

function lastSeenText(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return '—'
  if (seconds < 60) return `${seconds} 秒前`
  if (seconds < 3600) return `${Math.floor(seconds / 60)} 分钟前`
  return `${Math.floor(seconds / 3600)} 小时前`
}
</script>

<template>
  <PageContainer :loading="loading && !data">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title"><CloudServerOutlined aria-hidden="true" /> 节点与算力</h1>
        <p class="page-sub">实时查看各算力节点的 GPU 卡状态、显存与进程占用（每 5 秒自动刷新）</p>
      </div>
      <div class="page-actions">
        <a-button :loading="loading" @click="load()">
          <ReloadOutlined aria-hidden="true" /> 刷新
        </a-button>
      </div>
    </div>

    <a-alert v-if="loadError" type="error" show-icon :message="loadError" class="mb-3">
      <template #action>
        <a-button size="small" @click="load()">重试</a-button>
      </template>
    </a-alert>

    <template v-if="data?.supported">
      <div class="summary-grid">
        <div class="summary-card">
          <label>在线节点</label>
          <strong>{{ data.onlineNodes }} <span class="summary-unit">/ {{ data.totalNodes }}</span></strong>
        </div>
        <div class="summary-card">
          <label>总 GPU（在线节点）</label>
          <strong>{{ data.totalGpus }}</strong>
        </div>
        <div class="summary-card">
          <label>已占用</label>
          <strong class="is-used">{{ data.usedGpus }}</strong>
        </div>
        <div class="summary-card is-free">
          <label>空闲</label>
          <strong>{{ data.availableGpus }}</strong>
        </div>
      </div>

      <div v-if="data.updatedAt" class="refresh-hint">
        最近上报：<span :title="formatDateTimeTitle(data.updatedAt)">{{ formatDateTime(data.updatedAt, { seconds: true }) }}</span>
        （{{ formatRelativeTime(data.updatedAt) }}）
      </div>

      <a-alert v-if="data.reason" type="warning" show-icon :message="data.reason" class="mb-3" />

      <a-empty v-if="nodes.length === 0" description="暂无节点上报" />

      <a-card
        v-for="node in nodes"
        :key="node.nodeId"
        class="node-card"
        :bordered="false"
      >
        <template #title>
          <div class="node-title">
            <CloudServerOutlined aria-hidden="true" />
            <span class="node-name">{{ node.nodeName || node.nodeId }}</span>
            <span v-if="node.nodeName && node.nodeName !== node.nodeId" class="node-id">{{ node.nodeId }}</span>
            <a-tag :color="node.online ? 'green' : 'red'">{{ node.online ? '在线' : '离线' }}</a-tag>
          </div>
        </template>
        <template #extra>
          <span v-if="node.online" class="heartbeat" :title="formatDateTimeTitle(node.lastReportAt)">
            最近上报 {{ lastSeenText(node.lastSeenSeconds) }}
          </span>
          <span v-else class="heartbeat is-offline" :title="formatDateTimeTitle(node.lastReportAt)">
            最后上报 {{ formatDateTime(node.lastReportAt) }}（{{ lastSeenText(node.lastSeenSeconds) }}）
          </span>
        </template>

        <div class="node-meta">
          <span>地址：{{ node.address || '—' }}</span>
          <span>驱动：{{ node.driverVersion || '—' }}</span>
          <span>CUDA：{{ node.cudaVersion || '—' }}</span>
          <span>GPU：{{ node.gpus.length }} 张</span>
        </div>

        <a-table
          :data-source="node.gpus"
          :pagination="false"
          :row-key="gpuRowKey"
          size="small"
          :scroll="{ x: 1040 }"
        >
          <a-table-column key="index" title="卡号" :width="64">
            <template #default="{ record }">#{{ record.index }}</template>
          </a-table-column>
          <a-table-column key="model" title="型号 / UUID" :width="210">
            <template #default="{ record }">
              <div class="gpu-model">{{ record.model || '未知型号' }}</div>
              <div class="gpu-uuid" :title="record.uuid">{{ record.uuid || '—' }}</div>
            </template>
          </a-table-column>
          <a-table-column key="status" title="状态" :width="82">
            <template #default="{ record }">
              <a-tag :color="gpuStatusColor(record)">{{ gpuStatusLabel(record) }}</a-tag>
            </template>
          </a-table-column>
          <a-table-column key="memory" title="显存" :width="190">
            <template #default="{ record }">
              <div class="memory-line">
                <span>{{ record.memoryUsedMb }} / {{ record.memoryTotalMb }} MB</span>
                <span class="memory-free">空闲 {{ memoryText(record.memoryFreeMb) }}</span>
              </div>
              <a-progress
                :percent="memoryPercent(record)"
                size="small"
                :show-info="false"
                :stroke-color="record.occupied ? '#d97706' : '#16a34a'"
              />
            </template>
          </a-table-column>
          <a-table-column key="util" title="GPU 利用率" :width="132">
            <template #default="{ record }">
              <a-progress :percent="record.gpuUtilPercent" size="small" />
            </template>
          </a-table-column>
          <a-table-column key="temp" title="温度" :width="74">
            <template #default="{ record }">{{ record.temperatureC }}°C</template>
          </a-table-column>
          <a-table-column key="power" title="功耗" :width="124">
            <template #default="{ record }">
              {{ record.powerDrawW.toFixed(1) }} / {{ record.powerLimitW.toFixed(0) }} W
            </template>
          </a-table-column>
          <a-table-column key="processes" title="占用进程" :width="230">
            <template #default="{ record }">
              <template v-if="record.processes?.length">
                <div v-for="proc in record.processes" :key="`${proc.pid}-${proc.name}`" class="proc-row">
                  <span class="proc-name" :title="proc.name">{{ proc.name }}</span>
                  <span class="proc-meta">PID {{ proc.pid }} · {{ memoryText(proc.memoryMb) }}</span>
                </div>
              </template>
              <span v-else class="text-muted">—</span>
            </template>
          </a-table-column>
        </a-table>
      </a-card>
    </template>

    <a-empty
      v-else
      :description="data?.reason || '当前部署未启用节点 GPU 采集器，无法展示节点算力卡状态'"
    />
  </PageContainer>
</template>

<style scoped>
.summary-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
  gap: 12px;
  margin-bottom: 10px;
}
.summary-card {
  padding: 14px 16px;
  border-radius: 10px;
  border: 1px solid var(--mcp-border-soft);
  background: var(--mcp-surface);
}
.summary-card label {
  display: block;
  font-size: var(--font-size-xs);
  color: var(--mcp-text-muted);
  margin-bottom: 4px;
}
.summary-card strong {
  font-size: 24px;
  line-height: 1.1;
  color: var(--mcp-text-strong);
}
.summary-card strong.is-used { color: #b45309; }
.summary-card.is-free {
  border-color: var(--mcp-primary-bg);
  background: var(--mcp-primary-soft);
}
.summary-card.is-free strong { color: var(--mcp-primary-hover); }
.summary-unit {
  font-size: var(--font-size-sm);
  font-weight: 400;
  color: var(--mcp-text-muted);
}
.refresh-hint {
  font-size: var(--font-size-xs);
  color: var(--mcp-text-muted);
  margin-bottom: 12px;
}
.node-card {
  border-radius: 10px;
  border: 1px solid var(--mcp-border-soft);
  margin-bottom: 16px;
}
.node-title {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.node-name {
  font-weight: 700;
  color: var(--mcp-text-strong);
}
.node-id {
  font-size: var(--font-size-xs);
  color: var(--mcp-text-muted);
}
.heartbeat {
  font-size: var(--font-size-xs);
  color: var(--mcp-text-muted);
}
.heartbeat.is-offline { color: #b91c1c; }
.node-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 18px;
  padding: 8px 12px;
  margin-bottom: 10px;
  border-radius: 6px;
  background: var(--mcp-surface-muted);
  font-size: var(--font-size-xs);
  color: var(--mcp-text-secondary);
}
.gpu-model {
  font-weight: 600;
  color: var(--mcp-text-strong);
}
.gpu-uuid {
  font-size: var(--font-size-2xs);
  color: var(--mcp-text-muted);
  font-family: 'JetBrains Mono', Consolas, monospace;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 190px;
}
.memory-line {
  display: flex;
  justify-content: space-between;
  gap: 8px;
  font-size: var(--font-size-xs);
  color: var(--mcp-text-secondary);
}
.memory-free {
  color: var(--mcp-text-muted);
  white-space: nowrap;
}
.proc-row {
  display: flex;
  flex-direction: column;
  gap: 1px;
  line-height: 1.35;
}
.proc-row + .proc-row { margin-top: 4px; }
.proc-name {
  font-size: var(--font-size-xs);
  color: var(--mcp-text-strong);
  word-break: break-all;
}
.proc-meta {
  font-size: var(--font-size-2xs);
  color: var(--mcp-text-muted);
}
.text-muted { color: var(--mcp-text-muted); }
.mb-3 { margin-bottom: 12px; }
</style>