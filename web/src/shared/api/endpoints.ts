import { api, downloadFile, uploadFile } from './client'
import type {
  Task, TrainingJob, InferenceService, Workspace, Repo, Project,
  ApiKey, AuditLog, UsageRecord, StatsResp, PlaygroundResp, LLMModel, LLMProvider, ClusterGPUCapacity, ClusterNodesResp,
  Pipeline, ModelVersion, ExperimentData, ExportJob, RepoFile, Commit, DiffResp, ExperimentRun,
  User, RoleDef, PermissionDef, MeInfo, QuickStartStep, InferenceModelSnapshot,
  AblationGroupSummary, AblationCompareResp, ExperimentLineageResp,
  ModelVersionQuery, ExperimentDataQuery,
  CreatePipelineReq, CreateModelVersionReq, CreateExperimentDataReq,
  CreateExportReq, CreateDatasetReq, CommitRepoReq, CreateExperimentRunReq, AiAssistReq, AiAssistResp, AiAssistConfig,
  AiCustomProvider, AiCustomProviderReq, AiConversation, AiConversationListResp, AiConversationMessagesResp,
  InferenceEvaluationResp, CreateInferenceEvaluationReq, CanaryStats, InferenceAutoscaling, RunDetailResp,
  Dataset, DatasetVersion, DatasetPreview,
  FormOptionsResp, DeleteResp } from '@/shared/types'

// buildQuery 把筛选对象编码为 query string（跳过空值与 undefined/null，统一 URL 编码）。
function buildQuery(params: Record<string, string | number | undefined | null>): string {
  const sp = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined || v === null) continue
    const s = String(v).trim()
    if (s === '') continue
    sp.set(k, s)
  }
  const qs = sp.toString()
  return qs ? `?${qs}` : ''
}

export interface AuditQuery {
  limit?: number
  actor?: string
  resource?: string
  resourceId?: string
  action?: string
  /** RFC3339 起始时间（含） */
  from?: string
  /** RFC3339 结束时间（含） */
  to?: string
}

// 与后端 routes.go 一一对应的端点清单（参数命名、路径保持原契约；全部泛型化强类型）
export const apiGet = {
  tasks: (limit = 50) => api.get<Task[]>(`/tasks?limit=${limit}`),
  task: (id: string) => api.get<Task>(`/tasks/${encodeURIComponent(id)}`),
  quickstart: () => api.get<{ steps: QuickStartStep[] }>('/quickstart'),
  trainings: (limit = 50) => api.get<TrainingJob[]>(`/training-jobs?limit=${limit}`),
  pipelines: (limit = 20) => api.get<Pipeline[]>(`/pipelines?limit=${limit}`),
  pipeline: (id: string) => api.get<Pipeline>(`/pipelines/${encodeURIComponent(id)}`),
  inferenceServices: (limit = 50) => api.get<InferenceService[]>(`/inference-services?limit=${limit}`),
  inferenceStats: () => api.get<{ models: Record<string, InferenceModelSnapshot> }>('/inference/stats'),
  llmModels: () => api.get<LLMModel[]>('/llm/models'),
  llmProviders: () => api.get<LLMProvider[]>('/llm/providers'),
  gpuCapacity: () => api.get<ClusterGPUCapacity>('/cluster/gpu-capacity'),
  clusterNodes: () => api.get<ClusterNodesResp>('/cluster/nodes'),
  evaluations: (filters: { model?: string; limit?: number } = {}) =>
    api.get<InferenceEvaluationResp[]>(`/inference/evaluations${buildQuery({ limit: filters.limit ?? 50, model: filters.model })}`),
  evaluation: (id: string) => api.get<InferenceEvaluationResp>(`/inference/evaluations/${encodeURIComponent(id)}`),
  inferenceUsage: (limit = 20) => api.get<UsageRecord[]>(`/inference/usage?limit=${limit}`),
  canaryStats: (model: string, provider: string) =>
    api.get<CanaryStats>(`/inference/canary/stats${buildQuery({ model, provider })}`),
  run: (runId: string) => api.get<RunDetailResp>(`/runs/${encodeURIComponent(runId)}`),
  modelVersions: (limit = 50, filters: ModelVersionQuery = {}) =>
    api.get<ModelVersion[]>(`/model-versions${buildQuery({ limit, ...filters })}`),
  ablationGroups: (limit = 50, modelName = '') =>
    api.get<AblationGroupSummary[]>(`/model-versions/ablation-groups${buildQuery({ limit, modelName })}`),
  compareAblationGroup: (group: string, limit = 100) =>
    api.get<AblationCompareResp>(`/model-versions/compare${buildQuery({ group, limit })}`),
  experimentData: (limit = 50, filters: ExperimentDataQuery = {}) =>
    api.get<ExperimentData[]>(`/experiment-data${buildQuery({ limit, ...filters })}`),
  experimentDataLineage: (id: string) =>
    api.get<ExperimentLineageResp>(`/experiment-data/${encodeURIComponent(id)}/lineage`),
  exports: (limit = 50) => api.get<ExportJob[]>(`/exports?limit=${limit}`),
  datasets: (limit = 50, projectId?: string) =>
    api.get<Dataset[]>(`/datasets?limit=${limit}${projectId ? `&projectId=${encodeURIComponent(projectId)}` : ''}`),
  dataset: (id: string) => api.get<Dataset>(`/datasets/${encodeURIComponent(id)}`),
  datasetVersions: (id: string, limit = 50) =>
    api.get<DatasetVersion[]>(`/datasets/${encodeURIComponent(id)}/versions?limit=${limit}`),
  datasetVersion: (id: string, version: string) =>
    api.get<DatasetVersion>(`/datasets/${encodeURIComponent(id)}/versions/${encodeURIComponent(version)}`),
  datasetPreview: (id: string, version: string, offset: number, limit = 20) =>
    api.get<DatasetPreview>(
      `/datasets/${encodeURIComponent(id)}/versions/${encodeURIComponent(version)}/preview?offset=${offset}&limit=${limit}`,
    ),
  workspaces: (limit = 50) => api.get<Workspace[]>(`/workspaces?limit=${limit}`),
  workspace: (id: string) => api.get<Workspace>(`/workspaces/${encodeURIComponent(id)}`),
  repos: (wsId: string) => api.get<Repo[]>(`/workspaces/${encodeURIComponent(wsId)}/repos?limit=100`),
  repo: (repoId: string) => api.get<Repo>(`/repos/${encodeURIComponent(repoId)}`),
  repoFiles: (repoId: string) => api.get<RepoFile[]>(`/repos/${encodeURIComponent(repoId)}/files`),
  // path 通过 query 传递，支持 config/training.yaml 等多级目录
  repoFile: (repoId: string, path: string) =>
    api.get<RepoFile>(`/repos/${encodeURIComponent(repoId)}/file?path=${encodeURIComponent(path)}`),
  repoCommits: (repoId: string, limit = 50) => api.get<Commit[]>(`/repos/${encodeURIComponent(repoId)}/commits?limit=${limit}`),
  repoCommit: (repoId: string, hash: string) =>
    api.get<Commit>(`/repos/${encodeURIComponent(repoId)}/commits/${encodeURIComponent(hash)}`),
  repoCommitDiff: (repoId: string, hash: string) =>
    api.get<DiffResp>(`/repos/${encodeURIComponent(repoId)}/commits/${encodeURIComponent(hash)}/diff`),
  repoExperimentRuns: (repoId: string, limit = 50) =>
    api.get<ExperimentRun[]>(`/repos/${encodeURIComponent(repoId)}/experiment-runs?limit=${limit}`),
  repoExperimentRun: (repoId: string, runId: string) =>
    api.get<ExperimentRun>(`/repos/${encodeURIComponent(repoId)}/experiment-runs/${encodeURIComponent(runId)}`),
  aiAssistConfig: () => api.get<AiAssistConfig>('/ai/assist/config'),
  aiProviders: () => api.get<{ items: AiCustomProvider[] }>('/ai/providers'),
  projects: (limit = 50) => api.get<Project[]>(`/projects?limit=${limit}`),
  apiKeys: (limit = 50, project = '') =>
    api.get<ApiKey[]>(`/inference/api-keys${buildQuery({ limit, project })}`),
  audit: (arg: number | AuditQuery = {}) => {
    const q = typeof arg === 'number' ? { limit: arg } : arg
    return api.get<AuditLog[]>(`/audit${buildQuery({
      limit: q.limit ?? 50, actor: q.actor, resource: q.resource, resourceId: q.resourceId, action: q.action, from: q.from, to: q.to,
    })}`)
  },
  stats: () => api.get<StatsResp>('/stats'),
  formOptions: () => api.get<FormOptionsResp>('/form-options'),
  me: () => api.get<MeInfo>('/auth/me'),
  users: (limit = 50, offset = 0) => api.get<{ items: User[]; total: number }>(`/users?limit=${limit}&offset=${offset}`),
  roles: () => api.get<RoleDef[]>('/roles'),
  permissions: () => api.get<PermissionDef[]>('/permissions'),
  aiConversations: (repoId = '') =>
    api.get<AiConversationListResp>(`/ai/conversations${repoId ? `?repoId=${encodeURIComponent(repoId)}` : ''}`),
  aiConversationMessages: (id: string) =>
    api.get<AiConversationMessagesResp>(`/ai/conversations/${encodeURIComponent(id)}/messages`),
}

export const apiPost = {
  login: (username: string, password: string) =>
    api.post<{ token: string }>('/auth/login', { username, password }),
  register: (b: {
    username: string
    password: string
    email?: string
    phone?: string
    age?: number | null
    gender?: 'male' | 'female' | 'other' | 'unknown'
  }) => api.post<{ id: number }>('/auth/register', b),
  forgotPassword: (username: string) =>
    api.post<{ token?: string }>('/auth/forgot-password', { username }),
  resetPassword: (token: string, password: string) =>
    api.post<{ ok: boolean }>('/auth/reset-password', { token, password }),
  createTask: (b: Partial<Task>) => api.post<Task>('/tasks', b),
  cancelTask: (id: string) => api.post<Task>(`/tasks/${encodeURIComponent(id)}/cancel`),
  retryPipeline: (id: string) => api.post<Pipeline>(`/pipelines/${encodeURIComponent(id)}/retry`),
  createTraining: (b: Partial<TrainingJob>) => api.post<TrainingJob>('/training-jobs', b),
  cloneTraining: (b: { from: string; id?: string; name?: string; overrides?: Record<string, unknown> }) =>
    api.post<TrainingJob>('/training-jobs/clone', b),
  cancelTraining: (id: string) => api.post<TrainingJob>(`/training-jobs/${encodeURIComponent(id)}/cancel`),
  retryTraining: (id: string) => api.post<TrainingJob>(`/training-jobs/${encodeURIComponent(id)}/retry`),
  createInference: (b: Partial<InferenceService>) => api.post<InferenceService>('/inference-services', b),
  scaleInference: (id: string, replicas: number) =>
    api.post<InferenceService>(`/inference-services/${encodeURIComponent(id)}/scale`, { replicas }),
  updateInference: (id: string, b: Partial<InferenceService>) =>
    api.put<InferenceService>(`/inference-services/${encodeURIComponent(id)}`, b),
  releaseInference: (
    id: string,
    b: Partial<Pick<InferenceService, 'modelVersion' | 'modelVersionRef' | 'sourceRunId' | 'image' | 'replicas' | 'maxConcurrency' | 'autoscaling'>> = {},
  ) => api.post<InferenceService>(`/inference-services/${encodeURIComponent(id)}/release`, b),
  rollbackInference: (id: string) => api.post<InferenceService>(`/inference-services/${encodeURIComponent(id)}/rollback`),
  playground: (b: { model: string; messages: Array<{ role: string; content: string }>; temperature?: number; maxTokens?: number }) => api.post<PlaygroundResp>('/inference/playground', b),
  createEvaluation: (b: CreateInferenceEvaluationReq) => api.post<InferenceEvaluationResp>('/inference/evaluations', b),
  createModelVersion: (b: CreateModelVersionReq) => api.post<ModelVersion>('/model-versions', b),
  archiveModelVersion: (id: string) => api.post<ModelVersion>(`/model-versions/${encodeURIComponent(id)}/archive`),
  createExperimentData: (b: CreateExperimentDataReq) => api.post<ExperimentData>('/experiment-data', b),
  createExport: (b: CreateExportReq) => api.post<ExportJob>('/exports', b),
  createDataset: (b: CreateDatasetReq) => api.post<Dataset>('/datasets', b),
  uploadDatasetVersion: (id: string, file: File, changeSummary?: string) =>
    uploadFile<DatasetVersion>(`/datasets/${encodeURIComponent(id)}/versions`, file, { changeSummary: changeSummary ?? '' }),
  downloadExport: (id: string, fallbackName = `${id}.zip`) =>
    downloadFile(`/exports/${encodeURIComponent(id)}/download`, fallbackName),
  createWorkspace: (b: Partial<Workspace>) => api.post<Workspace>('/workspaces', b),
  createRepo: (wsId: string, b: Partial<Repo>) => api.post<Repo>(`/workspaces/${encodeURIComponent(wsId)}/repos`, b),
  createDir: (repoId: string, path: string) =>
    api.post<{ path: string }>(`/repos/${encodeURIComponent(repoId)}/fs/mkdir`, { path }),
  moveRepoPath: (repoId: string, from: string, to: string) =>
    api.post<{ from: string; to: string }>(`/repos/${encodeURIComponent(repoId)}/fs/move`, { from, to }),
  commitRepo: (repoId: string, b: CommitRepoReq) => api.post<Commit>(`/repos/${encodeURIComponent(repoId)}/commits`, b),
  rollbackCommit: (repoId: string, hash: string) =>
    api.post<Commit>(`/repos/${encodeURIComponent(repoId)}/commits/${encodeURIComponent(hash)}/rollback`, {}),
  experimentRun: (repoId: string, b: CreateExperimentRunReq) =>
    api.post<ExperimentRun>(`/repos/${encodeURIComponent(repoId)}/experiment-runs`, b),
  cancelExperimentRun: (repoId: string, runId: string) =>
    api.post<ExperimentRun>(`/repos/${encodeURIComponent(repoId)}/experiment-runs/${encodeURIComponent(runId)}/cancel`, {}),
  aiAssist: (b: AiAssistReq) => api.post<AiAssistResp>('/ai/assist', b),
  createAiProvider: (b: AiCustomProviderReq) => api.post<AiCustomProvider>('/ai/providers', b),
  createProject: (b: Partial<Project>) => api.post<Project>('/projects', b),
  createApiKey: (b: Partial<ApiKey>) => api.post<ApiKey>('/inference/api-keys', b),
  rotateApiKey: (id: string, b: { graceSeconds?: number; expiresAt?: string }) =>
    api.post<ApiKey>(`/inference/api-keys/${encodeURIComponent(id)}/rotate`, b),
  createUser: (b: import('@/shared/types').CreateUserReq) =>
    api.post<{ id: number }>('/users', b),
  createRole: (b: { name: string; description?: string; permissions: string[] }) =>
    api.post<{ ok: boolean; name: string }>('/roles', b),
}

export const apiDel = {
  deleteWorkspace: (id: string) => api.del<DeleteResp>(`/workspaces/${encodeURIComponent(id)}`),
  deleteRepo: (repoId: string) => api.del<DeleteResp>(`/repos/${encodeURIComponent(repoId)}`),
  deleteProject: (id: string) => api.del<DeleteResp>(`/projects/${encodeURIComponent(id)}`),
  deleteDataset: (id: string) => api.del<DeleteResp>(`/datasets/${encodeURIComponent(id)}`),
  deleteModelVersion: (id: string) => api.del<DeleteResp>(`/model-versions/${encodeURIComponent(id)}`),
  deleteInference: (id: string) => api.del<DeleteResp>(`/inference-services/${encodeURIComponent(id)}`),
  revokeApiKey: (id: string) => api.del<DeleteResp>(`/inference/api-keys/${encodeURIComponent(id)}`),
  repoFile: (repoId: string, path: string) =>
    api.del<{ deleted: boolean }>(`/repos/${encodeURIComponent(repoId)}/file?path=${encodeURIComponent(path)}`),
  deleteUser: (userId: number) => api.del<DeleteResp>(`/users/${userId}`),
  deleteRole: (name: string) => api.del<DeleteResp>(`/roles/${encodeURIComponent(name)}`),
  deleteAiProvider: (id: number) => api.del<{ deleted: boolean }>(`/ai/providers/${id}`),
  deleteAiConversation: (id: string) =>
    api.del<{ deleted: boolean }>(`/ai/conversations/${encodeURIComponent(id)}`),
}

export const apiPut = {
  saveRepoFile: (repoId: string, path: string, content: string) =>
    api.put<{ saved: boolean; path?: string }>(`/repos/${encodeURIComponent(repoId)}/file?path=${encodeURIComponent(path)}`, { content }),
  updateWorkspace: (id: string, b: Partial<Workspace>) =>
    api.put<Workspace>(`/workspaces/${encodeURIComponent(id)}`, b),
  updateRepo: (repoId: string, b: Partial<Repo>) =>
    api.put<Repo>(`/repos/${encodeURIComponent(repoId)}`, b),
  updateUser: (userId: number, b: import('@/shared/types').UpdateUserReq) =>
    api.put<{ ok: boolean }>(`/users/${userId}`, b),
  updateUserRoles: (userId: number, roles: string[]) =>
    api.put<{ ok: boolean }>(`/users/${userId}/roles`, { roles }),
  updateRole: (name: string, b: { description?: string; permissions?: string[] }) =>
    api.put<{ ok: boolean; name: string }>(`/roles/${encodeURIComponent(name)}`, b),
  updateAiProvider: (id: number, b: AiCustomProviderReq) => api.put<AiCustomProvider>(`/ai/providers/${id}`, b),
  renameAiConversation: (id: string, title: string) =>
    api.put<AiConversation>(`/ai/conversations/${encodeURIComponent(id)}`, { title }),
}


// 流式接口（SSE / 日志流）需要完整 URL，集中在此避免视图硬编码 /api/v1 路径。
export const apiStreamUrl = {
  taskLogs: (id: string) => `/api/v1/tasks/${encodeURIComponent(id)}/logs`,
  trainingLogs: (id: string, rank = 0) =>
    `/api/v1/training-jobs/${encodeURIComponent(id)}/logs?rank=${encodeURIComponent(String(rank))}`,
  playground: '/api/v1/inference/playground/stream',
}
