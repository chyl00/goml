// 统一状态色、中文状态名与终态判定：覆盖任务/训练/推理/流水线/导出等所有状态枚举。
// 单一事实源：视图与 StatusTag 不再各自维护 phaseColor/statusColor 映射。

export const STATUS_COLORS: Record<string, string> = {
  // 任务 / 训练 / 流水线（PascalCase）
  Pending: 'default',
  Queued: 'processing',
  Blocked: 'warning',
  Running: 'processing',
  Succeeded: 'success',
  Failed: 'error',
  Cancelled: 'default',
  TimedOut: 'warning',
  // 推理服务（后端枚举：Pending / Running / Degraded / Failed）
  Degraded: 'warning',
  // 导出 / IDE 实验运行（小写状态）
  pending: 'default',
  running: 'processing',
  completed: 'success',
  failed: 'error',
  cancelled: 'default',
  canceled: 'default',
}

export const STATUS_LABELS: Record<string, string> = {
  Pending: '等待中',
  Queued: '排队中',
  Blocked: '已阻塞',
  Running: '运行中',
  Succeeded: '已成功',
  Failed: '失败',
  Cancelled: '已取消',
  TimedOut: '已超时',
  Degraded: '降级',
  pending: '等待中',
  running: '运行中',
  completed: '已完成',
  failed: '失败',
  cancelled: '已取消',
  canceled: '已取消',
}

// 同时覆盖 PascalCase 与后端导出/实验运行使用的小写终态，避免各视图重复手写判断。
export const TERMINAL_PHASES = new Set([
  'Succeeded', 'Failed', 'Cancelled', 'TimedOut',
  'completed', 'failed', 'cancelled', 'canceled',
])

export function statusColor(status?: string | null): string {
  if (!status) return 'default'
  return STATUS_COLORS[status] ?? 'default'
}

export function statusLabel(status?: string | null): string {
  if (!status) return '—'
  return STATUS_LABELS[status] ?? status
}

export const ARCHIVE_STATUS_LABELS: Record<string, string> = {
  archived: '已归档',
  external: '外部权重',
  missing: '权重缺失',
}

export function archiveStatusLabel(status?: string | null): string {
  if (!status) return '—'
  return ARCHIVE_STATUS_LABELS[status] ?? status
}

export function isTerminalPhase(phase?: string | null): boolean {
  return !!phase && TERMINAL_PHASES.has(phase)
}
