import { describe, expect, it } from 'vitest'
import { MENU, filterMenuByPermissions, firstAccessiblePath, flattenMenu, type MenuPerm } from './permission'

const allow = (...keys: string[]) => (p: string) => keys.includes(p)

describe('permission menu helpers', () => {
  it('flattenMenu 保留权限码与分组信息', () => {
    const flat = flattenMenu(MENU)
    expect(flat.length).toBeGreaterThan(10)
    const users = flat.find((x) => x.key === 'users')
    expect(users?.permission).toBe('users:view')
    expect(users?.groupLabel).toBe('系统管理')
    expect(flat.find((x) => x.key === 'dashboard')?.permission).toBe('dashboard:view')
    expect(flat.find((x) => x.key === 'evaluations')?.permission).toBe('gateway:view')
  })

  it('filterMenuByPermissions 仅保留有权限的菜单，分组无子项时整体隐藏', () => {
    const filtered = filterMenuByPermissions(MENU, allow('dashboard:view', 'tasks:view'))
    expect(filtered.map((m) => m.key)).toEqual(['dashboard', 'compute'])
    expect(filtered[1].children?.map((c) => c.key)).toEqual(['tasks'])
  })

  it('filterMenuByPermissions 对空权限返回空菜单', () => {
    expect(filterMenuByPermissions(MENU, () => false)).toEqual([])
  })

  it('firstAccessiblePath 返回首个可访问菜单的绝对路径', () => {
    const can = allow('tasks:view')
    expect(firstAccessiblePath(MENU, can)).toBe('/tasks')
    expect(firstAccessiblePath(MENU, allow('roles:view'))).toBe('/roles')
  })

  it('firstAccessiblePath 无任何权限时返回空字符串', () => {
    expect(firstAccessiblePath(MENU, () => false)).toBe('')
  })

  it('菜单节点都声明了权限码，避免未授权菜单被渲染', () => {
    const flat = flattenMenu(MENU as MenuPerm[])
    for (const item of flat) {
      expect(item.permission, `menu ${item.key} missing permission`).toBeTruthy()
    }
  })
})