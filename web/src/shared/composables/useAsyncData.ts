import { ref, type Ref } from 'vue'
import message from '@/shared/utils/message'
import { getErrorMessage } from '../utils/error'

// 非列表型异步数据加载状态机：loading / error / data / reload，统一错误文案与 toast。
// 列表页优先使用 useList；仪表盘、网关、快速上手等聚合查询使用本 composable。
export function useAsyncData<T>(
  loader: () => Promise<T>,
  initial: T,
  opts: { notify?: boolean } = {},
) {
  const data = ref(initial) as Ref<T>
  const loading = ref(false)
  const error = ref('')

  async function reload(o: { errorFallback?: string } = {}) {
    loading.value = true
    error.value = ''
    try {
      data.value = await loader()
    } catch (e) {
      error.value = getErrorMessage(e, o.errorFallback ?? '加载失败')
      if (opts.notify !== false) message.error(error.value)
    } finally {
      loading.value = false
    }
  }

  return { data, loading, error, reload }
}