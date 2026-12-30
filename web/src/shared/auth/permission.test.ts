import { describe, expect, it } from 'vitest'
import { MENU, filterMenuByPermissions, firstAccessiblePath, flattenMenu, type MenuPerm } from './permission'

const allow = (...keys: string[]) => (p: string) => keys.includes(p)

describe('permission menu helpers', () => {
  it('flattenMenu 保留权限码、分组与分层信息', () => {
    const flat = flattenMenu(MENU)
    expect(flat.length).toBeGreaterThan(10)
    const users = flat.find((x) => x.key === 'users')
    expect(users?.permission).toBe('users:view')
    expect(users?.groupLabel).toBe('系统管理')
    expect(users?.tier).toBe('core')
    expect(flat.find((x) => x.key === 'dashboard')?.permission).toBe('dashboard:view')
    expect(flat.find((x) => x.key === 'evaluations')?.permission).toBe('gateway:view')
    expect(flat.find((x) => x.key === 'evaluations')?.groupLabel).toBe('扩展模块')
    expect(flat.find((x) => x.key === 'evaluations')?.tier).toBe('extension')
  })

  it('filterMenuByPermissions 仅保留有权限的菜单，分组无子项时整体隐藏', () => {
    const filtered = filterMenuByPermissions(MENU, allow('dashboard:view', 'tasks:view'))
    expect(filtered.map((m) => m.key)).toEqual(['dashboard', 'extensions'])
    expect(filtered[1].children?.map((c) => c.key)).toEqual(['tasks'])
    expect(filtered[1].tier).toBe('extension')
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

  it('核心流程围绕北极星链路收敛，扩展模块保留但不抢占主流程', () => {
    const flat = flattenMenu(MENU)
    expect(MENU.find((m) => m.key === 'workflow')?.children?.map((c) => c.key)).toEqual([
      'datasets', 'training', 'model-versions', 'inference', 'api-keys', 'gateway',
    ])
    expect(MENU.find((m) => m.key === 'dev')?.children?.map((c) => c.key)).toEqual(['ide'])
    expect(MENU.find((m) => m.key === 'admin')?.children?.map((c) => c.key)).toEqual(['users', 'nodes', 'roles', 'audit'])
    const extensions = MENU.find((m) => m.key === 'extensions')
    expect(MENU[MENU.length - 1]).toBe(extensions)
    expect(extensions?.tier).toBe('extension')
    expect(extensions?.children?.every((c) => c.tier === 'extension')).toBe(true)
    expect(extensions?.children?.map((c) => c.key)).toEqual([
      'experiment-data', 'evaluations', 'playground', 'model-market', 'pipelines',
      'tasks', 'exports', 'projects', 'workspaces', 'repos',
    ])
    expect(flat.find((x) => x.key === 'gateway')?.groupLabel).toBe('核心流程')
    expect(flat.find((x) => x.key === 'tasks')?.label).toBe('通用任务')
    expect(flat.find((x) => x.key === 'pipelines')?.label).toBe('训练流水线')
  })

  it('菜单叶子节点都声明了权限码，避免未授权菜单被渲染', () => {
    const flat = flattenMenu(MENU as MenuPerm[])
    for (const item of flat) {
      expect(item.permission, `menu ${item.key} missing permission`).toBeTruthy()
      expect(['core', 'extension']).toContain(item.tier)
    }
  })
})
