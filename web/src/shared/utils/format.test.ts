import { describe, expect, it } from 'vitest'
import { formatJsonCell, joinList } from './format'

describe('format utils', () => {
  it('joinList 处理数组、空值与标量', () => {
    expect(joinList(['a', 'b'])).toBe('a, b')
    expect(joinList(['a', 'b'], '/')).toBe('a/b')
    expect(joinList(null)).toBe('')
    expect(joinList(3)).toBe('3')
  })

  it('formatJsonCell 处理空值、字符串、对象与不可序列化值', () => {
    expect(formatJsonCell(null, '-')).toBe('-')
    expect(formatJsonCell('', '-')).toBe('-')
    expect(formatJsonCell('raw')).toBe('raw')
    expect(formatJsonCell({ a: 1 })).toBe('{"a":1}')
    const circular: Record<string, unknown> = {}
    circular.self = circular
    expect(formatJsonCell(circular, 'N/A')).toBe('N/A')
  })
})