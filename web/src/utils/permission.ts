// 权限码定义：菜单项 → 所需角色。
// 设计：每个菜单项声明所需角色（admin 全量通过），router 守卫 + MainLayout 菜单过滤共用此表。

export interface MenuPerm {
  key: string        // 路由 key（也是 path 后段）
  label: string      // 菜单显示名
  icon: string       // 图标名（antd 图标组件名）
  roles: string[]    // 允许访问的角色（admin 自动放行）
  group?: string     // 所属分组（用于侧边栏分组标题）
  groupLabel?: string // 分组显示名
  children?: MenuPerm[] // 子菜单（分组节点）
}

// 完整菜单树（带权限声明）—— 与 router routes 一一对应
export const MENU: MenuPerm[] = [
  { key: 'dashboard', label: '仪表盘', icon: 'DashboardOutlined', roles: ['viewer'] },
  { key: 'quickstart', label: '快速上手', icon: 'RocketOutlined', roles: ['viewer'] },
  {
    key: 'compute', label: '算力任务', icon: 'ThunderboltOutlined', roles: ['viewer'], group: 'compute',
    groupLabel: '算力任务',
    children: [
      { key: 'tasks', label: '任务', icon: 'CheckCircleOutlined', roles: ['viewer'], group: 'compute' },
      { key: 'training', label: '训练作业', icon: 'LineChartOutlined', roles: ['viewer'], group: 'compute' },
      { key: 'pipelines', label: '流水线', icon: 'ApartmentOutlined', roles: ['viewer'], group: 'compute' },
    ],
  },
  {
    key: 'inference', label: '推理服务', icon: 'ApiOutlined', roles: ['viewer'], group: 'inference',
    groupLabel: '推理服务',
    children: [
      { key: 'inference', label: '服务管理', icon: 'ApiOutlined', roles: ['viewer'], group: 'inference' },
      { key: 'gateway', label: '网关用量', icon: 'DashboardOutlined', roles: ['viewer'], group: 'inference' },
      { key: 'playground', label: '在线试用', icon: 'ExperimentOutlined', roles: ['viewer'], group: 'inference' },
    ],
  },
  {
    key: 'ml', label: '机器学习', icon: 'ExperimentOutlined', roles: ['viewer'], group: 'ml',
    groupLabel: '机器学习',
    children: [
      { key: 'model-versions', label: '模型版本', icon: 'FolderOpenOutlined', roles: ['viewer'], group: 'ml' },
      { key: 'experiment-data', label: '实验数据', icon: 'DatabaseOutlined', roles: ['viewer'], group: 'ml' },
      { key: 'exports', label: '导出任务', icon: 'DownloadOutlined', roles: ['viewer'], group: 'ml' },
    ],
  },
  {
    key: 'ide', label: '在线 IDE', icon: 'CodeOutlined', roles: ['viewer'], group: 'ide',
    groupLabel: '在线 IDE',
    children: [
      { key: 'workspaces', label: '工作空间', icon: 'FolderOutlined', roles: ['viewer'], group: 'ide' },
      { key: 'repos', label: '代码仓库', icon: 'GithubOutlined', roles: ['viewer'], group: 'ide' },
      { key: 'ide', label: '代码编辑', icon: 'EditOutlined', roles: ['viewer'], group: 'ide' },
      { key: 'ai-assist', label: 'AI 辅助', icon: 'RobotOutlined', roles: ['viewer'], group: 'ide' },
    ],
  },
  {
    key: 'governance', label: '治理', icon: 'SafetyOutlined', roles: ['viewer'], group: 'governance',
    groupLabel: '治理',
    children: [
      { key: 'projects', label: '项目', icon: 'ProjectOutlined', roles: ['viewer'], group: 'governance' },
      { key: 'api-keys', label: 'API Key', icon: 'KeyOutlined', roles: ['viewer'], group: 'governance' },
      { key: 'audit', label: '审计日志', icon: 'FileSearchOutlined', roles: ['admin'], group: 'governance' },
    ],
  },
  {
    key: 'admin', label: '系统管理', icon: 'SettingOutlined', roles: ['admin'], group: 'admin',
    groupLabel: '系统管理',
    children: [
      { key: 'users', label: '用户管理', icon: 'UserOutlined', roles: ['admin'], group: 'admin' },
      { key: 'roles', label: '角色权限', icon: 'SafetyCertificateOutlined', roles: ['admin'], group: 'admin' },
    ],
  },
]

// 扁平化菜单（供 MainLayout 渲染 + router 守卫匹配）
export interface FlatMenuItem {
  key: string
  label: string
  icon: string
  roles: string[]
  group?: string
  groupLabel?: string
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
          roles: child.roles,
          group: item.group ?? item.key,
          groupLabel: item.groupLabel ?? item.label,
        })
      }
    } else {
      out.push({
        key: item.key,
        label: item.label,
        icon: item.icon,
        roles: item.roles,
        group: item.group ?? item.key,
        groupLabel: item.groupLabel ?? item.label,
      })
    }
  }
  return out
}

// filterMenuByRoles 按当前用户角色过滤菜单（admin 全量通过）
export function filterMenuByRoles(items: MenuPerm[], hasAdmin: boolean, userRoles: string[]): MenuPerm[] {
  const roleSet = new Set(userRoles)
  const allowed = (roles: string[]) => hasAdmin || roles.some((r) => roleSet.has(r))
  const out: MenuPerm[] = []
  for (const item of items) {
    if (!allowed(item.roles)) continue
    if (!item.children) {
      out.push(item)
      continue
    }
    const children = item.children.filter((c) => allowed(c.roles))
    if (children.length > 0) out.push({ ...item, children })
  }
  return out
}
