import { describe, expect, it } from 'vitest'
import { buildGpuOptions, computeGpuMaxPerWorker } from './useGpuCapacity'
import type { ClusterGPUCapacity } from '@/shared/types'

function capacity(patch: Partial<ClusterGPUCapacity> = {}): ClusterGPUCapacity {
  return {
    supported: true,
    source: 'node-agent',
    namespace: 'default',
    totalGpus: 4,
    usedGpus: 1,
    availableGpus: 3,
    namespaceQuotaGpus: 0,
    namespaceUsedGpus: 0,
    namespaceAvailableGpus: 3,
    myRemainingGpus: 3,
    maxGpuPerWorker: 3,
    ...patch,
  }
}

describe('useGpuCapacity helpers', () => {
  it('按空闲算力与 Worker 数动态计算每 Worker GPU 上限', () => {
    expect(computeGpuMaxPerWorker(capacity(), 1)).toBe(3)
    expect(computeGpuMaxPerWorker(capacity(), 2)).toBe(1)
    expect(computeGpuMaxPerWorker(capacity(), 3)).toBe(1)
    expect(computeGpuMaxPerWorker(capacity(), 4)).toBe(0)
    expect(computeGpuMaxPerWorker(capacity(), 0)).toBe(3)
  })

  it('节点已上报但无空闲卡时上限为 0，不退回 0–8', () => {
    expect(computeGpuMaxPerWorker(capacity({ totalGpus: 4, usedGpus: 4, availableGpus: 0, myRemainingGpus: 0, maxGpuPerWorker: 0 }), 1)).toBe(0)
  })

  it('容量接口不可用或未上报采集器时保留 0–8 兜底', () => {
    expect(computeGpuMaxPerWorker(null, 1)).toBe(8)
    expect(computeGpuMaxPerWorker(capacity({ supported: false, myRemainingGpus: 0, maxGpuPerWorker: 8 }), 1)).toBe(8)
  })

  it('平台单 Worker 硬上限为 8 卡', () => {
    expect(computeGpuMaxPerWorker(capacity({ myRemainingGpus: 12, maxGpuPerWorker: 12 }), 1)).toBe(8)
  })

  it('选项只包含 0 卡到当前上限', () => {
    expect(buildGpuOptions(3).map((o) => o.value)).toEqual([0, 1, 2, 3])
    expect(buildGpuOptions(0)).toEqual([{ value: 0, label: '0 卡（仅 CPU）' }])
  })
})