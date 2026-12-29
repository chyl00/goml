// JSON 文本字段解析：表单里的 JSON 文本域统一走这里，避免裸 JSON.parse 导致提交崩溃。
// 空串返回 fallback；非法 JSON 抛出可读错误，由 withSubmit 统一 toast。
export function parseJsonField(text: string, fallback: unknown = {}): unknown {
  if (!text.trim()) return fallback
  try {
    return JSON.parse(text)
  } catch {
    throw new Error('JSON 格式错误，请检查输入')
  }
}


/** 宽松解析对象字段：兼容 JSON 字符串、已解析对象与空值，异常返回空对象。 */
export function parseObject(value: unknown): Record<string, unknown> {
  if (!value) return {}
  if (typeof value === 'string') {
    try {
      const parsed = JSON.parse(value)
      return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? (parsed as Record<string, unknown>) : {}
    } catch {
      return {}
    }
  }
  return typeof value === 'object' && !Array.isArray(value) ? (value as Record<string, unknown>) : {}
}
