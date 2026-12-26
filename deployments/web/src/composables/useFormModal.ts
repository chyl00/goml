import { ref } from 'vue'
import { withSubmit } from './useCrud'
import { message } from 'ant-design-vue'

// 表单弹窗状态机：open / submitting / reset / submit 包装。
// 视图只需提供表单 reactive 与提交逻辑，消除 11 个视图重复的 openModal/Object.assign/submit 序列。
export function useFormModal<T extends Record<string, unknown>>(
  defaults: T,
  submit: (form: T) => Promise<void>,
) {
  const modalOpen = ref(false)
  const submitting = ref(false)
  const form = ref<T>({ ...defaults }) as { value: T }

  function open() {
    form.value = { ...defaults }
    modalOpen.value = true
  }

  async function submitForm() {
    await withSubmit(submitting, async () => {
      await submit(form.value)
      modalOpen.value = false
    })
  }

  return { modalOpen, submitting, form, open, submit: submitForm }
}

// 表单提交后统一成功提示（替代各视图重复的 message.success）
export function notifyOk(msg = '操作成功') {
  message.success(msg)
}
