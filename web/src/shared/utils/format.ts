// 展示层通用格式化：表格列表/JSON 单元格/时间统一处理，避免视图内重复分支与原始 ISO 直出。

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

function pad2(value: number): string {
  return String(value).padStart(2, '0')
}

function parseDate(value?: string | number | Date | null): Date | null {
  if (value == null || value === '') return null
  const date = value instanceof Date ? value : new Date(value)
  return Number.isNaN(date.getTime()) ? null : date
}

export interface DateTimeOptions {
  /** 是否显示秒，默认 false（列表统一到分钟） */
  seconds?: boolean
  /** 是否显示年份，默认 true */
  year?: boolean
  /** 无法解析时的兜底文案 */
  fallback?: string
}

/** 本地时区日期时间：YYYY-MM-DD HH:mm(:ss)，无法解析时返回兜底值或原字符串。 */
export function formatDateTime(value?: string | number | Date | null, options: DateTimeOptions = {}): string {
  const { seconds = false, year = true, fallback } = options
  if (value == null || value === '') return fallback ?? '—'
  const date = parseDate(value)
  if (!date) return fallback ?? String(value)
  const datePart = `${year ? `${date.getFullYear()}-` : ''}${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}`
  const timePart = `${pad2(date.getHours())}:${pad2(date.getMinutes())}${seconds ? `:${pad2(date.getSeconds())}` : ''}`
  return `${datePart} ${timePart}`
}

/** 绝对时间完整标题（用于 tooltip），包含秒。 */
export function formatDateTimeTitle(value?: string | number | Date | null): string {
  return formatDateTime(value, { seconds: true, fallback: '' })
}

/** 相对时间：刚刚 / N 分钟前 / N 小时前 / N 天前 / 具体日期。 */
export function formatRelativeTime(value?: string | number | Date | null): string {
  if (value == null || value === '') return '—'
  const date = parseDate(value)
  if (!date) return String(value)
  const diff = Date.now() - date.getTime()
  if (diff < 0) return formatDateTime(date)
  const minute = 60_000
  if (diff < minute) return '刚刚'
  if (diff < 60 * minute) return `${Math.floor(diff / minute)} 分钟前`
  if (diff < 24 * 60 * minute) return `${Math.floor(diff / (60 * minute))} 小时前`
  if (diff < 7 * 24 * 60 * minute) return `${Math.floor(diff / (24 * 60 * minute))} 天前`
  return formatDateTime(date, { year: date.getFullYear() !== new Date().getFullYear() })
}