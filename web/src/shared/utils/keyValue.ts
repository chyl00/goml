// 表单键值对编辑器与后端 JSON 对象之间的转换与校验。
// 产品原则：环境变量等简单对象用「键 + 值」逐行编辑，不让用户手写 JSON。
export interface KeyValueRow {
  key: string
  value: string
}

export interface RowsToRecordOptions {
  /** 校验键名合法性，例如环境变量名只允许字母/数字/下划线且不以数字开头 */
  validateKey?: (key: string) => boolean
  /** 键名不合法时的提示后缀 */
  keyHint?: string
}

/** 将键值对行转换为 JSON 对象；完全空白的行忽略，缺失/重复/非法键抛出可读错误。 */
export function rowsToRecord(rows: KeyValueRow[], label: string, options: RowsToRecordOptions = {}): Record<string, string> {
  const out: Record<string, string> = {}
  rows.forEach((row, index) => {
    const key = row.key.trim()
    const value = row.value ?? ''
    if (!key && !value.trim()) return
    if (!key) throw new Error(`${label}第 ${index + 1} 行缺少名称`)
    if (options.validateKey && !options.validateKey(key)) {
      throw new Error(`${label}名称「${key}」格式不正确${options.keyHint ? `（${options.keyHint}）` : ''}`)
    }
    if (Object.prototype.hasOwnProperty.call(out, key)) {
      throw new Error(`${label}中存在重复名称「${key}」`)
    }
    out[key] = value
  })
  return out
}

/** 将后端返回的对象转为键值对行；非对象或空值返回空数组。 */
export function recordToRows(value: unknown): KeyValueRow[] {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return []
  return Object.entries(value as Record<string, unknown>).map(([key, v]) => ({
    key,
    value: v === null || v === undefined ? '' : typeof v === 'object' ? JSON.stringify(v) : String(v),
  }))
}

export const ENV_KEY_PATTERN = /^[A-Za-z_][A-Za-z0-9_]*$/
