<script setup lang="ts">
import { parseObject } from '@/shared/utils/json'
import { filterLabelOption } from '@/shared/utils/display'
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import message from '@/shared/utils/message'
import { useAuthStore } from '@/stores/auth'
import {
  AppstoreOutlined, CodeOutlined, DeleteOutlined, EditOutlined, EnvironmentOutlined,
  PlusOutlined, ReloadOutlined, RocketOutlined, SettingOutlined, UploadOutlined,
} from '@ant-design/icons-vue'
import { apiDel, apiGet, apiPost, apiPut } from '@/shared/api/endpoints'
import type { Repo, Workspace } from '@/shared/types'
import { useConfirm } from '@/shared/composables/useCrud'
import { genId } from '@/shared/utils/id'
import { getErrorMessage } from '@/shared/utils/error'
import { languageLabel, type CodeLanguageId } from '@/shared/utils/codeFormat'
import { mergeOptions, stringOptions, useFormOptions } from '@/shared/composables/formOptions'

const route = useRoute()
const router = useRouter()
const confirm = useConfirm()

const auth = useAuthStore()
const canWrite = computed(() => auth.hasPermission('ide:write'))
const canViewIde = computed(() => auth.hasPermission('ide:view'))
const canViewWorkspaces = computed(() => auth.hasPermission('workspaces:view'))

const workspaces = ref<Workspace[]>([])
const repos = ref<Repo[]>([])
const loading = ref(false)
const reposLoading = ref(false)
const error = ref('')
const selectedWsId = ref('')

const workspaceOptions = computed(() =>
  workspaces.value.map((w) => ({
    value: String(w.id),
    label: `${w.name || w.id}${w.id ? ` · ${w.id}` : ''}`,
  })),
)
const selectedWorkspace = computed(() => workspaces.value.find((w) => String(w.id) === selectedWsId.value) || null)

const repoLanguageOptions = [
  { value: 'python', label: 'Python' },
  { value: 'javascript', label: 'JavaScript' },
  { value: 'typescript', label: 'TypeScript' },
  { value: 'go', label: 'Go' },
  { value: 'shell', label: 'Shell' },
  { value: 'other', label: '其他' },
]

const { options: formOptions } = useFormOptions()
// 镜像候选：平台默认镜像 + 已有仓库环境配置；GPU 规格统一在发起实验运行时选择。
const repoImageOptions = computed(() => mergeOptions(
  stringOptions([formOptions.defaultTrainingImage, formOptions.defaultInferenceImage]),
  stringOptions([...formOptions.trainingImages, ...formOptions.inferenceImages]),
  stringOptions(repos.value.map((r) => String(parseObject(r.config).image || ''))),
))
async function loadWorkspaces() {
  loading.value = true
  error.value = ''
  try {
    workspaces.value = (await apiGet.workspaces(100)) || []
    const fromQuery = String(route.query.ws || '')
    const exists = workspaces.value.some((w) => String(w.id) === fromQuery)
    if (exists) selectedWsId.value = fromQuery
    else if (!workspaces.value.some((w) => String(w.id) === selectedWsId.value)) {
      selectedWsId.value = workspaces.value[0] ? String(workspaces.value[0].id) : ''
    }
    await loadRepos()
  } catch (e) {
    error.value = getErrorMessage(e, '加载工作空间失败')
  } finally {
    loading.value = false
  }
}

async function loadRepos() {
  if (!selectedWsId.value) {
    repos.value = []
    return
  }
  reposLoading.value = true
  try {
    repos.value = (await apiGet.repos(selectedWsId.value)) || []
  } catch (e) {
    message.error(getErrorMessage(e, '加载仓库列表失败'))
    repos.value = []
  } finally {
    reposLoading.value = false
  }
}

function switchWorkspace(id: string) {
  selectedWsId.value = id
  router.replace({ path: '/repos', query: { ...route.query, ws: id } })
}

watch(selectedWsId, (id, prev) => {
  if (id && id !== prev) loadRepos()
})

onMounted(loadWorkspaces)

function openIde(repo: Repo) {
  router.push({ path: '/ide', query: { repo: String(repo.id), name: repo.name || repo.id, ws: selectedWsId.value } })
}

// ---------- 仓库配置解析与摘要 ----------
function repoLanguageLabel(repo: Repo): string {
  const known: CodeLanguageId[] = ['python', 'javascript', 'typescript', 'json', 'yaml', 'markdown', 'html', 'css', 'sql', 'shell', 'text']
  const normalized = (repo.language || 'python').toLowerCase() as CodeLanguageId
  return languageLabel(known.includes(normalized) ? normalized : 'text')
}

function repoEnvSummary(repo: Repo): string[] {
  const o = parseObject(repo.config)
  const chips: string[] = []
  if (o.pythonVersion) chips.push(`Python ${String(o.pythonVersion)}`)
  const deps = Array.isArray(o.dependencies) ? o.dependencies : Array.isArray(o.packages) ? o.packages : []
  if (deps.length) chips.push(`${deps.length} 个依赖`)
  const env = parseObject(o.env)
  if (Object.keys(env).length) chips.push(`${Object.keys(env).length} 个环境变量`)
  if (o.image) chips.push(`镜像 ${String(o.image)}`)
  return chips
}

function fmtTime(iso?: string): string {
  if (!iso) return '-'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
}

// ---------- 仓库模板 ----------
interface TemplateFile {
  path: string
  content: string
}

const TEMPLATES: Record<string, { label: string; desc: string; files: TemplateFile[] }> = {
  blank: { label: '空白仓库', desc: '不生成任何文件，从零开始编写代码', files: [] },
  pytorch: {
    label: 'PyTorch 训练模板',
    desc: 'train.py + config.yaml + requirements.txt + README.md，包含训练/验证循环与 checkpoint 保存',
    files: [
      {
        path: 'train.py',
        content: `"""PyTorch 训练模板：支持从 MODEL_WEIGHT 恢复权重，保存 checkpoint 与指标。"""
import argparse
import os
from pathlib import Path

import torch
import torch.nn as nn
from torch.utils.data import DataLoader, TensorDataset


def build_model() -> nn.Module:
    # 在此定义模型结构
    return nn.Sequential(nn.Linear(32, 64), nn.ReLU(), nn.Linear(64, 1))


def build_dataset() -> TensorDataset:
    # 在此接入真实数据集
    x = torch.randn(256, 32)
    y = torch.randn(256, 1)
    return TensorDataset(x, y)


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--epochs", type=int, default=int(os.getenv("EPOCHS", "10")))
    parser.add_argument("--batch-size", type=int, default=int(os.getenv("BATCH_SIZE", "16")))
    parser.add_argument("--lr", type=float, default=float(os.getenv("LR", "1e-3")))
    parser.add_argument("--output-dir", type=str, default=os.getenv("OUTPUT_DIR", "outputs"))
    return parser.parse_args()


def main() -> None:
    args = parse_args()
    device = torch.device("cuda" if torch.cuda.is_available() else "cpu")
    model = build_model().to(device)

    weight_path = os.getenv("MODEL_WEIGHT", "").strip()
    if weight_path and Path(weight_path).is_file():
        state = torch.load(weight_path, map_location=device)
        model.load_state_dict(state["model"] if isinstance(state, dict) and "model" in state else state)
        print(f"[train] loaded weights from {weight_path}")

    loader = DataLoader(build_dataset(), batch_size=args.batch_size, shuffle=True)
    optimizer = torch.optim.AdamW(model.parameters(), lr=args.lr)
    criterion = nn.MSELoss()

    out_dir = Path(args.output_dir)
    out_dir.mkdir(parents=True, exist_ok=True)

    for epoch in range(1, args.epochs + 1):
        model.train()
        total_loss = 0.0
        for xb, yb in loader:
            xb, yb = xb.to(device), yb.to(device)
            optimizer.zero_grad()
            loss = criterion(model(xb), yb)
            loss.backward()
            optimizer.step()
            total_loss += loss.item() * xb.size(0)
        avg_loss = total_loss / len(loader.dataset)
        print(f"epoch {epoch}/{args.epochs} loss={avg_loss:.6f}")

    torch.save({"model": model.state_dict()}, out_dir / "best.pt")
    print(f"[train] saved checkpoint to {out_dir / 'best.pt'}")


if __name__ == "__main__":
    main()
`,
      },
      {
        path: 'config.yaml',
        content: `seed: 42
model:
  name: baseline
train:
  epochs: 10
  batch_size: 16
  lr: 0.001
data:
  root: data/
output:
  dir: outputs/
`,
      },
      {
        path: 'requirements.txt',
        content: `torch>=2.0
numpy>=1.24
pyyaml>=6.0
mlflow>=2.0
`,
      },
      {
        path: 'README.md',
        content: `# 训练项目

## 运行方式
- 在在线 IDE 中打开 train.py，修改 build_model / build_dataset。
- 点击右上角「运行」：选择训练类型，填写 lr / epochs / batch_size，指定模型权重（可选），一键提交训练作业。

## 环境变量
- MODEL_WEIGHT：可选，平台运行配置中指定的初始权重路径
- OUTPUT_DIR：可选，checkpoint 输出目录
`,
      },
    ],
  },
  inference: {
    label: '推理脚本模板',
    desc: 'infer.py + requirements.txt + README.md，使用 MODEL_WEIGHT 权重路径执行推理',
    files: [
      {
        path: 'infer.py',
        content: `"""推理脚本模板：读取 MODEL_WEIGHT 指定的权重并执行推理。"""
import os
import argparse

import torch
import torch.nn as nn

def build_model() -> nn.Module:
    # 在此定义与训练时一致的模型结构
    return nn.Sequential(nn.Linear(32, 64), nn.ReLU(), nn.Linear(64, 1))


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--weight", type=str, default=os.getenv("MODEL_WEIGHT", ""))
    args = parser.parse_args()
    if not args.weight:
        raise SystemExit("请指定模型权重：在运行配置中填写 MODEL_WEIGHT 或传 --weight")

    device = torch.device("cuda" if torch.cuda.is_available() else "cpu")
    model = build_model().to(device)
    state = torch.load(args.weight, map_location=device)
    model.load_state_dict(state["model"] if isinstance(state, dict) and "model" in state else state)
    model.eval()

    with torch.no_grad():
        sample = torch.randn(4, 32, device=device)
        preds = model(sample).cpu().tolist()
    print("predictions:", preds)


if __name__ == "__main__":
    main()
`,
      },
      {
        path: 'requirements.txt',
        content: `torch>=2.0
numpy>=1.24
`,
      },
      {
        path: 'README.md',
        content: `# 推理脚本

## 使用方式
1. 修改 infer.py 中的 build_model 为与训练一致的模型结构。
2. 在「实验与模型 → 模型版本」中复制权重路径，或手动填写路径。
3. 在在线 IDE 点击「运行」，类型选择「推理验证」，填入模型权重后提交。
`,
      },
    ],
  },
}

const templateKeys = ['blank', 'pytorch', 'inference'] as const

// ---------- 创建 / 编辑仓库 ----------
interface EnvRow {
  key: string
  value: string
}

const repoModal = reactive({
  open: false,
  editing: false,
  submitting: false,
  error: '',
  id: '',
  name: '',
  description: '',
  language: 'python',
  template: 'pytorch' as string,
  pythonVersion: '3.11',
  depsText: '',
  depsFileName: '',
  depsReplace: false,
  saveRequirements: false,
  envRows: [] as EnvRow[],
  image: '',
  otherConfig: '{}',
})

const editingRepoId = ref('')

function resetRepoForm() {
  repoModal.error = ''
  repoModal.id = ''
  repoModal.name = ''
  repoModal.description = ''
  repoModal.language = 'python'
  repoModal.template = 'pytorch'
  repoModal.pythonVersion = '3.11'
  repoModal.depsText = ''
  repoModal.depsFileName = ''
  repoModal.depsReplace = false
  repoModal.saveRequirements = false
  repoModal.envRows = []
  repoModal.image = ''
  repoModal.otherConfig = '{}'
}

function openCreateRepo() {
  if (!selectedWsId.value) {
    message.warning('请先创建一个工作空间')
    return
  }
  editingRepoId.value = ''
  repoModal.editing = false
  resetRepoForm()
  repoModal.open = true
}

function openEditRepo(repo: Repo) {
  editingRepoId.value = String(repo.id)
  repoModal.editing = true
  repoModal.error = ''
  repoModal.name = repo.name || ''
  repoModal.description = repo.description || ''
  repoModal.language = repo.language || 'python'
  repoModal.id = String(repo.id)
  const o = parseObject(repo.config)
  repoModal.pythonVersion = o.pythonVersion ? String(o.pythonVersion) : ''
  repoModal.image = o.image ? String(o.image) : ''
  const deps = Array.isArray(o.dependencies) ? o.dependencies : Array.isArray(o.packages) ? o.packages : []
  repoModal.depsText = deps.map(String).join('\n')
  repoModal.depsFileName = ''
  repoModal.depsReplace = false
  repoModal.saveRequirements = false
  const env = parseObject(o.env)
  repoModal.envRows = Object.entries(env).map(([key, value]) => ({ key, value: String(value) }))
  const rest: Record<string, unknown> = { ...o }
  for (const key of ['pythonVersion', 'dependencies', 'packages', 'env', 'gpu', 'image']) delete rest[key]
  repoModal.otherConfig = JSON.stringify(rest, null, 2)
  repoModal.open = true
}

function addEnvRow() {
  repoModal.envRows.push({ key: '', value: '' })
}

function removeEnvRow(index: number) {
  repoModal.envRows.splice(index, 1)
}

function parseDependencyLines(text: string): string[] {
  const out: string[] = []
  const seen = new Set<string>()
  for (const rawLine of text.replace(/\r\n/g, '\n').split('\n')) {
    let line = rawLine.trim()
    if (!line || line.startsWith('#')) continue
    line = line.replace(/\s+#.*$/, '').trim()
    if (!line || seen.has(line)) continue
    seen.add(line)
    out.push(line)
  }
  return out
}

function parseTomlDependencyArray(text: string): string[] {
  const key = /dependencies\s*=\s*\[/i.exec(text)
  if (!key) return []
  let i = key.index + key[0].length
  let depth = 1
  let quote = ''
  let body = ''
  for (; i < text.length; i++) {
    const ch = text[i]
    if (quote) {
      body += ch
      if (ch === '\\' && quote === '"') {
        i++
        body += text[i] ?? ''
        continue
      }
      if (ch === quote) quote = ''
      continue
    }
    if (ch === '"' || ch === "'") {
      quote = ch
      body += ch
      continue
    }
    if (ch === '#') {
      while (i < text.length && text[i] !== '\n') i++
      body += '\n'
      continue
    }
    if (ch === '[') depth++
    if (ch === ']') {
      depth--
      if (depth === 0) break
    }
    body += ch
  }
  return Array.from(body.matchAll(/["']([^"']+)["']/g))
    .map((m) => m[1].trim())
    .filter(Boolean)
}

function parseDependencyFile(fileName: string, text: string): string[] {
  const lower = fileName.toLowerCase()
  if (lower.endsWith('.toml')) {
    const items = parseTomlDependencyArray(text)
    if (items.length) return Array.from(new Set(items))
  }
  if (lower.endsWith('.yml') || lower.endsWith('.yaml')) {
    const normalized = text.replace(/\r\n/g, '\n')
    const inline = normalized.match(/^dependencies\s*:\s*\[([^\n]*)\]\s*$/im)
    if (inline) {
      const items = inline[1]
        .split(',')
        .map((part) => part.trim().replace(/^["']|["']$/g, ''))
        .filter(Boolean)
      if (items.length) return Array.from(new Set(items))
    }
    const out: string[] = []
    let inDeps = false
    for (const rawLine of normalized.split('\n')) {
      const trimmed = rawLine.trim()
      if (!trimmed || trimmed.startsWith('#')) continue
      if (!/^\s/.test(rawLine) && /^[A-Za-z0-9_-]+\s*:/.test(rawLine)) {
        inDeps = /^dependencies\s*:/i.test(rawLine)
        continue
      }
      if (!inDeps || !trimmed.startsWith('-')) continue
      const item = trimmed.replace(/^-\s*/, '').replace(/\s+#.*$/, '').trim()
      const named = /^name\s*:\s*(.+)$/i.exec(item)
      const value = (named ? named[1] : item).replace(/^["']|["']$/g, '').trim()
      if (value) out.push(value)
    }
    if (out.length) return Array.from(new Set(out))
  }
  return parseDependencyLines(text)
}

async function handleDepsUpload(file: File): Promise<boolean> {
  if (file.size > 256 * 1024) {
    message.warning('依赖文件不能超过 256 KB')
    return false
  }
  try {
    const text = await file.text()
    const incoming = parseDependencyFile(file.name || 'requirements.txt', text)
    if (!incoming.length) {
      message.warning('未从文件中解析出有效依赖，请检查文件内容')
      return false
    }
    const existing = parseDependencyLines(repoModal.depsText)
    const next = repoModal.depsReplace ? incoming : Array.from(new Set([...existing, ...incoming]))
    repoModal.depsText = next.join('\n')
    repoModal.depsFileName = file.name
    message.success(`已导入 ${incoming.length} 个依赖，当前共 ${next.length} 个`)
  } catch (e) {
    message.error(getErrorMessage(e, '读取依赖文件失败'))
  }
  return false
}

function buildRepoConfig(): Record<string, unknown> {
  let rest: Record<string, unknown> = {}
  const rawOther = repoModal.otherConfig.trim()
  if (rawOther && rawOther !== '{}') {
    let parsed: unknown
    try {
      parsed = JSON.parse(rawOther)
    } catch {
      throw new Error('其它配置不是合法 JSON')
    }
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      throw new Error('其它配置必须是 JSON 对象')
    }
    rest = parsed as Record<string, unknown>
  }
  const config: Record<string, unknown> = { ...rest }
  if (repoModal.pythonVersion.trim()) config.pythonVersion = repoModal.pythonVersion.trim()
  const deps = parseDependencyLines(repoModal.depsText)
  if (deps.length) config.dependencies = deps
  const env: Record<string, string> = {}
  for (const row of repoModal.envRows) {
    const key = row.key.trim()
    if (!key) continue
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(key)) throw new Error(`环境变量名「${key}」不合法（需以字母或下划线开头）`)
    env[key] = row.value
  }
  if (Object.keys(env).length) config.env = env
  if (repoModal.image.trim()) config.image = repoModal.image.trim()
  return config
}

async function submitRepo() {
  if (repoModal.submitting) return
  const name = repoModal.name.trim()
  if (!name) {
    repoModal.error = '请填写仓库名称'
    return
  }
  let config: Record<string, unknown>
  try {
    config = buildRepoConfig()
  } catch (e) {
    repoModal.error = getErrorMessage(e, '配置格式错误')
    return
  }
  repoModal.submitting = true
  repoModal.error = ''
  const deps = parseDependencyLines(repoModal.depsText)
  const shouldSaveRequirements = repoModal.saveRequirements && deps.length > 0
  const requirementsContent = deps.length ? `${deps.join('\n')}\n` : ''
  try {
    if (repoModal.editing) {
      await apiPut.updateRepo(editingRepoId.value, {
        name,
        description: repoModal.description.trim(),
        language: repoModal.language,
        config,
      })
      let requirementError = ''
      if (shouldSaveRequirements) {
        try {
          await apiPut.saveRepoFile(editingRepoId.value, 'requirements.txt', requirementsContent)
        } catch (e) {
          requirementError = getErrorMessage(e, 'requirements.txt 保存失败')
        }
      }
      repoModal.open = false
      if (requirementError) message.warning(`仓库配置已更新，但${requirementError}`)
      else message.success('仓库配置已更新')
      await loadRepos()
      return
    }
    if (!selectedWsId.value) throw new Error('请先选择工作空间')
    const repoId = genId('repo')
    await apiPost.createRepo(selectedWsId.value, {
      id: repoId,
      name,
      description: repoModal.description.trim(),
      language: repoModal.language,
      config,
    })
    const template = TEMPLATES[repoModal.template] || TEMPLATES.blank
    let templateError = ''
    if (template.files.length > 0) {
      try {
        for (const f of template.files) {
          await apiPut.saveRepoFile(repoId, f.path, f.content)
        }
      } catch (e) {
        templateError = getErrorMessage(e, '模板文件写入失败')
      }
    }
    if (shouldSaveRequirements) {
      try {
        await apiPut.saveRepoFile(repoId, 'requirements.txt', requirementsContent)
      } catch (e) {
        const msg = getErrorMessage(e, 'requirements.txt 保存失败')
        templateError = templateError ? `${templateError}；${msg}` : msg
      }
    }
    repoModal.open = false
    await loadRepos()
    if (templateError) {
      message.warning(`仓库「${name}」已创建，但${templateError}，可在 IDE 中手动新建文件`)
    } else {
      message.success(
        template.files.length > 0
          ? `仓库「${name}」已创建，并生成 ${template.files.length} 个模板文件`
          : `仓库「${name}」已创建`,
      )
    }
  } catch (e) {
    repoModal.error = getErrorMessage(e, '保存仓库失败')
  } finally {
    repoModal.submitting = false
  }
}

function removeRepo(repo: Repo) {
  confirm(
    '删除仓库',
    `确定删除仓库「${repo.name || repo.id}」？其下所有文件、提交历史与实验运行记录将一并删除，且不可恢复。`,
    async () => {
      try {
        await apiDel.deleteRepo(String(repo.id))
        await loadRepos()
      } catch (e) {
        message.error(getErrorMessage(e, '删除仓库失败'))
        throw e
      }
    },
  )
}

// ---------- 工作空间创建 ----------
const wsModal = reactive({
  open: false,
  submitting: false,
  error: '',
  name: '',
  description: '',
  pythonVersion: '3.11',
  cudaVersion: '',
})
const wsLanguageOptions = ['3.9', '3.10', '3.11', '3.12']
const cudaOptions = ['', '11.8', '12.1', '12.4', '12.8']

function openCreateWorkspace() {
  wsModal.name = ''
  wsModal.description = ''
  wsModal.pythonVersion = '3.11'
  wsModal.cudaVersion = ''
  wsModal.error = ''
  wsModal.open = true
}

async function submitWorkspace() {
  if (wsModal.submitting) return
  const name = wsModal.name.trim()
  if (!name) {
    wsModal.error = '请填写工作空间名称'
    return
  }
  wsModal.submitting = true
  wsModal.error = ''
  try {
    const config: Record<string, unknown> = {}
    if (wsModal.pythonVersion) config.pythonVersion = wsModal.pythonVersion
    if (wsModal.cudaVersion) config.cudaVersion = wsModal.cudaVersion
    const id = genId('ws')
    await apiPost.createWorkspace({ id, name, description: wsModal.description.trim(), config })
    wsModal.open = false
    await loadWorkspaces()
    selectedWsId.value = id
    await loadRepos()
    message.success(`工作空间「${name}」已创建`)
  } catch (e) {
    wsModal.error = getErrorMessage(e, '创建工作空间失败')
  } finally {
    wsModal.submitting = false
  }
}
</script>

<template>
  <section class="page repos-page" aria-labelledby="repos-page-title">
    <div class="page-header repo-top">
      <div class="page-heading">
        <h1 id="repos-page-title" class="page-title"><CodeOutlined aria-hidden="true" /> 代码仓库</h1>
        <p class="page-sub">每个仓库拥有独立的文件目录、依赖环境、提交历史与实验运行配置，互不影响。</p>
      </div>
      <div class="page-actions top-actions">
        <a-select
          :value="selectedWsId"
          :options="workspaceOptions"
          placeholder="选择工作空间"
          aria-label="选择工作空间"
          class="ws-select"
          @change="(v: unknown) => switchWorkspace(String(v ?? ''))"
        />
        <a-button v-if="canWrite" @click="openCreateWorkspace"><PlusOutlined aria-hidden="true" /> 新建工作空间</a-button>
        <a-button :disabled="!canViewWorkspaces" @click="router.push('/workspaces')">管理工作空间</a-button>
        <a-button @click="loadWorkspaces"><ReloadOutlined aria-hidden="true" /> 刷新</a-button>
        <a-button v-if="canWrite" type="primary" :disabled="!selectedWsId" @click="openCreateRepo"><PlusOutlined aria-hidden="true" /> 新建仓库</a-button>
      </div>
    </div>

    <div v-if="selectedWorkspace" class="ws-banner">
      <div class="ws-banner-left">
        <AppstoreOutlined />
        <strong>{{ selectedWorkspace.name || selectedWorkspace.id }}</strong>
        <code>{{ selectedWorkspace.id }}</code>
        <span v-if="selectedWorkspace.description" class="ws-desc">{{ selectedWorkspace.description }}</span>
      </div>
      <div class="ws-banner-right">
        <a-tag v-if="parseObject(selectedWorkspace.config).pythonVersion" color="blue">Python {{ parseObject(selectedWorkspace.config).pythonVersion }}</a-tag>
        <a-tag v-if="parseObject(selectedWorkspace.config).cudaVersion" color="purple">CUDA {{ parseObject(selectedWorkspace.config).cudaVersion }}</a-tag>
        <span class="repo-count">{{ repos.length }} 个仓库</span>
      </div>
    </div>

    <a-alert v-if="error" type="error" show-icon role="alert" :message="error" style="margin-bottom: var(--space-3)">
      <template #action><a-button size="small" @click="loadWorkspaces">重试</a-button></template>
    </a-alert>

    <div v-if="!loading && workspaces.length === 0" class="empty-card">
      <a-empty description="还没有工作空间">
        <a-button v-if="canWrite" type="primary" @click="openCreateWorkspace"><PlusOutlined /> 创建第一个工作空间</a-button>
      </a-empty>
    </div>

    <a-spin v-else :spinning="loading || reposLoading">
      <div v-if="repos.length === 0" class="empty-card">
        <a-empty description="这个工作空间还没有代码仓库">
          <a-button v-if="canWrite" type="primary" @click="openCreateRepo"><PlusOutlined /> 新建仓库</a-button>
        </a-empty>
      </div>

      <div v-else class="repo-grid">
        <div v-for="repo in repos" :key="repo.id" class="repo-card">
          <div class="card-head">
            <div class="card-title">
              <span class="repo-icon"><CodeOutlined /></span>
              <div class="title-text">
                <div class="repo-name">{{ repo.name || repo.id }}</div>
                <code class="repo-id">{{ repo.id }}</code>
              </div>
            </div>
            <a-tag color="blue">{{ repoLanguageLabel(repo) }}</a-tag>
          </div>
          <div class="card-desc">{{ repo.description || '暂无描述' }}</div>
          <div class="env-area">
            <div class="env-label"><EnvironmentOutlined /> 独立环境</div>
            <div class="env-tags">
              <template v-if="repoEnvSummary(repo).length > 0">
                <a-tag v-for="chip in repoEnvSummary(repo)" :key="chip" class="env-tag">{{ chip }}</a-tag>
              </template>
              <span v-else class="env-default">默认运行环境（未额外配置依赖）</span>
            </div>
          </div>
          <div class="card-foot">
            <span class="updated">更新于 {{ fmtTime(repo.updatedAt || repo.createdAt) }}</span>
            <div class="card-actions">
              <a-button size="small" type="primary" :disabled="!canViewIde" @click="openIde(repo)"><RocketOutlined aria-hidden="true" /> 打开 IDE</a-button>
              <a-tooltip v-if="canWrite" title="编辑仓库配置与环境"><a-button size="small" :aria-label="`编辑仓库 ${repo.name}`" @click="openEditRepo(repo)"><EditOutlined aria-hidden="true" /></a-button></a-tooltip>
              <a-tooltip v-if="canWrite" title="删除仓库"><a-button size="small" danger :aria-label="`删除仓库 ${repo.name}`" @click="removeRepo(repo)"><DeleteOutlined aria-hidden="true" /></a-button></a-tooltip>
            </div>
          </div>
        </div>
      </div>
    </a-spin>

    <!-- 创建 / 编辑仓库 -->
    <a-modal
      v-model:open="repoModal.open"
      :title="repoModal.editing ? '编辑仓库与环境配置' : '新建代码仓库'"
      width="760"
      centered
      wrap-class-name="app-form-modal"
      :confirm-loading="repoModal.submitting"
      :ok-text="repoModal.editing ? '保存' : '创建仓库'"
      cancel-text="取消"
      :body-style="{ maxHeight: '72vh', overflowY: 'auto', paddingRight: 'var(--space-1-5)' }"
      @ok="submitRepo"
    >
      <a-form layout="vertical">
        <div class="form-grid two">
          <a-form-item label="仓库名称" required>
            <a-input v-model:value="repoModal.name" placeholder="例如 gprnet-recovery" />
          </a-form-item>
          <a-form-item label="主要语言">
            <a-select v-model:value="repoModal.language" :options="repoLanguageOptions" />
          </a-form-item>
        </div>
        <a-form-item label="描述">
          <a-input v-model:value="repoModal.description" placeholder="这个仓库用于什么实验 / 项目" />
        </a-form-item>

        <template v-if="!repoModal.editing">
          <div class="section-title">初始模板</div>
          <div class="template-grid">
            <button
              v-for="key in templateKeys"
              :key="key"
              type="button"
              class="template-card"
              :class="{ active: repoModal.template === key }"
              :aria-pressed="repoModal.template === key"
              @click="repoModal.template = key"
            >
              <div class="template-label">{{ TEMPLATES[key].label }}</div>
              <div class="template-desc">{{ TEMPLATES[key].desc }}</div>
            </button>
          </div>
        </template>

        <div class="section-title"><SettingOutlined /> 独立运行环境配置</div>
        <div class="form-grid two">
          <a-form-item label="Python 版本">
            <a-select v-model:value="repoModal.pythonVersion" allow-clear placeholder="默认" :options="wsLanguageOptions.map((v) => ({ value: v, label: `Python ${v}` }))" />
          </a-form-item>
          <a-form-item label="默认镜像（可选择已有镜像或输入）">
            <a-auto-complete
              v-model:value="repoModal.image"
              :options="repoImageOptions"
              :filter-option="filterLabelOption"
              :placeholder="formOptions.defaultTrainingImage"
              style="width: 100%"
            />
          </a-form-item>
        </div>
        <div class="modal-hint repo-gpu-hint">GPU 规格不在建仓时固定，统一在在线 IDE 发起实验运行时按集群实时可用算力选择。</div>
        <a-form-item label="依赖包（每行一个，写入 config.dependencies 并在运行实验时安装）">
          <div class="deps-toolbar">
            <a-upload
              :before-upload="handleDepsUpload"
              :show-upload-list="false"
              accept=".txt,.in,.toml,.yml,.yaml"
            >
              <a-button size="small"><UploadOutlined /> 导入依赖文件</a-button>
            </a-upload>
            <a-checkbox v-model:checked="repoModal.depsReplace">覆盖现有依赖（默认合并去重）</a-checkbox>
            <a-checkbox v-model:checked="repoModal.saveRequirements">保存为仓库内 requirements.txt</a-checkbox>
            <span v-if="repoModal.depsFileName" class="deps-file">已导入：{{ repoModal.depsFileName }}</span>
          </div>
          <a-textarea v-model:value="repoModal.depsText" :rows="3" class="mono-input" placeholder="torch>=2.0&#10;numpy&#10;mlflow" />
          <div class="modal-hint">支持导入 requirements.txt / .in 等依赖清单（忽略空行与 # 注释，自动去重）；也可直接手改。运行实验时会自动执行依赖安装。</div>
        </a-form-item>
        <a-form-item label="环境变量">
          <div class="env-rows">
            <div v-if="repoModal.envRows.length === 0" class="env-empty">暂未配置环境变量（运行实验时合并运行弹窗中的环境变量，冲突时运行弹窗覆盖仓库配置）</div>
            <div class="modal-hint">平台保留变量（PATH、HOME、LD_PRELOAD、LD_LIBRARY_PATH、MODEL_WEIGHT、IDE_* 等）禁止覆盖。</div>
            <div v-for="(row, idx) in repoModal.envRows" :key="idx" class="env-row">
              <a-input v-model:value="row.key" placeholder="变量名，如 CUDA_VISIBLE_DEVICES" />
              <a-input v-model:value="row.value" placeholder="变量值" />
              <a-button type="text" danger size="small" :aria-label="`删除环境变量 ${idx + 1}`" @click="removeEnvRow(idx)"><DeleteOutlined aria-hidden="true" /></a-button>
            </div>
            <a-button size="small" type="dashed" @click="addEnvRow"><PlusOutlined /> 添加环境变量</a-button>
          </div>
        </a-form-item>
        <a-collapse ghost class="advanced-collapse">
          <a-collapse-panel key="other" header="高级：其它配置（JSON 对象，可选）">
            <a-textarea v-model:value="repoModal.otherConfig" :rows="2" class="mono-input" placeholder='{"framework": "pytorch"}' />
            <div class="field-hint">仅用于上方表单未覆盖的扩展字段，常见配置请使用上方表单。</div>
          </a-collapse-panel>
        </a-collapse>

        <a-alert v-if="repoModal.error" type="error" show-icon :message="repoModal.error" />
      </a-form>
    </a-modal>

    <!-- 新建工作空间 -->
    <a-modal
      v-model:open="wsModal.open"
      title="新建工作空间"
      width="520"
      :confirm-loading="wsModal.submitting"
      ok-text="创建"
      cancel-text="取消"
      @ok="submitWorkspace"
    >
      <a-form layout="vertical">
        <a-form-item label="名称" required>
          <a-input v-model:value="wsModal.name" placeholder="例如 室内巡检恢复实验" />
        </a-form-item>
        <a-form-item label="描述">
          <a-textarea v-model:value="wsModal.description" :rows="2" placeholder="这个工作空间用于哪类项目 / 实验" />
        </a-form-item>
        <div class="form-grid two">
          <a-form-item label="默认 Python 版本">
            <a-select v-model:value="wsModal.pythonVersion" :options="wsLanguageOptions.map((v) => ({ value: v, label: `Python ${v}` }))" />
          </a-form-item>
          <a-form-item label="CUDA 版本（可选）">
            <a-select v-model:value="wsModal.cudaVersion" :options="cudaOptions.map((v) => ({ value: v, label: v ? `CUDA ${v}` : '不指定' }))" />
          </a-form-item>
        </div>
        <div class="modal-hint">工作空间用于组织多个代码仓库；每个仓库内部的文件、依赖环境、提交历史与运行配置均完全隔离。</div>
        <a-alert v-if="wsModal.error" type="error" show-icon :message="wsModal.error" />
      </a-form>
    </a-modal>
  </section>
</template>

<style scoped>
.repos-page { padding-top: var(--space-1); }
.page-title { display: flex; align-items: center; gap: var(--space-1-75); }
.ws-select { width: 240px; }
.ws-banner {
  display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); padding: var(--space-2-5) var(--space-3-5); margin-bottom: var(--space-3-5);
  background: linear-gradient(90deg, var(--mcp-primary-soft), var(--mcp-surface-muted)); border: 1px solid var(--mcp-primary-bg); border-radius: 10px; flex-wrap: wrap;
}
.ws-banner-left { display: flex; align-items: center; gap: var(--space-1-75); font-size: var(--font-size-base); color: var(--mcp-primary-dark); flex-wrap: wrap; min-width: 0; }
.ws-banner-left code { background: var(--mcp-primary-bg); border-radius: 4px; padding: 0 var(--space-1-25); font-size: var(--font-size-2xs); }
.ws-desc { color: var(--mcp-text-muted); font-size: var(--font-size-xs); }
.ws-banner-right { display: flex; align-items: center; gap: var(--space-1-25); flex-wrap: wrap; }
.repo-count { font-size: var(--font-size-xs); color: var(--mcp-text-muted); margin-left: var(--space-1); }
.empty-card { background: var(--mcp-white); border: 1px dashed var(--mcp-border-strong); border-radius: 12px; padding: var(--space-9) var(--space-3); }
.repo-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(100%, 320px), 1fr)); gap: var(--space-3-5); }
.repo-card {
  background: var(--mcp-white); border: 1px solid var(--mcp-border); border-radius: 12px; padding: var(--space-3-5); display: flex; flex-direction: column; gap: var(--space-2-25);
  transition: border-color .15s, box-shadow .15s; min-width: 0;
}
.repo-card:hover { border-color: var(--mcp-primary-border); box-shadow: 0 4px 16px var(--mcp-primary-alpha-08); }
.card-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--space-2); }
.card-title { display: flex; gap: var(--space-2-25); min-width: 0; }
.repo-icon {
  width: 34px; height: 34px; border-radius: 9px; background: var(--mcp-primary-soft); color: var(--mcp-primary); font-size: var(--font-size-lg);
  display: inline-flex; align-items: center; justify-content: center; flex-shrink: 0;
}
.title-text { min-width: 0; }
.repo-name { font-size: var(--font-size-md); font-weight: 700; color: var(--mcp-text-strong); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 220px; }
.repo-id { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); font-family: 'JetBrains Mono', Consolas, monospace; }
.card-desc { font-size: var(--font-size-12-5); color: var(--mcp-text-secondary); line-height: 1.5; min-height: 36px; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.env-area { background: var(--mcp-surface-muted); border: 1px solid var(--mcp-border-soft); border-radius: 8px; padding: var(--space-1-75) var(--space-2-25); }
.env-label { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); margin-bottom: var(--space-1-25); display: flex; align-items: center; gap: var(--space-1); }
.env-tags { display: flex; flex-wrap: wrap; gap: var(--space-1); min-height: 22px; align-items: center; }
.env-tag { margin: 0; font-size: var(--font-size-10-5); line-height: 18px; padding: 0 var(--space-1-25); background: var(--mcp-white); color: var(--mcp-text-secondary); border-color: var(--mcp-border-subtle); }
.env-default { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }
.card-foot { display: flex; align-items: center; justify-content: space-between; gap: var(--space-2); margin-top: var(--space-0-5); flex-wrap: wrap; }
.updated { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }
.card-actions { display: flex; align-items: center; gap: var(--space-1); flex-wrap: wrap; }

.section-title { margin: var(--space-1) 0 var(--space-2); padding-left: var(--space-2); border-left: 3px solid var(--mcp-primary); font-size: var(--font-size-12-5); font-weight: 700; color: var(--mcp-code-bg); display: flex; align-items: center; gap: var(--space-1-25); }
.template-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: var(--space-2); margin-bottom: var(--space-3); }
.template-card {
  border: 1px solid var(--mcp-border-subtle); background: var(--mcp-white); border-radius: 8px; padding: var(--space-2-25); text-align: left; cursor: pointer;
  display: flex; flex-direction: column; gap: var(--space-1); transition: all .15s; min-width: 0;
}
.template-card:hover { border-color: var(--mcp-primary-border); }
.template-card.active { border-color: var(--mcp-primary); background: var(--mcp-primary-soft); box-shadow: inset 0 0 0 1px var(--mcp-primary); }
.template-label { font-size: var(--font-size-12-5); font-weight: 600; color: var(--mcp-code-bg); }
.template-desc { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); line-height: 1.45; }
.env-rows { display: flex; flex-direction: column; gap: var(--space-1-5); }
.env-row { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) 32px; gap: var(--space-1-5); align-items: center; }
.env-empty { font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.mono-input :deep(textarea) { font-family: 'JetBrains Mono', Consolas, monospace; font-size: var(--font-size-xs); }
.modal-hint { font-size: var(--font-size-xs); color: var(--mcp-text-muted); line-height: 1.55; }
.repo-gpu-hint { margin: -4px 0 var(--space-2); }
.deps-toolbar { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; margin-bottom: var(--space-1-5); }
.deps-file { font-size: var(--font-size-xs); color: var(--mcp-primary-dark); }
@media (max-width: 1024px) {
  .template-grid { grid-template-columns: 1fr; }
}
@media (max-width: 768px) {
  .ws-select { width: 100%; }
  .top-actions { width: 100%; }
  .top-actions :deep(.ant-btn) { flex: 1 1 auto; }
  .repo-name { max-width: 190px; }
}
</style>