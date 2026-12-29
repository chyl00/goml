<script setup lang="ts">
// 消息通知铃铛：未读角标 + 轻量原生下拉面板（管理员从审计日志获取近 10 条操作动态）。
// 权限感知：无 audit:view 权限时不发起 /audit 请求，避免非管理员控制台出现 403 错误。
// 交互原则：打开面板不自动清空未读；点击“全部已读”仅更新已读状态，不删除记录。
import { computed, onMounted, onUnmounted, ref, nextTick, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { ArrowRightOutlined, BellOutlined } from '@ant-design/icons-vue'
import { apiGet } from '@/shared/api/endpoints'
import { ApiError } from '@/shared/api/client'
import { useAuthStore } from '@/stores/auth'
import type { AuditLog } from '@/shared/types'
import { formatDateTimeTitle, formatRelativeTime } from '@/shared/utils/format'
import { auditActionLabel, auditResourceLabel, auditTone, type AuditTone } from '@/shared/utils/audit'

interface Notice {
  id: string | number
  title: string
  content: string
  time: string
  read: boolean
  tone: AuditTone
}

const auth = useAuthStore()

// 按用户名隔离已读时间戳，同一浏览器切换账号不会串用通知已读状态。
function seenKey(): string {
  return `mcp_notif_seen_at:${auth.user?.username || 'anonymous'}`
}

const wrapRef = ref<HTMLElement | null>(null)
const panelRef = ref<HTMLElement | null>(null)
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
    return Number(localStorage.getItem(seenKey()) || 0) || 0
  } catch {
    return 0
  }
}

function writeSeenAt(ts: number) {
  try {
    localStorage.setItem(seenKey(), String(ts))
  } catch {
    // 本地存储不可用时仅影响未读状态持久化，不阻断通知展示
  }
}

function shortId(value: string): string {
  return value.length > 16 ? `${value.slice(0, 12)}…` : value
}

function toNotice(log: AuditLog, index: number): Notice {
  const seenAt = readSeenAt()
  const ts = Date.parse(log.createdAt ?? '')
  const actor = log.actor || '系统'
  const resource = auditResourceLabel(log.resource ?? log.resourceType)
  const suffix = log.resourceId ? ` · ${shortId(log.resourceId)}` : ''
  return {
    id: log.id ?? `${log.createdAt ?? 'notice'}-${index}`,
    title: auditActionLabel(log.action),
    content: `${actor} · ${resource}${suffix}`,
    time: log.createdAt ?? '',
    read: !Number.isFinite(ts) || ts <= seenAt,
    tone: auditTone(log.action),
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
    notices.value = logs.map(toNotice)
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
  if (!open.value) return
  await nextTick()
  panelRef.value?.focus()
}

function markAllRead() {
  if (!unread.value) return
  notices.value.forEach((n) => {
    n.read = true
  })
  // 以服务端通知时间作为水位线，避免客户端时钟偏差导致“全部已读”失效
  const timestamps = notices.value
    .map((n) => Date.parse(n.time))
    .filter((ts) => Number.isFinite(ts))
  writeSeenAt(timestamps.length ? Math.max(...timestamps) : Date.now())
}

// 账号切换后重新拉取该用户的通知与已读状态
watch(() => auth.user?.username, () => {
  open.value = false
  notices.value = []
  if (auth.isAuthed()) loadNotices()
})
</script>

<template>
  <div ref="wrapRef" class="notif-wrap">
    <button
      ref="btnRef"
      type="button"
      class="bell-btn"
      :class="{ active: open }"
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
    <div
      v-if="open"
      id="notif-panel"
      ref="panelRef"
      class="notif-panel"
      role="dialog"
      aria-label="消息通知"
      tabindex="-1"
      @keydown.esc.stop
    >
      <div class="notif-head">
        <div class="notif-head-copy">
          <span class="notif-head-title">消息通知</span>
          <span class="notif-head-count" :class="{ 'has-unread': unread > 0 }">
            {{ unread > 0 ? `${unread} 条未读` : '已全部读完' }}
          </span>
        </div>
        <button type="button" class="notif-clear" :disabled="!unread" @click="markAllRead">
          {{ unread > 0 ? '全部已读' : '已全部读完' }}
        </button>
      </div>
      <div v-if="loading" class="notif-state" role="status">
        <span class="notif-spinner" aria-hidden="true"></span>
        <span>正在同步最新动态…</span>
      </div>
      <div v-else-if="error" class="notif-error" role="alert">
        <span>{{ error }}</span>
        <button type="button" class="notif-retry" @click="loadNotices">重试</button>
      </div>
      <div v-else-if="unavailable" class="notif-state">
        <BellOutlined class="notif-state-icon" aria-hidden="true" />
        <span>当前角色暂无通知权限</span>
      </div>
      <div v-else-if="!notices.length" class="notif-state">
        <BellOutlined class="notif-state-icon" aria-hidden="true" />
        <span class="notif-state-title">暂无新动态</span>
        <span class="notif-state-sub">平台操作与系统事件会显示在这里</span>
      </div>
      <div v-else class="notif-list">
        <RouterLink
          v-for="n in notices"
          :key="n.id"
          to="/audit"
          class="notif-item"
          :class="{ unread: !n.read }"
          @click="open = false"
        >
          <span class="notif-dot" :class="`tone-${n.tone}`" aria-hidden="true"></span>
          <span class="notif-body">
            <span class="notif-row">
              <span class="notif-title">{{ n.title }}</span>
              <time class="notif-time" :datetime="n.time" :title="formatDateTimeTitle(n.time)">
                {{ formatRelativeTime(n.time) }}
              </time>
            </span>
            <span class="notif-content" :title="n.content">{{ n.content }}</span>
          </span>
        </RouterLink>
      </div>
      <div v-if="canAudit" class="notif-foot">
        <RouterLink to="/audit" @click="open = false">
          查看全部审计日志 <ArrowRightOutlined aria-hidden="true" />
        </RouterLink>
      </div>
    </div>
  </div>
</template>

<style scoped>
.notif-wrap { position: relative; display: inline-flex; }
.bell-btn {
  position: relative;
  width: 38px;
  height: 38px;
  padding: 0;
  border: 1px solid transparent;
  border-radius: 11px;
  background: transparent;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--mcp-text-secondary);
  font-size: 17px;
  cursor: pointer;
  transition: background 0.15s ease, color 0.15s ease, border-color 0.15s ease;
}
.bell-btn:hover,
.bell-btn.active {
  background: var(--mcp-surface-hover);
  color: var(--mcp-text-strong);
  border-color: var(--mcp-border-soft);
}
.notif-badge {
  position: absolute;
  top: 1px;
  right: 0;
  min-width: 17px;
  height: 17px;
  padding: 0 4px;
  border-radius: 999px;
  background: var(--mcp-danger);
  color: var(--mcp-white);
  font-size: 10px;
  line-height: 17px;
  font-weight: 700;
  text-align: center;
  pointer-events: none;
  box-shadow: 0 0 0 2px var(--mcp-surface);
}
.notif-panel {
  position: absolute;
  right: 0;
  top: calc(100% + 10px);
  z-index: 1200;
  width: min(390px, calc(100vw - 24px));
  background: var(--mcp-surface);
  border: 1px solid var(--mcp-border);
  border-radius: 16px;
  box-shadow: var(--mcp-shadow-float);
  overflow: hidden;
}
.notif-panel:focus { outline: none; }
.notif-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  padding: 14px 16px;
  border-bottom: 1px solid var(--mcp-border-soft);
  background: linear-gradient(180deg, #fff 0%, #fbfcff 100%);
}
.notif-head-copy { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.notif-head-title { font-size: 15px; font-weight: 600; color: var(--mcp-text-strong); line-height: 1.4; }
.notif-head-count { font-size: 11.5px; color: var(--mcp-text-muted); line-height: 1.4; }
.notif-head-count.has-unread { color: var(--mcp-primary); font-weight: 500; }
.notif-clear {
  flex-shrink: 0;
  border: 1px solid var(--mcp-border);
  background: var(--mcp-surface);
  padding: 5px 10px;
  border-radius: 8px;
  color: var(--mcp-primary);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: background 0.15s ease, border-color 0.15s ease;
}
.notif-clear:hover:not(:disabled) { background: var(--mcp-primary-soft); border-color: var(--mcp-primary-border-soft); }
.notif-clear:disabled { color: var(--mcp-text-muted); cursor: default; background: var(--mcp-surface-muted); border-color: var(--mcp-border-soft); }
.notif-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  padding: 36px 20px;
  text-align: center;
  color: var(--mcp-text-muted);
  font-size: 13px;
}
.notif-state-icon { font-size: 26px; color: #cbd5e1; }
.notif-state-title { font-size: 14px; font-weight: 600; color: var(--mcp-text-secondary); }
.notif-state-sub { font-size: 12px; color: var(--mcp-text-muted); }
.notif-spinner {
  width: 18px;
  height: 18px;
  border-radius: 50%;
  border: 2px solid var(--mcp-border);
  border-top-color: var(--mcp-primary);
  animation: notif-spin 0.8s linear infinite;
}
@keyframes notif-spin { to { transform: rotate(360deg); } }
.notif-error {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 10px;
  padding: 24px 16px;
  color: var(--mcp-danger);
  font-size: 13px;
}
.notif-retry {
  padding: 5px 12px;
  border: 1px solid var(--mcp-border);
  border-radius: 8px;
  background: var(--mcp-white);
  color: var(--mcp-text);
  font-size: 12px;
  cursor: pointer;
}
.notif-retry:hover { border-color: var(--mcp-primary-border); color: var(--mcp-primary); }
.notif-list {
  max-height: min(430px, calc(100dvh - 190px));
  overflow-y: auto;
  padding: 6px;
}
.notif-item {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 10px 10px 9px;
  border-radius: 10px;
  text-decoration: none;
  transition: background 0.15s ease;
}
.notif-item:hover { background: var(--mcp-surface-hover); }
.notif-item.unread { background: #f4f8ff; }
.notif-item.unread:hover { background: #edf4ff; }
.notif-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  margin-top: 6px;
  flex-shrink: 0;
  background: #94a3b8;
}
.notif-dot.tone-info { background: var(--mcp-primary); }
.notif-dot.tone-success { background: var(--mcp-success); }
.notif-dot.tone-warning { background: var(--mcp-warning); }
.notif-dot.tone-danger { background: var(--mcp-danger); }
.notif-body { display: flex; flex-direction: column; gap: 4px; min-width: 0; flex: 1; }
.notif-row { display: flex; align-items: baseline; justify-content: space-between; gap: 10px; min-width: 0; }
.notif-title {
  font-size: 13px;
  font-weight: 500;
  color: var(--mcp-text);
  line-height: 1.45;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.notif-item.unread .notif-title { font-weight: 600; color: var(--mcp-text-strong); }
.notif-time { flex-shrink: 0; font-size: 11px; color: var(--mcp-text-muted); line-height: 1.4; }
.notif-content {
  font-size: 12px;
  color: var(--mcp-text-muted);
  line-height: 1.5;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.notif-foot {
  padding: 10px 16px;
  border-top: 1px solid var(--mcp-border-soft);
  background: var(--mcp-surface-muted);
  text-align: center;
  font-size: 12.5px;
}
.notif-foot a {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: var(--mcp-primary);
  font-weight: 500;
  text-decoration: none;
}
.notif-foot a:hover { text-decoration: underline; }
.notif-foot a :deep(svg) { font-size: 10px; }

@media (max-width: 520px) {
  .notif-panel {
    position: fixed;
    top: calc(var(--mcp-topbar-h) + 8px);
    left: 12px;
    right: 12px;
    width: auto;
  }
  .notif-list { max-height: min(430px, calc(100dvh - 210px)); }
}
</style>