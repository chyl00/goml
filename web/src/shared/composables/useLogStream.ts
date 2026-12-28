import { ref, watch } from 'vue'
import { useSSEStream } from './useSSEStream'

// 日志流弹窗状态机：封装 useSSEStream 的日志累积、loading/error、重试与关闭清理。
// 任务日志、训练日志（按 rank）复用同一套状态逻辑。
export function useLogStream() {
  const logs = ref('')
  const open = ref(false)
  const loading = ref(false)
  const error = ref<string | null>(null)
  const url = ref('')

  const { close: sseClose, open: sseOpen } = useSSEStream('', {
    onMessage: (frame) => {
      if (frame.data) {
        logs.value += frame.data + '\n'
        loading.value = false
      }
    },
    onError: (err) => {
      error.value = err.message
      loading.value = false
    },
    onOpen: () => { error.value = null },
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