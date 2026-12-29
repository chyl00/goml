import { ref, onUnmounted, type Ref } from 'vue'
import { getToken, handleAuthExpired } from '@/shared/api/client'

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
  method?: 'GET' | 'POST' // default GET；POST 用于 LLM 流式推理（非幂等，不建议自动重连）
  body?: unknown // POST JSON body
  headers?: Record<string, string>
  reconnectInterval?: number // ms, default 3000
  maxReconnect?: number // default 5；0 表示不自动重连
}

export interface UseSSEReturn {
  connected: Ref<boolean>
  error: Ref<string | null>
  close: () => void
  /** 打开（或切换到）新的 SSE 地址并建立连接，清除旧连接与重连定时器；newBody 用于 POST 切换请求体 */
  open: (newUrl: string, newBody?: unknown) => void
}

/**
 * useSSEStream — 封装 SSE 连接生命周期
 * - 自动解析 data: / event: / id: / retry: 帧（支持多行 data 与 CRLF）
 * - AbortController 取消连接，切址/关闭时丢弃过期响应，避免竞态
 * - 组件卸载自动清理（onUnmounted）
 * - 异常断开自动重连（指数退避），正常流结束不重连
 */
export function useSSEStream(
  url: string,
  options: UseSSEOptions = {},
): UseSSEReturn {
  const { onMessage, onError, onOpen, onClose, reconnectInterval = 3000, maxReconnect = 5 } = options
  const requestMethod = options.method ?? 'GET'
  const extraHeaders = options.headers ?? {}
  let currentBody: unknown = options.body

  const connected = ref(false)
  const error = ref<string | null>(null)
  let controller: AbortController | null = null
  let reconnectCount = 0
  let currentUrl = url
  let reconnectTimer: ReturnType<typeof setTimeout> | null = null
  let manuallyClosed = false

  function stripOneLeadingSpace(value: string): string {
    return value.startsWith(' ') ? value.slice(1) : value
  }

  function parseFrames(buffer: string): { frames: SSEFrame[]; rest: string } {
    const frames: SSEFrame[] = []
    // 统一 CRLF：SSE 规范允许 \r\n 作为行结束
    const normalized = buffer.replace(/\r\n/g, '\n')
    const blocks = normalized.split('\n\n')
    // 最后一段可能不完整，必须返回给调用方拼接到下一次读取
    const rest = blocks.pop() ?? ''

    for (const block of blocks) {
      const frame: SSEFrame = {}
      const lines = block.split('\n')
      for (const line of lines) {
        if (line.startsWith('event:')) frame.event = stripOneLeadingSpace(line.slice(6)).trim()
        else if (line.startsWith('data:')) {
          // SSE 规范：仅移除冒号后的一个前导空格，保留代码/日志中的缩进
          const data = stripOneLeadingSpace(line.slice(5))
          frame.data = frame.data !== undefined ? frame.data + '\n' + data : data
        } else if (line.startsWith('id:')) frame.id = stripOneLeadingSpace(line.slice(3)).trim()
        else if (line.startsWith('retry:')) frame.retry = parseInt(line.slice(6).trim(), 10)
        // 注释行（冒号开头）与未知字段忽略
      }
      if (frame.data !== undefined || frame.event !== undefined) {
        frames.push(frame)
      }
    }

    return { frames, rest }
  }

  async function connect() {
    if (manuallyClosed || !currentUrl) return
    const myController = new AbortController()
    controller = myController
    let reader: ReadableStreamDefaultReader<Uint8Array> | null = null
    let fatal = false

    try {
      const token = getToken()
      const headers: Record<string, string> = {
        Accept: 'text/event-stream',
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
        ...extraHeaders,
      }
      const init: RequestInit = {
        method: requestMethod,
        headers,
        signal: myController.signal,
      }
      if (requestMethod !== 'GET' && currentBody !== undefined) {
        headers['Content-Type'] = 'application/json'
        init.body = JSON.stringify(currentBody)
      }
      const res = await fetch(currentUrl, init)

      // fetch 返回前可能已被 close()/open() 替换，过期响应直接丢弃
      if (manuallyClosed || controller !== myController) return
      if (!res.ok || !res.body) {
        if (res.status === 401 || res.status === 403) {
          // 认证/授权失败重试无意义：停止自动重连；401 清理 token 并跳转登录
          fatal = true
          if (res.status === 401) handleAuthExpired()
        }
        let detail = `SSE HTTP ${res.status}`
        if (!res.ok && typeof res.text === 'function') {
          try {
            const parsed: unknown = JSON.parse(await res.text())
            if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
              const msg = (parsed as { message?: unknown }).message
              if (typeof msg === 'string' && msg.trim()) detail = msg.trim()
            }
          } catch {
            // 错误响应非 JSON 时保留 HTTP 状态描述
          }
        }
        throw new Error(detail)
      }

      connected.value = true
      error.value = null
      reconnectCount = 0
      onOpen?.()

      reader = res.body.getReader()
      const decoder = new TextDecoder()
      let buffer = ''

      while (true) {
        const { done, value } = await reader.read()
        if (manuallyClosed || controller !== myController) return
        if (done) break
        buffer += decoder.decode(value, { stream: true })
        const { frames, rest } = parseFrames(buffer)
        buffer = rest
        for (const frame of frames) {
          if (manuallyClosed || controller !== myController) return
          onMessage?.(frame)
        }
      }
      // 流正常结束：冲刷 decoder 并把最后一帧（若服务器未以空行结束）也交给回调
      buffer += decoder.decode()
      const tail = parseFrames(buffer + '\n\n')
      for (const frame of tail.frames) {
        if (manuallyClosed || controller !== myController) return
        onMessage?.(frame)
      }
      if (controller === myController) {
        controller = null
        connected.value = false
        onClose?.()
      }
    } catch (err) {
      // 主动 close/open 导致的 AbortError 或过期连接异常：静默忽略
      if (manuallyClosed || controller !== myController) return
      controller = null
      connected.value = false
      const msg = err instanceof Error ? err.message : String(err)
      error.value = msg
      onError?.(err instanceof Error ? err : new Error(msg))
      onClose?.()

      // 自动重连（指数退避）；401/403 等鉴权失败不再重试
      if (!fatal && reconnectCount < maxReconnect) {
        reconnectCount++
        const delay = reconnectInterval * Math.pow(2, reconnectCount - 1)
        reconnectTimer = setTimeout(() => {
          reconnectTimer = null
          if (!manuallyClosed) connect()
        }, delay)
      }
    } finally {
      if (reader) {
        try {
          reader.releaseLock()
        } catch {
          // 流已被取消时 releaseLock 可能抛错，忽略即可
        }
      }
    }
  }

  function close() {
    const wasActive = connected.value || controller !== null || reconnectTimer !== null
    manuallyClosed = true
    if (reconnectTimer) {
      clearTimeout(reconnectTimer)
      reconnectTimer = null
    }
    if (controller) {
      const active = controller
      controller = null
      active.abort()
    }
    connected.value = false
    if (wasActive) onClose?.()
  }

  function open(newUrl: string, newBody?: unknown) {
    // 切址：先彻底关闭旧连接（含重连定时器），再以新地址重建
    close()
    currentUrl = newUrl
    if (newBody !== undefined) currentBody = newBody
    manuallyClosed = false
    reconnectCount = 0
    error.value = null
    connect()
  }

  onUnmounted(() => {
    close()
  })

  // 初始连接（url 为空时由调用方后续通过 open 指定，避免空地址请求）
  if (currentUrl) connect()

  return { connected, error, close, open }
}