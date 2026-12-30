import { describe, expect, it } from 'vitest'
import { MODULE_GROUPS, MODULES, moduleById, sortedModules } from './registry'

describe('module registry', () => {
  it('模块 id 与 path 唯一，避免路由/菜单冲突', () => {
    const ids = MODULES.map((m) => m.id)
    const paths = MODULES.map((m) => m.path)
    expect(new Set(ids).size).toBe(ids.length)
    expect(new Set(paths).size).toBe(paths.length)
    for (const m of MODULES) {
      expect(m.id).toBe(m.path)
    }
  })

  it('每个模块都绑定存在的分组、权限码与 core/extension 分层', () => {
    const groupIds = new Set(MODULE_GROUPS.map((g) => g.id))
    for (const m of MODULES) {
      expect(groupIds.has(m.group), `module ${m.id} has unknown group ${m.group}`).toBe(true)
      expect(m.permission, `module ${m.id} missing permission`).toBeTruthy()
      expect(m.description, `module ${m.id} missing description`).toBeTruthy()
      const group = MODULE_GROUPS.find((g) => g.id === m.group)
      expect(m.tier).toBe(group?.tier)
    }
  })

  it('核心流程分组与扩展模块分组职责清晰', () => {
    const extensions = MODULE_GROUPS.find((g) => g.id === 'extensions')
    expect(extensions?.tier).toBe('extension')
    expect(extensions?.collapsible).toBe(true)
    expect(extensions?.defaultOpen).toBe(false)

    const coreGroups = MODULE_GROUPS.filter((g) => g.tier === 'core').map((g) => g.id)
    const workflow = sortedModules().filter((m) => m.group === 'workflow').map((m) => m.id)
    expect(workflow).toEqual(['datasets', 'training', 'model-versions', 'inference', 'api-keys', 'gateway'])
    expect(coreGroups).toEqual(['start', 'workflow', 'dev', 'admin'])
  })

  it('moduleById / sortedModules 按注册表元数据返回', () => {
    expect(moduleById('training')?.permission).toBe('training:view')
    expect(moduleById('missing')).toBeUndefined()
    const sorted = sortedModules()
    expect(sorted.map((m) => m.id)).toEqual(MODULES.map((m) => m.id))
    expect(sorted).not.toBe(MODULES)
  })
})
