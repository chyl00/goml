import { describe, expect, it } from 'vitest'
import { genId } from './id'

describe('genId', () => {
  it('生成带前缀的唯一 id', () => {
    const a = genId('task')
    const b = genId('task')
    expect(a).toMatch(/^task-/)
    expect(b).toMatch(/^task-/)
    expect(a).not.toBe(b)
  })

  it('默认前缀为 id', () => {
    expect(genId()).toMatch(/^id-/)
  })

  it('降级路径：crypto 不可用时仍返回非空调用', () => {
    const desc = Object.getOwnPropertyDescriptor(globalThis, 'crypto')
    Object.defineProperty(globalThis, 'crypto', { value: undefined, configurable: true })
    try {
      const v = genId('x')
      expect(v).toMatch(/^x-/)
      expect(v.length).toBeGreaterThan(3)
    } finally {
      if (desc) Object.defineProperty(globalThis, 'crypto', desc)
    }
  })
})
