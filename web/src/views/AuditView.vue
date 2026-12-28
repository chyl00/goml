<script setup lang="ts">
import { onMounted } from 'vue'
import { ReloadOutlined } from '@ant-design/icons-vue'
import { apiGet } from '@/shared/api/endpoints'
import { useList } from '@/shared/composables/useCrud'
import ListPage from '@/shared/components/ListPage.vue'
import { formatDateTime, formatDateTimeTitle } from '@/shared/utils/format'
import { auditActionLabel, auditResourceLabel } from '@/shared/utils/audit'
import type { AuditLog } from '@/shared/types'

const { loading, data, error, reload } = useList(apiGet.audit)

onMounted(reload)

function resourceOf(record: AuditLog): string {
  return record.resource ?? record.resourceType ?? ''
}
</script>

<template>
  <ListPage
    :data-source="data"
    :loading="loading"
    :error="error"
    :pagination="{ pageSize: 20 }"
    row-key="id"
    description="查看用户操作与系统变更留痕，支持按操作人、资源与时间追溯平台行为。"
    empty-text="暂无审计日志"
    empty-hint="用户操作与系统变更将在此留痕"
    @retry="reload()"
  >
    <template #toolbar>
      <span class="toolbar-spacer" />
      <a-button :loading="loading" @click="reload()">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
    </template>
    <a-table-column key="id" title="ID" data-index="id" :width="70" />
    <a-table-column key="actor" title="操作人" data-index="actor" :width="120">
      <template #default="{ record }">
        <span class="actor-cell">{{ record.actor || '系统' }}</span>
      </template>
    </a-table-column>
    <a-table-column key="action" title="操作" data-index="action" :width="230">
      <template #default="{ record }">
        <div class="cell-primary">{{ auditActionLabel(record.action) }}</div>
        <code v-if="record.action" class="cell-raw" :title="record.action">{{ record.action }}</code>
      </template>
    </a-table-column>
    <a-table-column key="resource" title="资源" data-index="resource" ellipsis>
      <template #default="{ record }">
        <div class="cell-primary">{{ auditResourceLabel(resourceOf(record)) }}</div>
        <code v-if="resourceOf(record)" class="cell-raw" :title="resourceOf(record)">{{ resourceOf(record) }}</code>
      </template>
    </a-table-column>
    <a-table-column key="resourceId" title="资源 ID" data-index="resourceId" :width="170" ellipsis>
      <template #default="{ record }">
        <code v-if="record.resourceId" class="mono">{{ record.resourceId }}</code>
        <span v-else class="cell-empty">—</span>
      </template>
    </a-table-column>
    <a-table-column key="ipAddress" title="IP 地址" data-index="ipAddress" :width="130">
      <template #default="{ record }">
        <code v-if="record.ipAddress" class="mono ip-cell">{{ record.ipAddress }}</code>
        <span v-else class="cell-empty">—</span>
      </template>
    </a-table-column>
    <a-table-column key="createdAt" title="时间" data-index="createdAt" :width="170">
      <template #default="{ record }">
        <span :title="formatDateTimeTitle(record.createdAt)">{{ formatDateTime(record.createdAt) }}</span>
      </template>
    </a-table-column>
  </ListPage>
</template>

<style scoped>
.actor-cell { font-weight: 500; color: var(--mcp-text-strong); }
.cell-primary { font-size: var(--font-size-base); color: var(--mcp-text); line-height: 1.45; }
.cell-raw {
  display: block;
  margin-top: 2px;
  max-width: 100%;
  font-size: 11px;
  color: var(--mcp-text-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  background: transparent;
  padding: 0;
}
.cell-empty { color: var(--mcp-text-muted); }
.ip-cell { font-size: 12px; color: var(--mcp-text-secondary); }
</style>