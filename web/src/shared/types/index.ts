// API 响应契约：与后端 internal/types json tag 对齐（lowerCamelCase）。
// endpoints.ts 泛型化基础；视图应优先引用本模块，禁止未类型化声明。

export interface Task {
  id: string
  name?: string
  uid?: string
  jobName?: string
  queueId?: string
  phase: string
  attempt?: number
  message?: string
  priority?: number
  dependsOn?: string[]
  image: string
  entrypoint?: string[]
  command?: string[]
  workingDir?: string
  env?: Record<string, string>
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
  datasetId?: string
  datasetVersion?: string
  datasetBucket?: string
  datasetObjectKey?: string
  datasetSha256?: string
  phase: string
  attempt?: number
  message?: string
  jobName?: string
  cancelRequested?: boolean
  submitter?: string
  createdAt?: string
  updatedAt?: string
  diagnosis?: { likelyCause?: string; suggestion?: string; matchedKeywords?: string[] }
}

export interface InferenceAutoscaling {
  enabled?: boolean
  targetLatencyMs?: number
  targetConcurrency?: number
  targetGpuCacheUsage?: number
  scaleUpCooldownSeconds?: number
  scaleDownAfterSeconds?: number
}

export interface InferenceService {
  id: string
  name?: string
  modelName?: string
  modelVersion?: string
  engine?: string
  backend?: string
  image?: string
  command?: string[]
  args?: string[]
  resources?: Record<string, string>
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
  autoscaling?: InferenceAutoscaling
  crdName?: string
  phase: string
  readyReplicas?: number
  currentReplicas?: number
  message?: string
  submitter?: string
  modelVersionRef?: string
  sourceRunId?: string
  previousModelVersion?: string
  previousModelVersionRef?: string
  previousSourceRunId?: string
  previousImage?: string
  trainingImage?: string
  checkpointSha256?: string
  createdAt?: string
  updatedAt?: string
}

export interface CanaryStats {
  model: string
  provider: string
  requests: number
  errors: number
  errorRate: number
  avgLatencyMs: number
}

export interface RunMetricPoint {
  key?: string
  value: number
  step: number
  timestamp?: number
}

export interface RunDetailResp {
  run: {
    runId: string
    runName?: string
    experimentId?: string
    status?: string
    metrics?: Record<string, number>
    tags?: Record<string, string>
  }
  history?: Record<string, RunMetricPoint[]>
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
  rotatedFrom?: string
}

export interface AuditLog {
  id?: number
  actor?: string
  action?: string
  /** 后端 AuditLogResp.resource（路由模式或资源类型） */
  resource?: string
  /** 兼容历史字段命名，优先读取 resource */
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
  owner?: string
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
  source?: string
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
  ttftMs?: number
  promptTokens?: number
  completionTokens?: number
  totalCost?: number
}

export interface LLMPrice {
  inputPerMillion?: number
  outputPerMillion?: number
  cachedPerMillion?: number
}

export interface LLMModelRoute {
  provider: string
  providerType?: string
  upstreamModel?: string
  weight?: number
  canary?: boolean
  local?: boolean
  price?: LLMPrice
}

// 对齐后端 provider.ModelInfo：模型广场 / 体验中心使用的模型目录
export interface LLMModel {
  id: string
  description?: string
  modelType?: string
  capabilities?: string[]
  contextWindow?: number
  maxOutput?: number
  rateLimitRpm?: number
  version?: string
  docsUrl?: string
  providers?: string[]
  hasLocal?: boolean
  routes?: LLMModelRoute[]
}

// 对齐后端 provider.ProviderInfo：脱敏后的云厂商/本地 Provider 目录
export interface ClusterGPUCapacity {
  supported: boolean
  reason?: string
  source?: 'kubernetes' | 'node-agent' | string
  namespace?: string
  gpuModel?: string
  nodeCount?: number
  updatedAt?: string
  totalGpus: number
  usedGpus: number
  availableGpus: number
  namespaceQuotaGpus: number
  namespaceUsedGpus: number
  namespaceAvailableGpus: number
  myRemainingGpus: number
  maxGpuPerWorker: number
}

export interface GPUProcess {
  pid: number
  name: string
  memoryMb: number
}

export interface GPUDevice {
  index: number
  uuid: string
  model: string
  memoryTotalMb: number
  memoryUsedMb: number
  memoryFreeMb: number
  gpuUtilPercent: number
  memoryUtilPercent: number
  temperatureC: number
  powerDrawW: number
  powerLimitW: number
  occupied: boolean
  processes?: GPUProcess[]
}

export interface GPUNode {
  nodeId: string
  nodeName?: string
  address?: string
  driverVersion?: string
  cudaVersion?: string
  online: boolean
  lastReportAt: string
  lastSeenSeconds: number
  gpus: GPUDevice[]
}

export interface ClusterNodesResp {
  supported: boolean
  reason?: string
  source?: string
  updatedAt?: string
  totalNodes: number
  onlineNodes: number
  totalGpus: number
  usedGpus: number
  availableGpus: number
  nodes: GPUNode[]
}

export interface LLMProvider {
  name: string
  type: string
  baseUrl?: string
  hasKey?: boolean
  disabled?: boolean
  timeoutSeconds?: number
  models?: string[]
  configured?: boolean
}

// --- 补齐缺失接口，统一强类型契约 ---

export interface Pipeline {
  id: string
  name?: string
  image: string
  config?: string
  experimentName?: string
  modelName: string
  minAccuracy: number
  workers: number
  timeoutSeconds: number
  backoffLimit: number
  phase: string
  currentStep?: string
  message: string
  dataTaskId?: string
  trainJobId?: string
  mlflowRunId?: string
  modelVersion?: string
  evalScore: number
  attempt: number
  submitter?: string
  createdAt: string
  updatedAt: string
  steps?: PipelineStep[]
}

export interface PipelineStep {
  id: number
  step: string
  phase: string
  message: string
  createdAt: string
}

export interface ModelVersion {
  id: string
  modelName: string
  version: string
  trainingJobId?: string
  weightPath?: string
  weightArchivePath?: string
  weightSha256?: string
  weightSize?: number
  archiveStatus?: 'archived' | 'external' | 'missing' | string
  metrics?: Record<string, unknown> | string | null
  hyperparams?: Record<string, unknown> | string | null
  ablationGroup?: string
  ablationVars?: Record<string, unknown> | string | null
  baselineVersionId?: string
  experimentBatch?: string
  iteration?: number
  experimenter?: string
  description?: string
  projectId?: string
  createdBy?: string
  createdAt?: string
}

export interface ModelVersionDiff {
  field: string
  value1?: unknown
  value2?: unknown
  diff?: unknown
}

export interface AblationVersionComparison {
  versionId: string
  version: string
  isBaseline: boolean
  diffs: ModelVersionDiff[]
  metricDeltas: Record<string, number>
  changedMetrics: string[]
}

export interface AblationGroupSummary {
  group: string
  modelName: string
  versionCount: number
  baselineVersionId?: string
  latestCreatedAt?: string
}

export interface AblationCompareResp {
  group: string
  baselineId: string
  baselineVersion: string
  versions: ModelVersion[]
  diffs: ModelVersionDiff[]
  comparisons: AblationVersionComparison[]
}

export interface ExperimentData {
  id: string
  dataVersion: string
  sourceDataset?: string
  sourceDatasetVersion?: string
  modelVersionId?: string
  weightPath?: string
  hyperparams?: Record<string, unknown> | string | null
  trainingEnv?: Record<string, unknown> | string | null
  experimenter?: string
  metrics?: Record<string, unknown> | string | null
  experimentBatch?: string
  trainingJobId?: string
  codeVersion?: string
  description?: string
  projectId?: string
  createdBy?: string
  createdAt?: string
  modelVersion?: ModelVersion
}

export interface ExperimentLineageEdge {
  id?: number
  sourceType: string
  sourceId: string
  targetType: string
  targetId: string
  relation: string
  metadata?: Record<string, unknown>
  createdAt?: string
}

export interface ExperimentLineageResp {
  experimentData: ExperimentData
  modelVersion?: ModelVersion
  relations: ExperimentLineageEdge[]
  relatedData: ExperimentData[]
}

export interface ExportJob {
  id: string
  type: 'model_version' | 'experiment_data' | 'batch' | string
  targetIds: string[]
  format: string
  destPath?: string
  status: 'pending' | 'running' | 'completed' | 'failed' | string
  resultPath?: string
  error?: string
  projectId?: string
  createdBy?: string
  createdAt?: string
  updatedAt?: string
}

// ---- 数据集管理 ----
export interface Dataset {
  id: string
  name: string
  projectId?: string
  format: string // jsonl | csv | parquet
  description?: string
  latestVersion: string
  rowCount: number
  status: string
  createdBy?: string
  createdAt: string
}

export interface DatasetColumn {
  name: string
  type: string // string | number | boolean | null
}

export interface DatasetInvalidRow {
  line: number
  reason: string
}

export interface DatasetStats {
  rowCount: number
  columnCount: number
  labelDistribution?: Record<string, number>
  missingCount: number
  invalidRows?: DatasetInvalidRow[]
}

export interface DatasetVersion {
  id: string
  datasetId: string
  version: string
  format: string
  objectKey: string
  sha256: string
  sizeBytes: number
  rowCount: number
  schema: DatasetColumn[]
  stats: DatasetStats
  changeSummary?: string
  status: 'ready' | 'failed' | string
  error?: string
  createdBy?: string
  createdAt: string
}

export interface DatasetPreview {
  columns: DatasetColumn[]
  rows: Array<Record<string, unknown>>
  total: number
  offset: number
  limit: number
}

export interface CreateDatasetReq {
  id?: string
  name: string
  projectId?: string
  format?: string
  description?: string
}

export interface ModelVersionQuery {
  modelName?: string
  ablationGroup?: string
  experimentBatch?: string
  experimenter?: string
  trainingJobId?: string
  archiveStatus?: string
  iterationMin?: number | string
  iterationMax?: number | string
  metricName?: string
  metricMin?: number | string
  metricMax?: number | string
}

export interface ExperimentDataQuery {
  dataVersion?: string
  sourceDataset?: string
  sourceDatasetVersion?: string
  modelVersionId?: string
  modelName?: string
  experimenter?: string
  experimentBatch?: string
  trainingJobId?: string
  keyword?: string
  hyperparamName?: string
  hyperparamMin?: number | string
  hyperparamMax?: number | string
  metricName?: string
  metricMin?: number | string
  metricMax?: number | string
}

export interface RepoFile {
  id: number
  repoId: string
  path: string
  content: string
  isDir: boolean
  createdAt?: string
  updatedAt?: string
}

export interface CommitFileChange {
  path: string
  action: 'added' | 'modified' | 'deleted' | string
}

export interface Commit {
  id: string | number
  repoId?: string
  hash?: string
  parentHash?: string
  message?: string
  author?: string
  files?: CommitFileChange[] | string
  snapshot?: Record<string, string>
  createdAt?: string
}

export interface DiffLine {
  type: 'equal' | 'add' | 'del'
  oldLine?: number
  newLine?: number
  content: string
}

export interface DiffFile {
  path: string
  action: 'added' | 'modified' | 'deleted' | string
  oldContent: string
  newContent: string
  oldLine: number
  newLine: number
  additions: number
  deletions: number
  lines: DiffLine[]
}

export interface DiffStats {
  filesChanged: number
  additions: number
  deletions: number
}

export interface DiffResp {
  hash: string
  parentHash?: string
  message?: string
  author?: string
  createdAt?: string
  stats: DiffStats
  files: DiffFile[]
}

export interface ExperimentRun {
  id: string
  repoId: string
  commitHash?: string
  type: 'training' | 'inference' | string
  modelWeight?: string
  params?: Record<string, unknown> | string
  envConfig?: Record<string, unknown> | string
  trainingJobId?: string
  status: 'pending' | 'running' | 'completed' | 'failed' | 'cancelled' | 'canceled' | string
  result?: Record<string, unknown> | string
  createdAt?: string
  updatedAt?: string
}

export interface CreateExperimentRunReq {
  id: string
  name?: string
  type: 'training' | 'inference'
  commitHash?: string
  modelWeight?: string
  params?: Record<string, unknown>
  envConfig?: Record<string, unknown>
}

export interface User {
  id: number
  username: string
  email?: string
  phone?: string
  age?: number | null
  gender?: 'male' | 'female' | 'other' | 'unknown' | string
  status?: 'active' | 'disabled' | string
  roles: string[]
  createdAt?: string
}

export interface CreateUserReq {
  username: string
  password: string
  email?: string
  phone?: string
  age?: number | null
  gender?: 'male' | 'female' | 'other' | 'unknown'
  status?: 'active' | 'disabled'
  roles?: string[]
}

export interface UpdateUserReq {
  email?: string
  phone?: string
  age?: number | null
  gender?: 'male' | 'female' | 'other' | 'unknown'
  status?: 'active' | 'disabled'
}

export interface RoleDef {
  name: string
  description?: string
  builtin?: boolean
  permissions?: string[]
}

export interface PermissionDef {
  key: string
  label: string
  group: string
  description?: string
}

export interface MeInfo {
  username: string
  roles: string[]
  permissions: string[]
}

export interface QuickStartStep {
  id: string
  title: string
  description: string
  message?: string
  exampleSpec?: Record<string, unknown> | string
  action?: string
  route?: string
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
  id: string
  name?: string
  image?: string
  config?: string
  experimentName?: string
  modelName: string
  minAccuracy?: number
  workers?: number
  timeoutSeconds?: number
  backoffLimit?: number
  submitter?: string
}

export interface CreateModelVersionReq {
  id?: string
  modelName: string
  version?: string
  trainingJobId?: string
  weightPath?: string
  metrics?: Record<string, unknown> | string
  hyperparams?: Record<string, unknown> | string
  ablationGroup?: string
  ablationVars?: Record<string, unknown> | string
  baselineVersionId?: string
  experimentBatch?: string
  iteration?: number
  experimenter?: string
  description?: string
  projectId?: string
}

export interface CreateExperimentDataReq {
  id?: string
  dataVersion?: string
  sourceDataset?: string
  sourceDatasetVersion?: string
  modelVersionId?: string
  weightPath?: string
  hyperparams?: Record<string, unknown> | string
  trainingEnv?: Record<string, unknown> | string
  experimenter?: string
  metrics?: Record<string, unknown> | string
  experimentBatch?: string
  trainingJobId?: string
  codeVersion?: string
  description?: string
  projectId?: string
}

export interface CreateExportReq {
  id?: string
  type: 'model_version' | 'experiment_data' | 'batch' | string
  targetIds: string[]
  format?: string
  destPath?: string
  projectId?: string
}

export interface CommitRepoReq {
  repoId?: string
  message: string
  files?: Array<{ path: string; content?: string; sha?: string; action?: string }>
}

export interface ChatMessage {
  role: 'system' | 'user' | 'assistant' | string
  content: string
}

export interface AiSource {
  title: string
  url: string
  snippet: string
}

export interface AiReference {
  path: string
  content: string
  language?: string
}

export interface AiSkillOption {
  id: string
  name: string
  description: string
  action: string
  needsPrompt?: boolean
  builtin?: boolean
}

export interface AiAssistReq {
  action: string
  language?: string
  code?: string
  prompt?: string
  context?: string
  fileName?: string
  model?: string
  temperature?: number
  maxTokens?: number
  webSearch?: boolean
  history?: ChatMessage[]
  references?: AiReference[]
  conversationId?: string
  repoId?: string
  userMessage?: string
}

export interface AiAssistResp {
  action?: string
  suggestion: string
  explanation?: string
  model?: string
  provider?: string
  latencyMs?: number
  promptTokens?: number
  completionTokens?: number
  totalCost?: number
  sources?: AiSource[]
  warnings?: string[]
  conversationId?: string
}

export interface AiConversation {
  id: string
  repoId: string
  title: string
  createdAt: string
  updatedAt: string
}

export interface AiConversationMessage {
  id: number
  role: 'user' | 'assistant' | string
  content: string
  meta?: AiAssistResp & { action?: string; fileName?: string; references?: string[]; webSearch?: boolean }
  createdAt: string
}

export interface AiConversationListResp {
  items: AiConversation[]
}

export interface AiConversationMessagesResp {
  conversation: AiConversation
  items: AiConversationMessage[]
}

export interface AiModelOption {
  id: string
  label?: string
  source?: 'platform' | 'custom' | string
  capabilities?: string[]
  contextWindow?: number
  providers?: string[]
  hasLocal?: boolean
}

export interface AiCustomProvider {
  id: number
  name: string
  baseUrl: string
  model: string
  hasKey: boolean
  enabled: boolean
  createdAt?: string
  updatedAt?: string
}

export interface AiCustomProviderReq {
  name: string
  baseUrl: string
  model: string
  apiKey?: string
  enabled?: boolean
}

export interface AiProviderOption {
  name: string
  type: string
  baseUrl?: string
  hasKey: boolean
  disabled: boolean
  configured: boolean
}

export interface AiAssistConfig {
  defaultModel: string
  models: AiModelOption[]
  providers: AiProviderOption[]
  skills?: AiSkillOption[]
  webSearchEnabled: boolean
  webSearchEndpoint?: string
  maxCodeBytes: number
  maxContextBytes: number
  maxReferenceFiles?: number
  maxReferenceBytes?: number
  perUserRpm?: number
  perUserConcurrency?: number
  perUserDailyTokens?: number
  requestTimeoutSeconds?: number
}

// --- 模型评测（对齐后端 types.CreateInferenceEvaluationReq / InferenceEvaluationResp）---

export interface InferenceEvalSampleReq {
  input: string
  expected?: string
}

export interface CreateInferenceEvaluationReq {
  model: string
  samples: InferenceEvalSampleReq[]
  maxTokens?: number
  temperature?: number
  passRateMin?: number
  avgLatencyMaxMs?: number
}

export interface InferenceEvalItem {
  input: string
  expected?: string
  output?: string
  passed: boolean
  score: number
  provider?: string
  version?: string
  latencyMs: number
  cost: number
  tokens: number
  error?: string
}

export interface InferenceEvalGate {
  passed: boolean
  reason?: string
  passRateMin?: number
  avgLatencyMaxMs?: number
}

export interface InferenceEvalSummary {
  model?: string
  totalSamples?: number
  passedSamples?: number
  passRate?: number
  avgScore?: number
  avgLatencyMs?: number
  totalCost?: number
  items?: InferenceEvalItem[]
}

export interface InferenceEvaluationResult {
  summary?: InferenceEvalSummary
  gate?: InferenceEvalGate
}

export interface InferenceEvaluationResp {
  id: string
  model: string
  status: string
  totalSamples: number
  passedSamples: number
  passRate: number
  avgScore: number
  avgLatencyMs: number
  totalCost: number
  gatePassed?: boolean
  result?: InferenceEvaluationResult | null
  error?: string
  projectId?: string
  createdBy?: string
  createdAt: string
  updatedAt: string
}

// --- 分页 ---

export interface DeleteResp {
  deleted: boolean
}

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

// 对齐后端 types.FormOptionsResp：表单枚举/默认值来自服务端配置，动态候选按当前用户可见范围聚合。
export interface SelectOption {
  label: string
  value: string
  disabled?: boolean
}

export interface FormOptionsResp {
  finetuneTypes: string[]
  apiKeyScopes: string[]
  exportTypes: string[]
  exportFormats: string[]
  defaultTrainingImage: string
  defaultInferenceImage: string
  trainingImages: string[]
  inferenceImages: string[]
  taskImages: string[]
  experimentNames: string[]
  trainingJobIds: string[]
  modelNames: string[]
  ablationGroups: string[]
  experimentBatches: string[]
  experimenters: string[]
  metricNames: string[]
  hyperparameterNames: string[]
  dataVersions: string[]
  sourceDatasets: string[]
  sourceDatasetVersions: string[]
  codeVersions: string[]
  submitters: string[]
  concurrencyGroups: string[]
}
