export interface ClipboardDeps {
  secureContext: boolean
  clipboard?: { writeText(text: string): Promise<void> }
  fallbackCopy: (text: string) => boolean
}

/**
 * defaultFallbackCopy 在非安全上下文（HTTP 内网访问）使用隐藏 textarea + execCommand 兜底。
 * 必须在用户点击的同步调用栈内执行，避免丢失浏览器用户手势授权。
 */
export function defaultFallbackCopy(text: string): boolean {
  if (typeof document === 'undefined' || !document.body) return false
  const textarea = document.createElement('textarea')
  textarea.value = text
  textarea.setAttribute('readonly', '')
  textarea.style.position = 'fixed'
  textarea.style.top = '0'
  textarea.style.left = '0'
  textarea.style.width = '1px'
  textarea.style.height = '1px'
  textarea.style.padding = '0'
  textarea.style.border = '0'
  textarea.style.opacity = '0'
  textarea.style.pointerEvents = 'none'
  const activeElement = document.activeElement as HTMLElement | null
  document.body.appendChild(textarea)
  try {
    textarea.focus()
    textarea.select()
    textarea.setSelectionRange(0, text.length)
    return document.execCommand('copy')
  } catch {
    return false
  } finally {
    textarea.remove()
    activeElement?.focus?.()
  }
}

/**
 * copyToClipboard 优先使用 Clipboard API；非 HTTPS/权限拒绝时自动降级为 execCommand。
 */
export async function copyToClipboard(text: string, deps: Partial<ClipboardDeps> = {}): Promise<boolean> {
  const secureContext = deps.secureContext ?? (typeof window !== 'undefined' && Boolean(window.isSecureContext))
  const clipboard = deps.clipboard ?? (typeof navigator !== 'undefined' ? navigator.clipboard : undefined)
  const fallbackCopy = deps.fallbackCopy ?? defaultFallbackCopy
  if (secureContext && clipboard?.writeText) {
    try {
      await clipboard.writeText(text)
      return true
    } catch {
      // 权限被拒绝或浏览器限制时继续走兜底复制
    }
  }
  return fallbackCopy(text)
}
