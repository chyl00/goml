import { describe, expect, it } from 'vitest'
import { auditResourceLabel } from './audit'

describe('audit route resource mapping', () => {
  it('优先匹配训练作业与推理子资源，避免被通用前缀抢占', () => {
    expect(auditResourceLabel('/api/v1/training-jobs/abc/cancel')).toBe('训练作业')
    expect(auditResourceLabel('/api/v1/training/cost-estimate')).toBe('训练作业')
    expect(auditResourceLabel('/api/v1/inference/api-keys')).toBe('API Key')
    expect(auditResourceLabel('/api/v1/inference/evaluations')).toBe('模型评测')
    expect(auditResourceLabel('/api/v1/inference/usage')).toBe('网关用量')
    expect(auditResourceLabel('/api/v1/inference/playground')).toBe('推理服务')
    expect(auditResourceLabel('/api/v1/webhook-templates')).toBe('Webhook')
  })

  it('资源类型与未知路由兜底', () => {
    expect(auditResourceLabel('pipeline')).toBe('流水线')
    expect(auditResourceLabel('/api/v1/unknown-thing/x')).toBe('unknown thing')
    expect(auditResourceLabel(undefined)).toBe('平台资源')
  })
})
