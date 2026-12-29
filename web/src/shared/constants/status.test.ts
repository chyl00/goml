import { describe, expect, it } from 'vitest'
import { isTerminalPhase, statusColor, statusLabel } from './status'

describe('status constants', () => {
  it('映射前后端状态色并兜底 default（不再包含不存在的 Ready/Creating/Draft）', () => {
    expect(statusColor('Running')).toBe('processing')
    expect(statusColor('Degraded')).toBe('warning')
    expect(statusColor('completed')).toBe('success')
    expect(statusColor('cancelled')).toBe('default')
    expect(statusColor('Ready')).toBe('default')
    expect(statusColor('Unknown')).toBe('default')
    expect(statusColor('')).toBe('default')
  })

  it('中文状态名覆盖小写终态', () => {
    expect(statusLabel('Running')).toBe('运行中')
    expect(statusLabel('completed')).toBe('已完成')
    expect(statusLabel('cancelled')).toBe('已取消')
    expect(statusLabel('custom-phase')).toBe('custom-phase')
  })

  it('终态判定覆盖 PascalCase 与小写终态', () => {
    for (const p of ['Succeeded', 'Failed', 'Cancelled', 'TimedOut', 'completed', 'failed', 'cancelled', 'canceled']) {
      expect(isTerminalPhase(p)).toBe(true)
    }
    for (const p of ['Pending', 'Queued', 'Blocked', 'Running', 'running', 'pending', undefined]) {
      expect(isTerminalPhase(p)).toBe(false)
    }
  })
})
