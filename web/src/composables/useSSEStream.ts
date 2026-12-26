import { ref, onUnmounted, type Ref } from 'vue'
import { getToken } from '@/api/client'

export interface SSEFrame {
  event?: string
  data?: string
  id?: string
  retry?: number
}

export interface UseSSEOptions {
  onMessage?: (frame: SSEFrame) => void
  onError?: (err: Error) => void
  onOpen?: () => void
  onClose?: () => void
  reconnectInterval?: number // ms, default 3000
  maxReconnect?: number // default 5
}

export interface UseSSEReturn {
  connected: Ref<boolean>
  error: Ref<string | null>
  close: () => void
}

/**
 * useSSEStream — 封装 SSE 连接生命周期
 * - 自动解析 data: 帧（支持多行 data 字段）
 * - AbortController 取消连接
 * - 组件卸载自动清理
 * - 自动重连（指数退避）
 */
export function useSSEStream(
  url: string,
  options: UseSSEOptions = {}
): UseSSEReturn {
  const { onMessage, onError, onOpen, onClose, reconnectInterval = 3000, maxReconnect = 5 } = options

  const connected = ref(false)
  const error = ref<string | null>(null)
  let controller: AbortController | null = null
  let reconnectCount = 0
  let reconnectTimer: ReturnType<typeof setTimeout> | null = null
  let manuallyClosed = false

  function parseFrames(buffer: string): SSEFrame[] {
    const frames: SSEFrame[] = []
    const blocks = buffer.split('\n\n')
    // 最后一段可能不完整，留给下次
    const remainder = blocks.pop() ?? ''

    for (const block of blocks) {
      const frame: SSEFrame = {}
      const lines = block.split('\n')
      for (const line of lines) {
        if (line.startsWith('event:')) frame.event = line.slice(6).trim()
        else if (line.startsWith('data:')) {
          const data = line.slice(5).trim()
          frame.data = frame.data ? frame.data + '\n' + data : data
        }
        else if (line.startsWith('id:')) frame.id = line.slice(4).trim()
        else if (line.startsWith('retry:')) frame.retry = parseInt(line.slice(6).trim(), 10)
        // 注释行（冒号开头）忽略
      }
      if (frame.data !== undefined || frame.event !== undefined) {
        frames.push(frame)
      }
    }

    return frames
  }

  async function connect() {
    if (manuallyClosed) return
    controller = new AbortController()

    try {
      const token = getToken()
      const res = await fetch(url, {
        method: 'GET',
        headers: {
          Accept: 'text/event-stream',
          ...(token ? { Authorization: `Bearer ${token}` } : {}),
        },
        signal: controller.signal,
      })

      if (!res.ok || !res.body) {
        throw new Error(`SSE HTTP ${res.status}`)
      }

      connected.value = true
      error.value = null
      reconnectCount = 0
      onOpen?.()

      const reader = res.body.getReader()
      const decoder = new TextDecoder()
      let buffer = ''

      try {
        while (true) {
          const { done, value } = await reader.read()
          if (done) break
          buffer += decoder.decode(value, { stream: true })
          const frames = parseFrames(buffer)
          buffer = ''
          for (const frame of frames) {
            onMessage?.(frame)
          }
        }
      } finally {
        reader.releaseLock()
      }
    } catch (err) {
      if (manuallyClosed) return
      connected.value = false
      const msg = err instanceof Error ? err.message : String(err)
      error.value = msg
      onError?.(err instanceof Error ? err : new Error(msg))
      onClose?.()

      // 自动重连
      if (reconnectCount < maxReconnect) {
        reconnectCount++
        const delay = reconnectInterval * Math.pow(2, reconnectCount - 1)
        reconnectTimer = setTimeout(() => connect(), delay)
      }
    }
  }

  function close() {
    manuallyClosed = true
    if (reconnectTimer) {
      clearTimeout(reconnectTimer)
      reconnectTimer = null
    }
    if (controller) {
      controller.abort()
      controller = null
    }
    connected.value = false
    onClose?.()
  }

  onUnmounted(() => {
    close()
  })

  // 初始连接
  connect()

  return { connected, error, close }
}
