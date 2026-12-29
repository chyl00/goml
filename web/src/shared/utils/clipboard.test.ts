import { afterEach, describe, expect, it, vi } from 'vitest'
import { copyToClipboard } from './clipboard'

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('copyToClipboard', () => {
  it('安全上下文优先调用 Clipboard API', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    const fallbackCopy = vi.fn().mockReturnValue(true)
    const ok = await copyToClipboard('hello', { secureContext: true, clipboard: { writeText }, fallbackCopy })
    expect(ok).toBe(true)
    expect(writeText).toHaveBeenCalledWith('hello')
    expect(fallbackCopy).not.toHaveBeenCalled()
  })

  it('非安全上下文跳过 Clipboard API 直接兜底', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    const fallbackCopy = vi.fn().mockReturnValue(true)
    const ok = await copyToClipboard('code', { secureContext: false, clipboard: { writeText }, fallbackCopy })
    expect(ok).toBe(true)
    expect(writeText).not.toHaveBeenCalled()
    expect(fallbackCopy).toHaveBeenCalledWith('code')
  })

  it('Clipboard API 拒绝后降级兜底', async () => {
    const writeText = vi.fn().mockRejectedValue(new Error('NotAllowedError'))
    const fallbackCopy = vi.fn().mockReturnValue(true)
    const ok = await copyToClipboard('code', { secureContext: true, clipboard: { writeText }, fallbackCopy })
    expect(ok).toBe(true)
    expect(fallbackCopy).toHaveBeenCalledWith('code')
  })

  it('兜底失败时返回 false', async () => {
    const ok = await copyToClipboard('code', { secureContext: false, fallbackCopy: () => false })
    expect(ok).toBe(false)
  })

  it('默认兜底通过隐藏 textarea 执行 execCommand copy 并清理节点', async () => {
    const remove = vi.fn()
    const textarea = {
      value: '',
      style: {} as Record<string, string>,
      setAttribute: vi.fn(),
      focus: vi.fn(),
      select: vi.fn(),
      setSelectionRange: vi.fn(),
      remove,
    }
    const appendChild = vi.fn()
    const execCommand = vi.fn().mockReturnValue(true)
    vi.stubGlobal('document', {
      body: { appendChild },
      activeElement: null,
      createElement: vi.fn().mockReturnValue(textarea),
      execCommand,
    })
    const ok = await copyToClipboard('long code', { secureContext: false })
    expect(ok).toBe(true)
    expect(appendChild).toHaveBeenCalledWith(textarea)
    expect(textarea.value).toBe('long code')
    expect(execCommand).toHaveBeenCalledWith('copy')
    expect(remove).toHaveBeenCalled()
  })
})
