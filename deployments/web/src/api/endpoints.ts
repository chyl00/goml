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
  repos: (wsId: string) => api.get<any[]>(`/workspaces/${encodeURIComponent(wsId)}/repos?limit=50`),
  repoFiles: (repoId: string) => api.get<any[]>(`/repos/${encodeURIComponent(repoId)}/files`),
  repoFile: (repoId: string, path: string) =>
    api.get<any>(`/repos/${encodeURIComponent(repoId)}/files/${encodeURIComponent(path)}`),
  repoCommits: (repoId: string) => api.get<any[]>(`/repos/${encodeURIComponent(repoId)}/commits?limit=10`),
  projects: (limit = 50) => api.get<any[]>(`/projects?limit=${limit}`),
  apiKeys: (limit = 50, project = 'default') =>
    api.get<any[]>(`/inference/api-keys?limit=${limit}&project=${encodeURIComponent(project)}`),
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
  releaseInference: (id: string) => api.post<any>(`/inference-services/${encodeURIComponent(id)}/release`),
  rollbackInference: (id: string) => api.post<any>(`/inference-services/${encodeURIComponent(id)}/rollback`),
  playground: (b: unknown) => api.post<any>('/inference/playground', b),
  createModelVersion: (b: unknown) => api.post<any>('/model-versions', b),
  createExperimentData: (b: unknown) => api.post<any>('/experiment-data', b),
  createExport: (b: unknown) => api.post<any>('/exports', b),
  createWorkspace: (b: unknown) => api.post<any>('/workspaces', b),
  deleteWorkspace: (id: string) => api.del<any>(`/workspaces/${encodeURIComponent(id)}`),
  createRepo: (wsId: string, b: unknown) => api.post<any>(`/workspaces/${encodeURIComponent(wsId)}/repos`, b),
  commitRepo: (repoId: string, b: unknown) => api.post<any>(`/repos/${encodeURIComponent(repoId)}/commits`, b),
  experimentRun: (repoId: string, b: unknown) => api.post<any>(`/repos/${encodeURIComponent(repoId)}/experiment-runs`, b),
  aiAssist: (b: unknown) => api.post<any>('/ai/assist', b),
  createProject: (b: unknown) => api.post<any>('/projects', b),
  deleteProject: (id: string) => api.del<any>(`/projects/${encodeURIComponent(id)}`),
  createApiKey: (b: unknown) => api.post<any>('/inference/api-keys', b),
  revokeApiKey: (id: string) => api.del<any>(`/inference/api-keys/${encodeURIComponent(id)}`),
}

export const apiPut = {
  saveRepoFile: (repoId: string, path: string, content: string) =>
    api.put<any>(`/repos/${encodeURIComponent(repoId)}/files/${encodeURIComponent(path)}`, { content }),
}
