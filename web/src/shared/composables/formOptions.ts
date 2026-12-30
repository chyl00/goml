import { reactive, ref } from 'vue'
import { apiGet } from '@/shared/api/endpoints'
import { getToken } from '@/shared/api/client'
import type { FormOptionsResp, SelectOption } from '@/shared/types'

const FALLBACK_OPTIONS: FormOptionsResp = {
  finetuneTypes: ['full', 'sft', 'lora', 'qlora', 'rlhf'],
  apiKeyScopes: ['inference:invoke', 'models:list'],
  exportTypes: ['model_version', 'experiment_data', 'batch'],
  exportFormats: ['zip', 'tar', 'tar.gz'],
  defaultTrainingImage: 'mini-ml-trainer:cpu',
  defaultInferenceImage: 'vllm/vllm-openai:latest',
  trainingImages: ['mini-ml-trainer:cpu', 'mini-ml-trainer:gpu'],
  inferenceImages: ['vllm/vllm-openai:latest'],
  taskImages: [],
  experimentNames: [],
  trainingJobIds: [],
  modelNames: [],
  ablationGroups: [],
  experimentBatches: [],
  experimenters: [],
  metricNames: [],
  hyperparameterNames: [],
  dataVersions: [],
  sourceDatasets: [],
  sourceDatasetVersions: [],
  codeVersions: [],
  submitters: [],
  concurrencyGroups: [],
}

const CACHE_TTL_MS = 60_000
// 缓存按当前 token 隔离：切换账号或 401 清 token 后自动失效，避免串用上一用户的可见候选。
let cache: FormOptionsResp | null = null
let cacheKey = ''
let cachedAt = 0
let pending: Promise<FormOptionsResp> | null = null
let pendingKey = ''

export function invalidateFormOptions() {
  cache = null
  cacheKey = ''
  cachedAt = 0
}

/**
 * 拉取后端全局表单选项目录（60s 缓存、并发去重）；接口异常时回退到与后端校验对齐的静态兜底，
 * 避免滚动发布或网络抖动导致表单无法打开。动态候选由各页面已加载资源列表补齐。
 */
export async function loadFormOptions(force = false): Promise<FormOptionsResp> {
  const token = getToken() || ''
  if (!force && cache && cacheKey === token && Date.now() - cachedAt < CACHE_TTL_MS) return cache
  if (pending && pendingKey === token) return pending
  pendingKey = token
  const request = apiGet.formOptions()
    .then((resp) => {
      const next = { ...FALLBACK_OPTIONS, ...resp }
      if ((getToken() || '') === token) {
        cache = next
        cacheKey = token
        cachedAt = Date.now()
      }
      return next
    })
    .catch(() => ({ ...FALLBACK_OPTIONS }))
    .finally(() => {
      if (pending === request) {
        pending = null
        pendingKey = ''
      }
    })
  pending = request
  return request
}

export function useFormOptions() {
  const options = reactive<FormOptionsResp>({ ...FALLBACK_OPTIONS })
  const loading = ref(false)

  async function load(force = false) {
    loading.value = true
    try {
      Object.assign(options, await loadFormOptions(force))
    } finally {
      loading.value = false
    }
  }

  load()
  return { options, loading, load }
}

/** 将字符串候选去重、排序并转为下拉选项；label 可自定义显示格式。 */
export function stringOptions(values: Array<string | undefined | null>, labelFn?: (value: string) => string): SelectOption[] {
  const unique = Array.from(new Set(values.map((v) => (v ?? '').trim()).filter(Boolean))).sort((a, b) => a.localeCompare(b))
  return unique.map((value) => ({ label: labelFn ? labelFn(value) : value, value }))
}

/** 合并多组 SelectOption 并按 value 去重（先出现者优先）。 */
export function mergeOptions(...groups: SelectOption[][]): SelectOption[] {
  const seen = new Set<string>()
  const out: SelectOption[] = []
  for (const group of groups) {
    for (const opt of group) {
      if (!opt || seen.has(opt.value)) continue
      seen.add(opt.value)
      out.push(opt)
    }
  }
  return out
}

/** 解析表单里的逗号/换行分隔多值（用于历史文本兼容，新表单应使用多选下拉）。 */
export function parseMultiValue(value: string | string[] | undefined): string[] {
  if (Array.isArray(value)) return value.map((v) => v.trim()).filter(Boolean)
  return (value ?? '').split(/[\n,，]+/).map((v) => v.trim()).filter(Boolean)
}