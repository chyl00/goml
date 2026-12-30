// 菜单与权限码定义：菜单项 → 所需权限码（由后端 /auth/me 下发，admin 角色自动拥有全部权限）。
// 设计：菜单过滤、路由守卫、面包屑与角色权限管理页共用同一份菜单配置；
// 菜单树由 shared/modules/registry.ts 的模块元数据派生，避免路由、菜单、分组多处硬编码漂移。
import { MODULE_GROUPS, sortedModules, type ModuleDef, type ModuleTier } from '@/shared/modules/registry'

export interface MenuPerm {
  key: string          // 路由 key（也是 path 后段）
  label: string        // 菜单显示名
  icon: string         // 图标名（antd 图标组件名）
  permission?: string  // 允许访问所需权限码（分组节点不配置，按子项过滤）
  group?: string       // 所属分组（用于侧边栏分组标题）
  groupLabel?: string  // 分组显示名
  tier?: ModuleTier    // core 核心流程 / extension 扩展模块
  description?: string // 模块/分组简短说明
  children?: MenuPerm[] // 子菜单（分组节点）
}

function toMenuPerm(m: ModuleDef, groupLabel: string): MenuPerm {
  return {
    key: m.id,
    label: m.label,
    icon: m.icon,
    permission: m.permission,
    group: m.group,
    groupLabel,
    tier: m.tier,
    description: m.description,
  }
}

function buildMenu(): MenuPerm[] {
  const modules = sortedModules()
  const menu: MenuPerm[] = []
  const startGroup = MODULE_GROUPS.find((g) => g.id === 'start')
  for (const m of modules) {
    if (m.group === 'start') {
      menu.push(toMenuPerm(m, startGroup?.label ?? m.label))
    }
  }
  for (const group of MODULE_GROUPS) {
    if (group.id === 'start') continue
    const children = modules
      .filter((m) => m.group === group.id)
      .map((m) => toMenuPerm(m, group.label))
    if (!children.length) continue
    menu.push({
      key: group.id,
      label: group.label,
      icon: group.icon,
      group: group.id,
      groupLabel: group.label,
      tier: group.tier,
      description: group.description,
      children,
    })
  }
  return menu
}

// 完整菜单树（带权限声明）—— 路由由同一份 registry 派生。
export const MENU: MenuPerm[] = buildMenu()

// 扁平化菜单（供 MainLayout 渲染 + 面包屑/首屏路由计算）
export interface FlatMenuItem {
  key: string
  label: string
  icon: string
  permission?: string
  group?: string
  groupLabel?: string
  tier?: ModuleTier
  description?: string
}

export function flattenMenu(items: MenuPerm[]): FlatMenuItem[] {
  const out: FlatMenuItem[] = []
  for (const item of items) {
    if (item.children) {
      for (const child of item.children) {
        out.push({
          key: child.key,
          label: child.label,
          icon: child.icon,
          permission: child.permission,
          group: item.group ?? item.key,
          groupLabel: item.groupLabel ?? item.label,
          tier: child.tier ?? item.tier,
          description: child.description ?? item.description,
        })
      }
    } else {
      out.push({
        key: item.key,
        label: item.label,
        icon: item.icon,
        permission: item.permission,
        group: item.group ?? item.key,
        groupLabel: item.groupLabel ?? item.label,
        tier: item.tier,
        description: item.description,
      })
    }
  }
  return out
}

// filterMenuByPermissions 按权限判定函数过滤菜单树（分组在至少有一个可见子项时保留）。
export function filterMenuByPermissions(items: MenuPerm[], can: (permission: string) => boolean): MenuPerm[] {
  const out: MenuPerm[] = []
  for (const item of items) {
    if (item.children?.length) {
      const children = item.children.filter((c) => !c.permission || can(c.permission))
      if (children.length > 0) out.push({ ...item, children })
      continue
    }
    if (!item.permission || can(item.permission)) out.push(item)
  }
  return out
}

// firstAccessiblePath 返回当前用户可访问的第一个菜单路径；没有任何权限时返回空字符串。
export function firstAccessiblePath(items: MenuPerm[], can: (permission: string) => boolean): string {
  const first = flattenMenu(items).find((item) => !item.permission || can(item.permission))
  return first ? `/${first.key}` : ''
}
