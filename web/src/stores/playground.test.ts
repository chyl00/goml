import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import {
  MAX_PERSISTED_MESSAGES,
  playgroundStorageKey,
  sanitizeMessages,
  usePlaygroundStore,
  type PlaygroundChatMessage,
} from './playground'

class MemoryStorage {
  private data = new Map<string, string>()
  getItem(key: string): string | null {
    return this.data.has(key) ? this.data.get(key)! : null
  }
  setItem(key: string, value: string): void {
    this.data.set(key, value)
  }
  removeItem(key: string): void {
    this.data.delete(key)
  }
  clear(): void {
    this.data.clear()
  }
  key(index: number): string | null {
    return Array.from(this.data.keys())[index] ?? null
  }
  get length(): number {
    return this.data.size
  }
}

let storage: MemoryStorage

beforeEach(() => {
  storage = new MemoryStorage()
  Object.defineProperty(globalThis, 'sessionStorage', { value: storage, configurable: true })
  setActivePinia(createPinia())
})

afterEach(() => {
  delete (globalThis as { sessionStorage?: Storage }).sessionStorage
})

describe('sanitizeMessages', () => {
  it('strip streaming messages and keeps recent N messages', () => {
    const list: PlaygroundChatMessage[] = []
    for (let i = 0; i < MAX_PERSISTED_MESSAGES + 10; i += 1) {
      list.push({ id: `m-${i}`, role: i % 2 === 0 ? 'user' : 'assistant', content: `内容 ${i}` })
    }
    list.push({ id: 'streaming', role: 'assistant', content: '临时', streaming: true })
    const out = sanitizeMessages(list)
    expect(out).toHaveLength(MAX_PERSISTED_MESSAGES)
    expect(out[0].id).toBe('m-10')
    expect(out.some((m) => m.id === 'streaming')).toBe(false)
  })

  it('caps total characters from newest messages', () => {
    const out = sanitizeMessages(
      [
        { id: 'old', role: 'user', content: 'a'.repeat(80) },
        { id: 'new', role: 'assistant', content: 'b'.repeat(80) },
      ],
      10,
      100,
    )
    expect(out.map((m) => m.id)).toEqual(['new'])
    expect(out[0].content).toHaveLength(80)
  })
})

describe('usePlaygroundStore', () => {
  it('persists conversations, selected model and params per user in sessionStorage', () => {
    const store = usePlaygroundStore()
    store.hydrate('alice')
    store.selectModel('qwen-7b')
    store.params.temperature = 0.3
    store.params.maxTokens = 1024
    store.params.systemPrompt = '你是严谨的助手'
    store.setMessages('qwen-7b', [
      { id: 'u1', role: 'user', content: '你好' },
      { id: 'a1', role: 'assistant', content: '你好，有什么可以帮你？' },
    ])
    store.flushPersist()
    expect(storage.getItem(playgroundStorageKey('alice'))).toContain('qwen-7b')

    setActivePinia(createPinia())
    const restored = usePlaygroundStore()
    restored.hydrate('alice')
    expect(restored.selectedModelId).toBe('qwen-7b')
    expect(restored.params.temperature).toBe(0.3)
    expect(restored.params.maxTokens).toBe(1024)
    expect(restored.params.systemPrompt).toBe('你是严谨的助手')
    expect(restored.messagesFor('qwen-7b').map((m) => m.content)).toEqual(['你好', '你好，有什么可以帮你？'])
  })

  it('isolates different users and clears model conversation persistently', () => {
    const store = usePlaygroundStore()
    store.hydrate('alice')
    store.selectModel('qwen-7b')
    store.setMessages('qwen-7b', [{ id: 'u1', role: 'user', content: 'alice 的消息' }])
    store.flushPersist()

    store.hydrate('bob')
    expect(store.messagesFor('qwen-7b')).toEqual([])
    expect(storage.getItem(playgroundStorageKey('bob'))).toBeNull()

    store.selectModel('qwen-7b')
    store.setMessages('qwen-7b', [{ id: 'u2', role: 'user', content: 'bob 的消息' }])
    store.clearConversation('qwen-7b')
    expect(store.messagesFor('qwen-7b')).toEqual([])
    expect(storage.getItem(playgroundStorageKey('bob'))).toContain('"conversations":{"qwen-7b":[]}')
    expect(storage.getItem(playgroundStorageKey('alice'))).toContain('alice 的消息')
  })
})
