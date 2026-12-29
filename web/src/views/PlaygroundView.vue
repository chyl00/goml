<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ClearOutlined, CopyOutlined, DeleteOutlined, ExperimentOutlined, LoadingOutlined,
  ReloadOutlined, SearchOutlined, SendOutlined, SettingOutlined, StopOutlined, ThunderboltOutlined,
} from '@ant-design/icons-vue'
import { apiGet } from '@/shared/api/endpoints'
import type { InferenceService, LLMModel, LLMProvider, PlaygroundResp } from '@/shared/types'
import { useAuthStore } from '@/stores/auth'
import { MAX_PERSISTED_ROUNDS, usePlaygroundStore, type PlaygroundChatMessage } from '@/stores/playground'
import { useSSEStream, type SSEFrame } from '@/shared/composables/useSSEStream'
import {
  parsePlaygroundDelta, parsePlaygroundDone, parsePlaygroundStreamError,
} from '@/shared/utils/playgroundStream'
import message from '@/shared/utils/message'
import { getErrorMessage } from '@/shared/utils/error'
import { copyToClipboard } from '@/shared/utils/clipboard'
import { splitCodeSegments } from '@/shared/utils/markdownCode'
import { filterLocalPlaygroundModels } from '@/shared/utils/playgroundModels'

interface ModelsState {
  models: LLMModel[]
  warning: string
}

interface PlaygroundStreamReq {
  model: string
  messages: Array<{ role: string; content: string }>
  temperature?: number
  maxTokens?: number
}

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const store = usePlaygroundStore()
const userKey = computed(() => auth.user?.username || 'guest')
watch(userKey, (username) => store.hydrate(username), { immediate: true })

const canUse = computed(() => auth.hasPermission('playground:use'))

const loadingModels = ref(true)
const modelsError = ref('')
const modelsState = reactive<ModelsState>({ models: [], warning: '' })
const modelSearch = ref('')
const selectedModelId = computed({
  get: () => store.selectedModelId,
  set: (value: string) => store.selectModel(value),
})

const CODE_SCROLL_HINT_LINES = 14

const messages = computed<PlaygroundChatMessage[]>({
  get: () => store.messagesFor(selectedModelId.value),
  set: (value) => store.setMessages(selectedModelId.value, value),
})
const input = ref('')
const lastMeta = ref<PlaygroundResp | null>(null)
const sending = ref(false)
const sendError = ref('')
const chatScrollRef = ref<HTMLElement | null>(null)

const params = store.params

const selectedModel = computed(() => modelsState.models.find((m) => m.id === selectedModelId.value) ?? null)
const canTrySelected = computed(() => (selectedModel.value?.routes ?? []).length > 0)

const filteredModels = computed(() => {
  const q = modelSearch.value.trim().toLowerCase()
  if (!q) return modelsState.models
  return modelsState.models.filter(
    (m) => m.id.toLowerCase().includes(q) || (m.description ?? '').toLowerCase().includes(q),
  )
})

const CAP_LABELS: Record<string, string> = {
  chat: '对话',
  completion: '文本生成',
  reasoning: '深度推理',
  embedding: '向量',
  vision: '视觉理解',
  code: '代码',
  tools: '工具调用',
}

function capLabel(cap: string): string {
  return CAP_LABELS[cap] ?? cap
}

function formatContext(tokens?: number): string {
  if (!tokens) return '未声明'
  if (tokens >= 1024 && tokens % 1024 === 0) return `${tokens / 1024}K`
  if (tokens >= 1000) return `${Math.round(tokens / 100) / 10}K`
  return String(tokens)
}

function formatCost(cost?: number): string {
  if (cost === undefined || cost === null || Number.isNaN(cost)) return '—'
  if (cost === 0) return '免费'
  return `¥${cost.toFixed(6)}`
}

function routeNames(): string[] {
  const names = (selectedModel.value?.routes ?? []).map((r) => (r.local ? '本地部署' : r.provider))
  return [...new Set(names)]
}

let msgSeq = 0
function nextMessageId(prefix: string): string {
  msgSeq += 1
  return `${prefix}-${Date.now()}-${msgSeq}`
}

// 当前流式请求上下文（仅用于当前正在生成的 assistant 占位消息）
let activeAssistantId = ''
let activeUserId = ''
let lastUserText = ''
let streamGotDone = false
let streamDoneResp: PlaygroundResp | null = null
let disposed = false

function finishStream(opts: { stopped?: boolean; error?: string } = {}) {
  if (!sending.value) return
  sending.value = false
  const assistantId = activeAssistantId
  const userId = activeUserId
  activeAssistantId = ''
  activeUserId = ''
  const msg = messages.value.find((m) => m.id === assistantId)

  if (opts.error) {
    // 请求失败：回滚本轮用户/助手消息并恢复输入，保证重试不会造成上下文重复。
    if (assistantId) messages.value = messages.value.filter((m) => m.id !== assistantId)
    if (userId) messages.value = messages.value.filter((m) => m.id !== userId)
    input.value = lastUserText
    sendError.value = opts.error
    return
  }
  if (!msg) return
  msg.streaming = false
  if (opts.stopped) {
    msg.stopped = true
    if (!msg.content && !msg.reasoning) msg.content = ''
    return
  }
  if (streamGotDone && streamDoneResp) {
    if (streamDoneResp.content) msg.content = streamDoneResp.content
    msg.meta = streamDoneResp
    lastMeta.value = streamDoneResp
  }
}

function handleFrame(frame: SSEFrame) {
  if (!sending.value) return
  const msg = messages.value.find((m) => m.id === activeAssistantId)
  if (!msg) return

  if (frame.event === 'delta') {
    const delta = parsePlaygroundDelta(frame.data)
    if (!delta) return
    if (delta.content) msg.content += delta.content
    if (delta.reasoning) msg.reasoning = (msg.reasoning ?? '') + delta.reasoning
    void scrollToBottom()
    return
  }
  if (frame.event === 'done') {
    const done = parsePlaygroundDone(frame.data)
    if (done) {
      streamGotDone = true
      streamDoneResp = done
    }
    return
  }
  if (frame.event === 'error') {
    finishStream({ error: parsePlaygroundStreamError(frame.data) })
    sse.close()
  }
}

// 体验中心采用真实 POST SSE（非幂等，关闭自动重连）；组件卸载时 useSSEStream 内部 onUnmounted 自动中止连接。
const sse = useSSEStream('', {
  method: 'POST',
  maxReconnect: 0,
  onMessage: handleFrame,
  onError: (err) => {
    if (!sending.value) return
    finishStream({ error: err.message || '流式连接失败，请稍后重试' })
  },
  onClose: () => {
    if (disposed || !sending.value) return
    if (streamGotDone) {
      finishStream()
    } else {
      finishStream({ error: '流式连接已断开，请重试' })
    }
  },
})

function stopGeneration() {
  if (!sending.value) return
  finishStream({ stopped: true })
  sse.close()
}

async function loadModels() {
  loadingModels.value = true
  modelsError.value = ''
  try {
    const [modelRes, serviceRes, providerRes] = await Promise.allSettled([
      apiGet.llmModels(),
      apiGet.inferenceServices(100),
      apiGet.llmProviders(),
    ])
    if (modelRes.status !== 'fulfilled') throw modelRes.reason
    const list = Array.isArray(modelRes.value) ? (modelRes.value as LLMModel[]) : []
    const services = serviceRes.status === 'fulfilled' && Array.isArray(serviceRes.value)
      ? (serviceRes.value as InferenceService[])
      : []
    const providers = providerRes.status === 'fulfilled' && Array.isArray(providerRes.value)
      ? (providerRes.value as LLMProvider[])
      : []
    const withRoutes = list.filter((m) => (m.routes ?? []).length > 0)
    modelsState.models = filterLocalPlaygroundModels(withRoutes, providers, services)
    if (!modelsState.models.length) {
      if (providerRes.status !== 'fulfilled' && withRoutes.length) {
        modelsState.warning = '读取模型 Provider 配置失败，暂时无法识别本地已部署模型，请稍后重试。'
      } else if (withRoutes.length) {
        modelsState.warning = '体验中心仅展示本地已部署模型，当前没有可用的本地模型。请先启动 vLLM 服务或在推理服务中部署模型。'
      } else if (list.length) {
        modelsState.warning = '当前没有已配置可用路由的模型，请先在网关配置中完善模型路由。'
      } else {
        modelsState.warning = ''
      }
    } else {
      modelsState.warning = ''
    }
    const queryModel = typeof route.query.model === 'string' ? route.query.model : ''
    const queryMatch = queryModel ? modelsState.models.find((m) => m.id === queryModel) : undefined
    const persistedMatch = selectedModelId.value ? modelsState.models.find((m) => m.id === selectedModelId.value) : undefined
    const nextModel = queryMatch ?? persistedMatch ?? modelsState.models[0] ?? null
    if (nextModel) {
      if (nextModel.id !== selectedModelId.value) selectedModelId.value = nextModel.id
      if (!lastMeta.value) lastMeta.value = lastAssistantMeta()
    } else {
      selectedModelId.value = ''
    }
  } catch (e) {
    modelsError.value = getErrorMessage(e, '加载模型列表失败')
    modelsState.models = []
  } finally {
    loadingModels.value = false
  }
}

function syncQueryModel() {
  const current = typeof route.query.model === 'string' ? route.query.model : ''
  if (selectedModelId.value && current !== selectedModelId.value) {
    router.replace({ path: route.path, query: { ...route.query, model: selectedModelId.value } })
  }
}

function lastAssistantMeta(): PlaygroundResp | null {
  for (let i = messages.value.length - 1; i >= 0; i -= 1) {
    const item = messages.value[i]
    if (item.role === 'assistant' && item.meta) return item.meta
  }
  return null
}

function selectModel(id: string) {
  if (sending.value || id === selectedModelId.value) return
  selectedModelId.value = id
  lastMeta.value = lastAssistantMeta()
  sendError.value = ''
  syncQueryModel()
}

function clearConversation() {
  if (sending.value) return
  store.clearConversation(selectedModelId.value)
  lastMeta.value = null
  sendError.value = ''
}

async function scrollToBottom() {
  await nextTick()
  const el = chatScrollRef.value
  if (el) el.scrollTop = el.scrollHeight
}

async function send() {
  if (sending.value) return
  const text = input.value.trim()
  if (!text) {
    message.warning('请输入要发送的内容')
    return
  }
  if (!canUse.value) {
    message.warning('当前账号没有模型体验权限（playground:use）')
    return
  }
  if (!selectedModel.value) {
    message.warning('请先选择模型')
    return
  }
  if (!canTrySelected.value) {
    message.warning('该模型未配置可用路由')
    return
  }

  const history = messages.value.slice(-20).map((m) => ({ role: m.role, content: m.content }))
  const system = params.systemPrompt.trim()
  const reqMessages: { role: string; content: string }[] = [
    ...(system ? [{ role: 'system', content: system }] : []),
    ...history,
    { role: 'user', content: text },
  ]

  const userId = nextMessageId('u')
  const assistantId = nextMessageId('a')
  messages.value.push({ id: userId, role: 'user', content: text })
  messages.value.push({ id: assistantId, role: 'assistant', content: '', streaming: true })
  input.value = ''
  sendError.value = ''
  sending.value = true
  activeAssistantId = assistantId
  activeUserId = userId
  lastUserText = text
  streamGotDone = false
  streamDoneResp = null
  await scrollToBottom()

  const maxTokens = Math.round(Number(params.maxTokens))
  const body: PlaygroundStreamReq = {
    model: selectedModel.value.id,
    messages: reqMessages,
  }
  const temperature = Number(params.temperature)
  if (Number.isFinite(temperature)) body.temperature = temperature
  if (Number.isFinite(maxTokens) && maxTokens > 0) body.maxTokens = maxTokens
  sse.open('/api/v1/inference/playground/stream', body)
}

function retrySend() {
  sendError.value = ''
  void send()
}

async function copyText(text: string, label: string) {
  const ok = await copyToClipboard(text)
  if (ok) {
    message.success(`${label}已复制`)
  } else {
    message.warning('复制失败，请手动选择文本复制')
  }
}

function codeLineCount(content: string): number {
  return content ? content.split('\n').length : 0
}

function segmentsOf(content: string) {
  return splitCodeSegments(content)
}

watch(
  () => route.query.model,
  (val) => {
    if (typeof val === 'string' && val && val !== selectedModelId.value && modelsState.models.some((m) => m.id === val)) {
      selectModel(val)
    }
  },
)

onBeforeUnmount(() => {
  if (sending.value) {
    finishStream({ stopped: true })
    sse.close()
  }
  disposed = true
  store.flushPersist()
})

onMounted(async () => {
  await loadModels()
  syncQueryModel()
})
</script>

<template>
  <div class="page playground-page">
    <header class="pg-header">
      <div>
        <h1 class="pg-title"><ExperimentOutlined aria-hidden="true" /> 体验中心</h1>
        <p class="pg-sub">选择模型进行实时流式对话（SSE 逐字输出），调参对比推理效果；所有结果均来自真实网关调用，并展示首 Token 延迟、Token 用量与估算成本。</p>
      </div>
      <div class="pg-header-actions">
        <a-button :loading="loadingModels" @click="loadModels">
          <ReloadOutlined v-if="!loadingModels" aria-hidden="true" /> 刷新模型
        </a-button>
      </div>
    </header>

    <a-alert
      v-if="!canUse"
      type="warning"
      show-icon
      message="当前账号无模型体验权限"
      description="需要 playground:use 权限后才能发送推理请求，你仍可浏览模型元数据与历史对话。"
      class="pg-banner"
    />

    <div class="pg-shell">
      <!-- 左：模型选择 -->
      <aside class="pg-panel model-panel" aria-label="模型选择">
        <div class="panel-head">
          <h2 class="panel-title">模型列表</h2>
          <span class="panel-count">{{ filteredModels.length }} / {{ modelsState.models.length }}</span>
        </div>
        <a-input v-model:value="modelSearch" allow-clear placeholder="搜索模型" size="small" class="model-search" aria-label="搜索模型">
          <template #prefix><SearchOutlined aria-hidden="true" /></template>
        </a-input>

        <div v-if="loadingModels" class="model-list" aria-busy="true">
          <div v-for="i in 4" :key="i" class="model-item skeleton-item">
            <div class="skeleton-line w-70" />
            <div class="skeleton-line w-90" />
          </div>
        </div>
        <div v-else-if="modelsError" class="panel-state">
          <a-alert type="error" show-icon :message="modelsError" />
          <a-button size="small" @click="loadModels">重试</a-button>
        </div>
        <div v-else-if="!modelsState.models.length" class="panel-state">
          <a-empty :description="modelsState.warning || '暂无可用模型，请先在网关配置中注册模型与 Provider'" />
          <a-button size="small" type="primary" @click="loadModels">重新加载</a-button>
        </div>
        <div v-else-if="!filteredModels.length" class="panel-state">
          <a-empty description="未找到匹配模型" />
          <a-button size="small" @click="modelSearch = ''">清空搜索</a-button>
        </div>
        <ul v-else class="model-list">
          <li v-for="m in filteredModels" :key="m.id">
            <button
              type="button"
              class="model-item"
              :class="{ active: m.id === selectedModelId }"
              :aria-pressed="m.id === selectedModelId"
              @click="selectModel(m.id)"
            >
              <span class="model-avatar" aria-hidden="true">{{ m.id.slice(0, 1).toUpperCase() }}</span>
              <span class="model-info">
                <span class="model-name">{{ m.id }}</span>
                <span class="model-desc">{{ m.description || '暂无描述' }}</span>
                <span v-if="(m.capabilities ?? []).length" class="model-tags">
                  <span v-for="cap in (m.capabilities ?? []).slice(0, 3)" :key="cap" class="mini-tag">{{ capLabel(cap) }}</span>
                </span>
              </span>
            </button>
          </li>
        </ul>
      </aside>

      <!-- 中：对话区 -->
      <section class="pg-panel chat-panel" aria-label="对话体验">
        <div class="chat-head">
          <div class="chat-model-info">
            <span class="chat-model-name">{{ selectedModel?.id || '未选择模型' }}</span>
            <span v-if="selectedModel" class="chat-model-sub">
              {{ selectedModel.description || '暂无模型描述' }}
            </span>
          </div>
          <div class="chat-head-actions">
            <a-button size="small" :disabled="!messages.length || sending" @click="clearConversation">
              <DeleteOutlined aria-hidden="true" /> 清空对话
            </a-button>
          </div>
        </div>

        <div ref="chatScrollRef" class="chat-scroll" aria-live="polite">
          <div v-if="!messages.length && !sending" class="chat-empty">
            <span class="chat-empty-icon" aria-hidden="true"><ThunderboltOutlined /></span>
            <h3 class="chat-empty-title">开始一段真实推理对话</h3>
            <p class="chat-empty-desc">
              当前模型：{{ selectedModel?.id || '无' }}。
              在下方输入问题，支持多轮上下文与实时流式输出，可随时停止生成；若模型输出 Markdown 代码块，会自动分段并支持一键复制。
            </p>
            <div v-if="selectedModel" class="chat-empty-chips">
              <span class="info-chip">上下文 {{ formatContext(selectedModel.contextWindow) }}</span>
              <span class="info-chip">{{ routeNames().join(' / ') || '暂无路由' }}</span>
              <span v-if="selectedModel.hasLocal" class="info-chip local">支持本地部署</span>
            </div>
          </div>

          <template v-else>
            <div v-for="msg in messages" :key="msg.id" class="chat-row" :class="msg.role">
              <div class="chat-avatar" aria-hidden="true">{{ msg.role === 'user' ? '我' : 'AI' }}</div>
              <div class="bubble" :class="msg.role">
                <template v-if="msg.role === 'user'">
                  <div class="bubble-text">{{ msg.content }}</div>
                </template>
                <template v-else>
                  <details v-if="msg.reasoning" class="reasoning-block" :open="!!msg.streaming && !msg.content">
                    <summary class="reasoning-summary">深度思考过程</summary>
                    <div class="reasoning-text">{{ msg.reasoning }}</div>
                  </details>
                  <template v-if="msg.content">
                    <template v-for="(seg, idx) in segmentsOf(msg.content)" :key="idx">
                      <div v-if="seg.type === 'code'" class="code-block">
                        <div class="code-head">
                          <span class="code-lang">{{ seg.lang || 'code' }}</span>
                          <span class="code-actions">
                            <span v-if="codeLineCount(seg.content) > CODE_SCROLL_HINT_LINES" class="code-scroll-hint">共 {{ codeLineCount(seg.content) }} 行 · 可滚动查看</span>
                            <button type="button" class="code-copy" @click="copyText(seg.content, '代码')"><CopyOutlined aria-hidden="true" /> 复制</button>
                          </span>
                        </div>
                        <pre class="code-body"><code>{{ seg.content }}</code></pre>
                      </div>
                      <div v-else class="bubble-text">{{ seg.content }}</div>
                    </template>
                    <span v-if="msg.streaming" class="stream-cursor" aria-hidden="true" />
                  </template>
                  <div v-else-if="msg.streaming" class="bubble-text muted streaming-wait">
                    <LoadingOutlined aria-hidden="true" /> 正在等待 {{ msg.meta?.model || selectedModel?.id }} 输出首个 Token…
                  </div>
                  <div v-else-if="msg.stopped" class="bubble-text muted">已停止生成</div>
                  <div v-else class="bubble-text muted">{{ msg.reasoning ? '模型仅返回了思考过程，未输出正文' : '模型返回了空内容' }}</div>
                  <div v-if="msg.streaming" class="streaming-note" role="status">
                    <span class="stream-dot" aria-hidden="true" /> 正在实时生成，可点击“停止生成”中断
                  </div>
                  <div v-else-if="msg.stopped" class="bubble-note">已手动停止生成，以上为已返回内容</div>
                  <div v-if="msg.meta" class="bubble-meta">
                    <span>Provider: {{ msg.meta.provider || '—' }}</span>
                    <span v-if="msg.meta.ttftMs !== undefined">首 Token {{ Math.round(msg.meta.ttftMs) }} ms</span>
                    <span>耗时 {{ Math.round(msg.meta.latencyMs ?? 0) }} ms</span>
                    <span>Tokens {{ msg.meta.promptTokens ?? 0 }} + {{ msg.meta.completionTokens ?? 0 }}</span>
                    <span>成本 {{ formatCost(msg.meta.totalCost) }}</span>
                    <button type="button" class="meta-copy" @click="copyText(msg.content, '回答')"><CopyOutlined aria-hidden="true" /> 复制回答</button>
                  </div>
                </template>
              </div>
            </div>

            <div v-if="sendError" class="chat-error" role="alert">
              <a-alert type="error" show-icon :message="sendError" description="已保留你的输入内容，可直接重试。" />
              <a-button size="small" type="primary" ghost @click="retrySend">重试发送</a-button>
            </div>
          </template>
        </div>

        <div class="composer">
          <a-textarea
            v-model:value="input"
            :rows="3"
            :maxlength="8000"
            placeholder="输入消息，Ctrl + Enter 发送"
            class="composer-input"
            aria-label="输入消息"
            :disabled="sending || !selectedModel"
            @keydown.ctrl.enter.prevent="send"
            @keydown.meta.enter.prevent="send"
          />
          <div class="composer-foot">
            <span class="composer-hint">
              {{ messages.length }} 条消息 · 最多携带最近 20 条上下文 · 本页保留最近 {{ MAX_PERSISTED_ROUNDS }} 轮
              <template v-if="selectedModel"> · {{ selectedModel.id }}</template>
            </span>
            <a-button v-if="sending" danger @click="stopGeneration">
              <StopOutlined aria-hidden="true" /> 停止生成
            </a-button>
            <a-button v-else type="primary" :disabled="!canUse || !selectedModel || !canTrySelected || !input.trim()" @click="send">
              <SendOutlined aria-hidden="true" /> 发送
            </a-button>
          </div>
        </div>
      </section>

      <!-- 右：参数与元数据 -->
      <aside class="pg-panel param-panel" aria-label="推理参数与模型信息">
        <div class="panel-head">
          <h2 class="panel-title"><SettingOutlined aria-hidden="true" /> 推理参数</h2>
          <a-button type="link" size="small" :disabled="!messages.length" @click="clearConversation">
            <ClearOutlined aria-hidden="true" /> 清空
          </a-button>
        </div>

        <div class="param-group">
          <label class="param-label" for="pg-temp">Temperature <span>{{ params.temperature.toFixed(1) }}</span></label>
          <a-slider id="pg-temp" v-model:value="params.temperature" :min="0" :max="2" :step="0.1" :disabled="sending" />
        </div>
        <div class="param-group">
          <label class="param-label" for="pg-max-tokens">最大输出 Tokens <span>{{ params.maxTokens }}</span></label>
          <a-input-number id="pg-max-tokens" v-model:value="params.maxTokens" :min="1" :max="32768" :step="64" :disabled="sending" class="param-number" />
        </div>
        <div class="param-group">
          <label class="param-label" for="pg-system">System Prompt</label>
          <a-textarea id="pg-system" v-model:value="params.systemPrompt" :rows="3" placeholder="可选：设定模型角色与回答约束" :disabled="sending" />
        </div>

        <a-divider class="param-divider" />

        <template v-if="selectedModel">
          <h3 class="param-title">模型信息</h3>
          <dl class="meta-list">
            <div><dt>模型 ID</dt><dd class="mono">{{ selectedModel.id }}</dd></div>
            <div><dt>上下文窗口</dt><dd>{{ formatContext(selectedModel.contextWindow) }}</dd></div>
            <div><dt>可用路由</dt><dd>{{ routeNames().join(' / ') || '未配置' }}</dd></div>
            <div><dt>能力标签</dt><dd>{{ (selectedModel.capabilities ?? []).map(capLabel).join('、') || '未声明' }}</dd></div>
          </dl>
          <div v-if="(selectedModel.routes ?? []).length" class="route-box">
            <div v-for="(r, i) in selectedModel.routes" :key="i" class="route-row">
              <span class="route-name">{{ r.local ? '本地部署' : r.provider }}</span>
              <span class="route-price">{{ (r.price?.inputPerMillion ?? 0) > 0 || (r.price?.outputPerMillion ?? 0) > 0 ? `¥${r.price?.inputPerMillion ?? 0}/¥${r.price?.outputPerMillion ?? 0} 每百万` : '本地 / 免费' }}</span>
            </div>
          </div>
        </template>
        <a-empty v-else description="请选择模型查看元数据" />

        <template v-if="lastMeta">
          <a-divider class="param-divider" />
          <h3 class="param-title">最近一次调用</h3>
          <dl class="meta-list">
            <div><dt>Provider</dt><dd>{{ lastMeta.provider || '—' }}</dd></div>
            <div><dt>首 Token / 总延迟</dt><dd>{{ lastMeta.ttftMs !== undefined ? `${Math.round(lastMeta.ttftMs)} ms / ` : '' }}{{ Math.round(lastMeta.latencyMs ?? 0) }} ms</dd></div>
            <div><dt>Token 用量</dt><dd>{{ lastMeta.promptTokens ?? 0 }} + {{ lastMeta.completionTokens ?? 0 }}</dd></div>
            <div><dt>估算成本</dt><dd>{{ formatCost(lastMeta.totalCost) }}</dd></div>
          </dl>
        </template>
      </aside>
    </div>
  </div>
</template>

<style scoped>
.playground-page { display: flex; flex-direction: column; gap: var(--space-4); }
.pg-header { display: flex; justify-content: space-between; align-items: flex-start; gap: var(--space-4); flex-wrap: wrap; }
.pg-title {
  margin: 0;
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--font-size-3xl);
  font-weight: 700;
  color: var(--mcp-text-strong);
  letter-spacing: -0.01em;
}
.pg-sub { margin: var(--space-1-5) 0 0; font-size: var(--font-size-base); color: var(--mcp-text-soft); }
.pg-banner { margin: 0; }
.pg-shell {
  display: grid;
  grid-template-columns: 256px minmax(0, 1fr) 300px;
  gap: var(--space-4);
  align-items: start;
}
.pg-panel {
  background: var(--mcp-surface);
  border: 1px solid var(--mcp-border);
  border-radius: var(--mcp-radius-xl);
  box-shadow: var(--mcp-shadow-card);
  min-width: 0;
}
.panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-3-5);
  border-bottom: 1px solid var(--mcp-border-soft);
}
.panel-title {
  margin: 0;
  font-size: var(--font-size-base);
  font-weight: 650;
  color: var(--mcp-text-strong);
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-5);
}
.panel-count { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); font-variant-numeric: tabular-nums; }

.model-panel { padding-bottom: var(--space-2); }
.model-search { margin: var(--space-3) var(--space-3) var(--space-2); width: calc(100% - var(--space-6)); }
.model-list { list-style: none; margin: 0; padding: var(--space-1) var(--space-2) var(--space-2); display: flex; flex-direction: column; gap: var(--space-1-5); max-height: 584px; overflow-y: auto; }
.model-item {
  width: 100%;
  display: flex;
  gap: var(--space-2-5);
  text-align: left;
  padding: var(--space-2-5);
  border: 1px solid transparent;
  border-radius: var(--mcp-radius-lg);
  background: transparent;
  color: inherit;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}
.model-item:hover { background: var(--mcp-surface-muted); }
.model-item.active {
  background: var(--mcp-primary-soft);
  border-color: var(--mcp-primary-border-soft);
}
.model-avatar {
  width: 30px;
  height: 30px;
  border-radius: var(--mcp-radius);
  background: var(--mcp-brand-gradient);
  color: var(--mcp-white);
  font-size: var(--font-size-base);
  font-weight: 700;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}
.model-info { display: flex; flex-direction: column; gap: var(--space-1); min-width: 0; flex: 1; }
.model-name { font-size: var(--font-size-base); font-weight: 600; color: var(--mcp-text-strong); overflow-wrap: anywhere; }
.model-desc { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); line-height: 1.5; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.model-tags { display: flex; flex-wrap: wrap; gap: var(--space-1); }
.mini-tag {
  font-size: var(--font-size-3xs);
  padding: 0 var(--space-1-5);
  line-height: 1.6;
  border-radius: var(--mcp-radius-pill);
  background: var(--mcp-indigo-soft);
  color: var(--mcp-indigo);
}
.panel-state {
  padding: var(--space-4);
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  align-items: center;
}
.skeleton-item { pointer-events: none; flex-direction: column; }
.skeleton-line { height: 10px; border-radius: var(--mcp-radius-pill); background: var(--mcp-surface-hover); animation: pulse 1.2s ease-in-out infinite alternate; }
.skeleton-line.w-70 { width: 70%; }
.skeleton-line.w-90 { width: 90%; }
@keyframes pulse { from { opacity: 0.55; } to { opacity: 1; } }

.chat-panel {
  display: flex;
  flex-direction: column;
  height: clamp(480px, calc(100vh - var(--mcp-topbar-h) - 170px), 820px);
}
.chat-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--mcp-border-soft);
  background: var(--mcp-surface-glass);
}
.chat-model-info { display: flex; flex-direction: column; gap: var(--space-0-5); min-width: 0; }
.chat-model-name { font-family: var(--font-mono); font-size: var(--font-size-md); font-weight: 650; color: var(--mcp-text-strong); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.chat-model-sub { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.chat-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: var(--space-5);
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  background: var(--mcp-surface-muted);
}
.chat-empty {
  margin: auto;
  max-width: 480px;
  text-align: center;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-6) var(--space-4);
}
.chat-empty-icon {
  width: 56px;
  height: 56px;
  border-radius: var(--mcp-radius-xl);
  background: var(--mcp-brand-gradient);
  color: var(--mcp-white);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: var(--font-size-26);
  box-shadow: var(--mcp-shadow-float);
}
.chat-empty-title { margin: var(--space-1) 0 0; font-size: var(--font-size-lg); font-weight: 650; color: var(--mcp-text-strong); }
.chat-empty-desc { margin: 0; font-size: var(--font-size-base); color: var(--mcp-text-soft); line-height: 1.7; }
.chat-empty-chips { display: flex; flex-wrap: wrap; justify-content: center; gap: var(--space-1-5); margin-top: var(--space-1); }
.info-chip {
  font-size: var(--font-size-2xs);
  line-height: 1.6;
  padding: 0 var(--space-2-5);
  border-radius: var(--mcp-radius-pill);
  border: 1px solid var(--mcp-border);
  background: var(--mcp-surface);
  color: var(--mcp-text-secondary);
}
.info-chip.local { background: var(--mcp-success-soft); border-color: var(--mcp-success-border); color: var(--mcp-success-text); }

.chat-row { display: flex; gap: var(--space-2-5); align-items: flex-start; max-width: 100%; }
.chat-row.user { flex-direction: row-reverse; }
.chat-avatar {
  width: 30px;
  height: 30px;
  border-radius: var(--mcp-radius);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: var(--font-size-2xs);
  font-weight: 700;
  flex-shrink: 0;
}
.chat-row.user .chat-avatar { background: var(--mcp-primary); color: var(--mcp-white); }
.chat-row.assistant .chat-avatar { background: var(--mcp-brand-gradient); color: var(--mcp-white); }
.bubble {
  max-width: min(84%, 720px);
  min-width: 0;
  border-radius: var(--mcp-radius-xl);
  padding: var(--space-3) var(--space-3-5);
  font-size: var(--font-size-md);
  line-height: 1.7;
}
.bubble.user {
  background: var(--mcp-chat-user-bg);
  border: 1px solid var(--mcp-chat-user-border);
  color: var(--mcp-text-strong);
  border-top-right-radius: var(--mcp-radius);
}
.bubble.assistant {
  background: var(--mcp-chat-assistant-bg);
  border: 1px solid var(--mcp-border);
  color: var(--mcp-text);
  border-top-left-radius: var(--mcp-radius);
  box-shadow: var(--shadow-1);
}
.bubble.typing { display: inline-flex; align-items: center; gap: var(--space-2); color: var(--mcp-text-soft); font-size: var(--font-size-base); }
.bubble-text { white-space: pre-wrap; overflow-wrap: anywhere; }
.bubble-text + .bubble-text { margin-top: var(--space-2); }
.bubble-text.muted { color: var(--mcp-text-muted); }
.code-block {
  margin: var(--space-2) 0;
  padding: 0;
  width: 100%;
  max-width: 100%;
  border-radius: var(--mcp-radius-lg);
  overflow: hidden;
  background: var(--mcp-code-header-bg);
  color: var(--mcp-code-text);
  border: 1px solid var(--mcp-code-border);
  font-family: var(--font-mono);
  font-size: var(--font-size-xs);
  line-height: 1.65;
  text-align: left;
  box-sizing: border-box;
}
.code-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-1-5) var(--space-3);
  background: var(--mcp-canvas);
  border-bottom: 1px solid var(--mcp-code-border);
  font-size: var(--font-size-2xs);
  color: var(--mcp-border-strong);
}
.code-lang { flex-shrink: 0; }
.code-actions { display: inline-flex; align-items: center; gap: var(--space-2); min-width: 0; }
.code-scroll-hint { color: var(--mcp-text-muted); font-size: var(--font-size-2xs); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.code-copy, .meta-copy {
  border: none;
  background: transparent;
  color: inherit;
  cursor: pointer;
  font-size: inherit;
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  padding: 0;
  flex-shrink: 0;
}
.code-copy:hover { color: var(--mcp-white); }
.code-body {
  margin: 0;
  max-width: 100%;
  max-height: min(360px, 46vh);
  overflow: auto;
  overscroll-behavior: auto;
  -webkit-overflow-scrolling: touch;
  font-family: inherit;
  font-size: inherit;
  line-height: inherit;
  white-space: pre;
  tab-size: 4;
  scrollbar-width: thin;
  scrollbar-color: rgba(148, 163, 184, 0.55) transparent;
}
.code-body::-webkit-scrollbar { width: 8px; height: 8px; }
.code-body::-webkit-scrollbar-track { background: transparent; }
.code-body::-webkit-scrollbar-thumb { background: rgba(148, 163, 184, 0.55); border-radius: 999px; }
.code-body::-webkit-scrollbar-thumb:hover { background: rgba(148, 163, 184, 0.8); }
.code-body code { display: block; width: max-content; min-width: 100%; padding: var(--space-3); box-sizing: border-box; font-family: inherit; white-space: pre; }
.bubble-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1-5) var(--space-3);
  margin-top: var(--space-3);
  padding-top: var(--space-2);
  border-top: 1px dashed var(--mcp-border);
  font-size: var(--font-size-2xs);
  color: var(--mcp-text-muted);
}
.meta-copy { color: var(--mcp-primary); font-weight: 600; }
.meta-copy:hover { color: var(--mcp-primary-hover); }
.chat-error { display: flex; flex-direction: column; align-items: flex-start; gap: var(--space-2); }
.chat-error :deep(.ant-alert) { width: 100%; }

.composer {
  border-top: 1px solid var(--mcp-border-soft);
  padding: var(--space-3) var(--space-4);
  background: var(--mcp-surface);
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}
.composer-foot { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); flex-wrap: wrap; }
.composer-hint { font-size: var(--font-size-2xs); color: var(--mcp-text-muted); }

.param-panel { padding-bottom: var(--space-4); }
.param-group { padding: var(--space-3) var(--space-3-5) 0; display: flex; flex-direction: column; gap: var(--space-1-5); }
.param-label { display: flex; justify-content: space-between; align-items: center; font-size: var(--font-size-xs); font-weight: 600; color: var(--mcp-text-secondary); }
.param-label span { font-family: var(--font-mono); font-weight: 600; color: var(--mcp-primary); }
.param-number { width: 100%; }
.param-divider { margin: var(--space-3) 0; }
.param-title { margin: 0; padding: 0 var(--space-3-5) var(--space-2); font-size: var(--font-size-xs); font-weight: 650; color: var(--mcp-text-secondary); text-transform: uppercase; letter-spacing: 0.04em; }
.meta-list { margin: 0; padding: 0 var(--space-3-5); display: flex; flex-direction: column; gap: var(--space-2); }
.meta-list > div { display: flex; justify-content: space-between; gap: var(--space-3); font-size: var(--font-size-xs); }
.meta-list dt { color: var(--mcp-text-muted); flex-shrink: 0; }
.meta-list dd { margin: 0; color: var(--mcp-text-strong); font-weight: 600; text-align: right; overflow-wrap: anywhere; }
.meta-list dd.mono { font-family: var(--font-mono); }
.route-box { margin: var(--space-3) var(--space-3-5) 0; padding: var(--space-2-5); border-radius: var(--mcp-radius); background: var(--mcp-surface-muted); border: 1px solid var(--mcp-border-soft); display: flex; flex-direction: column; gap: var(--space-1-5); }
.route-row { display: flex; justify-content: space-between; gap: var(--space-2); font-size: var(--font-size-2xs); }
.route-name { color: var(--mcp-text-secondary); font-weight: 600; }
.route-price { color: var(--mcp-text-muted); text-align: right; }

@media (max-width: 1180px) {
  .pg-shell { grid-template-columns: 224px minmax(0, 1fr); }
  .param-panel { grid-column: 1 / -1; }
  .model-list { max-height: 420px; }
  .chat-panel { height: 620px; }
}
@media (max-width: 820px) {
  .pg-shell { grid-template-columns: 1fr; }
  .model-list { flex-direction: row; overflow-x: auto; max-height: none; padding: var(--space-2) var(--space-3) var(--space-3); }
  .model-list li { min-width: 220px; flex: 0 0 220px; }
  .chat-panel { height: 560px; }
  .bubble { max-width: 90%; }
  .chat-scroll { padding: var(--space-3); }
}
@media (prefers-reduced-motion: reduce) {
  .skeleton-line { animation: none; }
}

.reasoning-block {
  margin-bottom: var(--space-2-5);
  padding: var(--space-2-5) var(--space-3);
  border: 1px dashed var(--mcp-border);
  border-radius: var(--mcp-radius-lg);
  background: var(--mcp-surface-muted);
}
.reasoning-summary {
  cursor: pointer;
  font-size: var(--font-size-xs);
  font-weight: 600;
  color: var(--mcp-text-soft);
  user-select: none;
}
.reasoning-text {
  margin-top: var(--space-2);
  font-size: var(--font-size-xs);
  line-height: 1.7;
  color: var(--mcp-text-soft);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.stream-cursor {
  display: inline-block;
  width: 8px;
  height: 1.05em;
  margin-left: 2px;
  vertical-align: text-bottom;
  border-radius: 2px;
  background: var(--mcp-primary);
  animation: blink-cursor 0.9s steps(2, start) infinite;
}
@keyframes blink-cursor { to { visibility: hidden; } }
.streaming-wait { display: inline-flex; align-items: center; gap: var(--space-1-5); }
.streaming-note {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-5);
  margin-top: var(--space-2);
  font-size: var(--font-size-2xs);
  color: var(--mcp-text-muted);
}
.stream-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--mcp-primary);
  animation: pulse-dot 1s ease-in-out infinite alternate;
}
@keyframes pulse-dot { from { opacity: 0.35; } to { opacity: 1; } }
.bubble-note {
  margin-top: var(--space-2);
  font-size: var(--font-size-2xs);
  color: var(--mcp-warning);
}
</style>