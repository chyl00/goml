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
