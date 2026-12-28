import { describe, expect, it } from 'vitest'
import { mergeOptions, parseMultiValue, stringOptions } from './formOptions'

describe('formOptions helpers', () => {
  it('stringOptions trims, deduplicates, sorts and maps labels', () => {
    expect(stringOptions(['b', ' a ', 'a', '', undefined, null])).toEqual([
      { value: 'a', label: 'a' },
      { value: 'b', label: 'b' },
    ])
    expect(stringOptions(['lora'], (v) => `微调-${v}`)).toEqual([{ value: 'lora', label: '微调-lora' }])
  })

  it('mergeOptions keeps first occurrence order and removes duplicates', () => {
    const merged = mergeOptions(
      [{ value: 'a', label: 'A' }, { value: 'b', label: 'B' }],
      [{ value: 'b', label: 'B2' }, { value: 'c', label: 'C' }],
    )
    expect(merged.map((o) => o.value)).toEqual(['a', 'b', 'c'])
    expect(merged[1].label).toBe('B')
  })

  it('parseMultiValue supports comma/newline separated legacy text', () => {
    expect(parseMultiValue('a, b\nc，d')).toEqual(['a', 'b', 'c', 'd'])
    expect(parseMultiValue([' x ', 'y'])).toEqual(['x', 'y'])
  })
})