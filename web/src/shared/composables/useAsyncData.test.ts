import { describe, expect, it, vi } from 'vitest'

vi.mock('ant-design-vue', () => ({
  message: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}))

import { useAsyncData } from './useAsyncData'

describe('useAsyncData', () => {
  it('成功时写入数据，失败时写入 error 且不抛出', async () => {
    let calls = 0
    const { data, loading, error, reload } = useAsyncData(
      async () => {
        calls++
        if (calls === 2) throw { code: 500, message: '服务异常' }
        return { count: 1 }
      },
      { count: 0 },
      { notify: false },
    )
    await reload()
    expect(data.value).toEqual({ count: 1 })
    expect(error.value).toBe('')
    expect(loading.value).toBe(false)

    await reload()
    expect(data.value).toEqual({ count: 1 })
    expect(error.value).toBe('服务异常')
    expect(loading.value).toBe(false)
  })
})