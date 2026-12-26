import { api } from './client'
import type {
  Task, TrainingJob, InferenceService, Workspace, Repo, Project,
  ApiKey, AuditLog, UsageRecord, StatsResp, PlaygroundResp,
} from '@/types'

// 与后端 routes.go 一一对应的端点清单（参数命名、路径保持原契约；泛型化消除 any）
export const apiGet = {
  tasks: (limit = 50) => api.get<Task[]>(`/tasks?limit=${limit}`),
  task: (id: string) => api.get<Task>(`/tasks/${encodeURIComponent(id)}`),
  quickstart: () => api.get<{ steps: Array<{ action: string; title: string; message: string; exampleSpec: unknown }> }>('/quickstart'),
  trainings: (limit = 50) => api.get<TrainingJob[]>(`/training-jobs?limit=${limit}`),
  pipelines: (limit = 20) => api.get<unknown[]>(`/pipelines?limit=${limit}`),
  inferenceServices: (limit = 50) => api.get<InferenceService[]>(`/inference-services?limit=${limit}`),
  inferenceStats: () => api.get<{ models: Record<string, unknown> }>('/inference/stats'),
  inferenceUsage: (limit = 20) => api.get<UsageRecord[]>(`/inference/usage?limit=${limit}`),
  modelVersions: (limit = 50) => api.get<unknown[]>(`/model-versions?limit=${limit}`),
  experimentData: (limit = 50) => api.get<unknown[]>(`/experiment-data?limit=${limit}`),
  exports: (limit = 50) => api.get<unknown[]>(`/exports?limit=${limit}`),
  workspaces: (limit = 50) => api.get<Workspace[]>(`/workspaces?limit=${limit}`),
  repos: (wsId: string) => api.get<Repo[]>(`/workspaces/${encodeURIComponent(wsId)}/repos?limit=50`),
  repoFiles: (repoId: string) => api.get<unknown[]>(`/repos/${encodeURIComponent(repoId)}/files`),
  repoFile: (repoId: string, path: string) =>
    api.get<{ path: string; content: string }>(`/repos/${encodeURIComponent(repoId)}/files/${encodeURIComponent(path)}`),
  repoCommits: (repoId: string) => api.get<unknown[]>(`/repos/${encodeURIComponent(repoId)}/commits?limit=10`),
  projects: (limit = 50) => api.get<Project[]>(`/projects?limit=${limit}`),
  apiKeys: (limit = 50, project = 'default') =>
    api.get<ApiKey[]>(`/inference/api-keys?limit=${limit}&project=${encodeURIComponent(project)}`),
  audit: (limit = 50) => api.get<AuditLog[]>(`/audit?limit=${limit}`),
  stats: () => api.get<StatsResp>('/stats'),
}

export const apiPost = {
  login: (username: string, password: string) =>
    api.post<{ token: string }>('/auth/login', { username, password }),
  createTask: (b: unknown) => api.post<Task>('/tasks', b),
  cancelTask: (id: string) => api.post<Task>(`/tasks/${encodeURIComponent(id)}/cancel`),
  retryPipeline: (id: string) => api.post<unknown>(`/pipelines/${encodeURIComponent(id)}/retry`),
  createTraining: (b: unknown) => api.post<TrainingJob>('/training-jobs', b),
  retryTraining: (id: string) => api.post<TrainingJob>(`/training-jobs/${encodeURIComponent(id)}/retry`),
  createInference: (b: unknown) => api.post<InferenceService>('/inference-services', b),
  releaseInference: (id: string) => api.post<InferenceService>(`/inference-services/${encodeURIComponent(id)}/release`),
  rollbackInference: (id: string) => api.post<InferenceService>(`/inference-services/${encodeURIComponent(id)}/rollback`),
  playground: (b: unknown) => api.post<PlaygroundResp>('/inference/playground', b),
  createModelVersion: (b: unknown) => api.post<unknown>('/model-versions', b),
  createExperimentData: (b: unknown) => api.post<unknown>('/experiment-data', b),
  createExport: (b: unknown) => api.post<unknown>('/exports', b),
  createWorkspace: (b: unknown) => api.post<Workspace>('/workspaces', b),
  deleteWorkspace: (id: string) => api.del<unknown>(`/workspaces/${encodeURIComponent(id)}`),
  createRepo: (wsId: string, b: unknown) => api.post<Repo>(`/workspaces/${encodeURIComponent(wsId)}/repos`, b),
  commitRepo: (repoId: string, b: unknown) => api.post<unknown>(`/repos/${encodeURIComponent(repoId)}/commits`, b),
  experimentRun: (repoId: string, b: unknown) => api.post<unknown>(`/repos/${encodeURIComponent(repoId)}/experiment-runs`, b),
  aiAssist: (b: unknown) => api.post<unknown>('/ai/assist', b),
  createProject: (b: unknown) => api.post<Project>('/projects', b),
  deleteProject: (id: string) => api.del<unknown>(`/projects/${encodeURIComponent(id)}`),
  createApiKey: (b: unknown) => api.post<ApiKey>('/inference/api-keys', b),
  revokeApiKey: (id: string) => api.del<unknown>(`/inference/api-keys/${encodeURIComponent(id)}`),
}

export const apiPut = {
  saveRepoFile: (repoId: string, path: string, content: string) =>
    api.put<{ saved: boolean }>(`/repos/${encodeURIComponent(repoId)}/files/${encodeURIComponent(path)}`, { content }),
}
