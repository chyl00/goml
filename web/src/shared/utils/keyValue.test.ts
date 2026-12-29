import { describe, expect, it } from 'vitest'
import { ENV_KEY_PATTERN, recordToRows, rowsToRecord } from './keyValue'

describe('keyValue helpers', () => {
  it('忽略完全空白行并保留字符串值', () => {
    expect(rowsToRecord([
      { key: ' CUDA_VISIBLE_DEVICES ', value: '0' },
      { key: '', value: '' },
      { key: 'EMPTY', value: '' },
    ], '环境变量')).toEqual({ CUDA_VISIBLE_DEVICES: '0', EMPTY: '' })
  })

  it('缺少名称、重复名称与非法名称给出可读错误', () => {
    expect(() => rowsToRecord([{ key: '', value: '1' }], '环境变量')).toThrow('第 1 行缺少名称')
    expect(() => rowsToRecord([{ key: 'A', value: '1' }, { key: 'A', value: '2' }], '环境变量')).toThrow('重复名称「A」')
    expect(() => rowsToRecord([{ key: '1BAD', value: 'x' }], '环境变量', {
      validateKey: (k) => ENV_KEY_PATTERN.test(k),
      keyHint: '需以字母或下划线开头',
    })).toThrow('格式不正确')
  })

  it('recordToRows 兼容字符串、数字、布尔与空值', () => {
    expect(recordToRows({ A: 'x', B: 1, C: true, D: null })).toEqual([
      { key: 'A', value: 'x' },
      { key: 'B', value: '1' },
      { key: 'C', value: 'true' },
      { key: 'D', value: '' },
    ])
    expect(recordToRows(undefined)).toEqual([])
    expect(recordToRows('not-object')).toEqual([])
  })
})
