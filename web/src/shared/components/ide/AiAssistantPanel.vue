<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import message from '@/shared/utils/message'
import {
  ApiOutlined, BulbOutlined, ClearOutlined, CloseOutlined, CodeOutlined, CopyOutlined,
  DeleteOutlined, EditOutlined, EnterOutlined, FileTextOutlined, GlobalOutlined, PlusOutlined, RobotOutlined, SearchOutlined, SendOutlined,
  SettingOutlined, ThunderboltOutlined, ToolOutlined,
} from '@ant-design/icons-vue'
import { apiDel, apiGet, apiPost, apiPut } from '@/shared/api/endpoints'
import type { AiAssistConfig, AiAssistReq, AiAssistResp, AiConversation, AiConversationMessage, AiCustomProvider, AiReference, AiSkillOption, ChatMessage, RepoFile } from '@/shared/types'
import { detectLanguage } from '@/shared/utils/codeFormat'
import { splitCodeSegments, type AnswerSegment } from '@/shared/utils/markdownCode'
import { getErrorMessage } from '@/shared/utils/error'
import { copyToClipboard } from '@/shared/utils/clipboard'
import { asArray } from '@/shared/utils/array'
import { useConfirm } from '@/shared/composables/useCrud'

const props = withDefaults(defineProps<{
  repoId?: string
  activePath?: string
  code?: string
  selection?: string
  selectionStartLine?: number
  selectionEndLine?: number
  cursorLine?: number
  files?: RepoFile[]
  openTabs?: Array<{ path: string; content: string }>
  disabled?: boolean
}>(), {
  repoId: '',
  activePath: '',
  code: '',
  selection: '',
  selectionStartLine: 0,
  selectionEndLine: 0,
  cursorLine: 1,
  files: () => [],
  openTabs: () => [],
  disabled: false,
})

const confirm = useConfirm()
const emit = defineEmits<{
  (e: 'apply', payload: { text: string; mode: 'replace' | 'insert' }): void
}>()

type AiAction = 'explain' | 'review' | 'fix' | 'generate' | 'chat'

interface ChatUiMessage {
  id: string
  role: 'user' | 'assistant'
  content: string
  action?: AiAction
  meta?: AiAssistResp
  pending?: boolean
  error?: string
}

interface SnippetAttachment {
  path: string
  code: string
  startLine?: number
  endLine?: number
}

const STARTER_PROMPTS = [
  '用 PyTorch 写一个带验证集的训练循环，包含 checkpoint 保存与早停',
  '把这段代码重构成更清晰的函数，并补充类型注解',
  '检查当前代码的边界条件与潜在异常处理问题',
  '解释当前文件中数据加载与模型前向的流程',
]

const config = ref<AiAssistConfig | null>(null)
const configLoading = ref(false)
const configError = ref('')
const model = ref('qwen-7b')
const webSearch = ref(false)
const includeCode = ref(true)
const temperature = ref(0.2)
const maxTokens = ref(2048)
const showSettings = ref(false)
const providerModalOpen = ref(false)
const providerSaving = ref(false)
const providerError = ref('')
const editingProvider = ref<AiCustomProvider | null>(null)
const providerForm = reactive({
  name: '',
  baseUrl: '',
  model: '',
  apiKey: '',
  enabled: true,
})
const prompt = ref('')
const sending = ref(false)
const messages = ref<ChatUiMessage[]>([])
const conversationId = ref('')
const conversations = ref<AiConversation[]>([])
const conversationLoading = ref(false)
const conversationError = ref('')
const messageLoading = ref(false)
const historyOpen = ref(false)
const renameModalOpen = ref(false)
const renamingConversation = ref<AiConversation | null>(null)
const renameTitle = ref('')
const renameSaving = ref(false)
let conversationLoadSeq = 0
let messageLoadSeq = 0
const scrollHost = ref<HTMLDivElement | null>(null)
let seq = 0
const attachedSnippet = ref<SnippetAttachment | null>(null)
const dismissedSnippetKey = ref('')
const referencedFiles = ref<AiReference[]>([])
const snippetModalOpen = ref(false)
const snippetStart = ref(1)
const snippetEnd = ref(1)
const fileModalOpen = ref(false)
const filePickerSelection = ref<string[]>([])
const fileLoading = ref(false)
const fileError = ref('')

const platformModels = computed(() => (config.value?.models ?? []).filter((m) => m.source !== 'custom'))
const customModels = computed(() => (config.value?.models ?? []).filter((m) => m.source === 'custom'))
const selectedModelInfo = computed(() => asArray(config.value?.models).find((m) => m.id === model.value))

function modelDisplayLabel(m: { id: string; label?: string }): string {
  return m.label || m.id
}

const providers = computed(() => config.value?.providers ?? [])

const webSearchAvailable = computed(() => config.value?.webSearchEnabled !== false)
const builtinSkills = computed<AiSkillOption[]>(() => asArray(config.value?.skills))
const maxReferenceFiles = computed(() => config.value?.maxReferenceFiles || 8)
const maxReferenceBytes = computed(() => config.value?.maxReferenceBytes || 48 * 1024)

const activeLanguage = computed(() => detectLanguage(props.activePath || ''))

const hasCode = computed(() => Boolean((props.code ?? '').trim()))
const hasInputCode = computed(() => Boolean(attachedSnippet.value?.code.trim() || hasCode.value || referencedFiles.value.length))

async function loadConfig() {
  configLoading.value = true
  configError.value = ''
  try {
    const cfg = await apiGet.aiAssistConfig()
    if (!cfg || typeof cfg !== 'object') throw new Error('AI 配置格式异常')
    config.value = { ...cfg, models: asArray(cfg.models), providers: asArray(cfg.providers), skills: asArray(cfg.skills) }
    const ids = config.value.models.map((m) => m.id)
    if (!ids.includes(model.value)) {
      model.value = ids.includes(cfg.defaultModel) ? cfg.defaultModel : (ids[0] || 'qwen-7b')
    }
    if (!webSearchAvailable.value) webSearch.value = false
  } catch (e) {
    configError.value = getErrorMessage(e, '加载 AI 配置失败')
  } finally {
    configLoading.value = false
  }
}

function resetProviderForm() {
  providerForm.name = ''
  providerForm.baseUrl = ''
  providerForm.model = ''
  providerForm.apiKey = ''
  providerForm.enabled = true
  providerError.value = ''
}

function openProviderModal(provider?: AiCustomProvider) {
  editingProvider.value = provider || null
  resetProviderForm()
  if (provider) {
    providerForm.name = provider.name
    providerForm.baseUrl = provider.baseUrl
    providerForm.model = provider.model
    providerForm.enabled = provider.enabled
  }
  providerModalOpen.value = true
}

async function saveProvider() {
  if (providerSaving.value) return
  providerError.value = ''
  const name = providerForm.name.trim()
  const baseUrl = providerForm.baseUrl.trim().replace(/\/+$/, '')
  const modelName = providerForm.model.trim()
  const apiKey = providerForm.apiKey.trim()
  const encoder = new TextEncoder()
  if (!name || Array.from(name).length > 64) { providerError.value = '请填写显示名称（不超过 64 个字符）'; return }
  if (!baseUrl || baseUrl.length > 512 || !/^https?:\/\/[^/\s]+/i.test(baseUrl)) { providerError.value = 'Base URL 需以 http:// 或 https:// 开头且不超过 512 个字符'; return }
  if (!modelName || Array.from(modelName).length > 128 || /[\r\n\t]/.test(modelName)) { providerError.value = '请填写模型名（不超过 128 个字符，且不含换行/制表符）'; return }
  if (!editingProvider.value && !apiKey) { providerError.value = '请填写 API Key'; return }
  if (encoder.encode(apiKey).length > 4096) { providerError.value = 'API Key 过长（不能超过 4096 字节）'; return }
  providerSaving.value = true
  try {
    const payload = { name, baseUrl, model: modelName, ...(apiKey ? { apiKey } : {}), enabled: providerForm.enabled }
    const saved = editingProvider.value
      ? await apiPut.updateAiProvider(editingProvider.value.id, payload)
      : await apiPost.createAiProvider(payload)
    await loadConfig()
    const savedModelId = `custom:${saved.id}`
    // 停用的自定义模型不会出现在可选目录中，不能强制把选中态切到已停用模型
    if (saved.enabled && (config.value?.models ?? []).some((m) => m.id === savedModelId)) {
      model.value = savedModelId
    }
    providerModalOpen.value = false
    message.success(editingProvider.value ? '自定义模型已更新' : '自定义模型已接入')
  } catch (e) {
    providerError.value = getErrorMessage(e, '保存自定义模型失败')
  } finally {
    providerSaving.value = false
  }
}

function deleteProvider(provider: AiCustomProvider) {
  void confirm('删除自定义模型', `确认删除「${provider.name}」？删除后使用该模型的对话将不可用。`, async () => {
    try {
      await apiDel.deleteAiProvider(provider.id)
      if (model.value === `custom:${provider.id}`) model.value = ''
      await loadConfig()
      providerModalOpen.value = false
    } catch (e) {
      message.error(getErrorMessage(e, '删除自定义模型失败'))
      return false
    }
  })
}

async function loadConversations() {
  const seq = ++conversationLoadSeq
  conversationLoading.value = true
  conversationError.value = ''
  try {
    const resp = await apiGet.aiConversations(props.repoId || '')
    if (seq !== conversationLoadSeq) return
    conversations.value = asArray(resp?.items)
  } catch (e) {
    if (seq !== conversationLoadSeq) return
    conversationError.value = getErrorMessage(e, '加载历史对话失败')
  } finally {
    if (seq === conversationLoadSeq) conversationLoading.value = false
  }
}

function storedMessageToUi(m: AiConversationMessage): ChatUiMessage {
  const role: 'user' | 'assistant' = m.role === 'assistant' ? 'assistant' : 'user'
  const rawMeta = m.meta && typeof m.meta === 'object' ? m.meta as AiAssistResp & { action?: string } : undefined
  const action = rawMeta?.action && ['explain', 'review', 'fix', 'generate', 'chat'].includes(rawMeta.action)
    ? rawMeta.action as AiAction
    : undefined
  return {
    id: `stored-${m.id}-${role}`,
    role,
    content: m.content || '',
    action: role === 'assistant' ? action : undefined,
    meta: role === 'assistant' ? rawMeta : undefined,
  }
}

function startNewConversation() {
  if (sending.value || messageLoading.value) return
  messageLoadSeq += 1
  conversationId.value = ''
  messages.value = []
  historyOpen.value = false
}

async function openConversation(conv: AiConversation) {
  if (sending.value || messageLoading.value) return
  const seq = ++messageLoadSeq
  messageLoading.value = true
  historyOpen.value = false
  try {
    const resp = await apiGet.aiConversationMessages(conv.id)
    if (seq !== messageLoadSeq) return
    conversationId.value = resp.conversation?.id || conv.id
    messages.value = asArray(resp.items).map(storedMessageToUi)
    await scrollToBottom()
  } catch (e) {
    if (seq === messageLoadSeq) message.error(getErrorMessage(e, '加载对话消息失败'))
  } finally {
    if (seq === messageLoadSeq) messageLoading.value = false
  }
}

function formatConversationTime(iso?: string): string {
  if (!iso) return ''
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return ''
  const now = new Date()
  const sameDay = date.getFullYear() === now.getFullYear() && date.getMonth() === now.getMonth() && date.getDate() === now.getDate()
  return sameDay
    ? date.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })
    : date.toLocaleDateString('zh-CN', { month: '2-digit', day: '2-digit' })
}

const activeConversation = computed<AiConversation | undefined>(() => conversations.value.find((c) => c.id === conversationId.value))

function openRenameConversation(conv: AiConversation) {
  if (sending.value || messageLoading.value) return
  renamingConversation.value = conv
  renameTitle.value = conv.title || ''
  renameModalOpen.value = true
}

async function submitRenameConversation() {
  const conv = renamingConversation.value
  if (!conv || renameSaving.value) return
  const title = renameTitle.value.trim().replace(/\s+/g, ' ')
  if (!title || Array.from(title).length > 100) {
    message.warning('标题不能为空且不超过 100 个字符')
    return
  }
  renameSaving.value = true
  try {
    const updated = await apiPut.renameAiConversation(conv.id, title)
    conversations.value = conversations.value.map((c) => c.id === conv.id ? { ...c, title: updated?.title || title, updatedAt: updated?.updatedAt || c.updatedAt } : c)
    renameModalOpen.value = false
    renamingConversation.value = null
    message.success('对话已重命名')
  } catch (e) {
    message.error(getErrorMessage(e, '重命名对话失败'))
  } finally {
    renameSaving.value = false
  }
}

async function deleteConversation(conv: AiConversation) {
  if (sending.value || messageLoading.value) return
  try {
    await apiDel.deleteAiConversation(conv.id)
    if (conversationId.value === conv.id) {
      conversationId.value = ''
      messages.value = []
    }
    await loadConversations()
    message.success('对话已删除')
  } catch (e) {
    message.error(getErrorMessage(e, '删除对话失败'))
  }
}

onMounted(() => {
  void loadConfig()
  void loadConversations()
})

function nextId(): string {
  seq += 1
  return `m-${Date.now()}-${seq}`
}

async function scrollToBottom() {
  await nextTick()
  if (scrollHost.value) scrollHost.value.scrollTop = scrollHost.value.scrollHeight
}

function selectionKey(): string {
  const sel = props.selection ?? ''
  return `${props.activePath}|${props.selectionStartLine || 0}|${props.selectionEndLine || 0}|${sel.length}|${sel.slice(0, 64)}`
}

function syncSelectionSnippet() {
  const sel = props.selection ?? ''
  if (!sel.trim()) return
  const key = selectionKey()
  if (key === dismissedSnippetKey.value) return
  if (attachedSnippet.value && attachedSnippet.value.code === sel && attachedSnippet.value.path === (props.activePath || '当前文件')) return
  attachedSnippet.value = {
    path: props.activePath || '当前文件',
    code: sel,
    startLine: props.selectionStartLine || undefined,
    endLine: props.selectionEndLine || undefined,
  }
}

let lastActivePath = props.activePath
watch(
  () => [props.selection, props.activePath, props.selectionStartLine, props.selectionEndLine] as const,
  () => {
    if (props.activePath !== lastActivePath) {
      lastActivePath = props.activePath
      attachedSnippet.value = null
      dismissedSnippetKey.value = ''
      return
    }
    syncSelectionSnippet()
  },
  { immediate: true },
)

watch(() => props.repoId, (next, prev) => {
  if (next !== prev) {
    attachedSnippet.value = null
    dismissedSnippetKey.value = ''
    referencedFiles.value = []
    messageLoadSeq += 1
    messageLoading.value = false
    conversationId.value = ''
    messages.value = []
    conversations.value = []
    historyOpen.value = false
    if (!sending.value) void loadConversations()
  }
})

const snippetFileLines = computed(() => (props.code ?? '').replace(/\r\n/g, '\n').split('\n'))
const snippetPreview = computed(() => {
  const total = snippetFileLines.value.length
  const start = Math.max(1, Math.min(snippetStart.value || 1, total))
  const end = Math.max(start, Math.min(snippetEnd.value || start, total))
  return snippetFileLines.value.slice(start - 1, end).join('\n')
})

function openSnippetModal() {
  if (!hasCode.value) {
    message.warning('请先打开一个代码文件')
    return
  }
  const total = snippetFileLines.value.length
  const start = props.selectionStartLine || props.cursorLine || 1
  const end = props.selectionEndLine || start
  snippetStart.value = Math.max(1, Math.min(start, total))
  snippetEnd.value = Math.max(snippetStart.value, Math.min(end, total))
  snippetModalOpen.value = true
}

function applySnippetSelection() {
  const total = snippetFileLines.value.length
  const start = Math.max(1, Math.min(snippetStart.value || 1, total))
  const end = Math.max(start, Math.min(snippetEnd.value || start, total))
  const code = snippetFileLines.value.slice(start - 1, end).join('\n')
  if (!code.trim()) {
    message.warning('所选行内容为空，请调整行范围')
    return
  }
  attachedSnippet.value = { path: props.activePath || '当前文件', code, startLine: start, endLine: end }
  dismissedSnippetKey.value = ''
  snippetModalOpen.value = false
  message.success(`已引用 ${start}-${end} 行代码片段`)
}

function removeSnippet() {
  dismissedSnippetKey.value = selectionKey()
  attachedSnippet.value = null
}

const referenceFileOptions = computed(() => {
  const list = (props.files ?? []).filter((f) => !f.isDir).map((f) => ({ path: f.path }))
  if (props.activePath && !list.some((f) => f.path === props.activePath)) list.unshift({ path: props.activePath })
  return list.sort((a, b) => a.path.localeCompare(b.path))
})

function openFileModal() {
  if (!props.repoId) {
    message.warning('请先进入一个代码仓库')
    return
  }
  fileError.value = ''
  filePickerSelection.value = []
  fileModalOpen.value = true
}

async function confirmReferencedFiles() {
  if (fileLoading.value) return
  const selected = [...new Set(filePickerSelection.value.map((p) => String(p).trim()).filter(Boolean))]
  if (selected.length === 0) {
    fileModalOpen.value = false
    return
  }
  const existing = new Set(referencedFiles.value.map((f) => f.path))
  const fresh = selected.filter((p) => !existing.has(p))
  const slots = Math.max(0, maxReferenceFiles.value - referencedFiles.value.length)
  if (slots <= 0) {
    message.warning(`最多引用 ${maxReferenceFiles.value} 个文件`)
    return
  }
  if (fresh.length > slots) {
    message.warning(`最多引用 ${maxReferenceFiles.value} 个文件，已忽略多余选择`)
    fresh.splice(slots)
  }
  fileLoading.value = true
  fileError.value = ''
  try {
    for (const path of fresh) {
      let content: string | undefined
      const open = (props.openTabs ?? []).find((t) => t.path === path)
      if (open) content = open.content
      if (content === undefined && path === props.activePath) content = props.code ?? ''
      if (content === undefined) {
        const file = await apiGet.repoFile(props.repoId, path)
        if (file.isDir) {
          message.warning(`${path} 是目录，已跳过`)
          continue
        }
        content = file.content ?? ''
      }
      referencedFiles.value.push({ path, content, language: detectLanguage(path) })
    }
    fileModalOpen.value = false
    if (fresh.length) message.success(`已引用 ${fresh.length} 个文件`)
  } catch (e) {
    fileError.value = getErrorMessage(e, '读取引用文件失败')
  } finally {
    fileLoading.value = false
  }
}

function removeReferencedFile(path: string) {
  referencedFiles.value = referencedFiles.value.filter((f) => f.path !== path)
}

function activePathLabel(): string {
  return props.activePath || '当前文件'
}

function codeWillCarryActive(action: AiAction): boolean {
  if (attachedSnippet.value) return attachedSnippet.value.path === activePathLabel()
  if (!(props.code ?? '').trim()) return false
  if (action === 'generate' || action === 'chat') return includeCode.value
  return true
}

function codeSliceLimit(): number {
  const maxCodeBytes = config.value?.maxCodeBytes || 65536
  const contextWindow = selectedModelInfo.value?.contextWindow || 8192
  const reserveOutput = Math.max(128, Math.min(maxTokens.value || 2048, contextWindow - 512))
  const promptBudget = Math.max(1024, contextWindow - reserveOutput - 384)
  // 保守按 2 字符/token 估算，预留系统提示与上下文空间。
  return Math.max(4000, Math.min(maxCodeBytes, promptBudget * 2))
}

function sliceAroundCursor(text: string, cursorLine: number, maxChars: number): string {
  if (text.length <= maxChars) return text
  const lines = text.split('\n')
  const lineIdx = Math.max(0, Math.min((cursorLine || 1) - 1, lines.length - 1))
  let offset = 0
  for (let i = 0; i < lineIdx; i += 1) offset += lines[i].length + 1
  offset += Math.floor((lines[lineIdx]?.length ?? 0) / 2)
  const half = Math.floor(maxChars / 2)
  let start = Math.max(0, offset - half)
  let end = Math.min(text.length, start + maxChars)
  start = Math.max(0, end - maxChars)
  const prefix = start > 0 ? '…（已截断）\n' : ''
  const suffix = end < text.length ? '\n…（已截断）' : ''
  return prefix + text.slice(start, end) + suffix
}

function currentCodeFor(action: AiAction, excludeReferencePath = ''): { code: string; context: string } {
  const snippet = attachedSnippet.value
  const fullCode = props.code ?? ''
  const snippetCode = snippet?.code || ''
  const pathLabel = props.activePath || '未命名'
  let code = ''
  if (action === 'generate' || action === 'chat') {
    code = snippetCode || (includeCode.value ? fullCode : '')
  } else {
    code = snippetCode || fullCode
  }
  const limit = codeSliceLimit()
  code = snippet ? code.slice(0, limit) : sliceAroundCursor(code, props.cursorLine || 1, limit)
  const referencedPaths = referencedFiles.value
    .filter((f) => f.path !== excludeReferencePath)
    .map((f) => f.path)
  const contextParts: string[] = []
  if (snippet) {
    const range = snippet.startLine
      ? `:${snippet.startLine}${snippet.endLine && snippet.endLine !== snippet.startLine ? `-${snippet.endLine}` : ''}`
      : ''
    contextParts.push(`用户引用了 ${snippet.path}${range} 的代码片段`)
  } else {
    contextParts.push(`当前文件：${pathLabel}`)
  }
  if (referencedPaths.length) {
    contextParts.push(`引用文件：${referencedPaths.join('、')}`)
  }
  return { code, context: contextParts.join('；') }
}

function buildHistory(): ChatMessage[] {
  const out: ChatMessage[] = []
  let total = 0
  for (let i = messages.value.length - 1; i >= 0; i--) {
    const m = messages.value[i]
    if (m.pending || m.error) continue
    const content = m.content.slice(0, 4000)
    if (total + content.length > 28000) break
    total += content.length
    out.unshift({ role: m.role, content })
    if (out.length >= 8) break
  }
  return out
}

function describeUserMessage(action: AiAction, promptText: string): string {
  const source = attachedSnippet.value ? '选中片段' : hasCode.value ? '当前文件' : '引用文件'
  switch (action) {
    case 'explain': return `解释${source}的代码${promptText ? `：${promptText}` : ''}`
    case 'review': return `审查${source}的代码${promptText ? `：${promptText}` : ''}`
    case 'fix': return `修复${source}中的错误${promptText ? `：${promptText}` : ''}`
    case 'generate': return `生成代码：${promptText}`
    default: return promptText
  }
}

function attachmentSummary(refs: AiReference[]): string {
  const parts: string[] = []
  if (attachedSnippet.value) {
    const s = attachedSnippet.value
    const range = s.startLine ? `:${s.startLine}${s.endLine && s.endLine !== s.startLine ? `-${s.endLine}` : ''}` : ''
    parts.push(`代码片段 ${s.path}${range}`)
  }
  if (refs.length) parts.push(`引用文件 ${refs.map((r) => r.path).join('、')}`)
  return parts.length ? `\n上下文附件：${parts.join('；')}` : ''
}

const utf8 = new TextEncoder()
function byteLen(text: string): number {
  return utf8.encode(text).length
}
function truncateBytes(text: string, maxBytes: number): string {
  const bytes = utf8.encode(text)
  if (bytes.length <= maxBytes) return text
  return new TextDecoder().decode(bytes.slice(0, maxBytes))
}

function collectReferences(excludePath = ''): { refs: AiReference[]; truncated: boolean; skippedActive: boolean } {
  const refs: AiReference[] = []
  let remaining = maxReferenceBytes.value
  let truncated = false
  let skippedActive = false
  const candidates = referencedFiles.value.filter((item) => {
    if (excludePath && item.path === excludePath) {
      skippedActive = true
      return false
    }
    return true
  }).slice(0, maxReferenceFiles.value)
  for (const item of candidates) {
    if (remaining <= 0) {
      truncated = true
      break
    }
    let content = item.content ?? ''
    if (byteLen(content) > remaining) {
      truncated = true
      const suffix = '\n…（已截断）'
      const budget = remaining - byteLen(suffix)
      content = budget > 0 ? truncateBytes(content, budget) + suffix : truncateBytes(content, remaining)
    }
    remaining -= byteLen(content)
    refs.push({ path: item.path, content, language: item.language || detectLanguage(item.path) })
  }
  return { refs, truncated, skippedActive }
}

function runSkill(skill: AiSkillOption) {
  const action = skill.action as AiAction
  if (!['explain', 'review', 'fix', 'generate', 'chat'].includes(action)) {
    message.warning('该内置技能暂不支持')
    return
  }
  void runAction(action)
}

async function runAction(action: AiAction) {
  if (sending.value || messageLoading.value || props.disabled) return
  if (!model.value.trim()) {
    message.warning('请先选择模型')
    return
  }
  const promptText = prompt.value.trim()
  const maxContextBytes = config.value?.maxContextBytes || 8192
  if (byteLen(promptText) > maxContextBytes) {
    message.warning(`输入内容超过 ${Math.floor(maxContextBytes / 1024)}KB 上限，请精简后重试`)
    return
  }
  const skill = builtinSkills.value.find((s) => s.action === action)
  if (action === 'chat' && !promptText) {
    message.warning('请输入你的问题或修改要求')
    return
  }
  if (skill?.needsPrompt && !promptText) {
    message.warning('请先输入需求描述')
    return
  }
  if ((action === 'explain' || action === 'review' || action === 'fix') && !hasInputCode.value) {
    message.warning('请先打开代码文件、选取代码片段或引用代码文件')
    return
  }
  const activeConvAtSend = conversationId.value
  const repoAtSend = props.repoId
  const history = action === 'chat' && !activeConvAtSend ? buildHistory() : undefined
  const excludeReferencePath = codeWillCarryActive(action) ? activePathLabel() : ''
  const raw = currentCodeFor(action, excludeReferencePath)
  const maxCodeBytes = config.value?.maxCodeBytes || 65536
  const code = truncateBytes(raw.code, maxCodeBytes)
  const { refs, truncated, skippedActive } = collectReferences(excludeReferencePath)
  if (skippedActive) message.info('当前文件已作为代码上下文携带，已自动忽略重复引用')
  if (truncated) message.info('引用文件内容超出长度上限，已自动截断')
  const context = truncateBytes(raw.context, maxContextBytes)
  const userVisible = describeUserMessage(action, promptText) + attachmentSummary(refs)

  messages.value.push({ id: nextId(), role: 'user', content: userVisible })
  const assistant: ChatUiMessage = { id: nextId(), role: 'assistant', content: '', action, pending: true }
  messages.value.push(assistant)
  sending.value = true
  await scrollToBottom()

  const contextParts = [context]
  if (activeLanguage.value) contextParts.push(`Language: ${activeLanguage.value}`)
  if (action !== 'generate' && action !== 'chat' && promptText) {
    contextParts.push(`用户补充/报错信息：${promptText}`)
  }
  const req: AiAssistReq = {
    action,
    language: activeLanguage.value,
    code,
    prompt: promptText,
    context: truncateBytes(contextParts.filter(Boolean).join('\n'), maxContextBytes),
    fileName: props.activePath ? truncateBytes(props.activePath, 256) : undefined,
    model: model.value.trim().slice(0, 64) || undefined,
    temperature: temperature.value,
    maxTokens: maxTokens.value || undefined,
    webSearch: webSearchAvailable.value && webSearch.value,
    history,
    references: refs.length ? refs : undefined,
    conversationId: activeConvAtSend || undefined,
    repoId: repoAtSend || undefined,
    userMessage: userVisible,
  }
  try {
    const resp = await apiPost.aiAssist(req)
    const idx = messages.value.findIndex((m) => m.id === assistant.id)
    if (idx >= 0) {
      messages.value[idx] = {
        ...messages.value[idx],
        content: resp.suggestion || '（模型未返回内容）',
        meta: resp,
        pending: false,
      }
    }
    if (props.repoId === repoAtSend) {
      if (conversationId.value === activeConvAtSend) {
        conversationId.value = resp.conversationId || activeConvAtSend
      }
      void loadConversations()
    }
    prompt.value = ''
  } catch (e) {
    const idx = messages.value.findIndex((m) => m.id === assistant.id)
    if (idx >= 0) {
      messages.value[idx] = {
        ...messages.value[idx],
        pending: false,
        error: getErrorMessage(e, 'AI 请求失败，请稍后重试'),
      }
    }
  } finally {
    sending.value = false
    await scrollToBottom()
  }
}

function onInputKeydown(e: KeyboardEvent) {
  if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
    e.preventDefault()
    runAction('chat')
  }
}

async function copyText(text: string) {
  const ok = await copyToClipboard(text)
  if (ok) message.success('已复制到剪贴板')
  else message.warning('复制失败，请手动选择文本复制')
}

function applyCode(text: string, mode: 'replace' | 'insert') {
  if (!hasCode.value && mode === 'replace') {
    emit('apply', { text, mode: 'replace' })
    return
  }
  emit('apply', { text, mode })
  message.success(mode === 'replace' ? '已替换当前编辑器内容' : '已插入到光标位置')
}

async function clearChat() {
  if (sending.value || messageLoading.value) return
  const cid = conversationId.value
  if (!cid) {
    messages.value = []
    return
  }
  try {
    await apiDel.deleteAiConversation(cid)
    if (conversationId.value === cid) {
      conversationId.value = ''
      messages.value = []
    }
    await loadConversations()
    message.success('对话已删除')
  } catch (e) {
    message.error(getErrorMessage(e, '删除对话失败'))
  }
}

function dismissMessage(id: string) {
  messages.value = messages.value.filter((m) => m.id !== id)
}

function segmentsFor(msg: ChatUiMessage): AnswerSegment[] {
  if (!msg.content) return []
  if (msg.action === 'fix' || msg.action === 'generate') {
    return [{ type: 'code', lang: activeLanguage.value, content: msg.content }]
  }
  return splitCodeSegments(msg.content)
}

function applyStarter(text: string) {
  prompt.value = text
}

function explainLine(msg: ChatUiMessage): string {
  const m = msg.meta
  if (!m) return ''
  const parts: string[] = []
  if (m.model) parts.push(m.model)
  if (m.provider) parts.push(m.provider)
  if (m.latencyMs) parts.push(`${Math.round(m.latencyMs)}ms`)
  if (m.promptTokens || m.completionTokens) parts.push(`tokens ${m.promptTokens ?? 0}+${m.completionTokens ?? 0}`)
  return parts.join(' · ')
}
</script>

<template>
  <div class="ai-panel">
    <div class="ai-head">
      <div class="ai-title">
        <RobotOutlined />
        <span>AI 编程助手</span>
        <a-tag v-if="config?.webSearchEnabled" color="blue" class="mini-tag"><GlobalOutlined /> 联网可用</a-tag>
      </div>
      <div class="ai-head-actions">
        <a-popover trigger="click" placement="bottomRight" title="已接入的大模型提供方">
          <template #content>
            <div class="provider-pop">
              <div class="provider-hint">
                模型提供方由平台推理网关统一接入（configs/config.yml → gateway.providers / models，密钥经环境变量注入）。
              </div>
              <div v-if="providers.length === 0" class="provider-empty">未读取到提供方目录</div>
              <div v-for="p in providers" :key="p.name" class="provider-row">
                <div class="provider-name">
                  <strong>{{ p.name }}</strong>
                  <a-tag :color="p.configured && !p.disabled ? 'green' : 'default'" class="mini-tag">{{ p.configured && !p.disabled ? '已配置' : '未配置' }}</a-tag>
                  <a-tag v-if="p.hasKey" color="blue" class="mini-tag">API Key ✓</a-tag>
                  <a-tag v-if="p.disabled" color="red" class="mini-tag">停用</a-tag>
                </div>
                <div class="provider-sub">{{ p.type }}<span v-if="p.baseUrl"> · {{ p.baseUrl }}</span></div>
              </div>
            </div>
          </template>
          <a-button type="text" size="small" title="模型与 API 接入信息" aria-label="模型与 API 接入信息"><ApiOutlined aria-hidden="true" /></a-button>
        </a-popover>
        <a-popconfirm :title="conversationId ? '删除当前对话及全部消息？' : '清空当前对话？'" :ok-text="conversationId ? '删除' : '清空'" cancel-text="取消" @confirm="clearChat">
          <a-button type="text" size="small" :title="conversationId ? '删除当前对话' : '清空对话'" :aria-label="conversationId ? '删除当前对话' : '清空对话'" :disabled="(messages.length === 0 && !conversationId) || sending || messageLoading"><ClearOutlined aria-hidden="true" /></a-button>
        </a-popconfirm>
        <a-button type="text" size="small" title="参数设置" aria-label="参数设置" :aria-expanded="showSettings" @click="showSettings = !showSettings"><SettingOutlined aria-hidden="true" /></a-button>
      </div>
    </div>

    <div class="ai-conv-bar">
      <a-button type="text" size="small" :disabled="sending || messageLoading" title="新对话" aria-label="新对话" @click="startNewConversation">
        <PlusOutlined aria-hidden="true" /> 新对话
      </a-button>
      <a-button type="text" size="small" :loading="conversationLoading && conversations.length === 0" :aria-expanded="historyOpen" title="历史对话" aria-label="历史对话" @click="historyOpen = !historyOpen">
        <FileTextOutlined aria-hidden="true" /> 历史对话 ({{ conversations.length }})
      </a-button>
      <span v-if="conversationId" class="conv-current" :title="activeConversation?.title || '当前对话'">{{ activeConversation?.title || '当前对话' }}</span>
    </div>
    <div v-if="historyOpen" class="ai-conv-list">
      <div v-if="conversationError" class="conv-empty">{{ conversationError }} <button type="button" class="link-btn" @click="loadConversations">重试</button></div>
      <div v-else-if="conversations.length === 0" class="conv-empty">{{ conversationLoading ? '加载中…' : '暂无历史对话，发送消息后会自动保存' }}</div>
      <template v-else>
        <div v-for="c in conversations" :key="c.id" class="conv-row" :class="{ active: c.id === conversationId }">
          <button type="button" class="conv-main" :disabled="sending || messageLoading" :title="c.title" @click="openConversation(c)">
            <span class="conv-title">{{ c.title || 'AI 对话' }}</span>
            <span class="conv-time">{{ formatConversationTime(c.updatedAt) }}</span>
          </button>
          <a-button type="text" size="small" class="conv-action" title="重命名" aria-label="重命名对话" :disabled="sending || messageLoading" @click.stop="openRenameConversation(c)"><EditOutlined aria-hidden="true" /></a-button>
          <a-popconfirm title="删除该对话？" ok-text="删除" cancel-text="取消" :disabled="sending || messageLoading" @confirm="deleteConversation(c)">
            <a-button type="text" size="small" class="conv-action conv-delete" title="删除" aria-label="删除对话" :disabled="sending || messageLoading" @click.stop><DeleteOutlined aria-hidden="true" /></a-button>
          </a-popconfirm>
        </div>
      </template>
    </div>

    <div class="ai-model-bar">
      <span class="setting-label">模型</span>
      <a-select
        v-model:value="model"
        size="small"
        class="ai-model-select"
        :loading="configLoading"
        :disabled="sending || disabled"
        placeholder="选择模型"
        aria-label="选择 AI 模型"
      >
        <a-select-opt-group v-if="platformModels.length" label="平台内置模型">
          <a-select-option v-for="m in platformModels" :key="m.id" :value="m.id">
            {{ modelDisplayLabel(m) }}
          </a-select-option>
        </a-select-opt-group>
        <a-select-opt-group v-if="customModels.length" label="我的 API 模型">
          <a-select-option v-for="m in customModels" :key="m.id" :value="m.id">
            {{ modelDisplayLabel(m) }}
          </a-select-option>
        </a-select-opt-group>
      </a-select>
      <a-button size="small" aria-label="接入自定义 API 模型" @click="openProviderModal()">
        <PlusOutlined aria-hidden="true" /> 接入 API 模型
      </a-button>
    </div>
    <div v-if="selectedModelInfo?.source === 'custom'" class="model-cap custom-model-tip">
      <ApiOutlined /> 当前使用你自行接入的 API 模型，请求将发送到该模型服务商；API Key 仅加密保存在平台。
    </div>

    <div v-if="showSettings" class="ai-settings">
      <div v-if="selectedModelInfo" class="model-cap">
        能力：{{ (selectedModelInfo.capabilities || ['chat']).join(' / ') }}
        <span v-if="selectedModelInfo.contextWindow"> · 上下文 {{ selectedModelInfo.contextWindow }} tokens</span>
      </div>
      <div class="setting-grid">
        <label class="setting-inline">温度
          <a-select v-model:value="temperature" size="small" style="width: 84px" aria-label="温度">
            <a-select-option :value="0">0 精确</a-select-option>
            <a-select-option :value="0.2">0.2</a-select-option>
            <a-select-option :value="0.5">0.5</a-select-option>
            <a-select-option :value="0.8">0.8 发散</a-select-option>
          </a-select>
        </label>
        <label class="setting-inline">最大 tokens
          <a-input-number v-model:value="maxTokens" size="small" :min="128" :max="8192" :step="256" style="width: 96px" aria-label="最大 tokens" />
        </label>
      </div>
      <div class="setting-row switch-row">
        <label class="setting-inline"><a-switch v-model:checked="includeCode" size="small" aria-label="携带当前文件代码" /> 携带当前文件代码</label>
      </div>
      <div v-if="configError" class="config-error">{{ configError }} <button type="button" class="link-btn" @click="loadConfig">重试</button></div>
    </div>

    <div ref="scrollHost" class="ai-messages">
      <div v-if="messageLoading" class="conv-loading"><a-spin size="small" /> 正在加载历史对话…</div>
      <div v-else-if="messages.length === 0" class="ai-empty">
        <div class="empty-icon"><ThunderboltOutlined /></div>
        <div class="empty-title">让 AI 帮你写代码、查问题、解释逻辑</div>
        <div class="empty-sub">默认携带当前文件内容（可在设置中关闭）；可在输入框选取代码片段、引用代码文件，并点击「内置技能」快速处理。补全由编辑器内置，联网检索为输入框开关。</div>
        <div class="starter-list">
          <button v-for="s in STARTER_PROMPTS" :key="s" type="button" class="starter-btn" @click="applyStarter(s)">
            <BulbOutlined /> {{ s }}
          </button>
        </div>
      </div>

      <div v-for="msg in messages" :key="msg.id" class="msg" :class="msg.role">
        <div class="msg-role">
          <span v-if="msg.role === 'user'"><CodeOutlined /> 你</span>
          <span v-else><RobotOutlined /> AI 助手</span>
          <button v-if="msg.role === 'user'" type="button" class="msg-del" title="移除" aria-label="移除该条消息" @click="dismissMessage(msg.id)"><DeleteOutlined aria-hidden="true" /></button>
        </div>
        <div class="msg-body">
          <template v-if="msg.role === 'user'">
            <div class="user-text">{{ msg.content }}</div>
          </template>
          <template v-else>
            <div v-if="msg.pending" class="thinking">
              <a-spin size="small" /> 正在分析代码并请求模型…
            </div>
            <div v-else-if="msg.error" class="msg-error">
              <a-alert type="error" show-icon :message="msg.error" />
            </div>
            <template v-else>
              <template v-for="(seg, si) in segmentsFor(msg)" :key="si">
                <div v-if="seg.type === 'text'" class="answer-text">{{ seg.content }}</div>
                <div v-else class="code-block">
                  <div class="code-block-head">
                    <span>{{ seg.lang || activeLanguage || 'code' }}</span>
                    <div class="code-block-actions">
                      <a-button type="text" size="small" @click="copyText(seg.content)"><CopyOutlined /> 复制</a-button>
                      <a-button type="text" size="small" @click="applyCode(seg.content, 'insert')"><EnterOutlined /> 插入</a-button>
                      <a-button type="text" size="small" @click="applyCode(seg.content, 'replace')">替换当前文件</a-button>
                    </div>
                  </div>
                  <pre class="code-pre"><code>{{ seg.content }}</code></pre>
                </div>
              </template>
              <div v-if="msg.meta?.warnings?.length" class="warnings">
                <a-alert v-for="(w, wi) in msg.meta.warnings" :key="wi" type="warning" show-icon :message="w" banner />
              </div>
              <div v-if="msg.meta?.sources?.length" class="sources">
                <div class="sources-title"><GlobalOutlined /> 检索来源</div>
                <a v-for="(src, idx) in msg.meta.sources" :key="src.url" :href="src.url" target="_blank" rel="noopener noreferrer" class="source-item">
                  <span class="source-idx">[{{ idx + 1 }}]</span>
                  <span class="source-main">
                    <span class="source-title">{{ src.title }}</span>
                    <span v-if="src.snippet" class="source-snippet">{{ src.snippet }}</span>
                  </span>
                </a>
              </div>
              <div v-if="explainLine(msg)" class="meta-line">{{ explainLine(msg) }}</div>
            </template>
          </template>
        </div>
      </div>
    </div>

    <div class="ai-skills">
      <div class="ai-skills-title"><ToolOutlined aria-hidden="true" /> 内置技能</div>
      <div class="ai-skills-list">
        <a-tooltip v-for="skill in builtinSkills" :key="skill.id" :title="skill.description">
          <button type="button" class="quick-btn" :aria-label="skill.name" :disabled="sending || messageLoading || disabled" @click="runSkill(skill)">
            <SearchOutlined v-if="skill.action === 'review'" />
            <ToolOutlined v-else-if="skill.action === 'fix'" />
            <ThunderboltOutlined v-else-if="skill.action === 'generate'" />
            <BulbOutlined v-else />
            <span>{{ skill.name }}</span>
          </button>
        </a-tooltip>
        <span v-if="builtinSkills.length === 0" class="skills-empty">暂未加载到内置技能</span>
      </div>
    </div>

    <div class="ai-input">
      <div class="context-attachments">
        <div class="attachment-list">
          <span v-if="attachedSnippet" class="context-chip snippet-chip">
            <CodeOutlined aria-hidden="true" />
            <span class="chip-text">
              {{ attachedSnippet.path }}<template v-if="attachedSnippet.startLine">:{{ attachedSnippet.startLine }}<template v-if="attachedSnippet.endLine && attachedSnippet.endLine !== attachedSnippet.startLine">-{{ attachedSnippet.endLine }}</template></template>
            </span>
            <button type="button" class="chip-remove" aria-label="移除代码片段" @click="removeSnippet"><CloseOutlined aria-hidden="true" /></button>
          </span>
          <span v-for="file in referencedFiles" :key="file.path" class="context-chip file-chip">
            <FileTextOutlined aria-hidden="true" />
            <span class="chip-text">{{ file.path }}</span>
            <button type="button" class="chip-remove" :aria-label="`移除引用文件 ${file.path}`" @click="removeReferencedFile(file.path)"><CloseOutlined aria-hidden="true" /></button>
          </span>
        </div>
        <div class="context-actions">
          <a-button size="small" type="text" :disabled="disabled || sending || !hasCode" @click="openSnippetModal">
            <CodeOutlined aria-hidden="true" /> 选取片段
          </a-button>
          <a-button size="small" type="text" :disabled="disabled || sending || !repoId" @click="openFileModal">
            <FileTextOutlined aria-hidden="true" /> 引用文件
          </a-button>
        </div>
      </div>
      <a-textarea
        v-model:value="prompt"
        :rows="3"
        :disabled="disabled"
        placeholder="描述问题、粘贴报错，或输入需求；可用上方按钮选取代码片段 / 引用文件（Ctrl/Cmd+Enter 发送）"
        aria-label="输入对话内容"
        @keydown="onInputKeydown"
      />
      <div class="input-footer">
        <div class="input-footer-left">
          <a-tooltip :title="webSearchAvailable ? (webSearch ? '已开启：模型输入会加入实时网络检索结果' : '已关闭：仅使用聊天框输入和代码上下文') : '服务端已禁用联网检索'">
            <label class="web-search-toggle">
              <a-switch v-model:checked="webSearch" size="small" :disabled="!webSearchAvailable || sending || disabled" aria-label="联网检索开关" />
              <GlobalOutlined aria-hidden="true" /> 联网检索
            </label>
          </a-tooltip>
          <span class="input-hint">
            {{ webSearchAvailable ? (webSearch ? '已开启，回答会结合检索结果' : '已关闭，仅使用输入内容') : '服务端未启用联网检索' }}
          </span>
        </div>
        <a-button type="primary" size="small" :loading="sending" :disabled="disabled || !model || messageLoading" @click="runAction('chat')">
          <SendOutlined /> 发送
        </a-button>
      </div>
    </div>

    <a-modal
      v-model:open="providerModalOpen"
      :title="editingProvider ? '编辑 API 模型' : '接入 API 模型'"
      :confirm-loading="providerSaving"
      :destroy-on-close="true"
      ok-text="保存"
      cancel-text="取消"
      width="480px"
      @ok="saveProvider"
    >
      <div class="provider-form">
        <div class="provider-field">
          <label for="ai-provider-name">显示名称</label>
          <a-input id="ai-provider-name" v-model:value="providerForm.name" placeholder="例如：我的 OpenAI / 公司网关" :maxlength="64" />
        </div>
        <div class="provider-field">
          <label for="ai-provider-base">Base URL（OpenAI 兼容）</label>
          <a-input id="ai-provider-base" v-model:value="providerForm.baseUrl" placeholder="https://api.openai.com/v1" :maxlength="512" />
        </div>
        <div class="provider-field">
          <label for="ai-provider-model">模型名</label>
          <a-input id="ai-provider-model" v-model:value="providerForm.model" placeholder="gpt-4o-mini / qwen-plus / deepseek-chat" :maxlength="128" />
        </div>
        <div class="provider-field">
          <label for="ai-provider-key">API Key{{ editingProvider ? '（留空保持不变）' : '' }}</label>
          <a-input-password id="ai-provider-key" v-model:value="providerForm.apiKey" autocomplete="new-password" placeholder="sk-..." :maxlength="4096" />
        </div>
        <a-alert
          type="info"
          show-icon
          message="API Key 仅以加密形式保存在平台，不会在页面回显，也不会写入日志。启用后，选择该模型的 AI 请求会发送到上面的 Base URL。"
        />
        <a-alert v-if="providerError" type="error" show-icon :message="providerError" />
      </div>
      <template v-if="editingProvider" #footer>
        <div class="provider-modal-footer">
          <a-button danger @click="editingProvider && deleteProvider(editingProvider)"><DeleteOutlined /> 删除</a-button>
          <span class="provider-modal-spacer" />
          <a-button @click="providerModalOpen = false">取消</a-button>
          <a-button type="primary" :loading="providerSaving" @click="saveProvider"><EditOutlined /> 保存</a-button>
        </div>
      </template>
    </a-modal>

    <a-modal
      v-model:open="renameModalOpen"
      title="重命名对话"
      :confirm-loading="renameSaving"
      :destroy-on-close="true"
      ok-text="保存"
      cancel-text="取消"
      width="420px"
      @ok="submitRenameConversation"
    >
      <div class="provider-form">
        <div class="provider-field">
          <label for="ai-conv-rename-title">对话标题</label>
          <a-input id="ai-conv-rename-title" v-model:value="renameTitle" :maxlength="100" show-count placeholder="输入对话标题" @press-enter="submitRenameConversation" />
        </div>
      </div>
    </a-modal>

    <a-modal
      v-model:open="snippetModalOpen"
      title="选取代码片段"
      ok-text="引用片段"
      cancel-text="取消"
      width="640px"
      @ok="applySnippetSelection"
    >
      <div class="snippet-modal">
        <div class="modal-hint">从当前文件 {{ activePath || '未命名' }} 选择行范围（共 {{ snippetFileLines.length }} 行），作为本次提问的代码片段上下文。</div>
        <div class="snippet-range-row">
          <label>起始行 <a-input-number v-model:value="snippetStart" size="small" :min="1" :max="snippetFileLines.length" /></label>
          <label>结束行 <a-input-number v-model:value="snippetEnd" size="small" :min="1" :max="snippetFileLines.length" /></label>
          <span class="snippet-count">{{ snippetPreview.length }} 字符</span>
        </div>
        <pre class="snippet-preview">{{ snippetPreview || '（空）' }}</pre>
      </div>
    </a-modal>

    <a-modal
      v-model:open="fileModalOpen"
      title="引用代码文件"
      :confirm-loading="fileLoading"
      ok-text="引用所选文件"
      cancel-text="取消"
      width="560px"
      @ok="confirmReferencedFiles"
    >
      <div class="file-modal">
        <div class="modal-hint">选择仓库中的代码文件作为模型上下文（可多选，最多 {{ maxReferenceFiles }} 个）。</div>
        <a-select
          v-model:value="filePickerSelection"
          mode="multiple"
          show-search
          option-filter-prop="label"
          placeholder="搜索并选择要引用的文件"
          style="width: 100%"
          :max-tag-count="3"
          aria-label="选择要引用的代码文件"
        >
          <a-select-option v-for="f in referenceFileOptions" :key="f.path" :value="f.path">
            {{ f.path }}
          </a-select-option>
        </a-select>
        <div v-if="referenceFileOptions.length === 0" class="modal-hint">当前仓库没有可引用的文件</div>
        <a-alert v-if="fileError" type="error" show-icon :message="fileError" />
      </div>
    </a-modal>
  </div>
</template>

<style scoped>
.ai-panel { display: flex; flex-direction: column; height: 100%; min-height: 0; background: var(--mcp-white); }
.ai-head {
  display: flex; align-items: center; justify-content: space-between; padding: var(--space-1-75) var(--space-2-5);
  border-bottom: 1px solid var(--mcp-border); background: var(--mcp-surface-muted);
}
.ai-title { display: flex; align-items: center; gap: var(--space-1-5); font-size: var(--font-size-base); font-weight: 700; color: var(--mcp-code-bg); }
.mini-tag { font-size: var(--font-size-3xs); line-height: 16px; margin-inline-end: 0; padding: 0 var(--space-1); }
.ai-head-actions { display: flex; align-items: center; gap: 0; }
.ai-head-actions :deep(.ant-btn) { padding: 0 var(--space-1-25); height: 24px; color: var(--mcp-text-muted); }
.provider-pop { max-width: 340px; max-height: 320px; overflow-y: auto; display: flex; flex-direction: column; gap: var(--space-2); }
.provider-hint { font-size: var(--font-size-xs); color: var(--mcp-text-muted); line-height: 1.5; }
.provider-empty { font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.provider-row { border-top: 1px solid var(--mcp-surface-hover); padding-top: var(--space-1-5); }
.provider-name { display: flex; align-items: center; gap: var(--space-1); flex-wrap: wrap; font-size: var(--font-size-xs); }
.provider-sub { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); margin-top: var(--space-0-5); word-break: break-all; }
.ai-model-bar {
  display: flex; align-items: center; gap: var(--space-1-5); padding: var(--space-1-5) var(--space-2-5);
  border-bottom: 1px solid var(--mcp-border-soft); background: var(--mcp-white);
}
.ai-conv-bar { display: flex; align-items: center; gap: var(--space-1); padding: var(--space-1) var(--space-2-5); border-bottom: 1px solid var(--mcp-border-soft); background: var(--mcp-white); }
.ai-conv-bar :deep(.ant-btn) { height: 24px; padding: 0 var(--space-1-5); font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }
.ai-conv-bar :deep(.ant-btn:hover:not(:disabled)) { color: var(--mcp-primary-hover); }
.conv-current { margin-left: auto; max-width: 45%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }
.ai-conv-list { max-height: 220px; overflow-y: auto; display: flex; flex-direction: column; gap: 2px; padding: var(--space-1); border-bottom: 1px solid var(--mcp-border-soft); background: var(--mcp-surface-cool); }
.conv-empty { padding: var(--space-1-5) var(--space-1-5); font-size: var(--font-size-2xs); color: var(--mcp-text-muted); line-height: 1.5; }
.conv-row { display: flex; align-items: center; gap: 2px; padding: 1px 2px; border-radius: 6px; }
.conv-row:hover { background: var(--mcp-white); }
.conv-row.active { background: var(--mcp-primary-soft); }
.conv-main { flex: 1; min-width: 0; display: flex; align-items: center; justify-content: space-between; gap: var(--space-1-5); border: none; background: transparent; text-align: left; cursor: pointer; padding: 4px 6px; color: var(--mcp-text-secondary); font-size: var(--font-size-2xs); }
.conv-main:disabled { opacity: .6; cursor: not-allowed; }
.conv-title { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.conv-time { flex-shrink: 0; color: var(--mcp-text-muted); font-size: var(--font-size-3xs); }
.conv-action { flex-shrink: 0; color: var(--mcp-text-muted); }
.conv-action:hover:not(:disabled) { color: var(--mcp-primary-hover); }
.conv-delete:hover:not(:disabled) { color: var(--mcp-danger); }
.conv-loading { display: flex; align-items: center; justify-content: center; gap: var(--space-2); padding: var(--space-4-5); font-size: var(--font-size-xs); color: var(--mcp-text-muted); }
.ai-model-select { flex: 1; min-width: 0; }
.ai-model-bar :deep(.ant-btn) { flex-shrink: 0; font-size: var(--font-size-2xs); }
.custom-model-tip { padding: var(--space-1) var(--space-2-5); border-bottom: 1px solid var(--mcp-border-soft); background: var(--mcp-surface-cool); }
.provider-form { display: flex; flex-direction: column; gap: var(--space-2-5); }
.provider-field { display: flex; flex-direction: column; gap: var(--space-1); font-size: var(--font-size-xs); color: var(--mcp-text-secondary); }
.provider-field label { font-weight: 600; }
.provider-modal-footer { display: flex; align-items: center; gap: var(--space-1-5); }
.provider-modal-spacer { flex: 1; }
.ai-settings { padding: var(--space-2) var(--space-2-5); border-bottom: 1px solid var(--mcp-border-soft); background: var(--mcp-surface-cool); display: flex; flex-direction: column; gap: var(--space-1-5); }
.setting-row { display: flex; align-items: center; gap: var(--space-1-5); }
.setting-label { font-size: var(--font-size-xs); color: var(--mcp-text-muted); flex-shrink: 0; }
.setting-grid { display: flex; gap: var(--space-2-5); flex-wrap: wrap; }
.setting-inline { display: inline-flex; align-items: center; gap: var(--space-1-25); font-size: var(--font-size-xs); color: var(--mcp-text-secondary); }
.switch-row { justify-content: space-between; flex-wrap: wrap; }
.model-cap { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }
.config-error { font-size: var(--font-size-xs); color: var(--mcp-danger); }
.link-btn { border: none; background: transparent; color: var(--mcp-primary-hover); cursor: pointer; padding: 0 var(--space-0-5); font-size: inherit; text-decoration: underline; }
.ai-messages { flex: 1; min-height: 0; overflow-y: auto; padding: var(--space-2-5); display: flex; flex-direction: column; gap: var(--space-3); }
.ai-empty { padding: var(--space-4-5) var(--space-1); text-align: center; }
.empty-icon { font-size: var(--font-size-26); color: var(--mcp-primary-muted); margin-bottom: var(--space-1-5); }
.empty-title { font-weight: 600; color: var(--mcp-code-bg); font-size: var(--font-size-base); }
.empty-sub { margin-top: var(--space-1); font-size: var(--font-size-xs); color: var(--mcp-text-muted); line-height: 1.5; }
.starter-list { margin-top: var(--space-3); display: flex; flex-direction: column; gap: var(--space-1-5); text-align: left; }
.starter-btn {
  border: 1px solid var(--mcp-border-subtle); background: var(--mcp-surface-muted); border-radius: 7px; padding: var(--space-1-75) var(--space-2-25); cursor: pointer;
  font-size: var(--font-size-xs); color: var(--mcp-text-slate); text-align: left; line-height: 1.45; display: flex; gap: var(--space-1-25); align-items: flex-start;
}
.starter-btn:hover { border-color: var(--mcp-primary-border); background: var(--mcp-primary-soft); color: var(--mcp-primary-hover); }
.msg { display: flex; flex-direction: column; gap: var(--space-0-75); }
.msg.user .msg-body { background: var(--mcp-primary-soft); border: 1px solid var(--mcp-primary-bg); border-radius: 8px; padding: var(--space-1-75) var(--space-2-25); }
.msg.assistant .msg-body { background: var(--mcp-white); border: 1px solid var(--mcp-border); border-radius: 8px; padding: var(--space-2) var(--space-2-25); }
.msg-role { display: flex; align-items: center; justify-content: space-between; font-size: var(--font-size-2xs); font-weight: 600; color: var(--mcp-text-muted); }
.msg.user .msg-role { justify-content: flex-end; gap: var(--space-1); }
.msg.user .msg-role span { order: 1; }
.msg-del { border: none; background: transparent; color: var(--mcp-text-muted); cursor: pointer; font-size: var(--font-size-xs); padding: var(--space-0-5) var(--space-1); min-width: 22px; min-height: 22px; }
.msg-del:hover { color: var(--mcp-danger); }
.user-text { font-size: var(--font-size-base); color: var(--mcp-primary-dark); white-space: pre-wrap; word-break: break-word; line-height: 1.55; }
.thinking { display: flex; align-items: center; gap: var(--space-2); font-size: var(--font-size-xs); color: var(--mcp-text-muted); padding: var(--space-1) 0; }
.answer-text { font-size: var(--font-size-base); color: var(--mcp-text); white-space: pre-wrap; word-break: break-word; line-height: 1.65; margin-bottom: var(--space-1-5); }
.code-block { border: 1px solid var(--mcp-border-subtle); border-radius: 7px; overflow: hidden; margin: var(--space-1) 0 var(--space-2); background: var(--mcp-text-strong); }
.code-block-head {
  display: flex; align-items: center; justify-content: space-between; padding: var(--space-0-5) var(--space-1-5) var(--space-0-5) var(--space-2-25);
  background: var(--mcp-code-bg); color: var(--mcp-border-strong); font-size: var(--font-size-2xs); font-family: monospace;
}
.code-block-actions { display: flex; gap: 0; }
.code-block-actions :deep(.ant-btn) { color: var(--mcp-border-strong); font-size: var(--font-size-2xs); padding: 0 var(--space-1-25); height: 22px; }
.code-block-actions :deep(.ant-btn:hover) { color: var(--mcp-white); background: var(--mcp-white-alpha-12); }
.code-pre { margin: 0; padding: var(--space-2) var(--space-2-5); overflow-x: auto; max-height: 300px; font-size: var(--font-size-xs); line-height: 1.55; color: var(--mcp-border-subtle); font-family: 'JetBrains Mono', Consolas, monospace; }
.code-pre code { white-space: pre; }
.warnings { margin: var(--space-1-5) 0; display: flex; flex-direction: column; gap: var(--space-1); }
.sources { margin-top: var(--space-1-5); border-top: 1px dashed var(--mcp-border-subtle); padding-top: var(--space-1-5); display: flex; flex-direction: column; gap: var(--space-1); }
.sources-title { font-size: var(--font-size-2xs); font-weight: 600; color: var(--mcp-text-secondary); }
.source-item { display: flex; gap: var(--space-1-25); text-decoration: none; color: var(--mcp-primary-hover); font-size: var(--font-size-xs); line-height: 1.4; }
.source-item:hover .source-title { text-decoration: underline; }
.source-idx { flex-shrink: 0; color: var(--mcp-text-muted); }
.source-main { display: flex; flex-direction: column; min-width: 0; }
.source-title { font-weight: 500; word-break: break-word; }
.source-snippet { color: var(--mcp-text-muted); font-size: var(--font-size-2xs); display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.meta-line { margin-top: var(--space-1-25); font-size: var(--font-size-2xs); color: var(--mcp-text-muted); font-family: monospace; }
.ai-skills { display: flex; flex-direction: column; gap: var(--space-1); padding: var(--space-1-5) var(--space-2); border-top: 1px solid var(--mcp-border-soft); background: var(--mcp-surface-cool); }
.ai-skills-title { display: flex; align-items: center; gap: var(--space-1); font-size: var(--font-size-2xs); font-weight: 600; color: var(--mcp-text-muted); }
.ai-skills-list { display: flex; flex-wrap: wrap; gap: var(--space-1); }
.skills-empty { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }
.quick-btn {
  display: inline-flex; align-items: center; gap: var(--space-0-75); border: 1px solid var(--mcp-border-subtle); background: var(--mcp-white); color: var(--mcp-text-secondary);
  border-radius: 12px; padding: var(--space-0-5) var(--space-1-75); font-size: var(--font-size-2xs); cursor: pointer;
}
.quick-btn:hover:not(:disabled) { border-color: var(--mcp-primary-border); color: var(--mcp-primary-hover); background: var(--mcp-primary-soft); }
.quick-btn:disabled { opacity: .5; cursor: not-allowed; }
.ai-input { border-top: 1px solid var(--mcp-border); padding: var(--space-2); background: var(--mcp-white); }
.ai-input :deep(textarea) { font-size: var(--font-size-12-5); resize: none; }
.context-attachments { display: flex; flex-direction: column; gap: var(--space-1); margin-bottom: var(--space-1-5); }
.attachment-list { display: flex; flex-wrap: wrap; gap: var(--space-1); }
.context-chip {
  display: inline-flex; align-items: center; gap: var(--space-0-75); max-width: 100%; padding: 2px 4px 2px var(--space-1-25);
  border: 1px solid var(--mcp-primary-border); border-radius: 5px; background: var(--mcp-primary-soft); color: var(--mcp-primary-hover);
  font-size: var(--font-size-2xs); line-height: 1.4;
}
.context-chip.file-chip { border-color: var(--mcp-border-subtle); background: var(--mcp-surface-muted); color: var(--mcp-text-secondary); }
.chip-text { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 180px; }
.chip-remove { display: inline-flex; align-items: center; justify-content: center; border: none; background: transparent; color: inherit; cursor: pointer; padding: 2px; min-width: 16px; min-height: 16px; opacity: .7; }
.chip-remove:hover { opacity: 1; }
.context-actions { display: flex; align-items: center; gap: var(--space-1); }
.context-actions :deep(.ant-btn) { height: 22px; padding: 0 var(--space-1); font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }
.context-actions :deep(.ant-btn:hover:not(:disabled)) { color: var(--mcp-primary-hover); }
.input-footer { display: flex; align-items: center; justify-content: space-between; margin-top: var(--space-1-25); gap: var(--space-1-5); }
.input-footer-left { display: flex; align-items: center; gap: var(--space-1-25); min-width: 0; flex-wrap: wrap; }
.web-search-toggle { display: inline-flex; align-items: center; gap: var(--space-1); font-size: var(--font-size-xs); color: var(--mcp-text-secondary); cursor: pointer; white-space: nowrap; }
.input-hint { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }
.snippet-modal, .file-modal { display: flex; flex-direction: column; gap: var(--space-2); }
.modal-hint { font-size: var(--font-size-xs); color: var(--mcp-text-muted); line-height: 1.5; }
.snippet-range-row { display: flex; align-items: center; gap: var(--space-2-5); flex-wrap: wrap; font-size: var(--font-size-xs); color: var(--mcp-text-secondary); }
.snippet-range-row label { display: inline-flex; align-items: center; gap: var(--space-1); }
.snippet-count { margin-left: auto; color: var(--mcp-text-muted); font-size: var(--font-size-2xs); }
.snippet-preview { margin: 0; padding: var(--space-2); max-height: 260px; overflow: auto; border: 1px solid var(--mcp-border-subtle); border-radius: 6px; background: var(--mcp-surface-muted); font-family: 'JetBrains Mono', Consolas, monospace; font-size: var(--font-size-xs); line-height: 1.55; white-space: pre; color: var(--mcp-text); }
</style>