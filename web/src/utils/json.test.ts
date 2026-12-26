import { describe, expect, it } from 'vitest'
import { parseJsonField } from './json'

describe('parseJsonField', () => {
  it('空串返回 fallback', () => {
    expect(parseJsonField('', { a: 1 })).toEqual({ a: 1 })
    expect(parseJsonField('   ', [])).toEqual([])
    expect(parseJsonField('')).toEqual({})
  })

  it('合法 JSON 正常解析', () => {
    expect(parseJsonField('{"a":1}')).toEqual({ a: 1 })
    expect(parseJsonField('[1,2]')).toEqual([1, 2])
    expect(parseJsonField('"x"')).toEqual('x')
  })

  it('非法 JSON 抛出可读错误', () => {
    expect(() => parseJsonField('{bad}')).toThrow('JSON 格式错误')
    expect(() => parseJsonField('{"a":')).toThrow('JSON 格式错误')
  })

  it('边界：纯空白与仅逗号', () => {
    expect(parseJsonField('\t\n ')).toEqual({})
    expect(() => parseJsonField(',')).toThrow('JSON 格式错误')
  })
})
