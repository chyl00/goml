import { computed, ref, watch, type ComputedRef, type Ref } from 'vue'
import { apiGet } from '@/shared/api/endpoints'
import type { ClusterGPUCapacity } from '@/shared/types'

export interface GpuOption {
  value: number
  label: string
}

// computeGpuMaxPerWorker：按“全部空闲卡数 / Worker 数 / 单 Worker 上限 / 平台硬上限 8”计算每 Worker 可选上限。
// capacity 为空或后端未启用可信容量来源（supported=false）时保留旧版 0–8 兜底。
export function computeGpuMaxPerWorker(capacity: ClusterGPUCapacity | null, workers: number): number {
  if (!capacity?.supported) return 8
  const free = Math.max(0, Math.floor(capacity.myRemainingGpus ?? 0))
  const cap = Math.max(0, Math.min(8, Math.floor(capacity.maxGpuPerWorker ?? 0)))
  const safeWorkers = Math.max(1, Math.floor(Number(workers) || 1))
  const perWorkerByRemaining = free > 0 ? Math.floor(free / safeWorkers) : 0
  return Math.max(0, Math.min(cap, free, perWorkerByRemaining))
}

export function buildGpuOptions(limit: number): GpuOption[] {
  const options: GpuOption[] = [{ value: 0, label: '0 卡（仅 CPU）' }]
  for (let i = 1; i <= Math.max(0, Math.floor(limit)); i += 1) {
    options.push({ value: i, label: `${i} 卡` })
  }
  return options
}

// useGpuCapacity 是实验运行与训练作业表单共用的 GPU 容量状态：
// 读取 /cluster/gpu-capacity，按当前 Worker 数计算动态可选项，并在上限缩小时自动收敛已选值。
export function useGpuCapacity(
  workers: Ref<number> | ComputedRef<number>,
  gpuPerWorker: { value: number },
) {
  const capacity = ref<ClusterGPUCapacity | null>(null)
  const loading = ref(false)
  const error = ref('')
  const supported = computed(() => !!capacity.value?.supported)
  const remaining = computed(() => (
    supported.value ? Math.max(0, Math.floor(capacity.value?.myRemainingGpus ?? 0)) : 8
  ))
  const maxPerWorker = computed(() => computeGpuMaxPerWorker(capacity.value, workers.value))
  const options = computed(() => buildGpuOptions(maxPerWorker.value))

  async function load() {
    if (loading.value) return
    loading.value = true
    error.value = ''
    try {
      capacity.value = await apiGet.gpuCapacity()
    } catch {
      capacity.value = null
      error.value = '当前无法读取 GPU 算力信息，请检查节点采集器或稍后重试'
    } finally {
      loading.value = false
    }
  }

  function reset() {
    capacity.value = null
    error.value = ''
  }

  watch([workers, maxPerWorker], () => {
    const current = Math.max(0, Math.floor(Number(gpuPerWorker.value) || 0))
    if (current > maxPerWorker.value) gpuPerWorker.value = maxPerWorker.value
  })

  return { capacity, loading, error, supported, remaining, maxPerWorker, options, load, reset }
}