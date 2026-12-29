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

export interface ListOptions {
  /** reload() 未显式传 limit 时使用的默认拉取条数，默认 50 */
  defaultLimit?: number
}

export function useList<T>(fetcher: (limit?: number) => Promise<T[]>, options: ListOptions = {}) {
  const defaultLimit = options.defaultLimit ?? 50
  const loading = ref(false)
  const data = ref<T[]>([]) as Ref<T[]>
  const error = ref('')
  let latestSeq = 0
  let nonSilentSeq = 0

  async function reload(arg: number | ReloadOptions = defaultLimit) {
    const opts: ReloadOptions = typeof arg === 'number' ? { limit: arg } : (arg && typeof arg === 'object' ? arg : {})
    const limit = typeof opts.limit === 'number' ? opts.limit : defaultLimit
    const silent = opts.silent === true
    const seq = ++latestSeq
    const loadingSeq = silent ? 0 : ++nonSilentSeq
    if (!silent) loading.value = true
    if (!silent) error.value = ''
    try {
      const rows = await fetcher(limit)
      // 仅最新请求可写入，避免慢的旧响应覆盖新结果
      if (seq === latestSeq) {
        data.value = rows
        error.value = ''
      }
    } catch (e) {
      if (seq !== latestSeq) return
      const msg = getErrorMessage(e, '加载失败')
      error.value = msg
      // 非静默刷新失败保留上一次成功数据，避免网络抖动清空整页；仅提示错误
      if (!silent) message.error(msg)
    } finally {
      if (loadingSeq && loadingSeq === nonSilentSeq) loading.value = false
    }
  }

  return { loading, data, error, reload }
}

export interface ConfirmOptions {
  okText?: string
  cancelText?: string
  /** 危险操作样式，默认 true；纯提示型确认（如放弃未保存修改）可设为 false */
  danger?: boolean
  /** 成功后提示文案；传 false 不弹成功 toast（例如仅关闭标签或切换页面） */
  successMessage?: string | false
}

// 高危操作二次确认（删除/取消等）
export function useConfirm() {
  return async function confirm(
    title: string,
    content: string,
    fn: () => Promise<boolean | void> | boolean | void,
    options: ConfirmOptions = {},
  ) {
    const { default: Modal } = await import('ant-design-vue/es/modal')
    Modal.confirm({
      title,
      content,
      okText: options.okText ?? '确认',
      cancelText: options.cancelText ?? '取消',
      okButtonProps: { danger: options.danger !== false },
      onOk: async () => {
        const ok = await fn()
        if (ok !== false && options.successMessage !== false) {
          message.success(options.successMessage ?? '操作成功')
        }
      },
    })
  }
}

// 返回布尔结果的确认弹窗（用于路由离开守卫等需要等待用户选择的场景）。
// 与 useConfirm 共用 Ant Design Modal.styles，避免页面里混用浏览器原生 confirm。
export async function confirmDialog(title: string, content: string, options: ConfirmOptions = {}): Promise<boolean> {
  const { default: Modal } = await import('ant-design-vue/es/modal')
  return new Promise((resolve) => {
    Modal.confirm({
      title,
      content,
      okText: options.okText ?? '确认',
      cancelText: options.cancelText ?? '取消',
      okButtonProps: { danger: options.danger !== false },
      onOk: () => resolve(true),
      onCancel: () => resolve(false),
    })
  })
}

// 表单提交通用包装：loading + 失败 toast + 返回是否成功（调用方据此避免失败后误报成功）
export async function withSubmit(loading: { value: boolean }, fn: () => Promise<void>): Promise<boolean> {
  // 防重入：提交进行中直接忽略重复点击，避免双击发出两次写请求
  if (loading.value) return false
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
