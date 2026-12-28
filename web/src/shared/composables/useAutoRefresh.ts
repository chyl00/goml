import { getCurrentScope, onScopeDispose, watch, type WatchSource } from 'vue'

// 列表自动刷新：存在非终态任务时按固定间隔静默拉取，终态/页面不可见时停止，
// 组件卸载（或 effectScope 销毁）自动清理定时器与监听。
export function useAutoRefresh(
  source: WatchSource,
  shouldRun: () => boolean,
  task: () => Promise<unknown> | unknown,
  intervalMs = 4000,
) {
  let timer: ReturnType<typeof setTimeout> | null = null
  let running = false
  let stopped = false

  function clear() {
    if (timer) {
      clearTimeout(timer)
      timer = null
    }
  }

  function hidden() {
    return typeof document !== 'undefined' && document.visibilityState === 'hidden'
  }

  function schedule() {
    clear()
    if (stopped || running || hidden() || !shouldRun()) return
    timer = setTimeout(tick, intervalMs)
  }

  async function tick() {
    timer = null
    if (stopped || hidden() || !shouldRun()) return
    running = true
    try {
      await task()
    } finally {
      running = false
      schedule()
    }
  }

  function onVisibility() {
    if (hidden()) clear()
    else schedule()
  }

  watch(source, schedule, { immediate: true })
  if (typeof document !== 'undefined') document.addEventListener('visibilitychange', onVisibility)

  function stop() {
    stopped = true
    clear()
    if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', onVisibility)
  }

  if (getCurrentScope()) onScopeDispose(stop)

  return { stop, schedule }
}