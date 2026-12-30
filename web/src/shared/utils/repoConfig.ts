import { parse } from 'yaml'

export interface RepoConfigParams {
  lr?: number
  epochs?: number
  batchSize?: number
  extra: Record<string, unknown>
  invalidFields: string[]
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function parsePositiveNumber(value: unknown): number | undefined {
  let parsed: number
  if (typeof value === 'number') parsed = value
  else if (typeof value === 'string' && value.trim() !== '') parsed = Number(value.trim())
  else return undefined
  return Number.isFinite(parsed) && parsed > 0 ? parsed : undefined
}

function parsePositiveInt(value: unknown): number | undefined {
  const parsed = parsePositiveNumber(value)
  return parsed !== undefined && Number.isInteger(parsed) ? parsed : undefined
}

/**
 * 从仓库 config.yaml 解析运行参数：
 * - lr / epochs / batch_size 优先取顶层字段，其次取 train 区块（仓库模板约定）；
 * - 其余字段原样保留在 extra，供高级参数 JSON 使用；
 * - 被表单消费的字段会从 extra（含 train 区块）中移除，避免提交时重复定义。
 */
export function parseRepoConfigParams(content: string): RepoConfigParams {
  if (!content.trim()) return { extra: {}, invalidFields: [] }
  let parsed: unknown
  try {
    parsed = parse(content)
  } catch (error) {
    const detail = error instanceof Error ? error.message : String(error)
    throw new Error(`config.yaml 不是有效的 YAML：${detail}`)
  }
  if (parsed == null) return { extra: {}, invalidFields: [] }
  if (!isRecord(parsed)) throw new Error('config.yaml 顶层必须是键值对象')

  const extra: Record<string, unknown> = { ...parsed }
  const invalidFields: string[] = []
  const rawTrain = extra.train
  const train = isRecord(rawTrain) ? { ...rawTrain } : undefined

  const take = (
    source: Record<string, unknown> | undefined,
    key: string,
    parseValue: (value: unknown) => number | undefined,
  ): number | undefined => {
    if (!source || !Object.prototype.hasOwnProperty.call(source, key)) return undefined
    const raw = source[key]
    delete source[key]
    const value = parseValue(raw)
    if (value === undefined) {
      invalidFields.push(key)
      return undefined
    }
    return value
  }

  const lr = take(extra, 'lr', parsePositiveNumber) ?? take(train, 'lr', parsePositiveNumber)
  const epochs = take(extra, 'epochs', parsePositiveInt) ?? take(train, 'epochs', parsePositiveInt)
  const batchSize = take(extra, 'batch_size', parsePositiveInt) ?? take(train, 'batch_size', parsePositiveInt)

  if (train) {
    if (Object.keys(train).length > 0) extra.train = train
    else delete extra.train
  }

  const result: RepoConfigParams = { extra, invalidFields: Array.from(new Set(invalidFields)) }
  if (lr !== undefined) result.lr = lr
  if (epochs !== undefined) result.epochs = epochs
  if (batchSize !== undefined) result.batchSize = batchSize
  return result
}

/** 优先根目录 config.yaml / config.yml，其次选择层级最浅的嵌套配置文件。 */
export function pickRepoConfigPath(paths: string[]): string {
  for (const name of ['config.yaml', 'config.yml']) {
    if (paths.includes(name)) return name
  }
  return paths
    .filter((path) => /(^|\/)config\.ya?ml$/i.test(path))
    .sort((a, b) => a.split('/').length - b.split('/').length || a.localeCompare(b))[0] || ''
}