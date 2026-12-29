<script setup lang="ts">
// 统一日志查看器：自动跟随最新日志、用户上滚时暂停、复制/下载、错误重试。
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { CopyOutlined, DownloadOutlined, VerticalAlignBottomOutlined } from '@ant-design/icons-vue'
import { copyToClipboard } from '@/shared/utils/clipboard'
import message from '@/shared/utils/message'

const props = withDefaults(defineProps<{
  logs: string
  loading?: boolean
  error?: string | null
  emptyText?: string
  loadingText?: string
  filename?: string
  maxHeight?: number
}>(), {
  loading: false,
  error: null,
  emptyText: '暂无日志输出',
  loadingText: '正在连接日志流…',
  filename: 'logs.txt',
  maxHeight: 440,
})

const emit = defineEmits<{ (e: 'retry'): void }>()

const scroller = ref<HTMLElement | null>(null)
const following = ref(true)
const copied = ref(false)
let copiedTimer: ReturnType<typeof setTimeout> | null = null

function scrollToBottom(behavior: ScrollBehavior = 'auto') {
  void nextTick(() => {
    const el = scroller.value
    if (el) el.scrollTo({ top: el.scrollHeight, behavior })
  })
}

function onScroll() {
  const el = scroller.value
  if (!el) return
  following.value = el.scrollHeight - el.scrollTop - el.clientHeight <= 24
}

function resumeFollowing() {
  following.value = true
  scrollToBottom('smooth')
}

watch(
  () => props.logs,
  () => {
    if (following.value) scrollToBottom()
  },
)

async function copyLogs() {
  if (!props.logs) return
  const ok = await copyToClipboard(props.logs)
  if (!ok) {
    message.error('复制失败，请手动选择日志文本复制')
    return
  }
  copied.value = true
  message.success('日志已复制')
  if (copiedTimer) clearTimeout(copiedTimer)
  copiedTimer = setTimeout(() => { copied.value = false }, 2000)
}

function downloadLogs() {
  if (!props.logs) return
  const safeName = (props.filename || 'logs.txt').replace(/[^\w.-]+/g, '_')
  const blob = new Blob(['\ufeff' + props.logs], { type: 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = safeName
  document.body.appendChild(link)
  link.click()
  link.remove()
  URL.revokeObjectURL(url)
}

onBeforeUnmount(() => {
  if (copiedTimer) clearTimeout(copiedTimer)
})
</script>

<template>
  <div class="log-viewer">
    <div class="log-viewer-bar">
      <div class="log-viewer-extra"><slot name="toolbar" /></div>
      <div class="log-viewer-actions">
        <span v-if="logs && !following" class="log-follow-state">已暂停自动滚动</span>
        <a-button v-if="logs && !following" size="small" type="link" @click="resumeFollowing">
          <VerticalAlignBottomOutlined aria-hidden="true" /> 回到底部
        </a-button>
        <a-button size="small" :disabled="!logs" @click="copyLogs">
          <CopyOutlined aria-hidden="true" /> {{ copied ? '已复制' : '复制' }}
        </a-button>
        <a-button size="small" :disabled="!logs" @click="downloadLogs">
          <DownloadOutlined aria-hidden="true" /> 下载
        </a-button>
      </div>
    </div>
    <div v-if="error" class="log-viewer-error" role="alert">
      <a-alert type="error" show-icon :message="error" :closable="false" />
      <a-button size="small" @click="emit('retry')">重试</a-button>
    </div>
    <div
      ref="scroller"
      class="log-viewer-body"
      :style="{ maxHeight: `${maxHeight}px` }"
      @scroll.passive="onScroll"
    >
      <div v-if="loading && !logs" class="log-viewer-empty">{{ loadingText }}</div>
      <pre v-else-if="logs" class="log-viewer-text">{{ logs }}</pre>
      <div v-else class="log-viewer-empty">{{ error ? '日志流连接失败' : emptyText }}</div>
    </div>
  </div>
</template>

<style scoped>
.log-viewer { display: flex; flex-direction: column; gap: var(--space-2); }
.log-viewer-bar { display: flex; align-items: center; justify-content: space-between; gap: var(--space-2); flex-wrap: wrap; }
.log-viewer-extra { flex: 1; min-width: 0; }
.log-viewer-actions { display: flex; align-items: center; gap: var(--space-1-5); margin-left: auto; }
.log-follow-state { font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.log-viewer-error { display: flex; align-items: flex-start; gap: var(--space-2); }
.log-viewer-error :deep(.ant-alert) { flex: 1; }
.log-viewer-body {
  min-height: 200px;
  overflow: auto;
  border-radius: 8px;
  background: var(--mcp-code-bg);
  color: #e2e8f0;
  padding: 12px 16px;
}
.log-viewer-text {
  margin: 0;
  font-family: var(--font-mono);
  font-size: 12.5px;
  line-height: 1.6;
  white-space: pre-wrap;
  word-break: break-word;
}
.log-viewer-empty {
  padding: 56px 0;
  text-align: center;
  color: #94a3b8;
  font-size: 13px;
}
</style>
