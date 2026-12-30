import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { TOKEN_KEY } from './client'
import { apiDel, apiGet, apiPost, apiPut } from './endpoints'

const store = new Map<string, string>()

function stubGlobals() {
  vi.stubGlobal('localStorage', {
    getItem: (k: string) => store.get(k) ?? null,
    setItem: (k: string, v: string) => store.set(k, v),
    removeItem: (k: string) => store.delete(k),
  })
  vi.stubGlobal('window', { location: { pathname: '/web/model-versions', href: '' } })
}

function okResponse(data: unknown) {
  return { ok: true, status: 200, json: async () => ({ code: 0, message: 'ok', data }) }
}

describe('endpoints query encoding', () => {
  beforeEach(() => {
    stubGlobals()
    store.set(TOKEN_KEY, 't')
  })
  afterEach(() => {
    vi.unstubAllGlobals()
    store.clear()
  })

  it('modelVersions 过滤空值并编码筛选参数', async () => {
    const fetchMock = vi.fn().mockResolvedValue(okResponse([]))
    vi.stubGlobal('fetch', fetchMock)
    await apiGet.modelVersions(50, {
      modelName: 'gpr net', metricName: 'accuracy', metricMin: '0.8', archiveStatus: '', experimentBatch: undefined,
    })
    const url = (fetchMock.mock.calls[0] as unknown as [string, RequestInit])[0]
    expect(url).toBe('/api/v1/model-versions?limit=50&modelName=gpr+net&metricName=accuracy&metricMin=0.8')
  })

  it('experimentData 支持多维反向查询参数', async () => {
    const fetchMock = vi.fn().mockResolvedValue(okResponse([]))
    vi.stubGlobal('fetch', fetchMock)
    await apiGet.experimentData(200, {
      keyword: 'gpr', modelName: 'gpr-net', hyperparamName: 'lr', hyperparamMin: '0.001', hyperparamMax: '0.1',
    })
    const url = (fetchMock.mock.calls[0] as unknown as [string, RequestInit])[0]
    expect(url).toContain('limit=200')
    expect(url).toContain('keyword=gpr')
    expect(url).toContain('hyperparamName=lr')
    expect(url).toContain('hyperparamMin=0.001')
  })

  it('在线 IDE 文件读写/移动/提交/回滚/运行端点路径与查询参数正确', async () => {
    const fetchMock = vi.fn().mockResolvedValue(okResponse({}))
    vi.stubGlobal('fetch', fetchMock)
    await apiGet.repoFile('repo 1', 'src/my model.py')
    await apiPut.saveRepoFile('repo1', 'train.py', 'print(1)')
    await apiDel.repoFile('repo1', 'src/old.py')
    await apiPost.createDir('repo1', 'src/utils')
    await apiPost.moveRepoPath('repo1', 'a.py', 'src/a.py')
    await apiPost.commitRepo('repo1', { message: 'init' })
    await apiPost.rollbackCommit('repo1', 'abc123')
    await apiPost.experimentRun('repo1', { id: 'run-1', type: 'training', params: { lr: 0.001 } })
    await apiPost.cancelExperimentRun('repo1', 'run-1')
    await apiGet.repoCommitDiff('repo1', 'abc123')
    await apiGet.repoExperimentRuns('repo1', 20)
    await apiGet.repoExperimentRun('repo1', 'run-1')
    const calls = fetchMock.mock.calls as unknown as Array<[string, RequestInit]>
    const urls = calls.map((c) => c[0])
    const methods = calls.map((c) => c[1]?.method ?? 'GET')
    expect(urls[0]).toBe('/api/v1/repos/repo%201/file?path=src%2Fmy%20model.py')
    expect(urls[1]).toBe('/api/v1/repos/repo1/file?path=train.py')
    expect(methods[1]).toBe('PUT')
    expect(JSON.parse(String(calls[1][1].body))).toEqual({ content: 'print(1)' })
    expect(urls[2]).toBe('/api/v1/repos/repo1/file?path=src%2Fold.py')
    expect(methods[2]).toBe('DELETE')
    expect(urls[3]).toBe('/api/v1/repos/repo1/fs/mkdir')
    expect(urls[4]).toBe('/api/v1/repos/repo1/fs/move')
    expect(urls[5]).toBe('/api/v1/repos/repo1/commits')
    expect(urls[6]).toBe('/api/v1/repos/repo1/commits/abc123/rollback')
    expect(urls[7]).toBe('/api/v1/repos/repo1/experiment-runs')
    expect(urls[8]).toBe('/api/v1/repos/repo1/experiment-runs/run-1/cancel')
    expect(urls[9]).toBe('/api/v1/repos/repo1/commits/abc123/diff')
    expect(urls[10]).toBe('/api/v1/repos/repo1/experiment-runs?limit=20')
    expect(urls[11]).toBe('/api/v1/repos/repo1/experiment-runs/run-1')
  })

  it('工作空间/仓库更新、AI 配置与删除端点正确', async () => {
    const fetchMock = vi.fn().mockResolvedValue(okResponse({}))
    vi.stubGlobal('fetch', fetchMock)
    await apiPut.updateWorkspace('ws 1', { name: '新名称' })
    await apiPut.updateRepo('repo1', { name: '新仓库', language: 'python' })
    await apiGet.aiAssistConfig()
    await apiPost.aiAssist({ action: 'chat', prompt: '你好', webSearch: true, model: 'qwen-plus' })
    await apiDel.deleteRepo('repo1')
    await apiDel.repoFile('repo1', 'tmp.txt')
    const calls = fetchMock.mock.calls as unknown as Array<[string, RequestInit]>
    expect(calls.map((c) => c[0])).toEqual([
      '/api/v1/workspaces/ws%201',
      '/api/v1/repos/repo1',
      '/api/v1/ai/assist/config',
      '/api/v1/ai/assist',
      '/api/v1/repos/repo1',
      '/api/v1/repos/repo1/file?path=tmp.txt',
    ])
    expect(calls.map((c) => c[1]?.method ?? 'GET')).toEqual(['PUT', 'PUT', 'GET', 'POST', 'DELETE', 'DELETE'])
    expect(JSON.parse(String(calls[3][1].body))).toMatchObject({ action: 'chat', prompt: '你好', webSearch: true })
  })

  it('模型广场、体验中心与推理服务生命周期端点正确', async () => {
    const fetchMock = vi.fn().mockResolvedValue(okResponse({}))
    vi.stubGlobal('fetch', fetchMock)
    await apiGet.llmModels()
    await apiGet.llmProviders()
    await apiPost.playground({ model: 'qwen-plus', messages: [{ role: 'user', content: 'hi' }], temperature: 0.5, maxTokens: 128 })
    await apiGet.evaluations({ model: 'qwen plus', limit: 20 })
    await apiGet.evaluation('eval/1')
    await apiPost.createEvaluation({ model: 'qwen-plus', samples: [{ input: '1+1', expected: '2' }], maxTokens: 64 })
    await apiPost.scaleInference('svc 1', 3)
    await apiPost.updateInference('svc 1', { replicas: 2 })
    await apiDel.deleteInference('svc 1')
    const calls = fetchMock.mock.calls as unknown as Array<[string, RequestInit]>
    expect(calls.map((c) => c[0])).toEqual([
      '/api/v1/llm/models',
      '/api/v1/llm/providers',
      '/api/v1/inference/playground',
      '/api/v1/inference/evaluations?limit=20&model=qwen+plus',
      '/api/v1/inference/evaluations/eval%2F1',
      '/api/v1/inference/evaluations',
      '/api/v1/inference-services/svc%201/scale',
      '/api/v1/inference-services/svc%201',
      '/api/v1/inference-services/svc%201',
    ])
    expect(calls.map((c) => c[1]?.method ?? 'GET')).toEqual(['GET', 'GET', 'POST', 'GET', 'GET', 'POST', 'POST', 'PUT', 'DELETE'])
    expect(JSON.parse(String(calls[2][1].body))).toMatchObject({ model: 'qwen-plus', maxTokens: 128 })
    expect(JSON.parse(String(calls[5][1].body))).toMatchObject({ model: 'qwen-plus', samples: [{ input: '1+1', expected: '2' }] })
    expect(JSON.parse(String(calls[6][1].body))).toEqual({ replicas: 3 })
  })

  it('消融组、血缘、归档与下载端点路径正确', async () => {
    const fetchMock = vi.fn().mockResolvedValue(okResponse([]))
    vi.stubGlobal('fetch', fetchMock)
    await apiGet.ablationGroups(20, 'gpr-net')
    await apiGet.compareAblationGroup('lr-ablation', 100)
    await apiGet.experimentDataLineage('ed/1')
    await apiPost.archiveModelVersion('mv 1')
    const urls = fetchMock.mock.calls.map((c) => (c as unknown as [string, RequestInit])[0])
    expect(urls[0]).toBe('/api/v1/model-versions/ablation-groups?limit=20&modelName=gpr-net')
    expect(urls[1]).toBe('/api/v1/model-versions/compare?group=lr-ablation&limit=100')
    expect(urls[2]).toBe('/api/v1/experiment-data/ed%2F1/lineage')
    expect(urls[3]).toBe('/api/v1/model-versions/mv%201/archive')
  })

  it('用户软删除端点使用 DELETE /users/:id', async () => {
    const fetchMock = vi.fn().mockResolvedValue(okResponse({ deleted: true }))
    vi.stubGlobal('fetch', fetchMock)
    const res = await apiDel.deleteUser(42)
    expect(res).toEqual({ deleted: true })
    const call = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(call[0]).toBe('/api/v1/users/42')
    expect(call[1]?.method).toBe('DELETE')
  })

  it('GPU 算力容量与管理员节点端点路径正确', async () => {
    const fetchMock = vi.fn().mockResolvedValue(okResponse({}))
    vi.stubGlobal('fetch', fetchMock)
    await apiGet.gpuCapacity()
    await apiGet.clusterNodes()
    const urls = fetchMock.mock.calls.map((c) => (c as unknown as [string, RequestInit])[0])
    expect(urls).toEqual(['/api/v1/cluster/gpu-capacity', '/api/v1/cluster/nodes'])
  })
})
