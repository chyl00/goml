import { describe, expect, it } from 'vitest'
import { isTerminalPhase, statusColor } from './status'

describe('status constants', () => {
  it('映射大小写状态色并兜底 default', () => {
    expect(statusColor('Running')).toBe('processing')
    expect(statusColor('completed')).toBe('success')
    expect(statusColor('Ready')).toBe('success')
    expect(statusColor('Unknown')).toBe('default')
    expect(statusColor('')).toBe('default')
  })

  it('终态判定覆盖 Succeeded/Failed/Cancelled/TimedOut', () => {
    for (const p of ['Succeeded', 'Failed', 'Cancelled', 'TimedOut']) {
      expect(isTerminalPhase(p)).toBe(true)
    }
    for (const p of ['Pending', 'Queued', 'Blocked', 'Running', undefined]) {
      expect(isTerminalPhase(p)).toBe(false)
    }
  })
})