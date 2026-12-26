// API 响应契约：与后端 internal/types json tag 对齐（lowerCamelCase）。
// endpoints.ts 泛型化基础；视图应优先引用本模块，避免 any。

export interface Task {
  id: string
  uid?: string
  jobName?: string
  queueId?: string
  phase: string
  attempt?: number
  message?: string
  priority?: number
  dependsOn?: string[]
  image: string
  command?: string[]
  timeoutSeconds?: number
  backoffLimit?: number
  concurrencyGroup?: string
  spot?: boolean
  callbackUrl?: string
  labels?: Record<string, string>
  gangSize?: number
  resources?: Record<string, string>
  cancelRequested?: boolean
  submitter?: string
  createdAt?: string
  updatedAt?: string
}

export interface TrainingJob {
  id: string
  name?: string
  image?: string
  command?: string[]
  config?: string
  workers?: number
  gpuPerWorker?: number
  resources?: Record<string, string>
  timeoutSeconds?: number
  backoffLimit?: number
  resume?: boolean
  spot?: boolean
  checkpointS3Uri?: string
  experimentName?: string
  mlflowExperimentId?: string
  mlflowRunId?: string
  modelName?: string
  modelVersion?: string
  phase: string
  attempt?: number
  message?: string
  jobName?: string
  cancelRequested?: boolean
  submitter?: string
  createdAt?: string
  updatedAt?: string
}

export interface InferenceService {
  id: string
  name?: string
  modelName?: string
  modelVersion?: string
  engine?: string
  backend?: string
  image?: string
  port?: number
  replicas?: number
  minReplicas?: number
  maxReplicas?: number
  gpuPerReplica?: number
  env?: Record<string, string>
  endpoint?: string
  serviceType?: string
  nodePort?: number
  healthPath?: string
  maxConcurrency?: number
  crdName?: string
  phase: string
  readyReplicas?: number
  currentReplicas?: number
  message?: string
  submitter?: string
  createdAt?: string
  updatedAt?: string
}

export interface Workspace {
  id: string
  userId?: string
  name?: string
  description?: string
  config?: Record<string, unknown> | string
  createdAt?: string
  updatedAt?: string
}

export interface Repo {
  id: string
  workspaceId?: string
  name?: string
  description?: string
  language?: string
  config?: Record<string, unknown> | string
  createdAt?: string
  updatedAt?: string
}

export interface Project {
  id: string
  name?: string
  namespace?: string
  owner?: string
  tokenBudgetDaily?: number
  tpmLimit?: number
  cpuRequest?: number
  gpuRequest?: number
  enabled?: boolean
  createdAt?: string
  updatedAt?: string
}

export interface ApiKey {
  id: string
  name?: string
  keyPrefix?: string
  project?: string
  scopes?: string[]
  allowedModels?: string[]
  allowedProjects?: string[]
  rpmLimit?: number
  tpmLimit?: number
  tokenBudget?: number
  enabled?: boolean
  expiresAt?: string
  createdBy?: string
  createdAt?: string
  apiKey?: string
}

export interface AuditLog {
  id?: number
  actor?: string
  action?: string
  resourceType?: string
  resourceId?: string
  detail?: Record<string, unknown> | string
  ipAddress?: string
  createdAt?: string
}

export interface UsageRecord {
  id?: number
  requestId?: string
  provider?: string
  model?: string
  modelVersion?: string
  serviceId?: string
  apiKeyId?: string
  project?: string
  promptTokens?: number
  completionTokens?: number
  cachedTokens?: number
  inputCost?: number
  outputCost?: number
  totalCost?: number
  latencyMs?: number
  ttftMs?: number
  tpotMs?: number
  status?: number
  stream?: boolean
  error?: string
  createdAt?: string
}

// 统计：后端 StatsResp = { byPhase, runningByGroup }
export interface StatsResp {
  byPhase: Record<string, number>
  runningByGroup: Record<string, number>
}

export interface PlaygroundResp {
  content?: string
  model?: string
  provider?: string
  latencyMs?: number
  promptTokens?: number
  completionTokens?: number
  totalCost?: number
}

// --- 补齐缺失接口，消除 any ---

export interface Pipeline {
  id: string
  name?: string
  description?: string
  steps?: PipelineStep[]
  phase?: string
  createdAt?: string
  updatedAt?: string
}

export interface PipelineStep {
  id?: string
  name?: string
  type?: string
  config?: Record<string, unknown> | string
  dependsOn?: string[]
  phase?: string
  attempt?: number
  message?: string
}

export interface ModelVersion {
  id: string
  runId?: string
  modelName?: string
  version?: number
  stage?: string
  sourceRunId?: string
  trainingImage?: string
  checkpointSha256?: string
  signature?: Record<string, unknown> | string
  createdAt?: string
}

export interface ExperimentData {
  id: string
  experimentId?: string
  runId?: string
  name?: string
  type?: string
  value?: number | string
  unit?: string
  step?: number
  createdAt?: string
}

export interface ExportJob {
  id: string
  name?: string
  type?: string
  config?: Record<string, unknown> | string
  status?: string
  destPath?: string
  resultPath?: string
  createdAt?: string
  updatedAt?: string
}

export interface RepoFile {
  id: string
  repoId?: string
  path: string
  content?: string
  sha?: string
  size?: number
  message?: string
  createdAt?: string
}

export interface Commit {
  id: string
  repoId?: string
  message?: string
  author?: string
  files?: RepoFile[]
  createdAt?: string
}

export interface User {
  id: number
  username: string
  email?: string
  roles: string[]
  createdAt?: string
}

export interface RoleDef {
  name: string
  description?: string
  menus?: string[]
}

export interface QuickStartStep {
  id: string
  title: string
  description: string
  message?: string
  exampleSpec?: Record<string, unknown> | string
  action?: string
  config?: Record<string, unknown> | string
}

export interface InferenceModelSnapshot {
  alias: string
  capabilities?: string[]
  contextWindow?: number
  priceInputPerMillion?: number
  priceOutputPerMillion?: number
  priceCachedPerMillion?: number
  requests?: number
  errors?: number
  tokens?: number
}

// --- 请求 DTO ---

export interface CreatePipelineReq {
  name: string
  description?: string
  steps: Array<{ name: string; type: string; config?: Record<string, unknown>; dependsOn?: string[] }>
}

export interface CreateModelVersionReq {
  id?: string
  runId?: string
  modelName: string
  stage?: string
  version?: number | string
  trainingJobId?: string
  weightPath?: string
  metrics?: Record<string, unknown> | string
  hyperparams?: Record<string, unknown> | string
  ablationGroup?: string
  ablationVars?: Record<string, unknown> | string
  experimenter?: string
  description?: string
}

export interface CreateExperimentDataReq {
  id?: string
  experimentId?: string
  runId?: string
  name?: string
  type?: string
  value?: number | string
  unit?: string
  step?: number
  dataVersion?: string
  sourceDataset?: string
  modelVersionId?: string
  weightPath?: string
  hyperparams?: Record<string, unknown> | string
  trainingEnv?: Record<string, unknown> | string
  metrics?: Record<string, unknown> | string
  experimenter?: string
  description?: string
}

export interface CreateExportReq {
  id?: string
  name?: string
  type: string
  config?: Record<string, unknown>
  targetIds?: string[]
  format?: string
  destPath?: string
}

export interface CommitRepoReq {
  repoId?: string
  message: string
  files: Array<{ path: string; content?: string; sha?: string; action?: string }>
}

export interface AiAssistReq {
  action: string
  language: string
  code: string
  prompt?: string
  context?: string
}

export interface AiAssistResp {
  suggestion: string
  explanation?: string
}

// --- 分页 ---

export interface PageResult<T> {
  items: T[]
  total: number
  page: number
  pageSize: number
}

export interface ApiResponse<T> {
  code: number
  message?: string
  data: T
}
