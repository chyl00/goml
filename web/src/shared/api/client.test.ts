import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, TOKEN_KEY, downloadFile, parseDispositionFilename } from './client'

// client.ts 依赖 localStorage/window/fetch；在 node 环境统一 stub（仅测试内，不改业务码）
const store = new Map<string, string>()
const stubs: Array<() => void> = []

function stubGlobals() {
  vi.stubGlobal('localStorage', {
    getItem: (k: string) => store.get(k) ?? null,
    setItem: (k: string, v: string) => store.set(k, v),
    removeItem: (k: string) => store.delete(k),
  })
  const reload = vi.fn()
  vi.stubGlobal('window', { location: { reload, pathname: '/web/tasks', href: '' } })
  stubs.push(() => {
    vi.unstubAllGlobals()
    store.clear()
  })
}

function jsonResponse(body: unknown, status = 200) {
  return {
    ok: status < 400,
    status,
    json: async () => body,
  } as unknown as Response
}

describe('api client', () => {
  beforeEach(() => {
    stubGlobals()
  })
  afterEach(() => stubs.forEach((u) => u()))

  it('成功 envelope 返回 data', async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse({ code: 0, message: 'ok', data: { id: 1 } }))
    vi.stubGlobal('fetch', fetchMock)
    const { api } = await import('./client')
    const data = await api.get<{ id: number }>('/tasks/abc')
    expect(data).toEqual({ id: 1 })
    expect(fetchMock).toHaveBeenCalledWith('/api/v1/tasks/abc', expect.objectContaining({ method: 'GET' }))
  })

  it('携带 Bearer token', async () => {
    store.set(TOKEN_KEY, 'tok123')
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse({ code: 0, data: null }))
    vi.stubGlobal('fetch', fetchMock)
    const { api } = await import('./client')
    await api.get('/x')
    const [, init] = fetchMock.mock.calls[0]
    expect((init as RequestInit).headers).toMatchObject({ Authorization: 'Bearer tok123' })
  })

  it('非 0 code 抛 ApiError(code, message)', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse({ code: 404, message: '任务不存在' })))
    const { api } = await import('./client')
    await expect(api.get('/x')).rejects.toMatchObject({ code: 404, message: '任务不存在' })
  })

  it('优先解析后端统一 msg 字段（data:null 错误响应）', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse({ code: 400, msg: '用户名已被使用', data: null }, 400)))
    const { api } = await import('./client')
    await expect(api.get('/x')).rejects.toMatchObject({ code: 400, message: '用户名已被使用' })
  })

  it('401 清 token 并抛登录过期', async () => {
    store.set(TOKEN_KEY, 'old')
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(jsonResponse({ code: 401, message: 'expired' }, 401)))
    const { api } = await import('./client')
    await expect(api.get('/x')).rejects.toMatchObject({ code: 401 })
    expect(store.has(TOKEN_KEY)).toBe(false)
  })

  it('网络异常抛 ApiError(-1)', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('failed')))
    const { api } = await import('./client')
    await expect(api.get('/x')).rejects.toMatchObject({ code: -1 })
  })

  it('响应非 JSON 抛解析失败', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ status: 500, json: async () => { throw new Error('bad') } } as unknown as Response))
    const { api } = await import('./client')
    await expect(api.get('/x')).rejects.toMatchObject({ code: 500 })
  })

  it('POST/PUT/DELETE body 序列化', async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse({ code: 0, data: {} }))
    vi.stubGlobal('fetch', fetchMock)
    const { api } = await import('./client')
    await api.post('/tasks', { a: 1 })
    await api.put('/tasks/1', { b: 2 })
    await api.del('/tasks/1')
    const post = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(post[1].method).toBe('POST')
    expect(post[1].body).toBe(JSON.stringify({ a: 1 }))
    const del = fetchMock.mock.calls[2] as unknown as [string, RequestInit]
    expect(del[1].method).toBe('DELETE')
  })

  it('解析 Content-Disposition 文件名（普通与 RFC 5987）', () => {
    expect(parseDispositionFilename('attachment; filename="export-1.zip"')).toBe('export-1.zip')
    expect(parseDispositionFilename("attachment; filename*=UTF-8''%E5%AF%BC%E5%87%BA.zip")).toBe('导出.zip')
    expect(parseDispositionFilename('')).toBe('')
  })

  it('downloadFile 带 Bearer 下载并触发保存', async () => {
    store.set(TOKEN_KEY, 'tok')
    const click = vi.fn()
    const remove = vi.fn()
    const appendChild = vi.fn()
    const anchor = { href: '', download: '', click, remove }
    vi.stubGlobal('document', { body: { appendChild }, createElement: () => anchor })
    vi.stubGlobal('URL', { createObjectURL: vi.fn(() => 'blob:x'), revokeObjectURL: vi.fn() })
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      headers: { get: (k: string) => (k.toLowerCase() === 'content-disposition' ? 'attachment; filename="export-1.zip"' : null) },
      blob: async () => new Blob(['zip-bytes']),
    })
    vi.stubGlobal('fetch', fetchMock)
    stubs.push(() => vi.unstubAllGlobals())
    const name = await downloadFile('/exports/e1/download', 'fallback.zip')
    expect(name).toBe('export-1.zip')
    expect(fetchMock).toHaveBeenCalledWith('/api/v1/exports/e1/download', expect.objectContaining({ method: 'GET' }))
    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(init.headers).toMatchObject({ Authorization: 'Bearer tok' })
    expect(appendChild).toHaveBeenCalledWith(anchor)
    expect(anchor.download).toBe('export-1.zip')
    expect(click).toHaveBeenCalled()
    expect(remove).toHaveBeenCalled()
  })

  it('downloadFile 对错误响应抛 ApiError（解析 envelope 错误信息）', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
      ok: false,
      status: 422,
      headers: { get: () => null },
      json: async () => ({ code: 422, message: 'export job is not completed' }),
    }))
    const { downloadFile: dl } = await import('./client')
    await expect(dl('/exports/e1/download')).rejects.toMatchObject({ code: 422, message: 'export job is not completed' })
  })
})
