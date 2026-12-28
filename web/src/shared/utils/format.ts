// 展示层通用格式化：表格列表/JSON 单元格统一处理，避免视图内重复 Array.isArray/JSON.stringify 分支。

export function joinList(value: unknown, sep = ', '): string {
  if (Array.isArray(value)) return value.join(sep)
  if (value == null) return ''
  return String(value)
}

export function formatJsonCell(value: unknown, fallback = ''): string {
  if (value == null || value === '') return fallback
  if (typeof value === 'string') return value
  try {
    return JSON.stringify(value)
  } catch {
    return fallback
  }
}