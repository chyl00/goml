import { describe, expect, it } from 'vitest'
import type { InferenceService, LLMModel, LLMProvider } from '@/shared/types'
import { filterLocalPlaygroundModels, isLocallyDeployedModel } from './playgroundModels'

const providers: LLMProvider[] = [
  { name: 'bailian', type: 'bailian', baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode', configured: false },
  { name: 'mock-local', type: 'openai_compatible', baseUrl: 'http://localhost:9999', configured: true },
  { name: 'vllm', type: 'openai_compatible', baseUrl: 'http://vllm:8000', configured: true },
  { name: 'remote-gateway', type: 'openai_compatible', baseUrl: 'https://api.example.com/v1', configured: true },
]

const services: InferenceService[] = [
  { id: 'svc-1', modelName: 'qwen2.5-0.5b-instruct', phase: 'Running' },
  { id: 'svc-failed', modelName: 'qwen-3b', phase: 'Failed' },
]

const models: LLMModel[] = [
  {
    id: 'qwen-7b',
    routes: [{ provider: 'vllm', providerType: 'openai_compatible', upstreamModel: 'qwen-7b' }],
  },
  {
    id: 'mock-model',
    routes: [{ provider: 'mock-local', providerType: 'openai_compatible', upstreamModel: 'mock-model' }],
  },
  {
    id: 'qwen2.5-0.5b-instruct',
    hasLocal: true,
    providers: ['local'],
    routes: [{ provider: 'local', providerType: 'local_vllm', local: true }],
  },
  {
    id: 'qwen-3b',
    hasLocal: true,
    routes: [{ provider: 'local', providerType: 'local_vllm', local: true, upstreamModel: 'qwen-3b' }],
  },
  {
    id: 'remote-openai',
    routes: [{ provider: 'remote-gateway', providerType: 'openai_compatible' }],
  },
  { id: 'qwen-plus', routes: [] },
]

describe('playgroundModels filter', () => {
  it('keeps vllm deployed model and hides mock, external and non-running local models', () => {
    const ids = filterLocalPlaygroundModels(models, providers, services).map((m) => m.id)
    expect(ids).toEqual(['qwen-7b', 'qwen2.5-0.5b-instruct'])
  })

  it('hides local_vllm model when no inference service is running', () => {
    const ids = filterLocalPlaygroundModels(models, providers, []).map((m) => m.id)
    expect(ids).toEqual(['qwen-7b'])
  })

  it('rejects disabled provider and public internet endpoint', () => {
    const qwen7b = models[0]
    const remote = models[4]
    expect(isLocallyDeployedModel(qwen7b, [{ ...providers[2], disabled: true }], [])).toBe(false)
    expect(isLocallyDeployedModel(remote, providers, [])).toBe(false)
    expect(isLocallyDeployedModel(qwen7b, providers, [])).toBe(true)
  })
})
