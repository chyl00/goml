import { api } from './client'

// 与后端 routes.go 一一对应的端点清单（参数命名、路径保持原契约）
export const apiGet = {
  tasks: (limit = 50) => api.get<any[]>(`/tasks?limit=${limit}`),
  task: (id: string) => api.get<any>(`/tasks/${encodeURIComponent(id)}`),
  quickstart: () => api.get<any>('/quickstart'),
  trainings: (limit = 50) => api.get<any[]>(`/training-jobs?limit=${limit}`),
  pipelines: (limit = 20) => api.get<any[]>(`/pipelines?limit=${limit}`),
  inferenceServices: (limit = 50) => api.get<any[]>(`/inference-services?limit=${limit}`),
  inferenceStats: () => api.get<any>('/inference/stats'),
  inferenceUsage: (limit = 20) => api.get<any[]>(`/inference/usage?limit=${limit}`),
  modelVersions: (limit = 50) => api.get<any[]>(`/model-versions?limit=${limit}`),
  experimentData: (limit = 50) => api.get<any[]>(`/experiment-data?limit=${limit}`),
  exports: (limit = 50) => api.get<any[]>(`/exports?limit=${limit}`),
  workspaces: (limit = 50) => api.get<any[]>(`/workspaces?limit=${limit}`),
  repos: (wsId: number) => api.get<any[]>(`/workspaces/${wsId}/repos?limit=50`),
  repoFiles: (repoId: number) => api.get<any[]>(`/repos/${repoId}/files`),
  repoFile: (repoId: number, path: string) =>
    api.get<any>(`/repos/${repoId}/files/${encodeURIComponent(path)}`),
  repoCommits: (repoId: number) => api.get<any[]>(`/repos/${repoId}/commits?limit=10`),
  projects: (limit = 50) => api.get<any[]>(`/projects?limit=${limit}`),
  apiKeys: (limit = 50) => api.get<any[]>(`/inference/api-keys?limit=${limit}`),
  audit: (limit = 50) => api.get<any[]>(`/audit?limit=${limit}`),
  stats: () => api.get<any>('/stats'),
}

export const apiPost = {
  login: (username: string, password: string) =>
    api.post<{ token: string }>('/auth/login', { username, password }),
  createTask: (b: unknown) => api.post<any>('/tasks', b),
  cancelTask: (id: string) => api.post<any>(`/tasks/${encodeURIComponent(id)}/cancel`),
  retryPipeline: (id: string) => api.post<any>(`/pipelines/${encodeURIComponent(id)}/retry`),
  createTraining: (b: unknown) => api.post<any>('/training-jobs', b),
  retryTraining: (id: string) => api.post<any>(`/training-jobs/${encodeURIComponent(id)}/retry`),
  createInference: (b: unknown) => api.post<any>('/inference-services', b),
  releaseInference: (name: string) => api.post<any>(`/inference-services/${encodeURIComponent(name)}/release`),
  rollbackInference: (name: string) => api.post<any>(`/inference-services/${encodeURIComponent(name)}/rollback`),
  playground: (b: unknown) => api.post<any>('/inference/playground', b),
  createModelVersion: (b: unknown) => api.post<any>('/model-versions', b),
  createExperimentData: (b: unknown) => api.post<any>('/experiment-data', b),
  createExport: (b: unknown) => api.post<any>('/exports', b),
  createWorkspace: (b: unknown) => api.post<any>('/workspaces', b),
  deleteWorkspace: (id: number) => api.del<any>(`/workspaces/${id}`),
  createRepo: (wsId: number, b: unknown) => api.post<any>(`/workspaces/${wsId}/repos`, b),
  commitRepo: (repoId: number, b: unknown) => api.post<any>(`/repos/${repoId}/commits`, b),
  experimentRun: (repoId: number, b: unknown) => api.post<any>(`/repos/${repoId}/experiment-runs`, b),
  aiAssist: (b: unknown) => api.post<any>('/ai/assist', b),
  createProject: (b: unknown) => api.post<any>('/projects', b),
  deleteProject: (id: number) => api.del<any>(`/projects/${id}`),
  createApiKey: (b: unknown) => api.post<any>('/inference/api-keys', b),
  revokeApiKey: (id: number) => api.del<any>(`/inference/api-keys/${id}`),
}

export const apiPut = {
  saveRepoFile: (repoId: number, path: string, content: string) =>
    api.put<any>(`/repos/${repoId}/files/${encodeURIComponent(path)}`, { content }),
}
