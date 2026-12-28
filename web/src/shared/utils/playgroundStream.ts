import type { PlaygroundResp } from '@/shared/types'

export interface PlaygroundDeltaPayload {
  content: string
  reasoning: string
  model?: string
  provider?: string
}

function parseObject(raw?: string): Record<string, unknown> | null {
  if (!raw) return null
  try {
    const parsed: unknown = JSON.parse(raw)
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      return parsed as Record<string, unknown>
    }
  } catch {
    // 非 JSON 帧（如心跳/注释）直接忽略
  }
  return null
}

function asString(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

function asNumber(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) ? value : undefined
}

/** 解析后端 SSE `event: delta` 帧（{ content, reasoning, model, provider }）。 */
export function parsePlaygroundDelta(raw?: string): PlaygroundDeltaPayload | null {
  const obj = parseObject(raw)
  if (!obj) return null
  const payload: PlaygroundDeltaPayload = {
    content: asString(obj.content),
    reasoning: asString(obj.reasoning),
  }
  const model = asString(obj.model)
  const provider = asString(obj.provider)
  if (model) payload.model = model
  if (provider) payload.provider = provider
  return payload
}

/** 解析后端 SSE `event: done` 帧（完整 PlaygroundResp，含 ttftMs）。 */
export function parsePlaygroundDone(raw?: string): PlaygroundResp | null {
  const obj = parseObject(raw)
  if (!obj) return null
  const provider = asString(obj.provider)
  return {
    content: asString(obj.content),
    model: asString(obj.model),
    provider,
    latencyMs: asNumber(obj.latencyMs),
    ttftMs: asNumber(obj.ttftMs),
    promptTokens: asNumber(obj.promptTokens),
    completionTokens: asNumber(obj.completionTokens),
    totalCost: asNumber(obj.totalCost),
  }
}

/** 解析后端 SSE `event: error` 帧（{ message }），缺省回退到通用提示。 */
export function parsePlaygroundStreamError(raw?: string): string {
  const obj = parseObject(raw)
  const msg = asString(obj?.message)
  return msg || '模型推理中断，请稍后重试'
}