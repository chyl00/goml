import { describe, expect, it } from 'vitest'
import { asArray } from './array'

describe('asArray', () => {
  it('returns the same array for array input', () => {
    const list = [{ id: 'a' }]
    expect(asArray(list)).toBe(list)
  })
  it('normalizes null and undefined to empty array', () => {
    expect(asArray<{ id: string }>(null)).toEqual([])
    expect(asArray<{ id: string }>(undefined)).toEqual([])
  })
  it('normalizes non-array values to empty array', () => {
    expect(asArray({} as unknown as string[])).toEqual([])
  })
})
