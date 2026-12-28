import { describe, expect, it } from 'vitest'
import { getErrorMessage } from './error'
import { formatJsonCell, joinList } from './format'

describe('getErrorMessage', () => {
  it('提取 ApiError 结构 message', () => {
    expect(getErrorMessage({ code: 422, message: '参数错误' }, '失败')).toBe('参数错误')
  })
  it('普通 Error/空值回退 fallback', () => {
    expect(getErrorMessage(new Error('boom'), '加载失败')).toBe('加载失败')
    expect(getErrorMessage(null, '加载失败')).toBe('加载失败')
  })
})

describe('format helpers', () => {
  it('joinList 处理数组与标量', () => {
    expect(joinList(['a', 'b'])).toBe('a, b')
    expect(joinList('x')).toBe('x')
    expect(joinList(null)).toBe('')
  })
  it('formatJsonCell 处理对象、字符串与空值', () => {
    expect(formatJsonCell({ a: 1 })).toBe('{"a":1}')
    expect(formatJsonCell('raw')).toBe('raw')
    expect(formatJsonCell(null)).toBe('')
  })
})