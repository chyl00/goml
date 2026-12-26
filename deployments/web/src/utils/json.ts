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
