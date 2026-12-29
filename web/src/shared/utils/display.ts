// 展示层共享映射：能力标签、上下文长度、成本与下拉过滤，避免各视图重复定义出现口径漂移。

export const MODEL_CAPABILITY_LABELS: Record<string, string> = {
  chat: '对话',
  completion: '文本生成',
  reasoning: '深度推理',
  embedding: '向量',
  vision: '视觉理解',
  code: '代码',
  tools: '工具调用',
}

export function capLabel(cap: string): string {
  return MODEL_CAPABILITY_LABELS[cap] ?? cap
}

export function formatContext(tokens?: number): string {
  if (!tokens) return '未声明'
  if (tokens >= 1024 && tokens % 1024 === 0) return `${tokens / 1024}K`
  if (tokens >= 1000) return `${Math.round(tokens / 100) / 10}K`
  return String(tokens)
}

export function formatCost(cost?: number): string {
  if (cost === undefined || cost === null || Number.isNaN(cost)) return '—'
  if (cost === 0) return '免费'
  return `¥${cost.toFixed(6)}`
}

export function filterLabelOption(input: string, option: { label?: unknown; value?: unknown }): boolean {
  const q = input.trim().toLowerCase()
  if (!q) return true
  return String(option.label ?? '').toLowerCase().includes(q) || String(option.value ?? '').toLowerCase().includes(q)
}

// matchesKeyword 列表页本地关键字检索：不区分大小写，任一字段命中即可。
export function matchesKeyword(keyword: string, ...values: Array<string | number | null | undefined>): boolean {
  const q = keyword.trim().toLowerCase()
  if (!q) return true
  return values.some((v) => v !== null && v !== undefined && String(v).toLowerCase().includes(q))
}

// shortId 缩短过长内部 ID，保留前缀和尾部便于用户辨认；短 ID 原样展示。
export function shortId(id?: string, maxLen = 16): string {
  const value = (id || '').trim()
  if (!value) return ''
  if (value.length <= maxLen) return value
  const head = Math.max(4, maxLen - 5)
  return `${value.slice(0, head)}…${value.slice(-4)}`
}

// recordLabel 高危操作确认文案中的资源标识：主显用户认识的名称，括号附带短 ID。
export function recordLabel(name: string | undefined, id: string | undefined, maxIdLen = 16): string {
  const rawId = (id || '').trim()
  const displayId = shortId(rawId, maxIdLen)
  const displayName = (name || '').trim()
  if (!displayName || displayName === rawId) return displayId ? `「${displayId}」` : ''
  return displayId ? `「${displayName}」（${displayId}）` : `「${displayName}」`
}

export function showTotalText(total: number): string {
  return `共 ${total} 条`
}
