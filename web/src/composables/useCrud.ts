import { ref } from 'vue'
import { message } from 'ant-design-vue'
import { ApiError } from '@/api/client'

// 通用列表页状态机：loading / data / reload + 统一错误 toast
export function useList<T>(fetcher: (limit?: number) => Promise<T[]>) {
  const loading = ref(false)
  const data = ref<T[]>([]) as { value: T[] }
  const error = ref('')

  async function reload(limit = 50) {
    loading.value = true
    error.value = ''
    try {
      data.value = await fetcher(limit)
    } catch (e) {
      error.value = e instanceof ApiError ? e.message : '加载失败'
      message.error(error.value)
      data.value = []
    } finally {
      loading.value = false
    }
  }

  return { loading, data, error, reload }
}

// 高危操作二次确认（删除/取消等）
export function useConfirm() {
  return async function confirm(title: string, content: string, fn: () => Promise<void> | void) {
    const { Modal } = await import('ant-design-vue')
    Modal.confirm({
      title,
      content,
      okText: '确认',
      cancelText: '取消',
      okButtonProps: { danger: true },
      onOk: async () => {
        await fn()
        message.success('操作成功')
      },
    })
  }
}

// 表单提交通用包装：loading + 成功 toast + 关闭
export async function withSubmit(loading: { value: boolean }, fn: () => Promise<void>) {
  loading.value = true
  try {
    await fn()
  } catch (e) {
    const msg = e instanceof ApiError ? e.message : e instanceof Error ? e.message : '提交失败'
    message.error(msg)
  } finally {
    loading.value = false
  }
}
