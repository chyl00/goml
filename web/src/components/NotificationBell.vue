<script setup lang="ts">
// 消息通知铃铛：未读角标 + 下拉通知列表（从审计日志获取真实通知）
import { ref, computed, onMounted } from 'vue'
import { BellOutlined } from '@ant-design/icons-vue'
import { apiGet } from '@/api/endpoints'
import type { AuditLog } from '@/types'

interface Notice {
  id: number
  title: string
  content: string
  time: string
  read: boolean
}

const open = ref(false)
const notices = ref<Notice[]>([])
const loading = ref(false)
const error = ref<string | null>(null)
const unread = computed(() => notices.value.filter((n) => !n.read).length)

async function loadNotices() {
  loading.value = true
  error.value = null
  try {
    const logs = await apiGet.audit(10)
    notices.value = logs.map((log: AuditLog) => ({
      id: log.id ?? 0,
      title: log.action ?? '操作',
      content: `${log.actor ?? '系统'} ${log.resourceType ?? ''}`,
      time: log.createdAt ?? '',
      read: true,
    }))
  } catch (e) {
    error.value = e instanceof Error ? e.message : '加载通知失败'
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  loadNotices()
})

function toggle() {
  open.value = !open.value
  if (open.value) notices.value.forEach((n) => (n.read = true))
}

function clearAll() {
  notices.value = []
}
</script>

<template>
  <a-dropdown trigger="click" placement="bottomRight" :open="open" @openChange="toggle">
    <a-badge :count="unread" :offset="[-2, 2]" size="small">
      <a-button type="text" class="bell-btn">
        <BellOutlined style="font-size: var(--font-size-lg)" />
      </a-button>
    </a-badge>
    <template #overlay>
      <div class="notif-panel">
        <div class="notif-head">
          <span>消息通知</span>
          <a v-if="notices.length" @click="clearAll">清空</a>
        </div>
        <a-spin v-if="loading" size="small" />
        <a-alert v-else-if="error" :message="error" type="error" show-icon :closable="false">
          <a-button size="small" @click="loadNotices">重试</a-button>
        </a-alert>
        <a-empty v-else-if="!notices.length" description="暂无通知" :image="undefined" />
        <div v-else class="notif-list">
          <div v-for="n in notices" :key="n.id" class="notif-item">
            <div class="notif-title">{{ n.title }}</div>
            <div class="notif-content">{{ n.content }}</div>
            <div class="notif-time">{{ n.time }}</div>
          </div>
        </div>
      </div>
    </template>
  </a-dropdown>
</template>

<style scoped>
.bell-btn {
  padding: var(--space-1) var(--space-2);
}
.notif-panel {
  width: 320px;
  background: var(--mcp-white, #fff);
  border-radius: var(--mcp-radius, 8px);
  box-shadow: var(--shadow-1);
  overflow: hidden;
}
.notif-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: var(--space-3) var(--space-4);
  font-weight: 600;
  border-bottom: 1px solid var(--mcp-border, #f0f0f0);
}
.notif-head a {
  color: var(--mcp-primary, #1677ff);
  font-size: var(--font-size-xs);
  cursor: pointer;
}
.notif-list {
  max-height: 360px;
  overflow-y: auto;
}
.notif-item {
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--mcp-border, #f5f5f5);
}
.notif-item:last-child {
  border-bottom: none;
}
.notif-title {
  font-size: var(--font-size-sm);
  font-weight: 500;
  color: var(--mcp-text, #1f2937);
}
.notif-content {
  font-size: var(--font-size-xs);
  color: var(--mcp-text-secondary, #6b7280);
  margin-top: var(--space-1);
}
.notif-time {
  font-size: var(--font-size-xs);
  color: var(--mcp-text-muted, #9ca3af);
  margin-top: var(--space-1);
}

@media (max-width: 480px) {
  .notif-panel {
    width: 280px;
  }
}
</style>
