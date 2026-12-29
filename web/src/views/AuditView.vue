<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { ReloadOutlined, SearchOutlined } from '@ant-design/icons-vue'
import { apiGet } from '@/shared/api/endpoints'
import { useList } from '@/shared/composables/useCrud'
import { matchesKeyword } from '@/shared/utils/display'
import ListPage from '@/shared/components/ListPage.vue'
import ListLimitNotice from '@/shared/components/ListLimitNotice.vue'
import { formatDateTime, formatDateTimeTitle } from '@/shared/utils/format'
import { auditActionLabel, auditResourceLabel } from '@/shared/utils/audit'
import { filterLabelOption } from '@/shared/utils/display'
import type { AuditLog } from '@/shared/types'

const LIST_LIMIT = 200
const keyword = ref('')
const filters = reactive({
  actor: '',
  resource: undefined as string | undefined,
  resourceId: '',
  range: undefined as [string, string] | undefined,
})

function queryParams() {
  const from = filters.range?.[0] ? new Date(`${filters.range[0]}T00:00:00`).toISOString() : undefined
  const to = filters.range?.[1] ? new Date(`${filters.range[1]}T23:59:59.999`).toISOString() : undefined
  return {
    actor: filters.actor.trim() || undefined,
    resource: filters.resource || undefined,
    resourceId: filters.resourceId.trim() || undefined,
    from,
    to,
  }
}

const { loading, data, error, reload } = useList<AuditLog>(
  (limit = LIST_LIMIT) => apiGet.audit({ ...queryParams(), limit }),
  { defaultLimit: LIST_LIMIT },
)
const visibleData = computed(() => data.value.filter((row) => {
  const res = row.resource ?? row.resourceType ?? ''
  return matchesKeyword(keyword.value, row.actor, row.action, auditActionLabel(row.action), res, auditResourceLabel(res), row.resourceId, row.ipAddress)
}))

const actorOptions = ref<{ value: string; label: string }[]>([])
const resourceOptions = ref<{ value: string; label: string }[]>([])
watch(data, (rows) => {
  const actors = new Set(actorOptions.value.map((o) => o.value))
  const resources = new Set(resourceOptions.value.map((o) => o.value))
  for (const row of rows) {
    const actor = (row.actor || '').trim()
    if (actor && !actors.has(actor)) {
      actors.add(actor)
      actorOptions.value.push({ value: actor, label: actor })
    }
    const res = row.resource || row.resourceType || ''
    if (res && !resources.has(res)) {
      resources.add(res)
      resourceOptions.value.push({ value: res, label: auditResourceLabel(res) })
    }
  }
}, { immediate: true })

const hasFilter = computed(() => Boolean(
  keyword.value.trim() || filters.actor.trim() || filters.resource || filters.resourceId.trim() || filters.range?.[0] || filters.range?.[1],
))

function resetFilters() {
  keyword.value = ''
  filters.actor = ''
  filters.resource = undefined
  filters.resourceId = ''
  filters.range = undefined
}

let filterTimer: ReturnType<typeof setTimeout> | undefined
watch(filters, () => {
  if (filterTimer) clearTimeout(filterTimer)
  filterTimer = setTimeout(() => { reload(LIST_LIMIT) }, 300)
}, { deep: true })

onMounted(() => reload(LIST_LIMIT))
onUnmounted(() => { if (filterTimer) clearTimeout(filterTimer) })

function resourceOf(record: AuditLog): string {
  return record.resource ?? record.resourceType ?? ''
}
</script>

<template>
  <ListPage
    :data-source="visibleData"
    :loading="loading"
    :error="error"
    :pagination="{ pageSize: 20 }"
    row-key="id"
    description="查看用户操作与系统变更留痕，支持关键词、操作人、资源与时间范围筛选追溯。"
    :empty-text="hasFilter ? '没有符合筛选条件的审计日志' : '暂无审计日志'"
    :empty-hint="hasFilter ? '可调整筛选条件或重置后查看全部日志' : '用户操作与系统变更将在此留痕'"
    :empty-action-text="hasFilter ? '重置筛选' : ''"
    @retry="reload(LIST_LIMIT)"
    @empty-action="resetFilters"
  >
    <template #toolbar>
      <a-input v-model:value="keyword" allow-clear placeholder="搜索操作、操作人、资源或 IP" class="audit-filter audit-filter-keyword" aria-label="搜索审计日志">
        <template #prefix><SearchOutlined aria-hidden="true" /></template>
      </a-input>
      <a-auto-complete
        v-model:value="filters.actor"
        :options="actorOptions"
        :filter-option="filterLabelOption"
        placeholder="操作人"
        aria-label="按操作人筛选"
        allow-clear
        class="audit-filter audit-filter-actor"
      />
      <a-select
        v-model:value="filters.resource"
        :options="resourceOptions"
        placeholder="资源"
        aria-label="按资源筛选"
        allow-clear
        show-search
        option-filter-prop="label"
        class="audit-filter audit-filter-resource"
      />
      <a-input
        v-model:value="filters.resourceId"
        placeholder="资源 ID"
        aria-label="按资源 ID 筛选"
        allow-clear
        class="audit-filter audit-filter-id"
      />
      <a-range-picker
        v-model:value="filters.range"
        value-format="YYYY-MM-DD"
        aria-label="按时间范围筛选"
        class="audit-filter audit-filter-range"
      />
      <a-button v-if="hasFilter" @click="resetFilters">重置</a-button>
      <span class="toolbar-spacer" />
      <a-button :loading="loading" @click="reload(LIST_LIMIT)">
        <ReloadOutlined v-if="!loading" aria-hidden="true" /> 刷新
      </a-button>
    </template>
    <template #before-table>
      <ListLimitNotice :count="data.length" :limit="LIST_LIMIT" label="审计日志" />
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
.audit-filter { flex: 0 1 auto; }
.audit-filter-keyword { width: 220px; }
.audit-filter-actor { width: 150px; }
.audit-filter-resource { width: 180px; }
.audit-filter-id { width: 170px; }
.audit-filter-range { width: 250px; }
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
