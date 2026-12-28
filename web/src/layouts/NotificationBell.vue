<script setup lang="ts">
// 消息通知铃铛：未读角标 + 轻量原生下拉面板（管理员从审计日志获取近 10 条操作动态）。
// 权限感知：无 audit:view 权限时不发起 /audit 请求，避免非管理员控制台出现 403 错误。
// 使用原生 button/div 替代 a-dropdown/a-badge，避免首屏加载 vc-trigger/dom-align 运行时。
import { computed, onMounted, onUnmounted, ref, nextTick } from 'vue'
import { RouterLink } from 'vue-router'
import { BellOutlined } from '@ant-design/icons-vue'
import { apiGet } from '@/shared/api/endpoints'
import { ApiError } from '@/shared/api/client'
import { useAuthStore } from '@/stores/auth'
import type { AuditLog } from '@/shared/types'

interface Notice {
  id: number
  title: string
  content: string
  time: string
  read: boolean
}

const SEEN_KEY = 'mcp_notif_seen_at'
const auth = useAuthStore()

const wrapRef = ref<HTMLElement | null>(null)
const btnRef = ref<HTMLButtonElement | null>(null)
const open = ref(false)
const notices = ref<Notice[]>([])
const loading = ref(false)
const error = ref<string | null>(null)
const unavailable = ref(false)
const canAudit = computed(() => auth.hasPermission('audit:view'))
const unread = computed(() => notices.value.filter((n) => !n.read).length)

function readSeenAt(): number {
  try {
    return Number(localStorage.getItem(SEEN_KEY) || 0) || 0
  } catch {
    return 0
  }
}

function writeSeenAt(ts: number) {
  try {
    localStorage.setItem(SEEN_KEY, String(ts))
  } catch {
    // 本地存储不可用时仅影响未读状态持久化，不阻断通知展示
  }
}

async function loadNotices() {
  error.value = null
  if (!canAudit.value) {
    unavailable.value = true
    notices.value = []
    return
  }
  unavailable.value = false
  loading.value = true
  try {
    const logs = await apiGet.audit(10)
    const seenAt = readSeenAt()
    notices.value = logs.map((log: AuditLog) => {
      const ts = Date.parse(log.createdAt ?? '')
      return {
        id: log.id ?? Math.random(),
        title: log.action ?? '操作',
        content: `${log.actor ?? '系统'} ${log.resourceType ?? ''}`.trim(),
        time: log.createdAt ?? '',
        read: !Number.isFinite(ts) || ts <= seenAt,
      }
    })
  } catch (e) {
    if (e instanceof ApiError && e.code === 403) {
      unavailable.value = true
      notices.value = []
    } else {
      error.value = e instanceof Error ? e.message : '加载通知失败'
    }
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  loadNotices()
  document.addEventListener('pointerdown', onDocPointerDown, true)
  document.addEventListener('keydown', onDocKeydown)
})
onUnmounted(() => {
  document.removeEventListener('pointerdown', onDocPointerDown, true)
  document.removeEventListener('keydown', onDocKeydown)
})

function onDocPointerDown(e: Event) {
  if (open.value && wrapRef.value && !wrapRef.value.contains(e.target as Node)) {
    open.value = false
  }
}

function onDocKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && open.value) {
    open.value = false
    btnRef.value?.focus()
  }
}

async function toggle() {
  open.value = !open.value
  if (open.value) {
    markAllRead()
    await nextTick()
    wrapRef.value?.querySelector<HTMLElement>('.notif-clear')?.focus()
  }
}

function markAllRead() {
  let changed = false
  notices.value.forEach((n) => {
    if (!n.read) {
      n.read = true
      changed = true
    }
  })
  if (changed || !readSeenAt()) writeSeenAt(Date.now())
}

function clearAll() {
  notices.value = []
  writeSeenAt(Date.now())
  btnRef.value?.focus()
}
</script>

<template>
  <div ref="wrapRef" class="notif-wrap">
    <button
      ref="btnRef"
      type="button"
      class="bell-btn"
      :aria-label="unread ? `消息通知，${unread} 条未读` : '消息通知'"
      title="消息通知"
      aria-haspopup="dialog"
      :aria-expanded="open"
      aria-controls="notif-panel"
      @click="toggle"
    >
      <BellOutlined aria-hidden="true" />
      <span v-if="unread" class="notif-badge" aria-hidden="true">{{ unread > 99 ? '99+' : unread }}</span>
    </button>
    <div v-if="open" id="notif-panel" class="notif-panel" role="dialog" aria-label="消息通知">
      <div class="notif-head">
        <span>消息通知</span>
        <button v-if="notices.length" type="button" class="notif-clear" @click="clearAll">全部已读</button>
      </div>
      <div v-if="loading" class="notif-state" role="status">加载中…</div>
      <div v-else-if="error" class="notif-error" role="alert">
        <span>{{ error }}</span>
        <button type="button" class="notif-retry" @click="loadNotices">重试</button>
      </div>
      <div v-else-if="unavailable" class="notif-state">当前角色暂无通知权限</div>
      <div v-else-if="!notices.length" class="notif-state">暂无通知</div>
      <div v-else class="notif-list">
        <div v-for="n in notices" :key="n.id" class="notif-item" :class="{ unread: !n.read }">
          <div class="notif-title">{{ n.title }}</div>
          <div class="notif-content">{{ n.content }}</div>
          <div class="notif-time">{{ n.time }}</div>
        </div>
      </div>
      <div v-if="canAudit" class="notif-foot">
        <RouterLink to="/audit" @click="open = false">查看审计日志</RouterLink>
      </div>
    </div>
  </div>
</template>

<style scoped>
.notif-wrap { position: relative; display: inline-flex; }
.bell-btn {
  position: relative;
  width: 36px;
  height: 36px;
  padding: 0;
  border: none;
  border-radius: 8px;
  background: transparent;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--mcp-text-secondary);
  font-size: var(--font-size-lg);
  cursor: pointer;
}
.bell-btn:hover { background: var(--mcp-surface-hover); color: var(--mcp-text-strong); }
.notif-badge {
  position: absolute;
  top: 1px;
  right: 1px;
  min-width: 15px;
  height: 15px;
  padding: 0 var(--space-0-75);
  border-radius: 8px;
  background: var(--mcp-danger);
  color: var(--mcp-white);
  font-size: var(--font-size-3xs);
  line-height: 15px;
  font-weight: 600;
  text-align: center;
  pointer-events: none;
}
.notif-panel {
  position: absolute;
  right: 0;
  top: calc(100% + 8px);
  z-index: 1200;
  width: min(320px, calc(100vw - 20px));
  background: var(--mcp-surface, var(--mcp-white));
  border: 1px solid var(--mcp-border);
  border-radius: var(--mcp-radius, 8px);
  box-shadow: var(--shadow-2);
  overflow: hidden;
}
.notif-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: var(--space-3) var(--space-4);
  font-weight: 600;
  border-bottom: 1px solid var(--mcp-border);
}
.notif-clear {
  border: none;
  background: transparent;
  padding: var(--space-0-5) var(--space-1);
  color: var(--mcp-primary);
  font-size: var(--font-size-xs);
  cursor: pointer;
}
.notif-clear:hover { text-decoration: underline; }
.notif-state {
  padding: var(--space-6) var(--space-4);
  text-align: center;
  color: var(--mcp-text-soft);
  font-size: var(--font-size-12-5);
}
.notif-error {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-4);
  color: var(--mcp-danger);
  font-size: var(--font-size-12-5);
}
.notif-retry {
  padding: var(--space-0-75) var(--space-3);
  border: 1px solid var(--mcp-border);
  border-radius: 6px;
  background: var(--mcp-white);
  color: var(--mcp-text);
  font-size: var(--font-size-xs);
  cursor: pointer;
}
.notif-list { max-height: 360px; overflow-y: auto; }
.notif-item {
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--mcp-border-soft);
}
.notif-item.unread { background: var(--mcp-surface-blue-soft); }
.notif-item:last-child { border-bottom: none; }
.notif-title {
  font-size: var(--font-size-sm);
  font-weight: 500;
  color: var(--mcp-text);
}
.notif-content {
  font-size: var(--font-size-xs);
  color: var(--mcp-text-soft);
  margin-top: var(--space-1);
}
.notif-time {
  font-size: var(--font-size-xs);
  color: var(--mcp-text-soft);
  margin-top: var(--space-1);
}
.notif-foot {
  padding: var(--space-2) var(--space-4);
  border-top: 1px solid var(--mcp-border-soft);
  text-align: center;
  font-size: var(--font-size-xs);
}
.notif-foot a { color: var(--mcp-primary); text-decoration: none; }
.notif-foot a:hover { text-decoration: underline; }
</style>