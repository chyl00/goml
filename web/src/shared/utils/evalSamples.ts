import type { InferenceEvalSampleReq } from '@/shared/types'

export interface ParsedEvalSamples {
  samples: InferenceEvalSampleReq[]
  error: string
}

export const MAX_EVAL_SAMPLES = 500
export const MAX_EVAL_SAMPLE_BYTES = 64 * 1024

function validateSample(item: unknown, index: number): { sample?: InferenceEvalSampleReq; error?: string } {
  if (!item || typeof item !== 'object' || Array.isArray(item)) {
    return { error: `第 ${index + 1} 条样本必须是对象` }
  }
  const obj = item as Record<string, unknown>
  if (typeof obj.input !== 'string' || !obj.input.trim()) {
    return { error: `第 ${index + 1} 条样本缺少 input 字段` }
  }
  if (obj.expected !== undefined && obj.expected !== null && typeof obj.expected !== 'string') {
    return { error: `第 ${index + 1} 条样本的 expected 必须是字符串` }
  }
  const input = obj.input.trim()
  const expected = typeof obj.expected === 'string' ? obj.expected.trim() : ''
  if (input.length > MAX_EVAL_SAMPLE_BYTES || expected.length > MAX_EVAL_SAMPLE_BYTES) {
    return { error: `第 ${index + 1} 条样本超过 64KB 上限` }
  }
  return { sample: expected ? { input, expected } : { input } }
}

/**
 * 解析模型评测样本：
 * 1) 以 `[` 开头时按 JSON 数组解析（元素为 { input, expected? }）；
 * 2) 否则按行解析，每行格式为 `输入内容 ||| 期望输出`（期望输出可省略）。
 * 返回与后端 CreateInferenceEvaluationReq.samples 完全一致的强类型样本与可展示错误。
 */
export function parseEvalSamples(raw: string): ParsedEvalSamples {
  const text = raw.trim()
  if (!text) return { samples: [], error: '请输入或粘贴评测样本' }

  if (text.startsWith('[')) {
    let parsed: unknown
    try {
      parsed = JSON.parse(text)
    } catch {
      return { samples: [], error: 'JSON 解析失败，请检查数组格式与引号是否闭合' }
    }
    if (!Array.isArray(parsed)) return { samples: [], error: 'JSON 样本必须是数组' }
    if (!parsed.length) return { samples: [], error: '请输入至少一条评测样本' }
    if (parsed.length > MAX_EVAL_SAMPLES) return { samples: [], error: `评测样本不能超过 ${MAX_EVAL_SAMPLES} 条` }
    const samples: InferenceEvalSampleReq[] = []
    for (let i = 0; i < parsed.length; i++) {
      const checked = validateSample(parsed[i], i)
      if (checked.error || !checked.sample) return { samples: [], error: checked.error ?? '样本格式不正确' }
      samples.push(checked.sample)
    }
    return { samples, error: '' }
  }

  const samples: InferenceEvalSampleReq[] = []
  const lines = text.split(/\r?\n/)
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i].trim()
    if (!line) continue
    const sep = line.indexOf('|||')
    const input = (sep >= 0 ? line.slice(0, sep) : line).trim()
    const expected = (sep >= 0 ? line.slice(sep + 3) : '').trim()
    if (!input) return { samples: [], error: `第 ${i + 1} 行输入内容为空` }
    if (input.length > MAX_EVAL_SAMPLE_BYTES || expected.length > MAX_EVAL_SAMPLE_BYTES) {
      return { samples: [], error: `第 ${i + 1} 行超过 64KB 上限` }
    }
    samples.push(expected ? { input, expected } : { input })
    if (samples.length > MAX_EVAL_SAMPLES) return { samples: [], error: `评测样本不能超过 ${MAX_EVAL_SAMPLES} 条` }
  }
  if (!samples.length) return { samples: [], error: '请输入至少一条评测样本' }
  return { samples, error: '' }
}