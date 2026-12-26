import { api } from './client'
import type {
  Task, TrainingJob, InferenceService, Workspace, Repo, Project,
  ApiKey, AuditLog, UsageRecord, StatsResp, PlaygroundResp,
  Pipeline, ModelVersion, ExperimentData, ExportJob, RepoFile, Commit,
  User, RoleDef, QuickStartStep, InferenceModelSnapshot,
  CreatePipelineReq, CreateModelVersionReq, CreateExperimentDataReq,
  CreateExportReq, CommitRepoReq, AiAssistReq, AiAssistResp,
} from '@/types'

// 与后端 routes.go 一一对应的端点清单（参数命名、路径保持原契约；泛型化消除 any）
export const apiGet = {
  tasks: (limit = 50) => api.get<Task[]>(`/tasks?limit=${limit}`),
  task: (id: string) => api.get<Task>(`/tasks/${encodeURIComponent(id)}`),
  quickstart: () => api.get<{ steps: QuickStartStep[] }>('/quickstart'),
  trainings: (limit = 50) => api.get<TrainingJob[]>(`/training-jobs?limit=${limit}`),
  pipelines: (limit = 20) => api.get<Pipeline[]>(`/pipelines?limit=${limit}`),
  inferenceServices: (limit = 50) => api.get<InferenceService[]>(`/inference-services?limit=${limit}`),
  inferenceStats: () => api.get<{ models: Record<string, InferenceModelSnapshot> }>('/inference/stats'),
  inferenceUsage: (limit = 20) => api.get<UsageRecord[]>(`/inference/usage?limit=${limit}`),
  modelVersions: (limit = 50) => api.get<ModelVersion[]>(`/model-versions?limit=${limit}`),
  experimentData: (limit = 50) => api.get<ExperimentData[]>(`/experiment-data?limit=${limit}`),
  exports: (limit = 50) => api.get<ExportJob[]>(`/exports?limit=${limit}`),
  workspaces: (limit = 50) => api.get<Workspace[]>(`/workspaces?limit=${limit}`),
  repos: (wsId: string) => api.get<Repo[]>(`/workspaces/${encodeURIComponent(wsId)}/repos?limit=50`),
  repoFiles: (repoId: string) => api.get<RepoFile[]>(`/repos/${encodeURIComponent(repoId)}/files`),
  repoFile: (repoId: string, path: string) =>
    api.get<RepoFile>(`/repos/${encodeURIComponent(repoId)}/files/${encodeURIComponent(path)}`),
  repoCommits: (repoId: string) => api.get<Commit[]>(`/repos/${encodeURIComponent(repoId)}/commits?limit=10`),
  projects: (limit = 50) => api.get<Project[]>(`/projects?limit=${limit}`),
  apiKeys: (limit = 50, project = 'default') =>
    api.get<ApiKey[]>(`/inference/api-keys?limit=${limit}&project=${encodeURIComponent(project)}`),
  audit: (limit = 50) => api.get<AuditLog[]>(`/audit?limit=${limit}`),
  stats: () => api.get<StatsResp>('/stats'),
  me: () => api.get<{ username: string; roles: string[] }>('/auth/me'),
  users: (limit = 50, offset = 0) => api.get<{ items: User[]; total: number }>(`/users?limit=${limit}&offset=${offset}`),
  roles: () => api.get<RoleDef[]>('/roles'),
}

export const apiPost = {
  login: (username: string, password: string) =>
    api.post<{ token: string }>('/auth/login', { username, password }),
  register: (username: string, password: string, email?: string) =>
    api.post<{ id: number }>('/auth/register', { username, password, email }),
  forgotPassword: (username: string) =>
    api.post<{ token?: string }>('/auth/forgot-password', { username }),
  resetPassword: (token: string, password: string) =>
    api.post<{ ok: boolean }>('/auth/reset-password', { token, password }),
  createTask: (b: Partial<Task>) => api.post<Task>('/tasks', b),
  cancelTask: (id: string) => api.post<Task>(`/tasks/${encodeURIComponent(id)}/cancel`),
  retryPipeline: (id: string) => api.post<Pipeline>(`/pipelines/${encodeURIComponent(id)}/retry`),
  createTraining: (b: Partial<TrainingJob>) => api.post<TrainingJob>('/training-jobs', b),
  retryTraining: (id: string) => api.post<TrainingJob>(`/training-jobs/${encodeURIComponent(id)}/retry`),
  createInference: (b: Partial<InferenceService>) => api.post<InferenceService>('/inference-services', b),
  releaseInference: (id: string) => api.post<InferenceService>(`/inference-services/${encodeURIComponent(id)}/release`),
  rollbackInference: (id: string) => api.post<InferenceService>(`/inference-services/${encodeURIComponent(id)}/rollback`),
  playground: (b: { model: string; messages: Array<{ role: string; content: string }>; temperature?: number; maxTokens?: number }) => api.post<PlaygroundResp>('/inference/playground', b),
  createModelVersion: (b: CreateModelVersionReq) => api.post<ModelVersion>('/model-versions', b),
  createExperimentData: (b: CreateExperimentDataReq) => api.post<ExperimentData>('/experiment-data', b),
  createExport: (b: CreateExportReq) => api.post<ExportJob>('/exports', b),
  createWorkspace: (b: Partial<Workspace>) => api.post<Workspace>('/workspaces', b),
  deleteWorkspace: (id: string) => api.del<{ ok: boolean }>(`/workspaces/${encodeURIComponent(id)}`),
  createRepo: (wsId: string, b: Partial<Repo>) => api.post<Repo>(`/workspaces/${encodeURIComponent(wsId)}/repos`, b),
  commitRepo: (repoId: string, b: CommitRepoReq) => api.post<Commit>(`/repos/${encodeURIComponent(repoId)}/commits`, b),
  experimentRun: (repoId: string, b: Record<string, unknown>) => api.post<{ runId: string }>(`/repos/${encodeURIComponent(repoId)}/experiment-runs`, b),
  aiAssist: (b: AiAssistReq) => api.post<AiAssistResp>('/ai/assist', b),
  createProject: (b: Partial<Project>) => api.post<Project>('/projects', b),
  deleteProject: (id: string) => api.del<{ ok: boolean }>(`/projects/${encodeURIComponent(id)}`),
  createApiKey: (b: Partial<ApiKey>) => api.post<ApiKey>('/inference/api-keys', b),
  revokeApiKey: (id: string) => api.del<{ ok: boolean }>(`/inference/api-keys/${encodeURIComponent(id)}`),
  createUser: (b: { username: string; password: string; roles?: string[]; email?: string }) =>
    api.post<{ id: number }>('/users', b),
}

export const apiPut = {
  saveRepoFile: (repoId: string, path: string, content: string) =>
    api.put<{ saved: boolean }>(`/repos/${encodeURIComponent(repoId)}/files/${encodeURIComponent(path)}`, { content }),
  updateUserRoles: (userId: number, roles: string[]) =>
    api.put<{ ok: boolean }>(`/users/${userId}/roles`, { roles }),
}
