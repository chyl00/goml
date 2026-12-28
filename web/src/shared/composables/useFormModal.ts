import { reactive, ref } from 'vue'
import { withSubmit } from './useCrud'
import message from '@/shared/utils/message'

// 表单弹窗状态机：open / submitting / reset / close / submit 包装。
// 视图只需提供默认值工厂与提交逻辑，消除重复的 modalOpen/submitting/Object.assign/submit 序列。
// 注意：defaults 使用工厂函数，保证每次打开都是全新对象（含数组/嵌套字段）。
export function useFormModal<T extends object>(
  defaults: () => T,
  submit: (form: T) => Promise<void>,
  opts: { closeOnSuccess?: boolean } = {},
) {
  const modalOpen = ref(false)
  const submitting = ref(false)
  const form = reactive({ ...defaults() }) as unknown as T

  function reset(patch?: Partial<T>) {
    Object.assign(form as object, defaults())
    if (patch) Object.assign(form as object, patch)
  }

  function open(patch?: Partial<T>) {
    reset(patch)
    modalOpen.value = true
  }

  function close() {
    modalOpen.value = false
  }

  async function submitForm() {
    const ok = await withSubmit(submitting, async () => {
      await submit(form)
    })
    // 仅提交成功时关闭；失败时保留用户输入，便于修正后重试
    if (ok && opts.closeOnSuccess !== false) modalOpen.value = false
  }

  return { modalOpen, submitting, form, open, close, submit: submitForm }
}

// 表单提交后统一成功提示（替代各视图重复的 message.success）
export function notifyOk(msg = '操作成功') {
  message.success(msg)
}