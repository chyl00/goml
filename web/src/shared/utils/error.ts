// 统一错误文案提取：优先使用 ApiError（含数值 code + message）的 message，
// 其余异常回退调用方给定文案，保持与原有 `e instanceof ApiError ? e.message : fallback` 语义一致，
// 同时避免 utils 层反向依赖 api/client（防止公共层循环依赖）。
export function getErrorMessage(err: unknown, fallback = '操作失败'): string {
  if (err && typeof err === 'object') {
    const e = err as { code?: unknown; message?: unknown }
    if (typeof e.code === 'number' && typeof e.message === 'string' && e.message.trim()) {
      return e.message
    }
  }
  return fallback
}