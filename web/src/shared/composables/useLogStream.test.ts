import { describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'

const mocks = vi.hoisted(() => ({
  opts: null as null | {
    onMessage: (f: { data: string }) => void
    onError: (e: { message: string }) => void
    onOpen: () => void
    onClose: () => void
  },
  open: vi.fn(),
  close: vi.fn(),
}))

vi.mock('./useSSEStream', () => ({
  useSSEStream: (_url: string, options: typeof mocks.opts) => {
    mocks.opts = options
    return { open: mocks.open, close: mocks.close }
  },
}))

import { MAX_LOG_CHARS, useLogStream } from './useLogStream'

describe('useLogStream', () => {
  it('start 打开并清空状态，消息累积与错误/重试/关闭清理正常', async () => {
    const s = useLogStream()
    s.start('/api/v1/tasks/t1/logs')
    expect(s.open.value).toBe(true)
    expect(s.loading.value).toBe(true)
    expect(mocks.open).toHaveBeenLastCalledWith('/api/v1/tasks/t1/logs')

    mocks.opts!.onMessage({ data: 'line-1' })
    mocks.opts!.onMessage({ data: 'line-2' })
    expect(s.logs.value).toBe('line-1\nline-2\n')
    expect(s.loading.value).toBe(false)

    mocks.opts!.onError({ message: 'stream failed' })
    expect(s.error.value).toBe('stream failed')
    expect(s.loading.value).toBe(false)

    s.retry()
    expect(s.logs.value).toBe('')
    expect(mocks.open).toHaveBeenCalledTimes(2)

    // 正常关闭/流结束：from loading 状态收敛，不残留加载动画
    s.loading.value = true
    mocks.opts!.onClose()
    expect(s.loading.value).toBe(false)

    s.close()
    await nextTick()
    expect(s.open.value).toBe(false)
    expect(mocks.close).toHaveBeenCalled()
  })

  it('日志过长时截断旧内容并保留尾部与提示', () => {
    const s = useLogStream()
    s.start('/api/v1/tasks/t1/logs')
    mocks.opts!.onMessage({ data: 'a'.repeat(MAX_LOG_CHARS + 256) })
    mocks.opts!.onMessage({ data: 'latest-line' })
    expect(s.logs.value.startsWith('[日志过长，已截断较早内容')).toBe(true)
    expect(s.logs.value.endsWith('latest-line\n')).toBe(true)
    expect(s.logs.value.length).toBeLessThan(MAX_LOG_CHARS + 128)
  })
})