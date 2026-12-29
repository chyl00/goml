import { ref, watch } from 'vue'
import { useSSEStream } from './useSSEStream'

// 日志流弹窗状态机：封装 useSSEStream 的日志累积、loading/error、重试与关闭清理。
// 任务日志、训练日志（按 rank）复用同一套状态逻辑。
// 单次展示最多保留最近 512K 字符，避免长训练流持续追加拖垮浏览器内存。
export const MAX_LOG_CHARS = 512 * 1024
const TRUNCATED_PREFIX = '[日志过长，已截断较早内容，仅保留最近约 512KB]\n'

export function useLogStream() {
  const logs = ref('')
  const open = ref(false)
  const loading = ref(false)
  const error = ref<string | null>(null)
  const url = ref('')

  const { close: sseClose, open: sseOpen } = useSSEStream('', {
    onMessage: (frame) => {
      if (frame.data) {
        let next = logs.value + frame.data + '\n'
        if (next.length > MAX_LOG_CHARS) {
          next = TRUNCATED_PREFIX + next.slice(next.length - MAX_LOG_CHARS)
        }
        logs.value = next
        loading.value = false
      }
    },
    onError: (err) => {
      error.value = err.message
      loading.value = false
    },
    onOpen: () => { error.value = null },
    // 正常结束/断开时结束 loading，避免零日志流一直停留在“正在连接”
    onClose: () => { loading.value = false },
  })

  watch(open, (visible) => {
    if (!visible) {
      sseClose()
      loading.value = false
    }
  })

  function start(nextUrl: string) {
    url.value = nextUrl
    open.value = true
    loading.value = true
    logs.value = ''
    error.value = null
    // 切址时 useSSEStream 内部会关闭旧连接并重建
    sseOpen(nextUrl)
  }

  function close() {
    open.value = false
    sseClose()
    loading.value = false
  }

  function retry() {
    if (url.value) start(url.value)
  }

  return { logs, open, loading, error, start, close, retry }
}