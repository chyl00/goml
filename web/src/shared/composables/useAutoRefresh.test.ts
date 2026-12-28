import { describe, expect, it, vi } from 'vitest'
import { effectScope, ref, nextTick } from 'vue'
import { useAutoRefresh } from './useAutoRefresh'

describe('useAutoRefresh', () => {
  it('存在非终态任务时轮询，任务全部终态后停止', async () => {
    vi.useFakeTimers()
    const data = ref([{ phase: 'Running' }])
    const task = vi.fn(async () => {
      data.value = [{ phase: 'Succeeded' }]
    })
    const scope = effectScope()
    scope.run(() => {
      useAutoRefresh(data, () => data.value.some((x) => x.phase === 'Running'), task, 1000)
    })
    vi.advanceTimersByTime(1000)
    await vi.runAllTimersAsync()
    expect(task).toHaveBeenCalledTimes(1)
    // 终态后不应再调度
    vi.advanceTimersByTime(5000)
    expect(task).toHaveBeenCalledTimes(1)
    scope.stop()
    vi.useRealTimers()
  })

  it('数据变为非终态后自动开始轮询，scope.stop 停止', async () => {
    vi.useFakeTimers()
    const data = ref([{ phase: 'Succeeded' }])
    const task = vi.fn(async () => {})
    const scope = effectScope()
    scope.run(() => {
      useAutoRefresh(data, () => data.value.some((x) => x.phase === 'Pending'), task, 500)
    })
    vi.advanceTimersByTime(1000)
    expect(task).not.toHaveBeenCalled()
    data.value = [{ phase: 'Pending' }]
    await nextTick()
    vi.advanceTimersByTime(500)
    expect(task).toHaveBeenCalledTimes(1)
    scope.stop()
    vi.advanceTimersByTime(5000)
    expect(task).toHaveBeenCalledTimes(1)
    vi.useRealTimers()
  })
})