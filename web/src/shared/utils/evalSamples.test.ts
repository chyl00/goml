import { describe, expect, it } from 'vitest'
import { parseEvalSamples } from './evalSamples'

describe('parseEvalSamples', () => {
  it('解析 JSON 数组样本并去空白', () => {
    const res = parseEvalSamples('[{"input":" 1+1=? ","expected":"2"},{"input":"讲个笑话"}]')
    expect(res.error).toBe('')
    expect(res.samples).toEqual([{ input: '1+1=?', expected: '2' }, { input: '讲个笑话' }])
  })

  it('解析逐行样本，支持省略期望输出与内容中的竖线', () => {
    const res = parseEvalSamples('1+1=? ||| 2\n\n天空是什么颜色\n公式 a|||b ||| 含 ||| 的内容')
    expect(res.error).toBe('')
    expect(res.samples).toEqual([
      { input: '1+1=?', expected: '2' },
      { input: '天空是什么颜色' },
      { input: '公式 a', expected: 'b ||| 含 ||| 的内容' },
    ])
  })

  it('拒绝空文本、损坏 JSON、非数组 JSON', () => {
    expect(parseEvalSamples('   ').error).toContain('请输入')
    expect(parseEvalSamples('[{"input":').error).toContain('JSON 解析失败')
    expect(parseEvalSamples('{"input":"x"}').samples).toEqual([{ input: '{"input":"x"}' }])
    expect(parseEvalSamples('[]').error).toContain('至少一条')
  })

  it('校验样本字段类型、必填 input 与单条大小上限', () => {
    expect(parseEvalSamples('[{"expected":"x"}]').error).toContain('缺少 input')
    expect(parseEvalSamples('[{"input":"x","expected":3}]').error).toContain('expected 必须是字符串')
    expect(parseEvalSamples('[null]').error).toContain('必须是对象')
    expect(parseEvalSamples('||| expected').error).toContain('输入内容为空')
    const big = 'a'.repeat(64 * 1024 + 1)
    expect(parseEvalSamples(`[{"input":"${big}"}]`).error).toContain('64KB')
  })

  it('限制样本数量不超过 500 条', () => {
    const lines = Array.from({ length: 501 }, (_, i) => `q${i}`).join('\n')
    expect(parseEvalSamples(lines).error).toContain('500')
  })
})