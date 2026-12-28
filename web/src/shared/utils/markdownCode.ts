export interface AnswerSegment {
  type: 'text' | 'code'
  lang?: string
  content: string
}

/**
 * splitCodeSegments 将 Markdown 回答拆分为文本段与 ``` 代码块段，便于前端渲染代码块操作按钮。
 * 未闭合的代码围栏按普通文本处理。
 */
export function splitCodeSegments(input: string): AnswerSegment[] {
  const text = input ?? ''
  const fence = /```([A-Za-z0-9_+-]*)[ \t]*\n?([\s\S]*?)```/g
  const segments: AnswerSegment[] = []
  let last = 0
  let m: RegExpExecArray | null
  while ((m = fence.exec(text)) !== null) {
    if (m.index > last) {
      const before = text.slice(last, m.index).trim()
      if (before) segments.push({ type: 'text', content: before })
    }
    segments.push({ type: 'code', lang: m[1] || undefined, content: m[2].replace(/\n$/, '') })
    last = m.index + m[0].length
  }
  if (last < text.length) {
    const rest = text.slice(last).trim()
    if (rest) segments.push({ type: 'text', content: rest })
  }
  if (segments.length === 0 && text.trim()) {
    segments.push({ type: 'text', content: text.trim() })
  }
  return segments
}

export function extractCodeBlocks(input: string): string[] {
  return splitCodeSegments(input).filter((s) => s.type === 'code').map((s) => s.content)
}