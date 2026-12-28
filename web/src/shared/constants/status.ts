// 统一状态色与终态判定：覆盖任务/训练/推理/流水线/导出等所有状态枚举。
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
  // 推理服务
  Ready: 'success',
  Creating: 'processing',
  Degraded: 'warning',
  Draft: 'default',
  // 导出 / 小写状态
  pending: 'default',
  running: 'processing',
  completed: 'success',
  failed: 'error',
  cancelled: 'default',
}

export const TERMINAL_PHASES = new Set(['Succeeded', 'Failed', 'Cancelled', 'TimedOut'])

export function statusColor(status?: string | null): string {
  if (!status) return 'default'
  return STATUS_COLORS[status] ?? 'default'
}

export function isTerminalPhase(phase?: string | null): boolean {
  return !!phase && TERMINAL_PHASES.has(phase)
}