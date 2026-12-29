import type { InferenceService, LLMModel, LLMProvider } from '@/shared/types'

const LOCAL_ENGINE_PROVIDERS = new Set(['vllm', 'sglang', 'tgi'])

function lower(v: unknown): string {
  return String(v ?? '').trim().toLowerCase()
}

function isMockName(v: unknown): boolean {
  return lower(v).includes('mock')
}

function isRunningService(svc: InferenceService): boolean {
  return lower(svc.phase) === 'running'
}

function isInternalBaseUrl(baseUrl?: string): boolean {
  const raw = String(baseUrl || '').trim()
  if (!raw) return false
  try {
    const host = new URL(raw).hostname.toLowerCase()
    if (!host) return false
    if (host === 'localhost' || host === '127.0.0.1' || host === '::1') return true
    if (host.endsWith('.local') || host.endsWith('.internal') || host.endsWith('.svc')) return true
    if (host === 'host.docker.internal') return true
    if (/^10\./.test(host) || /^192\.168\./.test(host) || /^172\.(1[6-9]|2\d|3[01])\./.test(host)) return true
    // Docker Compose 服务名（如 vllm / sglang）不含点号，视为内网地址
    return !host.includes('.') && !host.includes(':')
  } catch {
    return false
  }
}

/**
 * 体验中心仅展示本地已部署模型：
 * - 显式本地推理引擎类型（vllm/sglang/tgi）直接视为本地部署；
 * - local_vllm 路由需存在 Running 状态的推理服务匹配；
 * - openai_compatible 需 Provider 元数据指向内网地址且未禁用，并排除 mock 模型/Provider。
 */
export function isLocallyDeployedModel(
  model: LLMModel,
  providers: LLMProvider[],
  services: InferenceService[],
): boolean {
  if (isMockName(model.id)) return false
  const providerMap = new Map(providers.map((p) => [lower(p.name), p]))
  const runningModels = new Set<string>()
  for (const svc of services) {
    if (!isRunningService(svc)) continue
    for (const name of [svc.modelName, svc.id, svc.name]) {
      const key = lower(name)
      if (key) runningModels.add(key)
    }
  }
  return (model.routes ?? []).some((route) => {
    const providerType = lower(route.providerType)
    if (isMockName(route.provider) || isMockName(route.upstreamModel)) return false
    if (LOCAL_ENGINE_PROVIDERS.has(providerType)) return true
    if (providerType === 'local_vllm') {
      return [model.id, model.version, route.upstreamModel, route.provider, ...(model.providers ?? [])]
        .map(lower)
        .filter(Boolean)
        .some((name) => runningModels.has(name))
    }
    if (providerType === 'openai_compatible') {
      const provider = providerMap.get(lower(route.provider))
      if (!provider || provider.disabled || provider.configured === false) return false
      return isInternalBaseUrl(provider.baseUrl)
    }
    return false
  })
}

export function filterLocalPlaygroundModels(
  models: LLMModel[],
  providers: LLMProvider[],
  services: InferenceService[],
): LLMModel[] {
  return models.filter((m) => (m.routes ?? []).length > 0 && isLocallyDeployedModel(m, providers, services))
}
