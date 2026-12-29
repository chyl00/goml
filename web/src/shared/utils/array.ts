/** asArray 将后端可能返回的 null/undefined 列表规范化为数组，避免页面直接访问 .length/[0] 崩溃。 */
export function asArray<T>(value: T[] | null | undefined): T[] {
  return Array.isArray(value) ? value : []
}
