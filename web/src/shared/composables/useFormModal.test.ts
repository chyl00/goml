import { describe, expect, it, vi } from 'vitest'

vi.mock('ant-design-vue', () => ({
  message: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}))

// 失败场景由 withSubmit 内部 catch 并 toast，不向调用方抛出

import { useFormModal } from './useFormModal'

describe('useFormModal', () => {
  it('每次 open 重置为默认值并可叠加 patch', () => {
    const { form, open, close, modalOpen } = useFormModal(
      () => ({ name: '', tags: ['a'] as string[] }),
      async () => {},
    )
    open()
    expect(modalOpen.value).toBe(true)
    form.name = 'changed'
    form.tags.push('b')
    close()
    open({ name: 'prefill' })
    expect(form.name).toBe('prefill')
    expect(form.tags).toEqual(['a'])
  })

  it('提交成功后自动关闭弹窗', async () => {
    const submit = vi.fn(async () => {})
    const { form, open, submit: submitForm, modalOpen } = useFormModal(
      () => ({ name: '' }),
      submit,
    )
    open({ name: 'job' })
    await submitForm()
    expect(submit).toHaveBeenCalledWith(form)
    expect(modalOpen.value).toBe(false)
  })

  it('提交失败时保留弹窗与用户输入', async () => {
    const { form, open, submit: submitForm, modalOpen, submitting } = useFormModal(
      () => ({ name: '' }),
      async () => { throw new Error('boom') },
    )
    open({ name: 'bad' })
    await submitForm()
    expect(modalOpen.value).toBe(true)
    expect(submitting.value).toBe(false)
    expect(form.name).toBe('bad')
  })

  it('closeOnSuccess=false 时提交成功保持打开', async () => {
    const { open, submit: submitForm, modalOpen } = useFormModal(
      () => ({ name: '' }),
      async () => {},
      { closeOnSuccess: false },
    )
    open()
    await submitForm()
    expect(modalOpen.value).toBe(true)
  })
})