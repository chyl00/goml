import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

// 捕获 onUnmounted 钩子，在 node 测试环境模拟组件卸载（无需 DOM）
const hooks = vi.hoisted(() => ({ onUnmounted: null as null | (() => void) }))
vi.mock('vue', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue')>()
  return {
    ...actual,
    onUnmounted: (fn: () => void) => {
      hooks.onUnmounted = fn
    },
  }
})

import { useSSEStream, type SSEFrame } from './useSSEStream'

const encoder = new TextEncoder()

function streamBody(chunks: string[]) {
  return new ReadableStream<Uint8Array>({
    start(controller) {
      for (const chunk of chunks) controller.enqueue(encoder.encode(chunk))
      controller.close()
    },
  })
}

function sseResponse(chunks: string[], status = 200) {
  return {
    ok: status < 400,
    status,
    body: streamBody(chunks),
  } as unknown as Response
}

function pendingBody() {
  return {
    getReader: () => ({
      read: () => new Promise<{ done: boolean; value?: Uint8Array }>(() => {}),
      releaseLock: () => {},
    }),
  } as unknown as ReadableStream<Uint8Array>
}

describe('useSSEStream', () => {
  beforeEach(() => {
    hooks.onUnmounted = null
    vi.stubGlobal('localStorage', {
      getItem: () => 'tok-sse',
      setItem: () => {},
      removeItem: () => {},
    })
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('解析 data/event/id/multiline/CRLF 帧并处理跨 chunk 拼接，正常结束后关闭且不重连', async () => {
    const chunks = [
      ': keep-alive\r\n\r\ndata: line-1\r\n\r\nevent: progress\ndata: loss=0.12\n\n',
      'data: epoch=1\nid: 7\n\ndata: tail-without-blank-line',
    ]
    const fetchMock = vi.fn().mockResolvedValue(sseResponse(chunks))
    vi.stubGlobal('fetch', fetchMock)
    const frames: SSEFrame[] = []
    const onOpen = vi.fn()
    const onClose = vi.fn()
    const onError = vi.fn()
    const sse = useSSEStream('/api/v1/training-jobs/t1/logs', {
      onMessage: (f) => frames.push(f),
      onOpen,
      onClose,
      onError,
    })

    await vi.waitFor(() => expect(onClose).toHaveBeenCalledTimes(1))
    expect(onOpen).toHaveBeenCalledTimes(1)
    expect(onError).not.toHaveBeenCalled()
    expect(frames).toEqual([
      { data: 'line-1' },
      { event: 'progress', data: 'loss=0.12' },
      { data: 'epoch=1', id: '7' },
      { data: 'tail-without-blank-line' },
    ])
    expect(sse.connected.value).toBe(false)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/training-jobs/t1/logs',
      expect.objectContaining({
        method: 'GET',
        headers: expect.objectContaining({
          Accept: 'text/event-stream',
          Authorization: 'Bearer tok-sse',
        }),
      }),
    )
  })

  it('异常断开后按指数退避自动重连，重连成功恢复 connected=true', async () => {
    vi.useFakeTimers()
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(sseResponse([], 503))
      .mockResolvedValueOnce({ ok: true, status: 200, body: pendingBody() } as unknown as Response)
    vi.stubGlobal('fetch', fetchMock)
    const errors: string[] = []
    const sse = useSSEStream('/api/v1/logs', {
      onError: (e) => errors.push(e.message),
      reconnectInterval: 10,
      maxReconnect: 2,
    })

    await vi.advanceTimersByTimeAsync(0)
    expect(errors).toEqual(['SSE HTTP 503'])
    expect(sse.error.value).toBe('SSE HTTP 503')
    expect(sse.connected.value).toBe(false)
    expect(fetchMock).toHaveBeenCalledTimes(1)

    await vi.advanceTimersByTimeAsync(10)
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(sse.connected.value).toBe(true)
    expect(sse.error.value).toBeNull()
    sse.close()
  })

  it('超过 maxReconnect 后停止重连', async () => {
    vi.useFakeTimers()
    const fetchMock = vi.fn().mockRejectedValue(new Error('network down'))
    vi.stubGlobal('fetch', fetchMock)
    const onError = vi.fn()
    useSSEStream('/api/v1/logs', { onError, reconnectInterval: 10, maxReconnect: 2 })

    await vi.waitFor(() => expect(onError).toHaveBeenCalledTimes(1))
    await vi.advanceTimersByTimeAsync(10)
    await vi.waitFor(() => expect(onError).toHaveBeenCalledTimes(2))
    await vi.advanceTimersByTimeAsync(20)
    await vi.waitFor(() => expect(onError).toHaveBeenCalledTimes(3))
    await vi.advanceTimersByTimeAsync(200)
    expect(fetchMock).toHaveBeenCalledTimes(3)
  })

  it('close() 通过 AbortController 中止连接、清理重连定时器并触发一次 onClose', async () => {
    vi.useFakeTimers()
    const signals: AbortSignal[] = []
    const fetchMock = vi.fn().mockImplementation((_url: string, init: RequestInit) => {
      if (init.signal) signals.push(init.signal)
      return Promise.resolve({ ok: true, status: 200, body: pendingBody() } as unknown as Response)
    })
    vi.stubGlobal('fetch', fetchMock)
    const onClose = vi.fn()
    const sse = useSSEStream('/api/v1/logs', { onClose, reconnectInterval: 10, maxReconnect: 2 })

    await vi.waitFor(() => expect(sse.connected.value).toBe(true))
    expect(signals[0].aborted).toBe(false)
    sse.close()
    expect(signals[0].aborted).toBe(true)
    expect(sse.connected.value).toBe(false)
    expect(onClose).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(100)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('open() 切换地址时关闭旧连接并以新地址重建', async () => {
    vi.useFakeTimers()
    const fetchMock = vi.fn().mockImplementation(() =>
      Promise.resolve({ ok: true, status: 200, body: pendingBody() } as unknown as Response),
    )
    vi.stubGlobal('fetch', fetchMock)
    const sse = useSSEStream('', { reconnectInterval: 10 })
    expect(fetchMock).not.toHaveBeenCalled()

    sse.open('/api/v1/tasks/t1/logs')
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    expect(sse.connected.value).toBe(true)

    sse.open('/api/v1/training-jobs/j1/logs?rank=1')
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/tasks/t1/logs')
    expect(fetchMock.mock.calls[1][0]).toBe('/api/v1/training-jobs/j1/logs?rank=1')
    sse.close()
  })

  it('onUnmounted 钩子自动关闭活动连接', async () => {
    vi.useFakeTimers()
    const signals: AbortSignal[] = []
    const fetchMock = vi.fn().mockImplementation((_url: string, init: RequestInit) => {
      if (init.signal) signals.push(init.signal)
      return Promise.resolve({ ok: true, status: 200, body: pendingBody() } as unknown as Response)
    })
    vi.stubGlobal('fetch', fetchMock)
    const sse = useSSEStream('/api/v1/logs')
    await vi.waitFor(() => expect(sse.connected.value).toBe(true))
    expect(hooks.onUnmounted).toBeTypeOf('function')
    hooks.onUnmounted?.()
    expect(signals[0].aborted).toBe(true)
    expect(sse.connected.value).toBe(false)
  })

  it('POST 模式发送 JSON body、自定义请求头，并用 error 帧数据结束流', async () => {
    const fetchMock = vi.fn().mockResolvedValue(sseResponse([
      'event: delta\ndata: {"content":"hi"}\n\n',
      'event: done\ndata: {"content":"hi"}\n\n',
    ]))
    vi.stubGlobal('fetch', fetchMock)
    const frames: SSEFrame[] = []
    const onClose = vi.fn()
    const sse = useSSEStream('', {
      method: 'POST',
      maxReconnect: 0,
      headers: { 'X-Trace': 't1' },
      onMessage: (f) => frames.push(f),
      onClose,
    })
    sse.open('/api/v1/inference/playground/stream', { model: 'qwen-plus', messages: [{ role: 'user', content: 'hi' }] })
    await vi.waitFor(() => expect(onClose).toHaveBeenCalledTimes(1))
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/inference/playground/stream',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ model: 'qwen-plus', messages: [{ role: 'user', content: 'hi' }] }),
        headers: expect.objectContaining({
          Accept: 'text/event-stream',
          'Content-Type': 'application/json',
          'X-Trace': 't1',
          Authorization: 'Bearer tok-sse',
        }),
      }),
    )
    expect(frames.map((f) => f.event)).toEqual(['delta', 'done'])
  })

  it('支持 post body 时无自动重连（maxReconnect=0）', async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: false, status: 400, body: null, text: async () => JSON.stringify({ code: 400, message: 'model is required' }) } as unknown as Response)
    vi.stubGlobal('fetch', fetchMock)
    const onError = vi.fn()
    const sse = useSSEStream('', { method: 'POST', maxReconnect: 0, onError })
    sse.open('/api/v1/inference/playground/stream', {})
    await vi.waitFor(() => expect(onError).toHaveBeenCalledTimes(1))
    expect(onError.mock.calls[0][0].message).toBe('model is required')
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(sse.error.value).toBe('model is required')
  })
})
