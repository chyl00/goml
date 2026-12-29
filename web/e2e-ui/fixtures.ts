import type { Page, Route } from '@playwright/test'

// 端到端 Mock API：与 Go 后端契约保持一致（{ code: 0, data }），覆盖所有页面首屏数据。
// 仅用于前端 UI / 响应式 / 无障碍 / 路由性能验证，不替代后端集成测试。

export const NOW = '2026-12-28T09:30:00+08:00'

const workspace = {
  id: 'ws-1', userId: 'u-1', name: '室内巡检恢复实验', description: 'GPR-Net 与消融实验工作空间',
  config: { pythonVersion: '3.11', cuda: '12.4', env: { CUDA_VISIBLE_DEVICES: '0' } },
  createdAt: NOW, updatedAt: NOW,
}

const repo = {
  id: 'repo-1', workspaceId: 'ws-1', name: 'gprnet-recovery', description: '退化图像恢复训练仓库',
  language: 'python',
  config: { pythonVersion: '3.11', dependencies: ['torch==2.11', 'numpy'], env: { CUDA_VISIBLE_DEVICES: '0' }, gpu: 'auto' },
  createdAt: NOW, updatedAt: NOW,
}

const trainPy = 'import torch\n\n\ndef main():\n    print("hello gprnet")\n\n\nif __name__ == "__main__":\n    main()\n'

const files = [
  { id: 1, repoId: 'repo-1', path: 'src', content: '', isDir: true, createdAt: NOW, updatedAt: NOW },
  { id: 2, repoId: 'repo-1', path: 'src/train.py', content: trainPy, isDir: false, createdAt: NOW, updatedAt: NOW },
  { id: 3, repoId: 'repo-1', path: 'README.md', content: '# GPR-Net\n', isDir: false, createdAt: NOW, updatedAt: NOW },
]

const commit = {
  id: 1, repoId: 'repo-1', hash: 'abc123def456', parentHash: '', message: '初始化训练脚本',
  author: 'admin', files: ['src/train.py'], createdAt: NOW,
}

const run = {
  id: 'run-1', repoId: 'repo-1', commitHash: 'abc123def456', type: 'training', modelWeight: 'weights/best.pt',
  params: { name: 'gprnet-abl-lr', lr: 0.001, epochs: 10, batch_size: 16 },
  envConfig: { image: 'mini-ml-trainer:latest', workers: 1, gpuPerWorker: 1, timeoutSeconds: 3600 },
  trainingJobId: 'train-ide-run-1', status: 'running', result: { command: 'python src/train.py', jobPhase: 'Running' },
  createdAt: NOW, updatedAt: NOW,
}

const modelVersion = {
  id: 'mv-1', modelName: 'gpr-net', version: 'v3', trainingJobId: 'train-1', weightPath: 'weights/v3.pt',
  archiveStatus: 'archived', metrics: { accuracy: 0.91 }, hyperparams: { lr: 0.001 },
  ablationGroup: 'lr-ablation', experimentBatch: 'batch-1227', iteration: 120, experimenter: 'admin',
  description: '消融实验', createdAt: NOW,
}

const auditLogs = [
  { id: 1, actor: 'admin', action: 'POST /api/v1/tasks', resource: '/tasks', ip: '10.0.0.8', createdAt: NOW },
]

const permissions = [
  { key: 'dashboard:view', label: '查看仪表盘', group: '概览' },
  { key: 'dashboard:write', label: '管理概览', group: '概览' },
  { key: 'tasks:view', label: '查看任务', group: '算力任务' },
  { key: 'tasks:write', label: '提交任务', group: '算力任务' },
  { key: 'training:view', label: '查看训练作业', group: '算力任务' },
  { key: 'training:write', label: '创建训练作业', group: '算力任务' },
  { key: 'inference:view', label: '查看推理服务', group: '推理服务' },
  { key: 'inference:write', label: '管理推理服务', group: '推理服务' },
  { key: 'models:view', label: '查看模型版本', group: '机器学习' },
  { key: 'experiments:view', label: '查看实验数据', group: '机器学习' },
  { key: 'ide:view', label: '查看在线 IDE', group: '在线 IDE' },
  { key: 'ide:write', label: '编辑在线 IDE', group: '在线 IDE' },
  { key: 'projects:view', label: '查看项目', group: '治理' },
  { key: 'audit:view', label: '查看审计日志', group: '治理' },
  { key: 'users:view', label: '查看用户', group: '系统管理' },
  { key: 'users:write', label: '管理用户', group: '系统管理' },
  { key: 'roles:view', label: '查看角色', group: '系统管理' },
  { key: 'roles:write', label: '管理角色', group: '系统管理' },
]

const allPermissionKeys = permissions.map((p) => p.key)

const roles = [
  { name: 'admin', description: '系统管理员，拥有全部权限', builtin: true, permissions: allPermissionKeys },
  {
    name: 'submit', description: '可提交任务与修改工作空间代码', builtin: true,
    permissions: allPermissionKeys.filter((k) => !k.endsWith(':admin') && k !== 'roles:write' && k !== 'users:write'),
  },
  {
    name: 'viewer', description: '只读访问平台资源', builtin: true,
    permissions: allPermissionKeys.filter((k) => k.endsWith(':view')),
  },
]

const aiConfig = {
  defaultModel: 'qwen-plus',
  models: [
    { id: 'qwen-plus', capabilities: ['chat'], contextWindow: 131072, providers: ['dashscope'], hasLocal: false },
    { id: 'qwen-coder', capabilities: ['chat', 'code'], contextWindow: 65536, providers: ['dashscope'], hasLocal: false },
  ],
  providers: [
    { name: 'dashscope', type: 'openai-compatible', baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1', hasKey: true, disabled: false, configured: true },
  ],
  skills: [
    { id: 'explain', name: '解释代码', description: '逐段讲解代码逻辑', action: 'explain', builtin: true },
    { id: 'review', name: '审查代码', description: '检查缺陷与风险', action: 'review', builtin: true },
    { id: 'fix', name: '修复错误', description: '定位错误并输出修正代码', action: 'fix', builtin: true },
    { id: 'generate', name: '生成代码', description: '按需求生成代码', action: 'generate', needsPrompt: true, builtin: true },
  ],
  webSearchEnabled: true,
  webSearchEndpoint: 'https://cn.bing.com/search',
  maxCodeBytes: 65536,
  maxContextBytes: 8192,
  maxReferenceFiles: 8,
  maxReferenceBytes: 49152,
}

function dataFor(method: string, path: string, search: URLSearchParams): unknown {
  if (path === '/auth/me') return { username: 'admin', roles: ['admin'], permissions: allPermissionKeys }
  if (path === '/auth/login') return { token: 'mock-token' }
  if (path === '/auth/register') return { id: 2 }
  if (path === '/auth/forgot-password') return { token: 'reset-token' }
  if (path === '/auth/reset-password') return { ok: true }

  if (path === '/stats') return { byPhase: { Running: 2, Queued: 1, Succeeded: 8 }, runningByGroup: {} }
  if (path === '/quickstart') return { steps: [{ title: '提交第一个任务', command: 'mc task submit --image busybox', description: '使用 CLI 或页面提交任务' }] }
  if (path === '/tasks' || path === '/training-jobs' || path === '/pipelines' || path === '/inference-services') return []
  if (path === '/inference/stats') return { models: {} }
  if (path === '/inference/usage') return []

  if (path === '/model-versions/ablation-groups') return [{ group: 'lr-ablation', modelName: 'gpr-net', count: 3 }]
  if (path === '/model-versions/compare') return { group: 'lr-ablation', baseline: null, items: [], differences: [] }
  if (path === '/model-versions') return method === 'GET' ? [modelVersion] : modelVersion
  if (path === '/experiment-data') return method === 'GET' ? [] : {}
  if (path.endsWith('/lineage')) return { data: null, modelVersion: null, relatedData: [], relations: [] }
  if (path === '/exports') return method === 'GET' ? [] : { id: 'exp-1' }

  if (path === '/workspaces') return method === 'GET' ? [workspace] : workspace
  if (path === '/workspaces/ws-1') return workspace
  if (path === '/workspaces/ws-1/repos') return method === 'GET' ? [repo] : repo
  if (path === '/repos/repo-1') return repo
  if (path === '/repos/repo-1/files') return files
  if (path === '/repos/repo-1/file') {
    const target = search.get('path') || ''
    return files.find((f) => f.path === target) || files[1]
  }
  if (path === '/repos/repo-1/commits') return method === 'GET' ? [commit] : commit
  if (path === '/repos/repo-1/experiment-runs') return method === 'GET' ? [run] : run
  if (path === '/repos/repo-1/commits/abc123def456') return commit
  if (path === '/repos/repo-1/commits/abc123def456/diff') {
    return {
      hash: 'abc123def456', parentHash: '', message: '初始化训练脚本', author: 'admin', createdAt: NOW,
      stats: { filesChanged: 1, additions: 2, deletions: 0 },
      files: [{
        path: 'src/train.py', action: 'added', oldContent: '', newContent: trainPy,
        additions: 2, deletions: 0,
        lines: [{ type: 'add', newLine: 1, content: 'import torch' }, { type: 'equal', oldLine: 1, newLine: 2, content: '' }],
      }],
    }
  }

  if (path === '/ai/assist/config') return aiConfig
  if (path === '/ai/assist') return {
    action: 'complete', suggestion: 'def train():\n    return None', explanation: '已生成训练函数骨架',
    model: 'qwen-plus', provider: 'dashscope', latencyMs: 128.5, promptTokens: 42, completionTokens: 18, totalCost: 0.0002,
    sources: [], warnings: [],
  }

  if (path === '/projects') return method === 'GET' ? [] : { id: 'proj-1' }
  if (path === '/inference/api-keys') return method === 'GET' ? [] : { id: 'key-1' }
  if (path === '/audit') return auditLogs
  if (path === '/permissions') return permissions
  if (path === '/roles') return method === 'GET' ? roles : { ok: true, name: 'custom_role' }
  if (path.startsWith('/roles/')) {
    const name = decodeURIComponent(path.slice('/roles/'.length))
    return method === 'DELETE' ? { ok: true } : { ok: true, name }
  }
  if (path === '/users') {
    return method === 'GET'
      ? { items: [{ id: 1, username: 'admin', email: 'admin@example.com', roles: ['admin'], createdAt: NOW }], total: 1 }
      : { id: 2 }
  }
  if (path.startsWith('/users/') && path.endsWith('/roles')) return { ok: true }
  if (path === '/inference/playground') return { content: 'pong', model: 'qwen-plus', latencyMs: 50 }

  if (method === 'GET') return []
  return {}
}

export async function installApiMocks(page: Page) {
  await page.route('**/api/v1/**', async (route: Route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname.replace(/^\/api\/v1/, '')
    const body = dataFor(req.method(), path, url.searchParams)
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ code: 0, data: body }),
    })
  })
}

export async function loginAsAdmin(page: Page) {
  await installApiMocks(page)
  await page.addInitScript(() => localStorage.setItem('mcp_token', 'mock-token'))
}