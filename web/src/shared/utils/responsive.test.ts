import { describe, expect, it } from 'vitest'
import { BREAKPOINTS, clampToViewport, parseWidth, viewportMode } from './responsive'

describe('responsive utils', () => {
  it('maps mainstream device widths to viewport modes', () => {
    expect(viewportMode(1920)).toBe('desktop')
    expect(viewportMode(1440)).toBe('desktop')
    expect(viewportMode(1366)).toBe('desktop')
    expect(viewportMode(1025)).toBe('desktop')
    expect(viewportMode(1024)).toBe('tablet')
    expect(viewportMode(769)).toBe('tablet')
    expect(viewportMode(768)).toBe('mobile')
    expect(viewportMode(375)).toBe('mobile')
    expect(BREAKPOINTS.tablet).toBe(1024)
  })

  it('clamps modal width to viewport with gutter', () => {
    expect(clampToViewport(940, 1440)).toBe(940)
    expect(clampToViewport(940, 768)).toBe(720)
    expect(clampToViewport(560, 375, 16)).toBe(343)
    expect(clampToViewport(560, 320, 16)).toBe(288)
    expect(clampToViewport(560, 200, 16)).toBe(240)
    expect(clampToViewport(200, 320, 16)).toBe(200)
  })

  it('parses numeric and px width values with fallback', () => {
    expect(parseWidth(840)).toBe(840)
    expect(parseWidth('720px')).toBe(720)
    expect(parseWidth('560')).toBe(560)
    expect(parseWidth(undefined)).toBe(560)
    expect(parseWidth('bad', 480)).toBe(480)
  })
})