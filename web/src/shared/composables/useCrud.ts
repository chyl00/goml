import { getErrorMessage } from '@/shared/utils/error'
import { ref, type Ref } from 'vue'
import message from '@/shared/utils/message'
import { ApiError } from '@/shared/api/client'

// 通用列表页状态机：loading / data / reload + 统一错误 toast
// reload 支持 (limit) 或 ({ limit, silent })；传 silent=true 用于后台自动刷新（不闪 loading、不打断当前数据、失败不弹 toast）
export interface ReloadOptions {
  limit?: number
  silent?: boolean
}

export function useList<T>(fetcher: (limit?: number) => Promise<T[]>) {
  const loading = ref(false)
  const data = ref<T[]>([]) as Ref<T[]>
  const error = ref('')

  async function reload(arg: number | ReloadOptions = 50) {
    const opts: ReloadOptions = typeof arg === 'number' ? { limit: arg } : (arg && typeof arg === 'object' ? arg : {})
    const limit = typeof opts.limit === 'number' ? opts.limit : 50
    const silent = opts.silent === true
    if (!silent) loading.value = true
    error.value = ''
    try {
      data.value = await fetcher(limit)
    } catch (e) {
      error.value = getErrorMessage(e, '加载失败')
      if (!silent) {
        message.error(error.value)
        data.value = []
      }
    } finally {
      if (!silent) loading.value = false
    }
  }

  return { loading, data, error, reload }
}

// 高危操作二次确认（删除/取消等）
export function useConfirm() {
  return async function confirm(title: string, content: string, fn: () => Promise<boolean | void> | boolean | void) {
    const { default: Modal } = await import('ant-design-vue/es/modal')
    Modal.confirm({
      title,
      content,
      okText: '确认',
      cancelText: '取消',
      okButtonProps: { danger: true },
      onOk: async () => {
        const ok = await fn()
        if (ok !== false) message.success('操作成功')
      },
    })
  }
}

// 表单提交通用包装：loading + 失败 toast + 返回是否成功（调用方据此避免失败后误报成功）
export async function withSubmit(loading: { value: boolean }, fn: () => Promise<void>): Promise<boolean> {
  loading.value = true
  try {
    await fn()
    return true
  } catch (e) {
    const msg = e instanceof ApiError ? e.message : e instanceof Error ? e.message : '提交失败'
    message.error(msg)
    return false
  } finally {
    loading.value = false
  }
}
