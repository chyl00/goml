<script setup lang="ts">
import { filterLabelOption } from '@/shared/utils/display'
import { computed, defineAsyncComponent, nextTick, onActivated, onBeforeUnmount, onDeactivated, onMounted, reactive, ref, watch } from 'vue'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import message from '@/shared/utils/message'
import {
  ArrowLeftOutlined, CloseOutlined, CodeOutlined, DiffOutlined, DownloadOutlined,
  DownOutlined, ExperimentOutlined, FileAddOutlined, FolderOpenOutlined, FormatPainterOutlined, GitlabOutlined,
  HistoryOutlined, InfoCircleOutlined, LayoutOutlined, MenuOutlined, PlayCircleOutlined, ReloadOutlined, RobotOutlined,
  SaveOutlined, SearchOutlined, SettingOutlined, UndoOutlined,
} from '@ant-design/icons-vue'
import { apiDel, apiGet, apiPost, apiPut, apiStreamUrl } from '@/shared/api/endpoints'
import { useAuthStore } from '@/stores/auth'
import type {
  AiAssistResp, ClusterGPUCapacity, Commit, CreateExperimentRunReq, DiffResp, ExperimentRun, ModelVersion,
  Repo, RepoFile, TrainingJob, Workspace,
} from '@/shared/types'
import { useConfirm, confirmDialog } from '@/shared/composables/useCrud'
import { useAutoRefresh } from '@/shared/composables/useAutoRefresh'
import { useLogStream } from '@/shared/composables/useLogStream'
import { genId } from '@/shared/utils/id'
import { getErrorMessage } from '@/shared/utils/error'
import { parseJsonField, parseObject } from '@/shared/utils/json'
import { ENV_KEY_PATTERN, recordToRows, rowsToRecord, type KeyValueRow } from '@/shared/utils/keyValue'
import { asArray } from '@/shared/utils/array'
import { statusColor, statusLabel, isTerminalPhase } from '@/shared/constants/status'
import { baseName, replacePathPrefix } from '@/shared/utils/fileTree'
import { detectLanguage, languageLabel, type CodeLanguageId } from '@/shared/utils/codeFormat'
import { mergeOptions, stringOptions, useFormOptions } from '@/shared/composables/formOptions'
import IdeFileTree from '@/shared/components/ide/IdeFileTree.vue'
import DiffViewer from '@/shared/components/ide/DiffViewer.vue'
import AiAssistantPanel from '@/shared/components/ide/AiAssistantPanel.vue'
import LogViewer from '@/shared/components/LogViewer.vue'
import KeyValueEditor from '@/shared/components/KeyValueEditor.vue'

// CodeMirror 6 及语言包按需异步加载：避免进入 IDE 首屏就下载编辑器大 chunk。
const CodeEditor = defineAsyncComponent(() => import('@/shared/components/ide/CodeEditor.vue'))

interface EditorTab {
  path: string
  content: string
  original: string
  savedAt?: string
}

interface CursorState {
  line: number
  column: number
  selected: number
  selectionText: string
  selectionStartLine?: number
  selectionEndLine?: number
}

interface EditorExpose {
  format: () => { content: string; changed: boolean; error?: string }
  applyText: (text: string, mode?: 'replace' | 'insert' | 'selection') => void
  openSearch: () => void
  focus: () => void
  getCursorInfo: () => { line: number; column: number; selected: number; selectionText?: string; selectionStartLine?: number; selectionEndLine?: number }
}

const route = useRoute()
const router = useRouter()
const confirm = useConfirm()
const auth = useAuthStore()
const canWrite = computed(() => auth.hasPermission('ide:write'))

const repoId = computed(() => String(route.query.repo || ''))
const queryName = computed(() => String(route.query.name || ''))

const loading = ref(true)
const loadError = ref('')
const repo = ref<Repo | null>(null)
const workspace = ref<Workspace | null>(null)
const files = ref<RepoFile[]>([])
const commits = ref<Commit[]>([])
const runs = ref<ExperimentRun[]>([])
const modelVersions = ref<ModelVersion[]>([])
const filesLoading = ref(false)
// AI 面板偏好：记住用户上次展开/折叠选择；首次进入按屏幕宽度决定，窄屏默认折叠避免挤压代码区。
function initialAiOpen(): boolean {
  try {
    const saved = window.localStorage.getItem('mlp:ide:ai-open')
    if (saved === '1') return true
    if (saved === '0') return false
  } catch { /* 本地存储不可用时退回默认值 */ }
  return window.innerWidth >= 1440
}
const aiOpen = ref(initialAiOpen())
watch(aiOpen, (open) => {
  try { window.localStorage.setItem('mlp:ide:ai-open', open ? '1' : '0') } catch { /* ignore */ }
})
const mobileTreeOpen = ref(false)

// 仓库选择器：未带 ?repo= 进入 IDE 时直接在工作区内选择工作空间与代码仓库。
const workspaces = ref<Workspace[]>([])
const allRepos = ref<Repo[]>([])
const selectedWs = ref('')
const selectedRepo = ref('')
const catalogLoading = ref(false)
const catalogError = ref('')
const catalogRepos = computed(() =>
  selectedWs.value ? allRepos.value.filter((r) => String(r.workspaceId) === selectedWs.value) : allRepos.value,
)
const workspaceOptions = computed(() =>
  workspaces.value.map((w) => ({ value: String(w.id), label: w.name || String(w.id) })),
)
const repoOptions = computed(() =>
  allRepos.value.map((r) => ({
    value: String(r.id),
    label: `${r.name || r.id}${r.language ? ` · ${languageText(r.language)}` : ''}`,
  })),
)
const pickerRepoOptions = computed(() =>
  catalogRepos.value.map((r) => ({
    value: String(r.id),
    label: `${r.name || r.id}${r.language ? ` · ${languageText(r.language)}` : ''}`,
  })),
)

async function loadRepoCatalog() {
  catalogLoading.value = true
  catalogError.value = ''
  try {
    const wsList = asArray(await apiGet.workspaces(100))
    workspaces.value = wsList
    const repoFailures: string[] = []
    const repoGroups = await Promise.all(
      wsList.map((w) => apiGet.repos(String(w.id)).then(asArray).catch((e) => {
        repoFailures.push(`${w.name || w.id}：${getErrorMessage(e, '加载失败')}`)
        return [] as Repo[]
      })),
    )
    allRepos.value = repoGroups.flat()
    if (repoFailures.length) {
      message.warning(`部分工作空间的仓库列表加载失败：${repoFailures.join('；')}`)
    }
    if (repoId.value) {
      const current = allRepos.value.find((r) => String(r.id) === repoId.value)
      if (current) selectedWs.value = String(current.workspaceId || '')
    } else {
      const fromQuery = String(route.query.ws || '')
      if (fromQuery && wsList.some((w) => String(w.id) === fromQuery)) selectedWs.value = fromQuery
      else if (!wsList.some((w) => String(w.id) === selectedWs.value)) selectedWs.value = wsList[0] ? String(wsList[0].id) : ''
      if (selectedRepo.value && !catalogRepos.value.some((r) => String(r.id) === selectedRepo.value)) selectedRepo.value = ''
    }
  } catch (e) {
    catalogError.value = getErrorMessage(e, '加载工作空间与仓库列表失败')
  } finally {
    catalogLoading.value = false
  }
}

function onPickerWorkspaceChange() {
  if (selectedRepo.value && !catalogRepos.value.some((r) => String(r.id) === selectedRepo.value)) {
    selectedRepo.value = ''
  }
}

function enterRepo() {
  if (!selectedRepo.value) {
    message.warning('请先选择一个代码仓库')
    return
  }
  const target = allRepos.value.find((r) => String(r.id) === selectedRepo.value)
  router.push({
    path: '/ide',
    query: { repo: selectedRepo.value, name: target?.name || selectedRepo.value, ...(selectedWs.value ? { ws: selectedWs.value } : {}) },
  })
}

function navigateToRepo(next: string) {
  const target = allRepos.value.find((r) => String(r.id) === next)
  router.push({
    path: '/ide',
    query: { repo: next, name: target?.name || next, ...(target?.workspaceId ? { ws: String(target.workspaceId) } : {}) },
  })
}

async function switchRepo(value: unknown) {
  const next = String(value || '')
  if (!next || next === repoId.value) return
  if (dirtyPaths.value.length === 0) {
    navigateToRepo(next)
    return
  }
  await confirm(
    '切换代码仓库',
    `当前有 ${dirtyPaths.value.length} 个文件未保存，切换仓库后这些修改将丢失。是否继续？`,
    () => { navigateToRepo(next) },
    { okText: '放弃修改并切换', successMessage: false },
  )
}

const filesOnly = computed(() => files.value.filter((f) => !f.isDir))

// ---------- 编辑器标签与内容 ----------
const tabs = ref<EditorTab[]>([])
const activePath = ref('')
const editorKey = ref(0)
const editorRef = ref<EditorExpose | null>(null)
const cursor = ref<CursorState>({ line: 1, column: 1, selected: 0, selectionText: '' })
const savingFile = ref(false)

const activeTab = computed(() => tabs.value.find((t) => t.path === activePath.value) || null)
const activeDirty = computed(() => (activeTab.value ? activeTab.value.content !== activeTab.value.original : false))
const dirtyPaths = computed(() => tabs.value.filter((t) => t.content !== t.original).map((t) => t.path))
const activeContent = computed({
  get: () => activeTab.value?.content ?? '',
  set: (value: string) => {
    if (activeTab.value) activeTab.value.content = value
  },
})

function isDirty(tab: EditorTab): boolean {
  return tab.content !== tab.original
}

function shortHash(hash?: string): string {
  return (hash || '').slice(0, 8) || '-'
}

function languageText(lang?: string): string {
  const known: CodeLanguageId[] = ['python', 'javascript', 'typescript', 'json', 'yaml', 'markdown', 'html', 'css', 'sql', 'shell', 'text']
  const normalized = (lang || 'text').toLowerCase() as CodeLanguageId
  return languageLabel(known.includes(normalized) ? normalized : 'text')
}

function fmtTime(iso?: string): string {
  if (!iso) return '-'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
}

function prettyJSON(value: unknown): string {
  if (value === undefined || value === null || value === '') return '{}'
  if (typeof value === 'string') {
    try {
      return JSON.stringify(JSON.parse(value), null, 2)
    } catch {
      return value
    }
  }
  try {
    return JSON.stringify(value, null, 2)
  } catch {
    return String(value)
  }
}

const repoConfigChips = computed(() => {
  const o = parseObject(repo.value?.config)
  const chips: string[] = []
  if (o.pythonVersion) chips.push(`Python ${String(o.pythonVersion)}`)
  const deps = Array.isArray(o.dependencies) ? o.dependencies : Array.isArray(o.packages) ? o.packages : []
  if (deps.length) chips.push(`${deps.length} 个依赖`)
  const env = parseObject(o.env)
  if (Object.keys(env).length) chips.push(`${Object.keys(env).length} 个环境变量`)
  if (o.image) chips.push(`镜像 ${String(o.image)}`)
  return chips.length ? chips : ['默认运行环境']
})

// ---------- 加载数据 ----------
async function reloadFiles(showLoading = true) {
  if (!repoId.value) return
  if (showLoading) filesLoading.value = true
  try {
    files.value = asArray(await apiGet.repoFiles(repoId.value))
  } catch (e) {
    message.error(getErrorMessage(e, '加载文件列表失败'))
  } finally {
    filesLoading.value = false
  }
}

async function reloadCommits(silent = false) {
  if (!repoId.value) return
  try {
    commits.value = asArray(await apiGet.repoCommits(repoId.value, 50))
  } catch (e) {
    if (!silent) message.error(getErrorMessage(e, '加载提交历史失败'))
  }
}

async function reloadRuns(silent = false) {
  if (!repoId.value) return
  try {
    runs.value = asArray(await apiGet.repoExperimentRuns(repoId.value, 50))
  } catch (e) {
    if (!silent) message.error(getErrorMessage(e, '加载实验运行记录失败'))
  }
}

async function loadModelVersions() {
  try {
    modelVersions.value = asArray(await apiGet.modelVersions(100))
  } catch {
    modelVersions.value = []
  }
}

async function loadAll() {
  if (!repoId.value) {
    loading.value = false
    loadError.value = ''
    return
  }
  loading.value = true
  loadError.value = ''
  try {
    const [repoRes, fileRes, commitRes, runRes] = await Promise.allSettled([
      apiGet.repo(repoId.value),
      apiGet.repoFiles(repoId.value),
      apiGet.repoCommits(repoId.value, 50),
      apiGet.repoExperimentRuns(repoId.value, 50),
    ])
    if (repoRes.status !== 'fulfilled') throw repoRes.reason
    repo.value = repoRes.value
    files.value = fileRes.status === 'fulfilled' ? asArray(fileRes.value) : []
    commits.value = commitRes.status === 'fulfilled' ? asArray(commitRes.value) : []
    runs.value = runRes.status === 'fulfilled' ? asArray(runRes.value) : []
    if (fileRes.status === 'rejected') message.error(getErrorMessage(fileRes.reason, '加载文件失败'))
    if (commitRes.status === 'rejected' || runRes.status === 'rejected') {
      message.warning('提交历史或实验运行记录加载失败，请稍后刷新重试')
    }
    if (repo.value.workspaceId) {
      apiGet.workspace(repo.value.workspaceId)
        .then((ws) => { workspace.value = ws })
        .catch(() => { workspace.value = null })
    }
  } catch (e) {
    loadError.value = getErrorMessage(e, '加载仓库失败')
  } finally {
    loading.value = false
  }
}

function resetWorkspaceState() {
  tabs.value = []
  activePath.value = ''
  editorKey.value += 1
  commits.value = []
  runs.value = []
  diffOpen.value = false
  detailOpen.value = false
  panelOpen.value = false
  diff.value = null
  cursor.value = { line: 1, column: 1, selected: 0, selectionText: '' }
}

watch(repoId, (next, prev) => {
  if (next && next !== prev) {
    resetWorkspaceState()
    loadAll()
    loadModelVersions()
  }
})

useAutoRefresh(
  runs,
  () => runs.value.some((r) => r.status === 'pending' || r.status === 'running'),
  () => reloadRuns(true),
  4000,
)

// ---------- 文件打开 / 关闭 / 保存 ----------
async function openFile(path: string) {
  if (!path) return
  const existing = tabs.value.find((t) => t.path === path)
  if (existing) {
    activePath.value = path
    mobileTreeOpen.value = false
    return
  }
  try {
    const file = await apiGet.repoFile(repoId.value, path)
    if (file.isDir) {
      message.info('这是一个目录，请选择目录中的文件')
      return
    }
    const content = file.content ?? ''
    tabs.value.push({ path, content, original: content, savedAt: file.updatedAt })
    activePath.value = path
    mobileTreeOpen.value = false
    cursor.value = { line: 1, column: 1, selected: 0, selectionText: '' }
  } catch (e) {
    message.error(getErrorMessage(e, `打开文件 ${path} 失败`))
  }
}

function activateTab(path: string) {
  activePath.value = path
}

function removeTab(path: string) {
  const idx = tabs.value.findIndex((t) => t.path === path)
  if (idx < 0) return
  tabs.value.splice(idx, 1)
  if (activePath.value === path) {
    const next = tabs.value[idx] || tabs.value[idx - 1]
    activePath.value = next ? next.path : ''
    cursor.value = { line: 1, column: 1, selected: 0, selectionText: '' }
  }
}

async function closeTab(path: string) {
  const tab = tabs.value.find((t) => t.path === path)
  if (!tab) return
  if (isDirty(tab)) {
    confirm(
      '关闭未保存的文件',
      `${path} 有未保存的修改，关闭后将丢失。确认关闭？`,
      async () => { removeTab(path) },
      { okText: '关闭', successMessage: false },
    )
    return
  }
  removeTab(path)
}

function closeAffectedTabs(path: string) {
  const prefix = path.replace(/\/+$/, '')
  tabs.value = tabs.value.filter((t) => t.path !== prefix && !t.path.startsWith(`${prefix}/`))
  if (!tabs.value.some((t) => t.path === activePath.value)) {
    activePath.value = tabs.value[0]?.path || ''
    cursor.value = { line: 1, column: 1, selected: 0, selectionText: '' }
  }
}

async function persistTab(tab: EditorTab, quiet = false): Promise<boolean> {
  if (tab.content === tab.original) return true
  try {
    const snapshot = tab.content
    await apiPut.saveRepoFile(repoId.value, tab.path, snapshot)
    tab.original = snapshot
    tab.savedAt = new Date().toISOString()
    return true
  } catch (e) {
    message.error(getErrorMessage(e, `保存 ${tab.path} 失败${quiet ? '' : ''}`))
    return false
  }
}

async function saveFile(path = activePath.value, quiet = false): Promise<boolean> {
  if (!canWrite.value) return false
  if (savingFile.value) return false
  const tab = tabs.value.find((t) => t.path === path)
  if (!tab) {
    if (!quiet) message.info('当前没有打开的文件')
    return false
  }
  if (!isDirty(tab)) {
    if (!quiet) message.info('文件没有未保存修改')
    return true
  }
  savingFile.value = true
  try {
    const ok = await persistTab(tab, quiet)
    if (ok && !quiet) message.success(`已保存 ${tab.path}`)
    return ok
  } finally {
    savingFile.value = false
  }
}

async function saveAllDirty(quiet = true): Promise<boolean> {
  const dirty = tabs.value.filter(isDirty)
  if (dirty.length === 0) return true
  savingFile.value = true
  try {
    let count = 0
    for (const tab of dirty) {
      const ok = await persistTab(tab, quiet)
      if (!ok) return false
      count += 1
    }
    if (count > 0) message.info(`已自动保存 ${count} 个文件`)
    return true
  } finally {
    savingFile.value = false
  }
}

function revertActive() {
  const tab = activeTab.value
  if (!tab) return
  if (!isDirty(tab)) {
    message.info('没有需要撤销的修改')
    return
  }
  tab.content = tab.original
  message.info('已撤销未保存的修改')
}

function formatActive() {
  const result = editorRef.value?.format()
  if (!result) return
  if (result.error) {
    message.error(result.error)
    return
  }
  if (!result.changed) {
    message.info('代码已是规范格式，无需调整')
    return
  }
  message.success('已格式化，请记得保存（Ctrl+S）')
}

function openSearch() {
  editorRef.value?.openSearch()
}

function downloadActive() {
  const tab = activeTab.value
  if (!tab) return
  const blob = new Blob([tab.content], { type: 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = baseName(tab.path) || 'file.txt'
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  URL.revokeObjectURL(url)
}

function onCursor(info: { line: number; column: number; selected: number; selectionText?: string; selectionStartLine?: number; selectionEndLine?: number }) {
  cursor.value = {
    line: info.line,
    column: info.column,
    selected: info.selected,
    selectionText: info.selectionText || '',
    selectionStartLine: info.selectionStartLine,
    selectionEndLine: info.selectionEndLine,
  }
}

function onAiApply(payload: { text: string; mode: 'replace' | 'insert' }) {
  if (!activeTab.value) {
    message.warning('请先在编辑器中打开一个文件，再应用 AI 生成的代码')
    return
  }
  editorRef.value?.applyText(payload.text, payload.mode === 'replace' ? 'replace' : 'insert')
}

// ---------- 文件树操作 ----------
const fsModal = reactive({
  open: false,
  mode: 'file' as 'file' | 'dir' | 'rename',
  value: '',
  submitting: false,
  error: '',
})
const renameFrom = ref('')
const renameIsDir = ref(false)

const fsModalTitle = computed(() => {
  if (fsModal.mode === 'dir') return '新建目录'
  if (fsModal.mode === 'rename') return renameIsDir.value ? '重命名 / 移动目录' : '重命名 / 移动文件'
  return '新建文件'
})
const fsModalHint = computed(() => {
  if (fsModal.mode === 'rename') return `将 ${renameFrom.value} 移动到新路径；目录下的所有文件会一起移动。`
  if (fsModal.mode === 'dir') return '输入目录路径，例如 src/utils 或 configs。'
  return '输入文件路径，例如 train.py 或 src/model.py；文件会自动创建并打开。'
})
const fsModalPlaceholder = computed(() => (fsModal.mode === 'dir' ? '例如 src/utils' : fsModal.mode === 'rename' ? '新的路径' : '例如 train.py'))

function validatePathClient(raw: string): string | null {
  const p = raw.trim()
  if (!p) return '路径不能为空'
  if (p.startsWith('/')) return '路径不能以 / 开头'
  if (p.endsWith('/')) return '路径不能以 / 结尾'
  const segs = p.split('/')
  for (const seg of segs) {
    if (!seg) return '路径不能包含连续的 //'
    if (seg === '.' || seg === '..') return '路径不能包含 . 或 ..'
    if (!/^[\p{L}\p{N}._@+-]+$/u.test(seg)) return `路径片段「${seg}」包含不支持的字符（支持中文、字母、数字及 . _ - @ +）`
    if (seg.length > 128) return '单个路径片段过长'
  }
  if (p.length > 512) return '路径总长度不能超过 512 个字符'
  return null
}

function openNewFile(parentDir: string) {
  fsModal.mode = 'file'
  fsModal.value = parentDir ? `${parentDir.replace(/\/+$/, '')}/` : ''
  fsModal.error = ''
  fsModal.open = true
}

function openNewDir(parentDir: string) {
  fsModal.mode = 'dir'
  fsModal.value = parentDir ? `${parentDir.replace(/\/+$/, '')}/` : ''
  fsModal.error = ''
  fsModal.open = true
}

function openRename(node: { path: string; isDir: boolean }) {
  fsModal.mode = 'rename'
  renameFrom.value = node.path
  renameIsDir.value = node.isDir
  fsModal.value = node.path
  fsModal.error = ''
  fsModal.open = true
}

function applyLocalMove(from: string, to: string) {
  for (const tab of tabs.value) {
    const next = replacePathPrefix(tab.path, from, to)
    tab.path = next
  }
  if (activePath.value) activePath.value = replacePathPrefix(activePath.value, from, to)
}

async function submitFsModal() {
  if (fsModal.submitting) return
  const value = fsModal.value.trim()
  const pathError = validatePathClient(value)
  if (pathError) {
    fsModal.error = pathError
    return
  }
  fsModal.submitting = true
  fsModal.error = ''
  try {
    if (fsModal.mode === 'file') {
      await apiPut.saveRepoFile(repoId.value, value, '')
      fsModal.open = false
      await reloadFiles(true)
      await openFile(value)
      message.success('文件已创建')
    } else if (fsModal.mode === 'dir') {
      await apiPost.createDir(repoId.value, value)
      fsModal.open = false
      await reloadFiles(true)
      message.success('目录已创建')
    } else {
      if (value === renameFrom.value) {
        fsModal.open = false
        return
      }
      await apiPost.moveRepoPath(repoId.value, renameFrom.value, value)
      applyLocalMove(renameFrom.value, value)
      fsModal.open = false
      await reloadFiles(true)
      message.success('路径已更新')
    }
  } catch (e) {
    fsModal.error = getErrorMessage(e, '操作失败')
  } finally {
    fsModal.submitting = false
  }
}

function deleteNode(node: { path: string; isDir: boolean; name?: string }) {
  const path = node.path
  const isDir = Boolean(node.isDir)
  const affected = tabs.value.some((t) => t.path === path || t.path.startsWith(`${path}/`))
  confirm(
    isDir ? '删除目录' : '删除文件',
    `将删除 ${path}${isDir ? ' 及其下全部文件' : ''}${affected ? '，相关已打开标签会关闭（未保存修改将丢失）' : ''}。删除操作立即生效，提交后可记录到版本历史。`,
    async () => {
      try {
        await apiDel.repoFile(repoId.value, path)
        closeAffectedTabs(path)
        await reloadFiles(true)
      } catch (e) {
        message.error(getErrorMessage(e, '删除失败'))
        throw e
      }
    },
  )
}

async function handleUpload(payload: { parentDir: string; file: File }) {
  const { parentDir, file } = payload
  if (file.size > 1024 * 1024) {
    message.error('单文件大小不能超过 1MB（平台限制），请拆分后再上传')
    return
  }
  const safeName = file.name.replace(/[^\p{L}\p{N}._@+-]+/gu, '_')
  if (!safeName) {
    message.error('文件名不合法')
    return
  }
  const path = parentDir ? `${parentDir.replace(/\/+$/, '')}/${safeName}` : safeName
  try {
    const text = await file.text()
    await apiPut.saveRepoFile(repoId.value, path, text)
    await reloadFiles(true)
    await openFile(path)
    message.success(`已上传 ${path}`)
  } catch (e) {
    message.error(getErrorMessage(e, '上传文件失败（仅支持文本文件）'))
  }
}

// ---------- 快速打开 ----------
const quickOpen = ref(false)
const quickQuery = ref('')
const quickInputRef = ref<{ focus: () => void } | null>(null)
const quickResults = computed(() => {
  const q = quickQuery.value.trim().toLowerCase()
  return filesOnly.value
    .filter((f) => !q || f.path.toLowerCase().includes(q))
    .slice(0, 60)
})

async function openQuickOpen() {
  quickOpen.value = true
  quickQuery.value = ''
  await nextTick()
  quickInputRef.value?.focus()
}

function pickQuickFile(path: string) {
  quickOpen.value = false
  openFile(path)
}

function openFirstQuickFile() {
  if (quickResults.value.length > 0) pickQuickFile(quickResults.value[0].path)
}

// ---------- 版本提交 / 差异 / 回滚 ----------
const commitModalOpen = ref(false)
const commitMessage = ref('')
const commitError = ref('')
const committing = ref(false)

const commitModalHint = computed(() => {
  const dirtyCount = dirtyPaths.value.length
  const base = dirtyCount > 0
    ? `将先自动保存 ${dirtyCount} 个未保存文件，再把当前全部文件快照为新提交。`
    : '当前所有文件均已保存。提交会记录当前全部文件快照并自动计算与上一版本的差异。'
  return base
})

function openCommitModal() {
  if (!repoId.value) return
  commitMessage.value = ''
  commitError.value = ''
  commitModalOpen.value = true
}

async function doCommit() {
  if (committing.value) return
  const msg = commitMessage.value.trim()
  if (!msg) {
    commitError.value = '请填写提交说明'
    return
  }
  committing.value = true
  commitError.value = ''
  try {
    if (dirtyPaths.value.length > 0) {
      const ok = await saveAllDirty(true)
      if (!ok) throw new Error('自动保存未保存文件失败，请先处理保存错误再提交')
    }
    const created = await apiPost.commitRepo(repoId.value, { message: msg })
    commitModalOpen.value = false
    await reloadCommits(true)
    message.success(`已提交 ${shortHash(created.hash)}`)
    const latest = commits.value.find((c) => c.hash === created.hash) || created
    if (latest.hash) openCommitDiff(latest)
  } catch (e) {
    commitError.value = getErrorMessage(e, '提交失败')
  } finally {
    committing.value = false
  }
}

const diffOpen = ref(false)
const diffLoading = ref(false)
const diff = ref<DiffResp | null>(null)
const rollbackingHash = ref('')

async function openCommitDiff(commit: Commit) {
  if (!commit.hash) return
  diffOpen.value = true
  diffLoading.value = true
  diff.value = null
  try {
    diff.value = await apiGet.repoCommitDiff(repoId.value, commit.hash)
  } catch (e) {
    message.error(getErrorMessage(e, '加载差异失败'))
    diffOpen.value = false
  } finally {
    diffLoading.value = false
  }
}

function rollbackPrompt(commit: Commit) {
  if (!commit.hash) return
  const hash = commit.hash
  const unsaved = dirtyPaths.value.length > 0
  confirm(
    '回滚到历史版本',
    `将把工作区文件恢复到提交 ${shortHash(hash)}（${commit.message || '无说明'}），并自动生成一条新的回滚提交，历史提交不会被删除。${unsaved ? '当前未保存的修改将丢失。' : ''}`,
    async () => {
      rollbackingHash.value = hash
      try {
        await apiPost.rollbackCommit(repoId.value, hash)
        diffOpen.value = false
        tabs.value = []
        activePath.value = ''
        editorKey.value += 1
        cursor.value = { line: 1, column: 1, selected: 0, selectionText: '' }
        await Promise.all([reloadFiles(true), reloadCommits(true), reloadRuns(true)])
        panelOpen.value = true
        panelTab.value = 'commits'
      } catch (e) {
        message.error(getErrorMessage(e, '回滚失败'))
        throw e
      } finally {
        rollbackingHash.value = ''
      }
    },
  )
}

// ---------- 底部面板 ----------
const panelOpen = ref(false)
const panelTab = ref<'commits' | 'runs'>('commits')

function togglePanel(tab?: 'commits' | 'runs') {
  if (tab) {
    if (panelOpen.value && panelTab.value === tab) {
      panelOpen.value = false
      return
    }
    panelTab.value = tab
    panelOpen.value = true
    return
  }
  panelOpen.value = !panelOpen.value
}

const activeRunCount = computed(() => runs.value.filter((r) => !isTerminalPhase(r.status)).length)

// ---------- 实验运行 ----------
const gpuCapacity = ref<ClusterGPUCapacity | null>(null)
const gpuCapacityLoading = ref(false)
const gpuCapacityError = ref('')
const gpuCapacitySupported = computed(() => !!gpuCapacity.value?.supported)
const myRemainingGpus = computed(() => (
  gpuCapacitySupported.value ? Math.max(0, Math.floor(gpuCapacity.value?.myRemainingGpus ?? 0)) : 8
))

async function loadGpuCapacity() {
  gpuCapacityLoading.value = true
  gpuCapacityError.value = ''
  try {
    gpuCapacity.value = await apiGet.gpuCapacity()
  } catch (e) {
    gpuCapacity.value = null
    gpuCapacityError.value = getErrorMessage(e, '读取集群 GPU 算力失败')
  } finally {
    gpuCapacityLoading.value = false
  }
}

const runForm = reactive({
  open: false,
  submitting: false,
  error: '',
  name: '',
  type: 'training' as 'training' | 'inference',
  commitHash: '',
  command: '',
  modelWeight: '',
  lr: undefined as number | undefined,
  epochs: undefined as number | undefined,
  batchSize: undefined as number | undefined,
  extraParams: '{}',
  image: 'mini-ml-trainer:latest',
  workers: 1,
  gpuPerWorker: 0,
  timeoutSeconds: 3600,
  experimentName: '',
  envRows: [] as KeyValueRow[],
})

const runGpuMaxPerWorker = computed(() => {
  const cap = gpuCapacitySupported.value ? Math.floor(gpuCapacity.value?.maxGpuPerWorker ?? 8) : 8
  return Math.max(0, Math.min(8, cap))
})

const runGpuOptions = computed(() => {
  const remaining = gpuCapacitySupported.value ? myRemainingGpus.value : 8
  const perWorkerByRemaining = remaining > 0 ? Math.floor(remaining / Math.max(1, runForm.workers)) : 0
  const limit = gpuCapacitySupported.value
    ? Math.max(0, Math.min(runGpuMaxPerWorker.value, remaining, perWorkerByRemaining))
    : 8
  const options = [{ value: 0, label: '0 卡（仅 CPU）' }]
  for (let i = 1; i <= limit; i += 1) options.push({ value: i, label: `${i} 卡` })
  return options
})

watch(
  () => [runForm.workers, runForm.open, gpuCapacity.value] as const,
  () => {
    const maxAllowed = runGpuOptions.value[runGpuOptions.value.length - 1]?.value ?? 0
    if (runForm.gpuPerWorker > maxAllowed) runForm.gpuPerWorker = maxAllowed
  },
)

function guessCommand(type: string): string {
  const paths = filesOnly.value.map((f) => f.path)
  const has = (p: string) => paths.includes(p)
  const lang = (repo.value?.language || '').toLowerCase()
  if (type === 'inference') {
    for (const p of ['infer.py', 'predict.py', 'app.py']) {
      if (has(p)) return `python ${p}`
    }
  } else {
    for (const p of ['train.py', 'main.py', 'run.py']) {
      if (has(p)) return `python ${p}`
    }
  }
  if (lang === 'go' || has('go.mod')) return 'go run .'
  if (lang === 'javascript' || lang === 'typescript' || has('package.json')) return 'node index.js'
  if (lang === 'shell') {
    const sh = paths.find((p) => p.endsWith('.sh'))
    return sh ? `bash ${sh}` : 'bash run.sh'
  }
  if (paths.some((p) => p.endsWith('.py')) || has('requirements.txt')) {
    return type === 'inference' ? 'python infer.py' : 'python train.py'
  }
  return ''
}

const recommendedCommand = computed(() => guessCommand(runForm.type))

const commitOptions = computed(() => [
  { value: '', label: '当前工作区（最新文件，提交前自动保存）' },
  ...commits.value
    .filter((c) => c.hash)
    .map((c) => ({
      value: c.hash as string,
      label: `${shortHash(c.hash)} · ${c.message || '无说明'} · ${c.author || 'unknown'}`,
    })),
])

const weightOptions = computed(() =>
  modelVersions.value
    .map((v) => ({ path: v.weightPath || v.weightArchivePath || '', v }))
    .filter((item) => Boolean(item.path))
    .map(({ path, v }) => ({
      value: path,
      label: `${v.modelName} ${v.version} · ${path.split('/').pop() || path}`,
    })),
)

const { options: formOptions } = useFormOptions()
const runImageOptions = computed(() => mergeOptions(
  [{ value: formOptions.defaultTrainingImage, label: `${formOptions.defaultTrainingImage}（默认训练镜像）` }],
  stringOptions([...formOptions.trainingImages, ...formOptions.inferenceImages]),
))
const runExperimentOptions = computed(() => stringOptions([
  ...formOptions.experimentNames,
  ...runs.value.map((r) => runDisplayName(r)),
]))
function freshRunForm(): void {
  runForm.error = ''
  runForm.name = `${repo.value?.name || 'exp'}-${runForm.type === 'inference' ? 'infer' : 'train'}`
  runForm.commitHash = ''
  runForm.command = ''
  runForm.modelWeight = ''
  runForm.lr = undefined
  runForm.epochs = undefined
  runForm.batchSize = undefined
  runForm.extraParams = '{}'
  runForm.image = formOptions.defaultTrainingImage
  runForm.workers = 1
  runForm.gpuPerWorker = 0
  runForm.timeoutSeconds = 3600
  runForm.experimentName = runForm.name
  runForm.envRows = []
}

async function openRunModal() {
  if (!repoId.value) return
  runForm.type = 'training'
  freshRunForm()
  gpuCapacity.value = null
  runForm.open = true
  loadModelVersions()
  void loadGpuCapacity()
}

function parseObjectField(text: string, label: string): Record<string, unknown> {
  const parsed = parseJsonField(text, {})
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    throw new Error(`${label}必须是 JSON 对象，例如 {}`)
  }
  return parsed as Record<string, unknown>
}

async function submitRun() {
  if (runForm.submitting) return
  runForm.error = ''
  const name = runForm.name.trim()
  if (!name) {
    runForm.error = '请填写实验名称'
    return
  }
  if (runForm.workers < 1 || runForm.workers > 100) {
    runForm.error = 'Worker 数量必须在 1-100 之间'
    return
  }
  if (runForm.gpuPerWorker < 0 || runForm.gpuPerWorker > 8) {
    runForm.error = '每 Worker GPU 数必须在 0-8 之间'
    return
  }
  if (gpuCapacitySupported.value) {
    const remaining = myRemainingGpus.value
    const requested = runForm.workers * runForm.gpuPerWorker
    if (runForm.gpuPerWorker > runGpuMaxPerWorker.value) {
      runForm.error = `每 Worker GPU 数不能超过单 Worker 上限 ${runGpuMaxPerWorker.value} 卡`
      return
    }
    if (requested > remaining) {
      runForm.error = `当前剩余配额 ${remaining} 卡，本次申请 ${requested} 卡，请减少 Worker 数或每 Worker GPU 数`
      return
    }
  }
  if (runForm.timeoutSeconds < 0 || runForm.timeoutSeconds > 86400) {
    runForm.error = '超时时间必须在 0-86400 秒之间'
    return
  }
  let extra: Record<string, unknown>
  let env: Record<string, string>
  try {
    extra = parseObjectField(runForm.extraParams, '额外运行参数')
    env = rowsToRecord(runForm.envRows, '环境变量', { validateKey: (k) => ENV_KEY_PATTERN.test(k), keyHint: '需以字母或下划线开头，且只包含字母、数字和下划线' })
  } catch (e) {
    runForm.error = getErrorMessage(e, '参数格式错误')
    return
  }
  runForm.submitting = true
  try {
    if (!runForm.commitHash && dirtyPaths.value.length > 0) {
      const ok = await saveAllDirty(true)
      if (!ok) throw new Error('运行前自动保存失败，请先处理保存错误')
    }
    const params: Record<string, unknown> = { ...extra }
    if (runForm.command.trim()) {
      params.command = runForm.command.trim()
    } else if (recommendedCommand.value) {
      params.command = recommendedCommand.value
    }
    if (runForm.lr !== undefined && runForm.lr !== null) params.lr = runForm.lr
    if (runForm.epochs !== undefined && runForm.epochs !== null) params.epochs = runForm.epochs
    if (runForm.batchSize !== undefined && runForm.batchSize !== null) params.batch_size = runForm.batchSize

    const envConfig: Record<string, unknown> = {
      image: runForm.image.trim() || formOptions.defaultTrainingImage,
      workers: runForm.workers,
      gpuPerWorker: runForm.gpuPerWorker,
      timeoutSeconds: runForm.timeoutSeconds,
      experimentName: runForm.experimentName.trim() || name,
      env,
    }
    const payload: CreateExperimentRunReq = {
      id: genId('run'),
      name,
      type: runForm.type,
      commitHash: runForm.commitHash || undefined,
      modelWeight: runForm.modelWeight.trim() || undefined,
      params,
      envConfig,
    }
    const created = await apiPost.experimentRun(repoId.value, payload)
    runForm.open = false
    panelOpen.value = true
    panelTab.value = 'runs'
    await reloadRuns(true)
    if (created.status === 'failed') {
      const result = parseObject(created.result)
      message.warning(`运行记录已创建，但训练任务提交失败：${String(result.error || '请查看详情')}`)
      openRunDetail(created)
    } else {
      message.success(`实验运行已提交${created.trainingJobId ? `，训练任务 ${created.trainingJobId}` : ''}`)
    }
  } catch (e) {
    runForm.error = getErrorMessage(e, '提交实验运行失败')
  } finally {
    runForm.submitting = false
  }
}

function runDisplayName(run: ExperimentRun): string {
  const params = parseObject(run.params)
  const paramName = typeof params.name === 'string' ? params.name.trim() : ''
  return paramName || run.id
}

function runSummary(run: ExperimentRun): string {
  const result = parseObject(run.result)
  if (result.error) return `错误：${String(result.error)}`
  if (result.message) return String(result.message)
  if (result.command) return `命令：${String(result.command)}`
  if (result.jobPhase) return `训练作业阶段：${String(result.jobPhase)}`
  return ''
}

const detailOpen = ref(false)
const detailRunId = ref('')
const detailRunFallback = ref<ExperimentRun | null>(null)
const detailRun = computed<ExperimentRun | null>(() => {
  if (!detailRunId.value) return null
  return runs.value.find((r) => r.id === detailRunId.value) || detailRunFallback.value
})

function openRunDetail(run: ExperimentRun) {
  detailRunId.value = run.id
  detailRunFallback.value = run
  detailOpen.value = true
}

async function cancelRun(run: ExperimentRun) {
  confirm('取消实验运行', `确认取消运行 ${runDisplayName(run)}${run.trainingJobId ? `（训练任务 ${run.trainingJobId}）` : ''}？`, async () => {
    try {
      await apiPost.cancelExperimentRun(repoId.value, run.id)
      await reloadRuns(true)
    } catch (e) {
      message.error(getErrorMessage(e, '取消运行失败'))
      throw e
    }
  })
}

function cloneRun(run: ExperimentRun) {
  const params = parseObject(run.params)
  const envCfg = parseObject(run.envConfig)
  runForm.type = run.type === 'inference' ? 'inference' : 'training'
  runForm.name = `${runDisplayName(run).replace(/-run-\d+$/, '') || repo.value?.name || 'exp'}-${runForm.type === 'inference' ? 'infer' : 'train'}`
  runForm.commitHash = run.commitHash || ''
  const cmd = params.command
  runForm.command = Array.isArray(cmd) ? cmd.map(String).join(' ') : typeof cmd === 'string' ? cmd : ''
  runForm.modelWeight = run.modelWeight || ''
  runForm.lr = typeof params.lr === 'number' ? params.lr : undefined
  runForm.epochs = typeof params.epochs === 'number' ? params.epochs : undefined
  runForm.batchSize = typeof params.batch_size === 'number' ? params.batch_size : undefined
  const rest: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(params)) {
    if (!['command', 'name', 'lr', 'epochs', 'batch_size'].includes(k)) rest[k] = v
  }
  runForm.extraParams = JSON.stringify(rest, null, 2)
  runForm.image = typeof envCfg.image === 'string' && envCfg.image ? envCfg.image : formOptions.defaultTrainingImage
  runForm.workers = typeof envCfg.workers === 'number' ? envCfg.workers : 1
  runForm.gpuPerWorker = typeof envCfg.gpuPerWorker === 'number' ? envCfg.gpuPerWorker : 0
  runForm.timeoutSeconds = typeof envCfg.timeoutSeconds === 'number' ? envCfg.timeoutSeconds : 3600
  runForm.experimentName = typeof envCfg.experimentName === 'string' ? envCfg.experimentName : runForm.name
  runForm.envRows = recordToRows(parseObject(envCfg.env))
  runForm.error = ''
  gpuCapacity.value = null
  runForm.open = true
  loadModelVersions()
  void loadGpuCapacity()
}

// ---------- 运行日志 ----------
const {
  logs,
  open: logsOpen,
  loading: logsLoading,
  error: logsError,
  start: startLogs,
  close: closeLogs,
  retry: retryLogs,
} = useLogStream()
const logsJobId = ref('')

function viewRunLogs(run: ExperimentRun) {
  if (!run.trainingJobId) {
    message.warning('该运行尚未关联训练任务，暂无日志')
    return
  }
  logsJobId.value = run.trainingJobId
  startLogs(apiStreamUrl.trainingLogs(run.trainingJobId, 0))
}

// ---------- 仓库设置弹窗 ----------
const repoModal = reactive({
  open: false,
  submitting: false,
  error: '',
  name: '',
  description: '',
  language: 'python',
  pythonVersion: '',
  image: '',
  depsText: '',
  envRows: [] as KeyValueRow[],
  otherConfig: '{}',
})
const repoLanguageOptions = [
  { value: 'python', label: 'Python' },
  { value: 'javascript', label: 'JavaScript' },
  { value: 'typescript', label: 'TypeScript' },
  { value: 'go', label: 'Go' },
  { value: 'shell', label: 'Shell' },
  { value: 'other', label: '其他' },
]

function openRepoSettings() {
  if (!repo.value) return
  repoModal.name = repo.value.name || ''
  repoModal.description = repo.value.description || ''
  repoModal.language = repo.value.language || 'python'
  const o = parseObject(repo.value.config)
  repoModal.pythonVersion = o.pythonVersion ? String(o.pythonVersion) : ''
  repoModal.image = o.image ? String(o.image) : ''
  const deps = Array.isArray(o.dependencies) ? o.dependencies : Array.isArray(o.packages) ? o.packages : []
  repoModal.depsText = deps.map(String).join('\n')
  repoModal.envRows = recordToRows(o.env)
  const rest: Record<string, unknown> = { ...o }
  for (const key of ['pythonVersion', 'dependencies', 'packages', 'env', 'gpu', 'image']) delete rest[key]
  repoModal.otherConfig = JSON.stringify(rest, null, 2)
  repoModal.error = ''
  repoModal.open = true
}

function buildRepoConfig(): Record<string, unknown> {
  const rest = parseObjectField(repoModal.otherConfig, '其它配置')
  for (const key of ['pythonVersion', 'dependencies', 'packages', 'env', 'gpu', 'image']) delete rest[key]
  const config: Record<string, unknown> = { ...rest }
  if (repoModal.pythonVersion.trim()) config.pythonVersion = repoModal.pythonVersion.trim()
  if (repoModal.image.trim()) config.image = repoModal.image.trim()
  const deps = repoModal.depsText
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line && !line.startsWith('#'))
  if (deps.length) config.dependencies = Array.from(new Set(deps))
  const env = rowsToRecord(repoModal.envRows, '环境变量', { validateKey: (k) => ENV_KEY_PATTERN.test(k), keyHint: '需以字母或下划线开头，且只包含字母、数字和下划线' })
  if (Object.keys(env).length) config.env = env
  return config
}

async function saveRepoSettings() {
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
  try {
    const updated = await apiPut.updateRepo(repoId.value, {
      name,
      description: repoModal.description.trim(),
      language: repoModal.language,
      config,
    })
    repo.value = updated
    repoModal.open = false
    message.success('仓库与环境配置已更新')
  } catch (e) {
    repoModal.error = getErrorMessage(e, '保存失败')
  } finally {
    repoModal.submitting = false
  }
}

// ---------- 全局快捷键与离开保护 ----------
function globalKeydown(e: KeyboardEvent) {
  if (!(e.ctrlKey || e.metaKey) || e.altKey) return
  const key = e.key.toLowerCase()
  if (key === 's') {
    e.preventDefault()
    if (activeTab.value) saveFile()
  } else if (key === 'p') {
    const target = e.target as HTMLElement | null
    if (target && ['INPUT', 'TEXTAREA'].includes(target.tagName)) return
    e.preventDefault()
    openQuickOpen()
  }
}

onBeforeRouteLeave(async () => {
  if (dirtyPaths.value.length === 0) return true
  return confirmDialog(
    '离开代码编辑器',
    `当前有 ${dirtyPaths.value.length} 个文件尚未保存。确定离开代码编辑器吗？`,
    { okText: '离开', cancelText: '继续编辑', danger: true },
  )
})

function beforeUnloadHandler(e: BeforeUnloadEvent) {
  if (dirtyPaths.value.length > 0) {
    e.preventDefault()
    e.returnValue = ''
  }
}

onMounted(() => {
  window.addEventListener('keydown', globalKeydown)
  window.addEventListener('beforeunload', beforeUnloadHandler)
  if (repoId.value) loadAll()
  loadRepoCatalog()
  loadModelVersions()
  // 空闲时预取编辑器代码块，打开文件时无需等待下载
  const prefetch = () => { void import('@/shared/components/ide/CodeEditor.vue') }
  const w = window as Window & { requestIdleCallback?: (cb: () => void, opts?: { timeout: number }) => number }
  if (typeof w.requestIdleCallback === 'function') w.requestIdleCallback(prefetch, { timeout: 2000 })
  else window.setTimeout(prefetch, 500)
})

onActivated(() => {
  // keep-alive 缓存 IDE 页面：切回编辑器时恢复快捷键与离开提醒，切走时由 onDeactivated 摘除避免影响其他页面。
  window.addEventListener('keydown', globalKeydown)
  window.addEventListener('beforeunload', beforeUnloadHandler)
})

onDeactivated(() => {
  window.removeEventListener('keydown', globalKeydown)
  window.removeEventListener('beforeunload', beforeUnloadHandler)
  mobileTreeOpen.value = false
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', globalKeydown)
  window.removeEventListener('beforeunload', beforeUnloadHandler)
})

function goRepos() {
  router.push('/repos')
}
</script>

<template>
  <div class="ide-page">
    <div v-if="!repoId" class="ide-picker">
      <div class="picker-card">
        <div class="picker-icon"><CodeOutlined /></div>
        <h2>选择代码仓库开始编辑</h2>
        <p class="picker-desc">先选择工作空间与代码仓库，进入在线 IDE 后即可浏览目录、编辑文件、提交代码，并在右侧展开可折叠的 AI 编程助手。</p>
        <div class="picker-fields">
          <div class="picker-field">
            <span>工作空间</span>
            <a-select
              v-model:value="selectedWs"
              :options="workspaceOptions"
              :loading="catalogLoading"
              placeholder="选择工作空间"
              aria-label="选择工作空间"
              @change="onPickerWorkspaceChange"
            />
          </div>
          <div class="picker-field">
            <span>代码仓库 / 目录</span>
            <a-select
              v-model:value="selectedRepo"
              :options="pickerRepoOptions"
              :loading="catalogLoading"
              show-search
              option-filter-prop="label"
              placeholder="选择代码仓库"
              aria-label="选择代码仓库"
            />
          </div>
        </div>
        <a-alert v-if="catalogError" type="error" show-icon :message="catalogError" class="picker-alert" />
        <div v-if="!catalogLoading && !catalogError && workspaces.length === 0" class="picker-empty">
          还没有可用工作空间，请先到「代码仓库」页面创建工作空间与代码仓库。
        </div>
        <div v-else-if="!catalogLoading && !catalogError && selectedWs && catalogRepos.length === 0" class="picker-empty">
          当前工作空间下还没有代码仓库，请先到「代码仓库」页面创建。
        </div>
        <div class="picker-actions">
          <a-button type="primary" :disabled="!selectedRepo" @click="enterRepo">
            <CodeOutlined aria-hidden="true" /> 进入编辑器
          </a-button>
          <a-button @click="goRepos"><FolderOpenOutlined aria-hidden="true" /> 管理仓库</a-button>
          <a-button :loading="catalogLoading" @click="loadRepoCatalog"><ReloadOutlined aria-hidden="true" /> 刷新</a-button>
        </div>
      </div>
    </div>

    <div v-else-if="loadError" class="ide-error">
      <a-result status="error" title="加载仓库失败" :sub-title="loadError">
        <template #extra>
          <a-button type="primary" @click="loadAll">重试</a-button>
          <a-button @click="goRepos">返回仓库列表</a-button>
        </template>
      </a-result>
    </div>

    <a-spin v-else :spinning="loading" tip="正在加载代码工作空间…">
      <div class="ide-shell">
        <header class="ide-top">
          <div class="top-left">
            <button
              type="button"
              class="mobile-tree-btn"
              aria-label="打开文件树"
              :aria-expanded="mobileTreeOpen"
              aria-controls="ide-file-tree-panel"
              @click="mobileTreeOpen = true"
            >
              <MenuOutlined aria-hidden="true" />
            </button>
            <a-button type="text" size="small" class="back-btn" aria-label="返回仓库列表" @click="goRepos">
              <ArrowLeftOutlined aria-hidden="true" /> <span class="btn-label">仓库</span>
            </a-button>
            <div class="repo-title">
              <CodeOutlined aria-hidden="true" />
              <a-select
                v-if="allRepos.length > 1"
                :value="repoId"
                size="small"
                class="repo-switch-select"
                :options="repoOptions"
                show-search
                option-filter-prop="label"
                aria-label="切换代码仓库"
                @change="switchRepo"
              />
              <strong v-else>{{ repo?.name || queryName || repoId }}</strong>
              <a-tag color="blue" class="mini-tag">{{ languageText(repo?.language || 'python') }}</a-tag>
              <span v-if="workspace" class="ws-label">/ {{ workspace.name || workspace.id }}</span>
            </div>
          </div>
          <div class="top-center">
            <a-button size="small" @click="togglePanel('commits')">
              <HistoryOutlined aria-hidden="true" /> 历史 <span class="count-pill">{{ commits.length }}</span>
            </a-button>
            <a-button size="small" @click="togglePanel('runs')">
              <ExperimentOutlined aria-hidden="true" /> 运行
              <span v-if="activeRunCount" class="run-count">{{ activeRunCount }}</span>
              <span v-else class="count-pill">{{ runs.length }}</span>
            </a-button>
          </div>
          <div class="top-actions">
            <a-button size="small" type="primary" ghost aria-label="提交代码" :disabled="!canWrite" @click="openCommitModal">
              <GitlabOutlined aria-hidden="true" /> <span class="btn-label">提交</span>
            </a-button>
            <a-button size="small" type="primary" aria-label="运行实验" :disabled="!canWrite" @click="openRunModal">
              <PlayCircleOutlined aria-hidden="true" /> <span class="btn-label">运行</span>
            </a-button>
            <a-button size="small" :type="aiOpen ? 'default' : 'primary'" :aria-pressed="aiOpen" aria-label="切换 AI 助手面板" @click="aiOpen = !aiOpen">
              <RobotOutlined aria-hidden="true" /> <span class="btn-label">AI 助手</span>
            </a-button>
          </div>
        </header>

        <div class="ide-body">
          <div v-if="mobileTreeOpen" class="ide-left-scrim" aria-hidden="true" @click="mobileTreeOpen = false" />
          <aside id="ide-file-tree-panel" class="ide-left" :class="{ 'mobile-open': mobileTreeOpen }" aria-label="文件树与仓库信息">
            <div class="repo-card">
              <div class="repo-card-head">
                <span class="repo-name" :title="repo?.name">{{ repo?.name || queryName }}</span>
                <div class="repo-card-actions">
                  <a-button type="text" size="small" title="仓库与环境配置" aria-label="仓库与环境配置" @click="openRepoSettings">
                    <SettingOutlined aria-hidden="true" />
                  </a-button>
                  <a-button type="text" size="small" class="tree-close-btn" title="关闭文件树" aria-label="关闭文件树" @click="mobileTreeOpen = false">
                    <CloseOutlined aria-hidden="true" />
                  </a-button>
                </div>
              </div>
              <div v-if="repo?.description" class="repo-desc">{{ repo.description }}</div>
              <div class="env-chips">
                <a-tag v-for="chip in repoConfigChips" :key="chip" class="env-chip">{{ chip }}</a-tag>
              </div>
              <div class="env-note">
                <InfoCircleOutlined /> 独立文件目录 / 提交历史 / 依赖环境 / 运行配置
              </div>
            </div>
            <div class="tree-wrap">
              <IdeFileTree
                :files="files"
                :readonly="!canWrite"
                :active-path="activePath"
                :dirty-paths="dirtyPaths"
                :loading="filesLoading"
                @select="openFile"
                @new-file="openNewFile"
                @new-dir="openNewDir"
                @rename="openRename"
                @delete="deleteNode"
                @upload-file="handleUpload"
                @refresh="reloadFiles()"
              />
            </div>
          </aside>

          <main class="ide-main">
            <div class="tab-bar">
              <div class="tabs-scroll" :role="tabs.length ? 'tablist' : undefined" :aria-label="tabs.length ? '打开的文件' : undefined">
                <div
                  v-for="tab in tabs"
                  :key="tab.path"
                  class="tab"
                  :class="{ active: tab.path === activePath }"
                  :title="tab.path"
                  role="tab"
                  :aria-selected="tab.path === activePath"
                  :tabindex="tab.path === activePath ? 0 : -1"
                  @click="activateTab(tab.path)"
                  @keydown.enter.prevent="activateTab(tab.path)"
                  @keydown.space.prevent="activateTab(tab.path)"
                >
                  <span v-if="isDirty(tab)" class="tab-dirty" aria-label="未保存" />
                  <span class="tab-name">{{ baseName(tab.path) }}</span>
                  <button type="button" class="tab-close" title="关闭" :aria-label="`关闭 ${baseName(tab.path)}`" @click.stop="closeTab(tab.path)"><CloseOutlined aria-hidden="true" /></button>
                </div>
                <span v-if="tabs.length === 0" class="tab-empty">未打开文件</span>
              </div>
              <div class="tab-actions">
                <a-tooltip title="快速打开文件 (Ctrl+P)">
                  <a-button type="text" size="small" aria-label="快速打开文件" @click="openQuickOpen"><SearchOutlined aria-hidden="true" /></a-button>
                </a-tooltip>
                <a-tooltip :title="panelOpen ? '收起底部面板' : '展开提交 / 运行面板'">
                  <a-button type="text" size="small" :aria-label="panelOpen ? '收起底部面板' : '展开提交运行面板'" :aria-expanded="panelOpen" @click="togglePanel()"><LayoutOutlined aria-hidden="true" /></a-button>
                </a-tooltip>
              </div>
            </div>

            <div class="editor-toolbar">
              <div v-if="activeTab" class="breadcrumb">
                <span v-for="(seg, i) in activePath.split('/')" :key="i" class="crumb">
                  <span v-if="i" class="sep">/</span>{{ seg }}
                </span>
                <span v-if="activeDirty" class="dirty-badge">未保存</span>
              </div>
              <div v-else class="breadcrumb muted">编辑区</div>
              <div v-if="activeTab" class="toolbar-actions">
                <a-tooltip title="格式化 (Shift+Alt+F)"><a-button size="small" type="text" @click="formatActive"><FormatPainterOutlined /> 格式化</a-button></a-tooltip>
                <a-tooltip title="查找 / 替换 (Ctrl+F)"><a-button size="small" type="text" @click="openSearch"><SearchOutlined /> 查找</a-button></a-tooltip>
                <a-tooltip title="撤销未保存修改"><a-button size="small" type="text" :disabled="!activeDirty" @click="revertActive"><UndoOutlined /> 撤销</a-button></a-tooltip>
                <a-tooltip title="下载当前文件"><a-button size="small" type="text" aria-label="下载当前文件" @click="downloadActive"><DownloadOutlined aria-hidden="true" /></a-button></a-tooltip>
                <a-button size="small" :loading="savingFile" :disabled="!canWrite || !activeDirty" @click="saveFile()"><SaveOutlined aria-hidden="true" /> 保存</a-button>
              </div>
            </div>

            <div class="editor-host">
              <CodeEditor
                v-if="activeTab"
                ref="editorRef"
                :key="`${repoId}:${activePath}:${editorKey}`"
                v-model="activeContent"
                :path="activePath"
                :read-only="!canWrite"
                @save="saveFile()"
                @cursor="onCursor"
              />
              <div v-else class="editor-empty">
                <div class="empty-logo"><CodeOutlined /></div>
                <div class="empty-title">开始编码</div>
                <div class="empty-desc">从左侧选择文件，或新建文件 / 上传代码。编辑器内置语法高亮、代码补全（Ctrl+Space 可触发 AI 补全）、JSON 语法校验、格式化与查找替换。</div>
                <div class="empty-actions">
                  <a-button v-if="canWrite" type="primary" @click="openNewFile('')"><FileAddOutlined /> 新建文件</a-button>
                  <a-button @click="openQuickOpen"><SearchOutlined /> 快速打开 (Ctrl+P)</a-button>
                </div>
                <div class="shortcut-hints">
                  <span><kbd>Ctrl+S</kbd> 保存</span>
                  <span><kbd>Ctrl+P</kbd> 快速打开</span>
                  <span><kbd>Shift+Alt+F</kbd> 格式化</span>
                  <span><kbd>Ctrl+F</kbd> 查找替换</span>
                  <span><kbd>Ctrl+Space</kbd> 代码补全</span>
                </div>
              </div>
            </div>

            <div class="status-bar" role="status" aria-live="polite">
              <div class="status-left">
                <span v-if="activeTab">行 {{ cursor.line }}，列 {{ cursor.column }}<template v-if="cursor.selected">（已选 {{ cursor.selected }} 字符）</template></span>
                <span v-else>就绪</span>
                <span class="divider" />
                <span>{{ languageText(activePath ? detectLanguage(activePath) : (repo?.language || '')) }}</span>
                <span class="divider" />
                <span :class="{ 'status-dirty': activeDirty }">{{ activeDirty ? '● 未保存' : activeTab ? '已保存' : '无文件' }}</span>
              </div>
              <div class="status-right">
                <span v-if="commits[0]">最新提交 {{ shortHash(commits[0].hash) }}</span>
                <span>Ctrl+Space 补全</span>
                <span>{{ filesOnly.length }} 个文件</span>
                <span v-if="repo?.name" :title="repo.name">{{ repo.name }}</span>
              </div>
            </div>

            <section v-if="panelOpen" class="bottom-panel">
              <div class="panel-head">
                <div class="panel-tabs" role="tablist" aria-label="底部面板">
                  <button type="button" role="tab" :aria-selected="panelTab === 'commits'" :class="{ active: panelTab === 'commits' }" @click="panelTab = 'commits'">
                    <HistoryOutlined aria-hidden="true" /> 提交历史 <em>{{ commits.length }}</em>
                  </button>
                  <button type="button" role="tab" :aria-selected="panelTab === 'runs'" :class="{ active: panelTab === 'runs' }" @click="panelTab = 'runs'">
                    <ExperimentOutlined aria-hidden="true" /> 实验运行 <em>{{ runs.length }}</em>
                    <span v-if="activeRunCount" class="pulse-dot" />
                  </button>
                </div>
                <div class="panel-head-actions">
                  <a-button v-if="panelTab === 'commits'" size="small" type="primary" ghost :disabled="!canWrite" @click="openCommitModal">
                    <GitlabOutlined aria-hidden="true" /> 提交当前更改
                  </a-button>
                  <a-button v-else size="small" type="primary" ghost :disabled="!canWrite" @click="openRunModal">
                    <PlayCircleOutlined aria-hidden="true" /> 新建实验运行
                  </a-button>
                  <a-button type="text" size="small" title="收起" aria-label="收起底部面板" @click="panelOpen = false"><DownOutlined aria-hidden="true" /></a-button>
                </div>
              </div>

              <div class="panel-body">
                <template v-if="panelTab === 'commits'">
                  <div v-if="commits.length === 0" class="panel-empty">
                    还没有提交记录。写完代码后点击「提交」，平台会为当前全部文件生成快照并自动计算差异。
                  </div>
                  <div v-for="(c, ci) in commits" :key="c.hash || ci" class="commit-row" :class="{ current: ci === 0 }">
                    <div class="commit-dot" />
                    <div class="commit-main">
                      <div class="commit-msg">
                        {{ c.message || '（无提交说明）' }}
                        <a-tag v-if="ci === 0" color="green" class="mini-tag">当前</a-tag>
                      </div>
                      <div class="commit-sub">
                        <code>{{ shortHash(c.hash) }}</code>
                        <span>{{ c.author || 'unknown' }}</span>
                        <span>{{ fmtTime(c.createdAt) }}</span>
                      </div>
                    </div>
                    <div class="commit-actions">
                      <a-button size="small" type="link" @click="openCommitDiff(c)"><DiffOutlined /> 差异</a-button>
                      <a-button
                        v-if="canWrite"
                        size="small"
                        type="link"
                        :disabled="ci === 0"
                        :loading="rollbackingHash === c.hash"
                        @click="rollbackPrompt(c)"
                      >回滚</a-button>
                    </div>
                  </div>
                </template>

                <template v-else>
                  <div v-if="runs.length === 0" class="panel-empty">
                    还没有实验运行。点击「新建实验运行」可指定模型权重、超参和环境配置，一键提交到平台训练调度。
                  </div>
                  <div v-for="r in runs" :key="r.id" class="run-row">
                    <div class="run-main">
                      <div class="run-title">
                        <a-tag :color="statusColor(r.status)" class="mini-tag">{{ statusLabel(r.status) }}</a-tag>
                        <strong>{{ runDisplayName(r) }}</strong>
                        <span class="run-type">{{ r.type === 'inference' ? '推理' : '训练' }}</span>
                      </div>
                      <div class="run-sub">
                        <span v-if="r.commitHash">commit {{ shortHash(r.commitHash) }}</span>
                        <span v-if="r.trainingJobId">训练任务 {{ r.trainingJobId }}</span>
                        <span>ID {{ r.id }}</span>
                        <span>{{ fmtTime(r.createdAt) }}</span>
                      </div>
                      <div v-if="runSummary(r)" class="run-summary">{{ runSummary(r) }}</div>
                    </div>
                    <div class="run-actions">
                      <a-button size="small" type="link" @click="openRunDetail(r)">详情</a-button>
                      <a-button size="small" type="link" :disabled="!r.trainingJobId" @click="viewRunLogs(r)">日志</a-button>
                      <a-button v-if="canWrite && !isTerminalPhase(r.status)" size="small" type="link" danger @click="cancelRun(r)">取消</a-button>
                      <a-button size="small" type="link" @click="cloneRun(r)">复用配置</a-button>
                    </div>
                  </div>
                </template>
              </div>
            </section>
          </main>

          <aside class="ide-right" :class="{ collapsed: !aiOpen }">
            <AiAssistantPanel
              v-if="aiOpen"
              :repo-id="repoId"
              :active-path="activePath"
              :code="activeTab?.content || ''"
              :selection="cursor.selectionText"
              :selection-start-line="cursor.selectionStartLine"
              :selection-end-line="cursor.selectionEndLine"
              :cursor-line="cursor.line"
              :files="filesOnly"
              :open-tabs="tabs"
              @apply="onAiApply"
            />
            <div v-else class="ai-collapsed" title="展开 AI 助手" @click="aiOpen = true">
              <RobotOutlined />
              <span>AI 助手</span>
            </div>
          </aside>
        </div>
      </div>
    </a-spin>

    <!-- 新建 / 重命名 弹窗 -->
    <a-modal
      v-model:open="fsModal.open"
      :title="fsModalTitle"
      :confirm-loading="fsModal.submitting"
      ok-text="确定"
      cancel-text="取消"
      @ok="submitFsModal"
    >
      <div class="modal-hint">{{ fsModalHint }}</div>
      <a-input
        v-model:value="fsModal.value"
        :placeholder="fsModalPlaceholder"
        @press-enter="submitFsModal"
      />
      <a-alert v-if="fsModal.error" type="error" show-icon :message="fsModal.error" style="margin-top: var(--space-2)" />
    </a-modal>

    <!-- 提交弹窗 -->
    <a-modal
      v-model:open="commitModalOpen"
      title="提交代码快照"
      :confirm-loading="committing"
      ok-text="提交"
      cancel-text="取消"
      @ok="doCommit"
    >
      <div class="modal-hint">{{ commitModalHint }}</div>
      <a-textarea
        v-model:value="commitMessage"
        :rows="3"
        placeholder="填写本次修改说明，例如：新增数据增强并修复训练脚本入口"
        show-count
        :maxlength="500"
      />
      <a-alert v-if="commitError" type="error" show-icon :message="commitError" style="margin-top: var(--space-2)" />
    </a-modal>

    <!-- 运行实验弹窗 -->
    <a-modal
      v-model:open="runForm.open"
      title="新建实验运行"
      width="840"
      centered
      wrap-class-name="app-form-modal"
      :confirm-loading="runForm.submitting"
      ok-text="保存并运行"
      cancel-text="取消"
      :body-style="{ maxHeight: '68vh', overflowY: 'auto', paddingRight: 'var(--space-1-5)' }"
      @ok="submitRun"
    >
      <a-form layout="vertical" class="run-form">
        <div class="gpu-overview" :class="{ 'is-unavailable': !gpuCapacitySupported }">
          <div class="gpu-overview-head">
            <span class="gpu-overview-title">集群 GPU 算力与配额</span>
            <a-button type="link" size="small" :loading="gpuCapacityLoading" @click="loadGpuCapacity">刷新</a-button>
          </div>
          <a-spin v-if="gpuCapacityLoading && !gpuCapacity" size="small" />
          <div v-else-if="gpuCapacitySupported && gpuCapacity" class="gpu-stats">
            <div class="gpu-stat">
              <label>集群总 GPU</label>
              <strong>{{ gpuCapacity.totalGpus }}</strong>
            </div>
            <div class="gpu-stat">
              <label>当前可用</label>
              <strong>{{ gpuCapacity.availableGpus }}</strong>
            </div>
            <div class="gpu-stat is-highlight">
              <label>我的剩余配额</label>
              <strong>{{ gpuCapacity.myRemainingGpus }}</strong>
            </div>
            <div v-if="gpuCapacity.namespaceQuotaGpus > 0" class="gpu-stat">
              <label>命名空间配额</label>
              <strong>{{ gpuCapacity.namespaceUsedGpus }} / {{ gpuCapacity.namespaceQuotaGpus }}</strong>
            </div>
          </div>
          <div v-else class="gpu-overview-hint">
            {{ gpuCapacityError || (gpuCapacity?.reason ? `当前环境暂不可查询集群算力：${gpuCapacity.reason}` : '当前环境未启用 Kubernetes，GPU 仍按 0-8 卡校验，提交时由平台侧兜底检查。') }}
          </div>
        </div>
        <div class="form-grid">
          <a-form-item label="实验名称" required>
            <a-input v-model:value="runForm.name" placeholder="例如 gprnet-train-001" />
          </a-form-item>
          <a-form-item label="运行类型">
            <a-radio-group v-model:value="runForm.type" button-style="solid">
              <a-radio-button value="training">模型训练</a-radio-button>
              <a-radio-button value="inference">推理验证</a-radio-button>
            </a-radio-group>
          </a-form-item>
        </div>

        <a-form-item label="代码版本">
          <a-select v-model:value="runForm.commitHash" :options="commitOptions" />
          <div class="field-hint">
            {{ runForm.commitHash ? '将使用所选历史提交的代码快照运行，不包含当前工作区修改。' : '将先自动保存所有未保存文件，再以当前工作区快照运行。' }}
          </div>
        </a-form-item>

        <a-form-item label="启动命令（可选）">
          <a-input v-model:value="runForm.command" :placeholder="recommendedCommand ? `留空自动使用推荐命令：${recommendedCommand}` : '例如 python train.py'">
            <template v-if="recommendedCommand" #addonAfter>
              <button type="button" class="link-btn" @click="runForm.command = recommendedCommand">填入推荐</button>
            </template>
          </a-input>
          <div class="field-hint">平台会把当前代码快照挂载到容器 <code>/workspace</code> 并执行该命令；留空时按仓库文件自动选择入口（train.py / main.py / infer.py 等）。</div>
        </a-form-item>

        <a-form-item label="模型权重（可选）">
          <a-auto-complete
            v-model:value="runForm.modelWeight"
            :options="weightOptions"
            :filter-option="filterLabelOption"
            placeholder="从已登记模型版本选择，或手动填写权重路径（如 s3://models/.../best.pt）"
            allow-clear
          />
          <div class="field-hint">选中后以环境变量 <code>MODEL_WEIGHT</code> 注入运行环境，可用于推理、微调或恢复训练。</div>
        </a-form-item>

        <div class="section-title">运行参数（写入训练作业 config）</div>
        <div class="form-grid three">
          <a-form-item label="学习率 lr">
            <a-input-number v-model:value="runForm.lr" :min="0" :step="0.0001" style="width: 100%" placeholder="如 0.001" />
          </a-form-item>
          <a-form-item label="训练轮数 epochs">
            <a-input-number v-model:value="runForm.epochs" :min="1" :step="1" style="width: 100%" placeholder="如 100" />
          </a-form-item>
          <a-form-item label="批大小 batch_size">
            <a-input-number v-model:value="runForm.batchSize" :min="1" :step="1" style="width: 100%" placeholder="如 16" />
          </a-form-item>
        </div>
        <a-collapse ghost class="advanced-collapse">
          <a-collapse-panel key="extra" header="高级：自定义运行参数（JSON，可选）">
            <a-form-item label="额外参数（JSON 对象）">
              <a-textarea v-model:value="runForm.extraParams" :rows="2" class="mono-input" placeholder='{"seed": 42, "amp": true}' />
              <div class="field-hint">仅用于上方表单未覆盖的扩展字段；命令、lr、epochs、batch_size 以表单为准。</div>
            </a-form-item>
          </a-collapse-panel>
        </a-collapse>

        <div class="section-title">环境与调度配置</div>
        <div class="form-grid three">
          <a-form-item label="镜像（可选择已有镜像或输入）">
            <a-auto-complete
              v-model:value="runForm.image"
              :options="runImageOptions"
              :filter-option="filterLabelOption"
              :placeholder="formOptions.defaultTrainingImage"
              style="width: 100%"
            />
          </a-form-item>
          <a-form-item label="Worker 数">
            <a-input-number v-model:value="runForm.workers" :min="1" :max="100" style="width: 100%" />
          </a-form-item>
          <a-form-item label="每 Worker GPU">
            <a-select
              v-model:value="runForm.gpuPerWorker"
              :options="runGpuOptions"
              :loading="gpuCapacityLoading"
              aria-label="每 Worker GPU 数"
            />
            <div class="field-hint">
              {{ gpuCapacitySupported
                ? `总计可申请 ${myRemainingGpus} 卡，当前 Worker 数 ${runForm.workers} 下每 Worker 最多 ${runGpuOptions[runGpuOptions.length - 1]?.value ?? 0} 卡。`
                : '算力概览不可用，保留 0-8 卡兜底范围。' }}
            </div>
          </a-form-item>
        </div>
        <div class="form-grid two">
          <a-form-item label="超时时间（秒）">
            <a-input-number v-model:value="runForm.timeoutSeconds" :min="0" :max="86400" :step="300" style="width: 100%" />
          </a-form-item>
          <a-form-item label="MLflow 实验名">
            <a-auto-complete
              v-model:value="runForm.experimentName"
              :options="runExperimentOptions"
              :filter-option="filterLabelOption"
              placeholder="选择已有实验，或输入新实验名（默认与实验名称一致）"
              style="width: 100%"
            />
          </a-form-item>
        </div>
        <a-form-item label="环境变量（可选）">
          <KeyValueEditor
            v-model="runForm.envRows"
            key-placeholder="变量名，例如 CUDA_VISIBLE_DEVICES"
            value-placeholder="变量值"
            add-text="添加环境变量"
            empty-text="暂未配置环境变量"
          />
        </a-form-item>

        <a-alert v-if="runForm.error" type="error" show-icon :message="runForm.error" />
        <div class="run-tip">
          <InfoCircleOutlined /> 提交后会真实创建平台训练作业并关联 MLflow 运行；运行状态每 4 秒自动同步，可在运行列表查看日志、取消或复用配置。
        </div>
      </a-form>
    </a-modal>

    <!-- 运行详情抽屉 -->
    <a-drawer v-model:open="detailOpen" title="实验运行详情" width="680" :destroy-on-close="false">
      <template v-if="detailRun">
        <div class="detail-head">
          <a-tag :color="statusColor(detailRun.status)">{{ statusLabel(detailRun.status) }}</a-tag>
          <strong>{{ runDisplayName(detailRun) }}</strong>
          <span class="detail-type">{{ detailRun.type === 'inference' ? '推理验证' : '模型训练' }}</span>
        </div>
        <div class="detail-actions">
          <a-button size="small" :disabled="!detailRun.trainingJobId" @click="viewRunLogs(detailRun)">查看训练日志</a-button>
          <a-button v-if="canWrite && !isTerminalPhase(detailRun.status)" size="small" danger @click="cancelRun(detailRun)">取消运行</a-button>
          <a-button size="small" @click="detailOpen = false; cloneRun(detailRun)">复用配置新建运行</a-button>
        </div>
        <div class="detail-grid">
          <div class="detail-item"><label>运行 ID</label><code>{{ detailRun.id }}</code></div>
          <div class="detail-item"><label>代码版本</label><code>{{ detailRun.commitHash ? shortHash(detailRun.commitHash) : '当前工作区快照' }}</code></div>
          <div class="detail-item"><label>训练任务</label><code>{{ detailRun.trainingJobId || '-' }}</code></div>
          <div class="detail-item"><label>模型权重</label><code class="wrap">{{ detailRun.modelWeight || '-' }}</code></div>
          <div class="detail-item"><label>创建时间</label><span>{{ fmtTime(detailRun.createdAt) }}</span></div>
          <div class="detail-item"><label>更新时间</label><span>{{ fmtTime(detailRun.updatedAt) }}</span></div>
        </div>
        <div class="detail-section">
          <div class="detail-section-title">运行参数 params</div>
          <pre class="json-pre">{{ prettyJSON(detailRun.params) }}</pre>
        </div>
        <div class="detail-section">
          <div class="detail-section-title">环境配置 envConfig</div>
          <pre class="json-pre">{{ prettyJSON(detailRun.envConfig) }}</pre>
        </div>
        <div class="detail-section">
          <div class="detail-section-title">运行结果 result</div>
          <pre class="json-pre">{{ prettyJSON(detailRun.result) }}</pre>
        </div>
      </template>
      <a-empty v-else description="运行记录不存在" />
    </a-drawer>

    <!-- 训练日志弹窗 -->
    <a-modal v-model:open="logsOpen" :title="`训练日志 · ${logsJobId || '训练任务'}`" width="880" :footer="null" centered @cancel="closeLogs">
      <LogViewer
        :logs="logs"
        :loading="logsLoading"
        :error="logsError"
        :filename="`training-${logsJobId || 'job'}-logs.txt`"
        empty-text="暂无日志输出（任务可能仍在排队）"
        @retry="retryLogs"
      />
    </a-modal>

    <!-- 差异对比抽屉 -->
    <a-drawer v-model:open="diffOpen" title="提交差异对比" width="940" :body-style="{ padding: 'var(--space-3) var(--space-4)' }">
      <DiffViewer
        :diff="diff"
        :loading="diffLoading"
        :rollbacking-hash="rollbackingHash"
        :current-hash="commits[0]?.hash || ''"
        @rollback="(hash) => { const target = commits.find((c) => c.hash === hash); if (target) rollbackPrompt(target) }"
      />
    </a-drawer>

    <!-- 仓库设置弹窗 -->
    <a-modal
      v-model:open="repoModal.open"
      title="仓库与环境配置"
      :confirm-loading="repoModal.submitting"
      ok-text="保存"
      cancel-text="取消"
      width="640"
      centered
      wrap-class-name="app-form-modal"
      @ok="saveRepoSettings"
    >
      <a-form layout="vertical">
        <div class="form-grid two">
          <a-form-item label="仓库名称" required>
            <a-input v-model:value="repoModal.name" />
          </a-form-item>
          <a-form-item label="主要语言">
            <a-select v-model:value="repoModal.language" :options="repoLanguageOptions" />
          </a-form-item>
        </div>
        <a-form-item label="描述">
          <a-input v-model:value="repoModal.description" placeholder="这个仓库用于什么实验 / 项目" />
        </a-form-item>
        <div class="form-grid two">
          <a-form-item label="Python 版本">
            <a-input v-model:value="repoModal.pythonVersion" placeholder="如 3.11（留空使用平台默认）" />
          </a-form-item>
          <a-form-item label="默认镜像（可选）">
            <a-input v-model:value="repoModal.image" placeholder="留空使用平台默认训练镜像" />
          </a-form-item>
        </div>
        <a-form-item label="依赖包（每行一个，可选）">
          <a-textarea v-model:value="repoModal.depsText" :rows="3" class="mono-input" placeholder="torch>=2.0&#10;numpy" />
          <div class="field-hint">保存到环境配置的 <code>dependencies</code>；支持直接粘贴 requirements.txt 中的包名/版本，空行与 # 注释会被忽略。</div>
        </a-form-item>
        <a-form-item label="环境变量（可选）">
          <KeyValueEditor
            v-model="repoModal.envRows"
            key-placeholder="变量名，例如 CUDA_VISIBLE_DEVICES"
            value-placeholder="变量值"
            add-text="添加环境变量"
            empty-text="暂未配置环境变量"
          />
          <div class="field-hint">每个仓库独立保存自己的环境配置；仓库环境变量会在实验运行时注入容器，平台保留变量禁止覆盖。GPU 规格在发起实验运行时按集群实时可用算力选择。</div>
        </a-form-item>
        <a-collapse ghost class="advanced-collapse">
          <a-collapse-panel key="repo-other" header="高级：其它配置（JSON，可选）">
            <a-textarea v-model:value="repoModal.otherConfig" :rows="4" class="mono-input" placeholder='{}' />
            <div class="field-hint">仅用于上方表单未覆盖的扩展字段；常见配置请使用上方表单。</div>
          </a-collapse-panel>
        </a-collapse>
        <a-alert v-if="repoModal.error" type="error" show-icon :message="repoModal.error" />
      </a-form>
    </a-modal>

    <!-- 快速打开文件 -->
    <a-modal v-model:open="quickOpen" title="快速打开文件" width="620" :footer="null" centered>
      <a-input
        ref="quickInputRef"
        v-model:value="quickQuery"
        placeholder="输入文件名或路径关键字，回车打开第一个匹配"
        allow-clear
        @press-enter="openFirstQuickFile"
      />
      <div class="quick-list">
        <div v-if="quickResults.length === 0" class="quick-empty">没有匹配的文件</div>
        <button v-for="f in quickResults" :key="f.path" class="quick-item" @click="pickQuickFile(f.path)">
          <span class="quick-path">{{ f.path }}</span>
          <span class="quick-lang">{{ languageText(detectLanguage(f.path)) }}</span>
        </button>
      </div>
    </a-modal>
  </div>
</template>

<style scoped>
.ide-page { height: 100%; min-height: 520px; display: flex; flex-direction: column; background: var(--mcp-surface-muted); overflow: hidden; }
.ide-page :deep(.ant-spin-nested-loading),
.ide-page :deep(.ant-spin-container) { flex: 1; min-height: 0; height: 100%; display: flex; flex-direction: column; }
.ide-error { flex: 1; display: flex; align-items: center; justify-content: center; background: var(--mcp-white); }
.ide-picker { flex: 1; overflow-y: auto; display: flex; align-items: center; justify-content: center; padding: var(--space-5); background: var(--mcp-surface-muted); }
.picker-card {
  width: min(620px, 100%); background: var(--mcp-white); border: 1px solid var(--mcp-border);
  border-radius: 16px; padding: var(--space-6); box-shadow: 0 12px 36px rgba(15, 23, 42, .08);
}
.picker-icon {
  width: 48px; height: 48px; border-radius: 12px; display: flex; align-items: center; justify-content: center;
  background: var(--mcp-primary-soft); color: var(--mcp-primary-hover); font-size: 24px; margin-bottom: var(--space-3);
}
.picker-card h2 { margin: 0 0 var(--space-1-5); font-size: var(--font-size-xl); color: var(--mcp-code-bg); }
.picker-desc { margin: 0 0 var(--space-4); color: var(--mcp-text-muted); line-height: 1.6; font-size: var(--font-size-sm); }
.picker-fields { display: grid; grid-template-columns: 1fr 1fr; gap: var(--space-3); }
.picker-field { display: flex; flex-direction: column; gap: var(--space-1-5); font-size: var(--font-size-xs); font-weight: 600; color: var(--mcp-text-secondary); }
.picker-field :deep(.ant-select) { width: 100%; }
.picker-alert { margin-top: var(--space-3); }
.picker-empty { margin-top: var(--space-3); padding: var(--space-2-5); border-radius: 8px; background: var(--mcp-surface-cool); color: var(--mcp-text-muted); font-size: var(--font-size-xs); }
.picker-actions { display: flex; gap: var(--space-2); margin-top: var(--space-4); flex-wrap: wrap; }
.repo-switch-select { width: 200px; max-width: 42vw; }
@media (max-width: 640px) {
  .picker-card { padding: var(--space-4); }
  .picker-fields { grid-template-columns: 1fr; }
}
.ide-shell { flex: 1; min-height: 0; height: 100%; display: flex; flex-direction: column; overflow: hidden; }

.ide-top {
  height: 46px; flex-shrink: 0; display: flex; align-items: center; justify-content: space-between; gap: var(--space-2);
  padding: 0 var(--space-2-5); background: var(--mcp-white); border-bottom: 1px solid var(--mcp-border);
}
.top-left { display: flex; align-items: center; gap: var(--space-1-5); min-width: 0; flex: 1; }
.mobile-tree-btn {
  display: none; width: 30px; height: 30px; flex-shrink: 0; align-items: center; justify-content: center;
  border: 1px solid var(--mcp-border-subtle); border-radius: 6px; background: var(--mcp-white); color: var(--mcp-text-slate); cursor: pointer; font-size: var(--font-size-md);
}
.back-btn { color: var(--mcp-text-secondary); flex-shrink: 0; }
.repo-title { display: flex; align-items: center; gap: var(--space-1-5); min-width: 0; font-size: var(--font-size-base); color: var(--mcp-code-bg); }
.repo-title strong { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 260px; }
.ws-label { font-size: var(--font-size-xs); color: var(--mcp-text-muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 160px; }
.mini-tag { font-size: var(--font-size-2xs); line-height: 18px; margin-inline-end: 0; padding: 0 var(--space-1-25); }
.top-center { display: flex; align-items: center; gap: var(--space-1-5); flex-shrink: 0; }
.count-pill { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); margin-left: var(--space-0-5); }
.run-count {
  display: inline-flex; align-items: center; justify-content: center; min-width: 16px; height: 16px; padding: 0 var(--space-1);
  margin-left: var(--space-0-75); border-radius: 8px; background: var(--mcp-primary); color: var(--mcp-white); font-size: var(--font-size-3xs);
}
.top-actions { display: flex; align-items: center; gap: var(--space-1-5); flex-shrink: 0; }

.ide-body { flex: 1; min-height: 0; display: flex; overflow: hidden; position: relative; }
.ide-left {
  width: 246px; flex-shrink: 0; display: flex; flex-direction: column; background: var(--mcp-surface-muted);
  border-right: 1px solid var(--mcp-border); min-height: 0;
}
.ide-left-scrim { display: none; }
.repo-card { padding: var(--space-2) var(--space-2-5) var(--space-2-25); border-bottom: 1px solid var(--mcp-border); background: var(--mcp-white); }
.repo-card-head { display: flex; align-items: center; justify-content: space-between; gap: var(--space-1); }
.repo-card-actions { display: flex; align-items: center; gap: var(--space-0-5); flex-shrink: 0; }
.tree-close-btn { display: none; }
.repo-name { font-size: var(--font-size-base); font-weight: 700; color: var(--mcp-text-strong); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.repo-desc { margin-top: var(--space-0-75); font-size: var(--font-size-xs); color: var(--mcp-text-muted); line-height: 1.4; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.env-chips { margin-top: var(--space-1-5); display: flex; flex-wrap: wrap; gap: var(--space-1); }
.env-chip { font-size: var(--font-size-2xs); line-height: 18px; padding: 0 var(--space-1-25); margin: 0; background: var(--mcp-surface-hover); color: var(--mcp-text-secondary); border-color: var(--mcp-border-subtle); }
.env-note { margin-top: var(--space-1-5); font-size: var(--font-size-2xs); color: var(--mcp-text-muted); display: flex; align-items: flex-start; gap: var(--space-1); line-height: 1.4; }
.tree-wrap { flex: 1; min-height: 0; overflow: hidden; display: flex; flex-direction: column; }

.ide-main { flex: 1; min-width: 0; display: flex; flex-direction: column; background: var(--mcp-white); min-height: 0; }
.tab-bar { height: 34px; flex-shrink: 0; display: flex; align-items: stretch; background: var(--mcp-surface-hover); border-bottom: 1px solid var(--mcp-border-subtle); }
.tabs-scroll { flex: 1; min-width: 0; display: flex; align-items: stretch; overflow-x: auto; scrollbar-width: thin; }
.tab {
  display: flex; align-items: center; gap: var(--space-1-25); padding: 0 var(--space-2) 0 var(--space-2-5); min-width: 96px; max-width: 200px;
  font-size: var(--font-size-xs); color: var(--mcp-text-muted); border-right: 1px solid var(--mcp-border-subtle); cursor: pointer; user-select: none; background: var(--mcp-surface-hover);
}
.tab.active { background: var(--mcp-white); color: var(--mcp-primary-hover); font-weight: 600; box-shadow: inset 0 -2px 0 var(--mcp-primary); }
.tab-name { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.tab-dirty { width: 7px; height: 7px; border-radius: 50%; background: var(--mcp-warning-bright); flex-shrink: 0; }
.tab-close { border: none; background: transparent; color: var(--mcp-text-muted); cursor: pointer; padding: 0 var(--space-0-5); font-size: var(--font-size-2xs); border-radius: 3px; display: inline-flex; align-items: center; min-width: 18px; min-height: 18px; justify-content: center; }
.tab-close:hover { background: var(--mcp-border-subtle); color: var(--mcp-text-slate); }
.tab-empty { display: flex; align-items: center; padding: 0 var(--space-3); font-size: var(--font-size-xs); color: var(--mcp-text-soft); }
.tab-actions { display: flex; align-items: center; gap: 0; padding: 0 var(--space-1); border-left: 1px solid var(--mcp-border-subtle); }

.editor-toolbar {
  height: 34px; flex-shrink: 0; display: flex; align-items: center; justify-content: space-between; gap: var(--space-2);
  padding: 0 var(--space-2-5); border-bottom: 1px solid var(--mcp-border-soft); background: var(--mcp-surface-alt);
}
.breadcrumb { display: flex; align-items: center; gap: var(--space-0-5); font-size: var(--font-size-xs); color: var(--mcp-text-secondary); min-width: 0; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.breadcrumb.muted { color: var(--mcp-text-muted); }
.sep { color: var(--mcp-text-muted); }
.dirty-badge { margin-left: var(--space-2); font-size: var(--font-size-10-5); color: var(--mcp-warning-strong); background: var(--mcp-warning-bg); border: 1px solid var(--mcp-warning-border); border-radius: 8px; padding: 0 var(--space-1-5); line-height: 16px; }
.toolbar-actions { display: flex; align-items: center; gap: var(--space-0-5); flex-shrink: 0; }
.toolbar-actions :deep(.ant-btn-text) { color: var(--mcp-text-secondary); font-size: var(--font-size-xs); padding: 0 var(--space-1-5); height: 26px; }

.editor-host { flex: 1; min-height: 0; position: relative; overflow: hidden; background: var(--mcp-white); }
.editor-host :deep(.code-editor-host) { height: 100%; }
.editor-empty { height: 100%; display: flex; flex-direction: column; align-items: center; justify-content: center; padding: var(--space-6); text-align: center; }
.empty-logo { width: 54px; height: 54px; border-radius: 14px; background: var(--mcp-primary-soft); color: var(--mcp-primary); font-size: var(--font-size-26); display: flex; align-items: center; justify-content: center; margin-bottom: var(--space-2-5); }
.empty-title { font-size: var(--font-size-lg); font-weight: 700; color: var(--mcp-text-strong); }
.empty-desc { margin-top: var(--space-1-5); max-width: 430px; font-size: var(--font-size-12-5); color: var(--mcp-text-muted); line-height: 1.6; }
.empty-actions { margin-top: var(--space-3-5); display: flex; gap: var(--space-2); }
.shortcut-hints { margin-top: var(--space-4); display: flex; flex-wrap: wrap; gap: var(--space-2-5); justify-content: center; font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.shortcut-hints kbd { background: var(--mcp-surface-hover); border: 1px solid var(--mcp-border-subtle); border-radius: 4px; padding: var(--space-px) var(--space-1-25); font-family: monospace; color: var(--mcp-text-secondary); }

.status-bar {
  height: 24px; flex-shrink: 0; display: flex; align-items: center; justify-content: space-between; gap: var(--space-2);
  padding: 0 var(--space-2-5); background: var(--mcp-primary-soft); border-top: 1px solid var(--mcp-primary-bg); font-size: var(--font-size-2xs); color: var(--mcp-primary-strong);
}
.status-left, .status-right { display: flex; align-items: center; gap: var(--space-2); white-space: nowrap; overflow: hidden; }
.status-right { color: var(--mcp-text-soft); }
.divider { width: 1px; height: 11px; background: var(--mcp-primary-border-soft); display: inline-block; }
.status-dirty { color: var(--mcp-warning-strong); font-weight: 600; }

.bottom-panel { height: 226px; flex-shrink: 0; display: flex; flex-direction: column; border-top: 1px solid var(--mcp-border-subtle); background: var(--mcp-white); }
.panel-head { height: 36px; flex-shrink: 0; display: flex; align-items: center; justify-content: space-between; padding: 0 var(--space-2) 0 var(--space-2-5); border-bottom: 1px solid var(--mcp-border-soft); background: var(--mcp-surface-muted); }
.panel-tabs { display: flex; align-items: stretch; gap: var(--space-0-5); height: 100%; }
.panel-tabs button {
  border: none; background: transparent; cursor: pointer; font-size: var(--font-size-xs); color: var(--mcp-text-muted); padding: 0 var(--space-2-25);
  display: inline-flex; align-items: center; gap: var(--space-1); position: relative;
}
.panel-tabs button.active { color: var(--mcp-primary-hover); font-weight: 600; box-shadow: inset 0 -2px 0 var(--mcp-primary); }
.panel-tabs em { font-style: normal; font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }
.pulse-dot { width: 6px; height: 6px; border-radius: 50%; background: var(--mcp-primary); animation: pulse 1.4s infinite; }
@keyframes pulse { 0%,100% { opacity: 1; } 50% { opacity: .25; } }
.panel-head-actions { display: flex; align-items: center; gap: var(--space-1); }
.panel-body { flex: 1; min-height: 0; overflow-y: auto; padding: var(--space-1) var(--space-1-5) var(--space-2); }
.panel-empty { padding: var(--space-6-5) var(--space-3-5); text-align: center; font-size: var(--font-size-12-5); color: var(--mcp-text-muted); line-height: 1.6; }

.commit-row { display: flex; gap: var(--space-2-25); align-items: flex-start; padding: var(--space-1-75) var(--space-2); border-radius: 7px; }
.commit-row:hover { background: var(--mcp-surface-muted); }
.commit-dot { width: 8px; height: 8px; border-radius: 50%; background: var(--mcp-border-strong); margin-top: var(--space-1-25); flex-shrink: 0; }
.commit-row.current .commit-dot { background: var(--mcp-success-bright); box-shadow: 0 0 0 3px var(--mcp-success-bg); }
.commit-main { flex: 1; min-width: 0; }
.commit-msg { font-size: var(--font-size-12-5); color: var(--mcp-code-bg); font-weight: 500; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.commit-sub { margin-top: var(--space-0-5); display: flex; gap: var(--space-2); font-size: var(--font-size-2xs); color: var(--mcp-text-muted); flex-wrap: wrap; }
.commit-sub code { font-family: 'JetBrains Mono', Consolas, monospace; color: var(--mcp-primary); background: var(--mcp-primary-soft); border-radius: 3px; padding: 0 var(--space-1); }
.commit-actions, .run-actions { display: flex; align-items: center; gap: 0; flex-shrink: 0; }
.commit-actions :deep(.ant-btn-link), .run-actions :deep(.ant-btn-link) { font-size: var(--font-size-xs); padding: 0 var(--space-1-25); height: 24px; }

.run-row { display: flex; gap: var(--space-2); align-items: flex-start; padding: var(--space-1-75) var(--space-2); border-radius: 7px; }
.run-row:hover { background: var(--mcp-surface-muted); }
.run-main { flex: 1; min-width: 0; }
.run-title { display: flex; align-items: center; gap: var(--space-1-5); font-size: var(--font-size-12-5); color: var(--mcp-code-bg); flex-wrap: wrap; }
.run-title strong { font-weight: 600; }
.run-type { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); background: var(--mcp-surface-hover); border-radius: 4px; padding: 0 var(--space-1-25); }
.run-sub { margin-top: var(--space-0-5); display: flex; gap: var(--space-2); flex-wrap: wrap; font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }
.run-summary { margin-top: var(--space-0-5); font-size: var(--font-size-11-5); color: var(--mcp-warning-strong); word-break: break-word; }

.ide-right { width: 356px; flex-shrink: 0; border-left: 1px solid var(--mcp-border); background: var(--mcp-white); display: flex; flex-direction: column; min-height: 0; }
.ide-right.collapsed { width: 34px; }
.ai-collapsed {
  height: 100%; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: var(--space-1-5);
  cursor: pointer; color: var(--mcp-primary); font-size: var(--font-size-xs); writing-mode: vertical-rl; letter-spacing: 3px; background: var(--mcp-surface-muted);
}
.ai-collapsed:hover { background: var(--mcp-primary-soft); }

.modal-hint { font-size: var(--font-size-12-5); color: var(--mcp-text-muted); line-height: 1.6; margin-bottom: var(--space-2); }
.field-hint { margin-top: var(--space-1); font-size: var(--font-size-xs); color: var(--mcp-text-muted); line-height: 1.45; }
.field-hint code, .run-tip code { background: var(--mcp-surface-hover); border-radius: 3px; padding: 0 var(--space-0-75); font-family: monospace; color: var(--mcp-text-secondary); }
.run-form :deep(.ant-form-item) { margin-bottom: var(--space-2-5); }
.link-btn { border: none; background: transparent; color: var(--mcp-primary-hover); cursor: pointer; padding: 0 var(--space-0-5); font-size: var(--font-size-xs); text-decoration: underline; }
.section-title { margin: var(--space-2) 0 var(--space-2); padding-left: var(--space-2); border-left: 3px solid var(--mcp-primary); font-size: var(--font-size-12-5); font-weight: 700; color: var(--mcp-code-bg); }
.mono-input :deep(textarea), textarea.mono-input { font-family: 'JetBrains Mono', Consolas, monospace; font-size: var(--font-size-xs); }
.gpu-overview { padding: var(--space-2-25) var(--space-2-5); margin-bottom: var(--space-2-5); border-radius: 8px; border: 1px solid var(--mcp-primary-bg); background: var(--mcp-primary-soft); }
.gpu-overview.is-unavailable { border-color: var(--mcp-border-soft); background: var(--mcp-surface-muted); }
.gpu-overview-head { display: flex; align-items: center; justify-content: space-between; gap: var(--space-2); }
.gpu-overview-title { font-size: var(--font-size-xs); font-weight: 700; color: var(--mcp-text-strong); }
.gpu-overview-hint { margin-top: var(--space-1); font-size: var(--font-size-xs); color: var(--mcp-text-muted); line-height: 1.5; }
.gpu-stats { display: grid; grid-template-columns: repeat(auto-fit, minmax(108px, 1fr)); gap: var(--space-2); margin-top: var(--space-1-5); }
.gpu-stat { display: flex; flex-direction: column; gap: 2px; padding: var(--space-1-5) var(--space-2); border-radius: 6px; background: var(--mcp-white); border: 1px solid var(--mcp-border-soft); }
.gpu-stat label { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }
.gpu-stat strong { font-size: var(--font-size-lg); color: var(--mcp-text-strong); line-height: 1.2; }
.gpu-stat.is-highlight { border-color: var(--mcp-primary-border-soft); background: var(--mcp-white); }
.gpu-stat.is-highlight strong { color: var(--mcp-primary-hover); }
.run-tip { margin-top: var(--space-1-5); padding: var(--space-1-75) var(--space-2-25); background: var(--mcp-primary-soft); border: 1px solid var(--mcp-primary-bg); border-radius: 6px; font-size: var(--font-size-11-5); color: var(--mcp-primary-strong); line-height: 1.5; display: flex; gap: var(--space-1-25); align-items: flex-start; }

.detail-head { display: flex; align-items: center; gap: var(--space-2); font-size: var(--font-size-md); color: var(--mcp-text-strong); margin-bottom: var(--space-2); flex-wrap: wrap; }
.detail-type { font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.detail-actions { display: flex; gap: var(--space-1-5); margin-bottom: var(--space-3); flex-wrap: wrap; }
.detail-grid { display: grid; grid-template-columns: 1fr 1fr; gap: var(--space-2) var(--space-3-5); padding: var(--space-2-5); background: var(--mcp-surface-muted); border: 1px solid var(--mcp-border-soft); border-radius: 8px; margin-bottom: var(--space-3); }
.detail-item { display: flex; flex-direction: column; gap: var(--space-0-5); min-width: 0; }
.detail-item label { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }
.detail-item span, .detail-item code { font-size: var(--font-size-xs); color: var(--mcp-code-bg); }
.detail-item code.wrap { word-break: break-all; }
.detail-section { margin-top: var(--space-2-5); }
.detail-section-title { font-size: var(--font-size-xs); font-weight: 600; color: var(--mcp-text-secondary); margin-bottom: var(--space-1); }
.json-pre { margin: 0; padding: var(--space-2-25) var(--space-2-5); background: var(--mcp-text-strong); color: var(--mcp-border-subtle); border-radius: 7px; font-size: var(--font-size-11-5); line-height: 1.55; overflow-x: auto; max-height: 220px; font-family: 'JetBrains Mono', Consolas, monospace; }


.quick-list { margin-top: var(--space-2); max-height: 380px; overflow-y: auto; display: flex; flex-direction: column; gap: var(--space-0-5); }
.quick-empty { padding: var(--space-5); text-align: center; font-size: var(--font-size-12-5); color: var(--mcp-text-muted); }
.quick-item {
  display: flex; align-items: center; justify-content: space-between; gap: var(--space-2); padding: var(--space-1-75) var(--space-2-25); border-radius: 6px;
  border: none; background: transparent; cursor: pointer; text-align: left; font-size: var(--font-size-12-5); color: var(--mcp-code-bg);
}
.quick-item:hover { background: var(--mcp-primary-soft); color: var(--mcp-primary-hover); }
.quick-path { font-family: 'JetBrains Mono', Consolas, monospace; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.quick-lang { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); flex-shrink: 0; }

@media (max-width: 1180px) {
  .ide-left { width: 208px; }
  .ide-right { width: 310px; }
  .ws-label { display: none; }
}
@media (max-width: 1024px) {
  .ide-left { width: 196px; }
  .ide-right { width: 292px; }
  .repo-title strong { max-width: 170px; }
  .toolbar-actions :deep(.ant-btn-text) { padding: 0 var(--space-1); }
}
@media (max-width: 960px) {
  .ide-right:not(.collapsed) { position: absolute; right: 0; top: 0; bottom: 0; z-index: 24; box-shadow: -4px 0 16px var(--mcp-line-alpha-14); }
  .top-center { display: none; }
}
@media (max-width: 768px) {
  .ide-page { min-height: 420px; }
  .ide-top { padding: 0 var(--space-2); gap: var(--space-1); }
  .mobile-tree-btn { display: inline-flex; }
  .back-btn { padding: 0 var(--space-1); }
  .back-btn .btn-label, .top-actions .btn-label { display: none; }
  .repo-title strong { max-width: 92px; }
  .repo-title .mini-tag { display: none; }
  .top-actions { gap: var(--space-1); }
  .top-actions :deep(.ant-btn) { width: 30px; height: 30px; padding: 0; display: inline-flex; align-items: center; justify-content: center; }
  .ide-left {
    position: absolute; left: 0; top: 0; bottom: 0; z-index: 26; width: min(270px, 84vw);
    transform: translateX(-102%); transition: transform 0.18s ease; box-shadow: 4px 0 18px var(--mcp-line-alpha-16);
  }
  .ide-left.mobile-open { transform: translateX(0); }
  .ide-left-scrim { display: block; position: absolute; inset: 0; z-index: 25; background: var(--mcp-scrim); }
  .tree-close-btn { display: inline-flex; }
  .ide-right:not(.collapsed) { width: min(340px, 92vw); }
  .ide-right.collapsed { width: 32px; }
  .ide-right.collapsed .ai-collapsed { writing-mode: horizontal-tb; letter-spacing: 0; padding: 0 var(--space-1-5); }
  .editor-toolbar { padding: 0 var(--space-1-5); }
  .toolbar-actions :deep(.ant-btn) span:not(.ant-btn-icon) { display: none; }
  .toolbar-actions :deep(.ant-btn) { min-width: 28px; padding: 0 var(--space-1-25); }
  .status-right { display: none; }
  .bottom-panel { height: 200px; }
  .detail-grid { grid-template-columns: 1fr; }
  .empty-actions { flex-wrap: wrap; justify-content: center; }
}
</style>