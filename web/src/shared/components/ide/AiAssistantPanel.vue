<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref } from 'vue'
import message from '@/shared/utils/message'
import {
  ApiOutlined, BulbOutlined, ClearOutlined, CodeOutlined, CopyOutlined,
  DeleteOutlined, EditOutlined, EnterOutlined, GlobalOutlined, PlusOutlined, RobotOutlined, SendOutlined,
  SettingOutlined, ThunderboltOutlined, ToolOutlined,
} from '@ant-design/icons-vue'
import { apiDel, apiGet, apiPost, apiPut } from '@/shared/api/endpoints'
import type { AiAssistConfig, AiAssistReq, AiAssistResp, AiCustomProvider, ChatMessage } from '@/shared/types'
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
  disabled?: boolean
}>(), {
  repoId: '',
  activePath: '',
  code: '',
  selection: '',
  disabled: false,
})

const confirm = useConfirm()
const emit = defineEmits<{
  (e: 'apply', payload: { text: string; mode: 'replace' | 'insert' }): void
}>()

type AiAction = 'explain' | 'review' | 'fix' | 'complete' | 'generate' | 'chat' | 'search'

interface ChatUiMessage {
  id: string
  role: 'user' | 'assistant'
  content: string
  action?: AiAction
  meta?: AiAssistResp
  pending?: boolean
  error?: string
}

const QUICK_ACTIONS: Array<{ key: AiAction; label: string; desc: string; needsPrompt: boolean }> = [
  { key: 'explain', label: '解释代码', desc: '逐段讲解当前代码逻辑', needsPrompt: false },
  { key: 'review', label: '审查代码', desc: '找缺陷/边界/安全风险', needsPrompt: false },
  { key: 'fix', label: '修复错误', desc: '按报错或选中代码给修正版', needsPrompt: false },
  { key: 'complete', label: '补全代码', desc: '补全当前逻辑或函数', needsPrompt: false },
  { key: 'generate', label: '生成代码', desc: '按需求描述生成代码', needsPrompt: true },
  { key: 'search', label: '联网检索', desc: '检索最新文档与用法', needsPrompt: true },
]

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
const scrollHost = ref<HTMLDivElement | null>(null)
let seq = 0

const platformModels = computed(() => (config.value?.models ?? []).filter((m) => m.source !== 'custom'))
const customModels = computed(() => (config.value?.models ?? []).filter((m) => m.source === 'custom'))
const selectedModelInfo = computed(() => asArray(config.value?.models).find((m) => m.id === model.value))

function modelDisplayLabel(m: { id: string; label?: string }): string {
  return m.label || m.id
}

const providers = computed(() => config.value?.providers ?? [])

const webSearchAvailable = computed(() => config.value?.webSearchEnabled !== false)

const activeLanguage = computed(() => detectLanguage(props.activePath || ''))

const hasCode = computed(() => Boolean((props.code ?? '').trim()))

async function loadConfig() {
  configLoading.value = true
  configError.value = ''
  try {
    const cfg = await apiGet.aiAssistConfig()
    if (!cfg || typeof cfg !== 'object') throw new Error('AI 配置格式异常')
    config.value = { ...cfg, models: asArray(cfg.models), providers: asArray(cfg.providers) }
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

onMounted(async () => {
  await loadConfig()
})

function nextId(): string {
  seq += 1
  return `m-${Date.now()}-${seq}`
}

async function scrollToBottom() {
  await nextTick()
  if (scrollHost.value) scrollHost.value.scrollTop = scrollHost.value.scrollHeight
}

function currentCodeFor(action: AiAction): { code: string; context: string } {
  const selection = (props.selection ?? '').trim()
  const fullCode = props.code ?? ''
  const chosen = selection || fullCode
  switch (action) {
    case 'generate':
      return {
        code: includeCode.value ? fullCode.slice(0, 60000) : '',
        context: `Language: ${activeLanguage.value}; File: ${props.activePath || 'untitled'}`,
      }
    case 'search':
      return {
        code: '',
        context: `Language: ${activeLanguage.value}; File: ${props.activePath || 'untitled'}`,
      }
    case 'chat':
      return {
        code: includeCode.value ? chosen.slice(0, 60000) : '',
        context: selection ? `用户选中了 ${props.activePath || '当前文件'} 的片段` : `当前文件：${props.activePath || '未命名'}`,
      }
    default:
      return {
        code: chosen.slice(0, 60000),
        context: selection ? `以下为 ${props.activePath || '当前文件'} 中选中的代码片段` : `当前文件：${props.activePath || '未命名'}`,
      }
  }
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
  const selectionNote = (props.selection ?? '').trim() ? '（选中片段）' : ''
  switch (action) {
    case 'explain': return `解释${selectionNote || '当前文件'}的代码${promptText ? `：${promptText}` : ''}`
    case 'review': return `审查${selectionNote || '当前文件'}的代码${promptText ? `：${promptText}` : ''}`
    case 'fix': return `修复${selectionNote || '当前文件'}中的错误${promptText ? `：${promptText}` : ''}`
    case 'complete': return `补全${selectionNote || '当前文件'}的代码${promptText ? `：${promptText}` : ''}`
    case 'generate': return `生成代码：${promptText}`
    case 'search': return `联网检索：${promptText}`
    default: return promptText
  }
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

async function runAction(action: AiAction) {
  if (sending.value || props.disabled) return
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
  const meta = QUICK_ACTIONS.find((a) => a.key === action)
  if (action === 'chat' && !promptText) {
    message.warning('请输入你的问题或修改要求')
    return
  }
  if (meta?.needsPrompt && !promptText) {
    message.warning(`请先输入${action === 'search' ? '检索问题' : '需求描述'}`)
    return
  }
  if (action !== 'generate' && action !== 'search' && action !== 'chat' && !hasCode.value) {
    message.warning('请先打开一个代码文件')
    return
  }
  const history = action === 'chat' ? buildHistory() : undefined
  const raw = currentCodeFor(action)
  const maxCodeBytes = config.value?.maxCodeBytes || 65536
  const code = truncateBytes(raw.code, maxCodeBytes)
  const context = truncateBytes(raw.context, maxContextBytes)
  const userVisible = describeUserMessage(action, promptText)

  messages.value.push({ id: nextId(), role: 'user', content: userVisible })
  const assistant: ChatUiMessage = { id: nextId(), role: 'assistant', content: '', action, pending: true }
  messages.value.push(assistant)
  sending.value = true
  await scrollToBottom()

  const contextParts = [context]
  if (activeLanguage.value) contextParts.push(`Language: ${activeLanguage.value}`)
  if (action !== 'generate' && action !== 'search' && action !== 'chat' && promptText) {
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
    webSearch: action === 'search' ? true : webSearch.value,
    history,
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
    if (action === 'chat' || action === 'generate' || action === 'search') prompt.value = ''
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

function clearChat() {
  messages.value = []
}

function dismissMessage(id: string) {
  messages.value = messages.value.filter((m) => m.id !== id)
}

function segmentsFor(msg: ChatUiMessage): AnswerSegment[] {
  if (!msg.content) return []
  if (msg.action === 'complete' || msg.action === 'fix' || msg.action === 'generate') {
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
        <a-button type="text" size="small" title="清空对话" aria-label="清空对话" :disabled="messages.length === 0" @click="clearChat"><ClearOutlined aria-hidden="true" /></a-button>
        <a-button type="text" size="small" title="参数设置" aria-label="参数设置" :aria-expanded="showSettings" @click="showSettings = !showSettings"><SettingOutlined aria-hidden="true" /></a-button>
      </div>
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
        <a-tooltip :title="webSearchAvailable ? '回答前检索网络最新资料并标注来源' : '服务端已禁用联网检索'">
          <label class="setting-inline">
            <a-switch v-model:checked="webSearch" size="small" :disabled="!webSearchAvailable" aria-label="联网检索" /> 联网检索
          </label>
        </a-tooltip>
      </div>
      <div v-if="configError" class="config-error">{{ configError }} <button type="button" class="link-btn" @click="loadConfig">重试</button></div>
    </div>

    <div ref="scrollHost" class="ai-messages">
      <div v-if="messages.length === 0" class="ai-empty">
        <div class="empty-icon"><ThunderboltOutlined /></div>
        <div class="empty-title">让 AI 帮你写代码、查问题、解释逻辑</div>
        <div class="empty-sub">会自动携带当前文件内容（可在设置中关闭）。可选择平台内置 Qwen-7B，或接入你自己的 OpenAI 兼容 API 模型。</div>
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

    <div class="ai-quick">
      <a-tooltip v-for="a in QUICK_ACTIONS" :key="a.key" :title="a.desc">
        <button type="button" class="quick-btn" :aria-label="a.label" :disabled="sending || disabled" @click="runAction(a.key)">
          <ToolOutlined v-if="a.key === 'fix'" />
          <GlobalOutlined v-else-if="a.key === 'search'" />
          <ThunderboltOutlined v-else-if="a.key === 'generate'" />
          <BulbOutlined v-else />
          <span>{{ a.label }}</span>
        </button>
      </a-tooltip>
    </div>

    <div class="ai-input">
      <a-textarea
        v-model:value="prompt"
        :rows="3"
        :disabled="disabled"
        placeholder="描述问题、粘贴报错，或输入需求（Ctrl/Cmd+Enter 发送对话）"
        aria-label="输入对话内容"
        @keydown="onInputKeydown"
      />
      <div class="input-footer">
        <span class="input-hint">
          {{ config?.webSearchEnabled ? '联网检索已启用开关，可在设置中切换' : '当前服务端未启用联网检索' }}
        </span>
        <a-button type="primary" size="small" :loading="sending" :disabled="disabled || !model" @click="runAction('chat')">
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
.ai-quick { display: flex; flex-wrap: wrap; gap: var(--space-1); padding: var(--space-1-5) var(--space-2); border-top: 1px solid var(--mcp-border-soft); background: var(--mcp-surface-cool); }
.quick-btn {
  display: inline-flex; align-items: center; gap: var(--space-0-75); border: 1px solid var(--mcp-border-subtle); background: var(--mcp-white); color: var(--mcp-text-secondary);
  border-radius: 12px; padding: var(--space-0-5) var(--space-1-75); font-size: var(--font-size-2xs); cursor: pointer;
}
.quick-btn:hover:not(:disabled) { border-color: var(--mcp-primary-border); color: var(--mcp-primary-hover); background: var(--mcp-primary-soft); }
.quick-btn:disabled { opacity: .5; cursor: not-allowed; }
.ai-input { border-top: 1px solid var(--mcp-border); padding: var(--space-2); background: var(--mcp-white); }
.ai-input :deep(textarea) { font-size: var(--font-size-12-5); resize: none; }
.input-footer { display: flex; align-items: center; justify-content: space-between; margin-top: var(--space-1-25); gap: var(--space-1-5); }
.input-hint { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }
</style>