import { describe, expect, it } from 'vitest'
import { parseRepoConfigParams, pickRepoConfigPath } from './repoConfig'

describe('parseRepoConfigParams', () => {
  it('回填模板 config.yaml 的 train 区块参数并保留其余字段', () => {
    const result = parseRepoConfigParams(`seed: 42
model:
  name: baseline
train:
  epochs: 10
  batch_size: 16
  lr: 0.001
data:
  root: data/
output:
  dir: outputs/
`)
    expect(result.lr).toBe(0.001)
    expect(result.epochs).toBe(10)
    expect(result.batchSize).toBe(16)
    expect(result.invalidFields).toEqual([])
    expect(result.extra).toEqual({
      seed: 42,
      model: { name: 'baseline' },
      data: { root: 'data/' },
      output: { dir: 'outputs/' },
    })
  })

  it('优先取顶层字段，并保留 train 区块的未消费字段', () => {
    const result = parseRepoConfigParams(`lr: 0.01
train:
  lr: 0.001
  epochs: 5
  optimizer: adam
batch_size: "32"
`)
    expect(result.lr).toBe(0.01)
    expect(result.epochs).toBe(5)
    expect(result.batchSize).toBe(32)
    expect(result.extra).toEqual({ train: { lr: 0.001, optimizer: 'adam' } })
  })

  it('字符串数值可识别，非法值不进入表单但保留提示', () => {
    const result = parseRepoConfigParams(`lr: "1e-3"
epochs: 0
batch_size: 8
amp: true
`)
    expect(result.lr).toBeCloseTo(0.001)
    expect(result.epochs).toBeUndefined()
    expect(result.batchSize).toBe(8)
    expect(result.invalidFields).toEqual(['epochs'])
    expect(result.extra).toEqual({ amp: true })
  })

  it('空内容和纯注释返回空对象', () => {
    expect(parseRepoConfigParams('')).toEqual({ extra: {}, invalidFields: [] })
    expect(parseRepoConfigParams('# comment only\n')).toEqual({ extra: {}, invalidFields: [] })
  })

  it('非法 YAML 与非对象顶层抛出可读错误', () => {
    expect(() => parseRepoConfigParams('lr: [0.001')).toThrow('config.yaml 不是有效的 YAML')
    expect(() => parseRepoConfigParams('- lr\n- 0.001\n')).toThrow('config.yaml 顶层必须是键值对象')
  })
})

describe('pickRepoConfigPath', () => {
  it('优先根目录 config.yaml，其次 config.yml', () => {
    expect(pickRepoConfigPath(['configs/config.yaml', 'config.yml', 'config.yaml'])).toBe('config.yaml')
    expect(pickRepoConfigPath(['configs/config.yaml', 'config.yml'])).toBe('config.yml')
  })

  it('没有根目录配置时选择层级最浅的嵌套配置', () => {
    expect(pickRepoConfigPath(['a/b/config.yaml', 'configs/config.yaml', 'train.py'])).toBe('configs/config.yaml')
  })

  it('没有配置文件时返回空字符串', () => {
    expect(pickRepoConfigPath(['train.py', 'README.md'])).toBe('')
  })
})