import { describe, expect, it } from 'vitest'
import {
  parsePlaygroundDelta,
  parsePlaygroundDone,
  parsePlaygroundStreamError,
} from './playgroundStream'

describe('playgroundStream frame parsers', () => {
  it('解析 delta 帧的 content/reasoning/model/provider', () => {
    expect(parsePlaygroundDelta('{"content":"你好","reasoning":"思考","model":"qwen-plus","provider":"bailian"}')).toEqual({
      content: '你好', reasoning: '思考', model: 'qwen-plus', provider: 'bailian',
    })
    expect(parsePlaygroundDelta('{"content":"a"}')).toEqual({ content: 'a', reasoning: '' })
  })

  it('解析 done 帧并过滤非数值/缺失字段', () => {
    const done = parsePlaygroundDone(
      '{"content":"完成","model":"qwen-plus","provider":"bailian","latencyMs":120,"ttftMs":35,"promptTokens":4,"completionTokens":2,"totalCost":0.001}',
    )
    expect(done).toEqual({
      content: '完成', model: 'qwen-plus', provider: 'bailian', latencyMs: 120, ttftMs: 35,
      promptTokens: 4, completionTokens: 2, totalCost: 0.001,
    })
    expect(parsePlaygroundDone('{"latencyMs":"bad"}')).toMatchObject({ content: '', latencyMs: undefined })
  })

  it('解析 error 帧消息并提供兜底文案', () => {
    expect(parsePlaygroundStreamError('{"message":"上游限流"}')).toBe('上游限流')
    expect(parsePlaygroundStreamError('{"message":""}')).toBe('模型推理中断，请稍后重试')
    expect(parsePlaygroundStreamError()).toBe('模型推理中断，请稍后重试')
  })

  it('对损坏 JSON 与数组 JSON 安全返回 null', () => {
    expect(parsePlaygroundDelta('not-json')).toBeNull()
    expect(parsePlaygroundDelta('[1,2]')).toBeNull()
    expect(parsePlaygroundDone('')).toBeNull()
  })
})