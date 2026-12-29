import { describe, expect, it } from 'vitest'
import { matchesKeyword, recordLabel, shortId, showTotalText } from './display'

describe('display helpers', () => {
  it('matches keyword against any field case-insensitively', () => {
    expect(matchesKeyword('', 'abc')).toBe(true)
    expect(matchesKeyword('QWEN', 'model', 'Qwen2.5-7B')).toBe(true)
    expect(matchesKeyword('qwen', 'model', undefined, 3)).toBe(false)
  })

  it('shortens long ids while keeping prefix and suffix', () => {
    expect(shortId('proj_8f2a')).toBe('proj_8f2a')
    expect(shortId('proj_1234567890abcdef')).toBe('proj_123456…cdef')
    expect(shortId('')).toBe('')
  })

  it('recordLabel shows name plus short id, falls back to id', () => {
    expect(recordLabel('推荐算法', 'proj_8f2a')).toBe('「推荐算法」（proj_8f2a）')
    expect(recordLabel('', 'proj_8f2a')).toBe('「proj_8f2a」')
    expect(recordLabel('proj_8f2a', 'proj_8f2a')).toBe('「proj_8f2a」')
    expect(recordLabel('长名称', 'train_1234567890abcdef')).toBe('「长名称」（train_12345…cdef）')
  })

  it('formats pagination total', () => {
    expect(showTotalText(12)).toBe('共 12 条')
  })
})