import { describe, expect, it, vi } from 'vitest'

// 隔离 ant-design-vue（不引入真实组件/单例，避免 node 环境 DOM 依赖）
vi.mock('@/shared/utils/message', () => ({
  default: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
}))
vi.mock('ant-design-vue/es/modal', () => ({
  default: { confirm: vi.fn() },
}))

import { useList, useConfirm, confirmDialog, withSubmit } from './useCrud'
import { ApiError } from '@/shared/api/client'
import message from '@/shared/utils/message'
import Modal from 'ant-design-vue/es/modal'

describe('useList', () => {
  it('成功加载数据', async () => {
    const { loading, data, reload } = useList(async () => [{ id: 1 }])
    const p = reload(10)
    expect(loading.value).toBe(true)
    await p
    expect(data.value).toEqual([{ id: 1 }])
    expect(loading.value).toBe(false)
  })

  it('defaultLimit 作为 reload() 的默认拉取上限', async () => {
    const fetcher = vi.fn(async () => [])
    const { reload } = useList(fetcher, { defaultLimit: 200 })
    await reload()
    expect(fetcher).toHaveBeenCalledWith(200)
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

  it('silent 刷新失败不清空数据、不弹 toast、不闪 loading', async () => {
    const fetcher = vi.fn(async () => {
      throw new ApiError(500, '后台失败')
    })
    const { data, loading, reload } = useList<{ id: number }>(fetcher)
    data.value = [{ id: 1 }]
    await reload({ silent: true })
    expect(fetcher).toHaveBeenCalledWith(50)
    expect(data.value).toEqual([{ id: 1 }])
    expect(loading.value).toBe(false)
  })

  it('模板 @click 传入事件对象时 limit 回退 50', async () => {
    const fetcher = vi.fn(async () => [])
    const { reload } = useList(fetcher)
    await reload({ type: 'click' } as unknown as number)
    expect(fetcher).toHaveBeenCalledWith(50)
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

  it('失败路径：toast 错误 + loading 复位 + 返回 false（不抛出）', async () => {
    const loading = { value: false }
    const fn = vi.fn(async () => {
      throw new ApiError(404, '不存在')
    })
    await expect(withSubmit(loading, fn)).resolves.toBe(false)
    expect(message.error).toHaveBeenCalledWith('不存在')
    expect(loading.value).toBe(false)
  })
})

describe('confirmDialog', () => {
  it('等待用户选择并返回布尔结果', async () => {
    vi.mocked(Modal.confirm).mockClear()
    const p1 = confirmDialog('离开编辑', '有未保存修改', { okText: '放弃修改并离开' })
    await vi.waitFor(() => expect(Modal.confirm).toHaveBeenCalledTimes(1))
    let opts: { okText?: string; onOk: () => void; onCancel: () => void } = (Modal.confirm as ReturnType<typeof vi.fn>).mock.calls[0][0]
    expect(opts.okText).toBe('放弃修改并离开')
    opts.onOk()
    await expect(p1).resolves.toBe(true)

    const p2 = confirmDialog('离开编辑', '有未保存修改')
    await vi.waitFor(() => expect(Modal.confirm).toHaveBeenCalledTimes(2))
    opts = (Modal.confirm as ReturnType<typeof vi.fn>).mock.calls[1][0]
    opts.onCancel()
    await expect(p2).resolves.toBe(false)
  })
})

describe('useConfirm', () => {
  it('返回确认函数并调用 Modal.confirm（高危 danger）', async () => {
    vi.mocked(Modal.confirm).mockClear()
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
    expect(message.success).toHaveBeenCalledWith('操作成功')
  })

  it('回调返回 false（withSubmit 失败）时不弹成功提示', async () => {
    const confirm = useConfirm()
    const fn = vi.fn(async () => false)
    await confirm('取消任务', '确定取消？', fn)
    const calls = (Modal.confirm as ReturnType<typeof vi.fn>).mock.calls
    const opts = calls[calls.length - 1][0] as { onOk: () => Promise<void> }
    vi.mocked(message.success).mockClear()
    await opts.onOk()
    expect(fn).toHaveBeenCalled()
    expect(message.success).not.toHaveBeenCalled()
  })

  it('支持自定义按钮文案、成功提示与关闭成功 toast', async () => {
    const confirm = useConfirm()
    const fn = vi.fn()
    await confirm('清空对话', '确定清空？', fn, { okText: '清空', successMessage: false })
    const calls = (Modal.confirm as ReturnType<typeof vi.fn>).mock.calls
    const opts = calls[calls.length - 1][0] as {
      okText: string
      onOk: () => Promise<void>
    }
    expect(opts.okText).toBe('清空')
    vi.mocked(message.success).mockClear()
    await opts.onOk()
    expect(fn).toHaveBeenCalled()
    expect(message.success).not.toHaveBeenCalled()
  })
})
