// 响应式断点与弹窗宽度工具：与 styles/global.css 中的 @media 断点保持一致。
// 断点约定：桌面 ≥1025（1366/1440/1920），平板 769-1024，移动 ≤768。
export const BREAKPOINTS = {
  mobile: 768,
  tablet: 1024,
  wide: 1440,
} as const

export type ViewportMode = 'mobile' | 'tablet' | 'desktop'

export function viewportMode(width: number): ViewportMode {
  if (width <= BREAKPOINTS.mobile) return 'mobile'
  if (width <= BREAKPOINTS.tablet) return 'tablet'
  return 'desktop'
}

// 将目标宽度限制在当前视口内（保留两侧安全边距），避免移动端弹窗/抽屉溢出。
export function clampToViewport(desired: number, viewportWidth: number, gutter = 24): number {
  const max = Math.max(240, viewportWidth - gutter * 2)
  return Math.min(desired, max)
}

// 解析形如 "720px" / "560" 的宽度值为数值，非法值回退 fallback。
export function parseWidth(value: string | number | undefined, fallback = 560): number {
  if (typeof value === 'number' && Number.isFinite(value)) return value
  if (typeof value === 'string') {
    const n = Number.parseFloat(value)
    if (Number.isFinite(n)) return n
  }
  return fallback
}