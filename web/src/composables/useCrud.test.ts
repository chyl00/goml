import { describe, expect, it, vi } from 'vitest'

// 隔离 ant-design-vue（不引入真实组件/单例，避免 node 环境 DOM 依赖）
vi.mock('ant-design-vue', () => ({
  message: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
  Modal: { confirm: vi.fn() },
}))

import { useList, useConfirm, withSubmit } from './useCrud'
import { ApiError } from '@/api/client'
import { message, Modal } from 'ant-design-vue'

describe('useList', () => {
  it('成功加载数据', async () => {
    const { loading, data, reload } = useList(async () => [{ id: 1 }])
    const p = reload(10)
    expect(loading.value).toBe(true)
    await p
    expect(data.value).toEqual([{ id: 1 }])
    expect(loading.value).toBe(false)
  })

  it('加载失败：toast 错误 + data 清空 + error 记录', async () => {
    const { data, error, reload } = useList(async () => {
      throw new ApiError(500, '内部错误')
    })
    await reload()
    expect(data.value).toEqual([])
    expect(error.value).toBe('内部错误')
    expect(message.error).toHaveBeenCalledWith('内部错误')
  })

  it('非 ApiError 失败使用默认文案', async () => {
    const { error, reload } = useList(async () => {
      throw new Error('boom')
    })
    await reload()
    expect(error.value).toBe('加载失败')
  })
})

describe('withSubmit', () => {
  it('成功路径：fn 执行 + loading 复位', async () => {
    const loading = { value: false }
    const fn = vi.fn(async () => {})
    await withSubmit(loading, fn)
    expect(fn).toHaveBeenCalled()
    expect(loading.value).toBe(false)
  })

  it('失败路径：toast 错误 + loading 复位（不抛出）', async () => {
    const loading = { value: false }
    const fn = vi.fn(async () => {
      throw new ApiError(404, '不存在')
    })
    await expect(withSubmit(loading, fn)).resolves.toBeUndefined()
    expect(message.error).toHaveBeenCalledWith('不存在')
    expect(loading.value).toBe(false)
  })
})

describe('useConfirm', () => {
  it('返回确认函数并调用 Modal.confirm（高危 danger）', async () => {
    const confirm = useConfirm()
    const fn = vi.fn()
    await confirm('删除任务', '确定删除？', fn)
    expect(Modal.confirm).toHaveBeenCalledWith(
      expect.objectContaining({ title: '删除任务', okText: '确认', okButtonProps: { danger: true } }),
    )
    // onOk 回调执行 fn + 成功提示
    const opts = (Modal.confirm as ReturnType<typeof vi.fn>).mock.calls[0][0] as { onOk: () => Promise<void> }
    await opts.onOk()
    expect(fn).toHaveBeenCalled()
  })
})
