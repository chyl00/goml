import { defineStore } from 'pinia'
import { reactive, ref, watch } from 'vue'
import type { PlaygroundResp } from '@/shared/types'

export const MAX_PERSISTED_ROUNDS = 50
export const MAX_PERSISTED_MESSAGES = MAX_PERSISTED_ROUNDS * 2
export const MAX_PERSISTED_CHARS = 200_000
const STORAGE_PREFIX = 'mlp:playground:v1:'
const PERSIST_DEBOUNCE_MS = 250

export interface PlaygroundChatMessage {
  id: string
  role: 'user' | 'assistant'
  content: string
  reasoning?: string
  streaming?: boolean
  stopped?: boolean
  meta?: PlaygroundResp
}

export interface PlaygroundParams {
  temperature: number
  maxTokens: number
  systemPrompt: string
}

export interface PlaygroundPersistedState {
  version: 1
  selectedModelId: string
  params: PlaygroundParams
  conversations: Record<string, PlaygroundChatMessage[]>
}

function defaultParams(): PlaygroundParams {
  return { temperature: 0.7, maxTokens: 512, systemPrompt: '' }
}

export function playgroundStorageKey(username: string): string {
  return `${STORAGE_PREFIX}${username || 'guest'}`
}

function session(): Storage | null {
  try {
    if (typeof window !== 'undefined' && window.sessionStorage) return window.sessionStorage
    const candidate = (globalThis as { sessionStorage?: Storage }).sessionStorage
    return candidate ?? null
  } catch {
    return null
  }
}

// 仅持久化已完成/已中止的纯文本消息：剥离 streaming 标记，按条数与总字符数裁剪，避免 sessionStorage 膨胀。
export function sanitizeMessages(
  input: PlaygroundChatMessage[],
  maxMessages = MAX_PERSISTED_MESSAGES,
  maxChars = MAX_PERSISTED_CHARS,
): PlaygroundChatMessage[] {
  const clean: PlaygroundChatMessage[] = []
  for (const m of input) {
    if (!m || (m.role !== 'user' && m.role !== 'assistant') || typeof m.content !== 'string' || m.streaming) continue
    const item: PlaygroundChatMessage = { id: String(m.id || ''), role: m.role, content: m.content }
    if (m.reasoning) item.reasoning = m.reasoning
    if (m.stopped) item.stopped = true
    if (m.meta) item.meta = m.meta
    clean.push(item)
  }
  const capped = clean.slice(-Math.max(1, maxMessages))
  const out: PlaygroundChatMessage[] = []
  let total = 0
  for (let i = capped.length - 1; i >= 0; i -= 1) {
    const raw = capped[i]
    let size = raw.content.length + (raw.reasoning?.length ?? 0)
    if (size > maxChars) {
      if (out.length > 0) break
      const content = raw.content.slice(0, maxChars)
      out.push({ ...raw, content })
      break
    }
    if (total + size > maxChars && out.length > 0) break
    if (total + size > maxChars) {
      const content = raw.content.slice(0, Math.max(0, maxChars - total))
      out.push({ ...raw, content })
      total = maxChars
      break
    }
    out.push(raw)
    total += size
  }
  return out.reverse()
}

function sanitizeConversations(raw: Record<string, PlaygroundChatMessage[]>): Record<string, PlaygroundChatMessage[]> {
  const out: Record<string, PlaygroundChatMessage[]> = {}
  for (const [modelId, messages] of Object.entries(raw)) {
    if (!modelId || !Array.isArray(messages)) continue
    out[modelId] = sanitizeMessages(messages)
  }
  return out
}

export const usePlaygroundStore = defineStore('playground', () => {
  const selectedModelId = ref('')
  const params = reactive<PlaygroundParams>(defaultParams())
  const conversations = reactive<Record<string, PlaygroundChatMessage[]>>({})
  let activeStorageKey = ''
  let persistTimer: ReturnType<typeof setTimeout> | null = null

  function readPersisted(key: string): PlaygroundPersistedState | null {
    const storage = session()
    if (!storage) return null
    try {
      const raw = storage.getItem(key)
      if (!raw) return null
      const parsed = JSON.parse(raw) as Partial<PlaygroundPersistedState>
      if (!parsed || parsed.version !== 1) return null
      return parsed as PlaygroundPersistedState
    } catch {
      return null
    }
  }

  function hydrate(username: string): void {
    const key = playgroundStorageKey(username)
    if (key === activeStorageKey) return
    if (persistTimer) {
      clearTimeout(persistTimer)
      persistTimer = null
    }
    activeStorageKey = key
    selectedModelId.value = ''
    Object.assign(params, defaultParams())
    for (const modelId of Object.keys(conversations)) delete conversations[modelId]
    const saved = readPersisted(key)
    if (!saved) return
    if (typeof saved.selectedModelId === 'string') selectedModelId.value = saved.selectedModelId
    const savedParams = saved.params
    if (savedParams && typeof savedParams === 'object') {
      if (typeof savedParams.temperature === 'number' && Number.isFinite(savedParams.temperature)) {
        params.temperature = Math.min(2, Math.max(0, savedParams.temperature))
      }
      if (typeof savedParams.maxTokens === 'number' && Number.isFinite(savedParams.maxTokens)) {
        params.maxTokens = Math.min(32768, Math.max(1, Math.round(savedParams.maxTokens)))
      }
      if (typeof savedParams.systemPrompt === 'string') {
        params.systemPrompt = savedParams.systemPrompt.slice(0, 8000)
      }
    }
    if (saved.conversations && typeof saved.conversations === 'object') {
      for (const [modelId, messages] of Object.entries(saved.conversations)) {
        if (Array.isArray(messages)) conversations[modelId] = sanitizeMessages(messages)
      }
    }
    if (selectedModelId.value && !conversations[selectedModelId.value]) {
      conversations[selectedModelId.value] = []
    }
  }

  function flushPersist(): void {
    if (persistTimer) {
      clearTimeout(persistTimer)
      persistTimer = null
    }
    if (!activeStorageKey) return
    const storage = session()
    if (!storage) return
    const payload: PlaygroundPersistedState = {
      version: 1,
      selectedModelId: selectedModelId.value,
      params: { ...params },
      conversations: sanitizeConversations(conversations),
    }
    try {
      storage.setItem(activeStorageKey, JSON.stringify(payload))
      return
    } catch {
      // 配额不足时降级：仅保留最近 20 条消息并截断到 50K 字符，再次失败则静默放弃。
    }
    const reduced: PlaygroundPersistedState = {
      ...payload,
      conversations: Object.fromEntries(
        Object.entries(payload.conversations).map(([modelId, messages]) => [
          modelId,
          sanitizeMessages(messages.slice(-20), 20, 50_000),
        ]),
      ),
    }
    try {
      storage.setItem(activeStorageKey, JSON.stringify(reduced))
    } catch {
      // 浏览器禁用或配额仍不足：忽略持久化失败，不影响当前页面使用。
    }
  }

  function schedulePersist(): void {
    if (!activeStorageKey) return
    if (persistTimer) clearTimeout(persistTimer)
    persistTimer = setTimeout(() => {
      persistTimer = null
      flushPersist()
    }, PERSIST_DEBOUNCE_MS)
  }

  function selectModel(modelId: string): void {
    selectedModelId.value = modelId
    if (modelId && !conversations[modelId]) conversations[modelId] = []
  }

  function messagesFor(modelId: string): PlaygroundChatMessage[] {
    if (!modelId) return []
    return conversations[modelId] ?? []
  }

  function setMessages(modelId: string, messages: PlaygroundChatMessage[]): void {
    if (!modelId) return
    conversations[modelId] = messages
  }

  function clearConversation(modelId: string): void {
    if (!modelId) return
    conversations[modelId] = []
    flushPersist()
  }

  watch(selectedModelId, schedulePersist)
  watch(params, schedulePersist, { deep: true })
  watch(conversations, schedulePersist, { deep: true })

  return {
    selectedModelId,
    params,
    conversations,
    hydrate,
    flushPersist,
    selectModel,
    messagesFor,
    setMessages,
    clearConversation,
  }
})
