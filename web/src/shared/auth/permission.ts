// 菜单与权限码定义：菜单项 → 所需权限码（由后端 /auth/me 下发，admin 角色自动拥有全部权限）。
// 设计：菜单过滤、路由守卫、面包屑与角色权限管理页共用同一份 MENU 配置，避免多处硬编码漂移。

export interface MenuPerm {
  key: string          // 路由 key（也是 path 后段）
  label: string        // 菜单显示名
  icon: string         // 图标名（antd 图标组件名）
  permission?: string  // 允许访问所需权限码（分组节点不配置，按子项过滤）
  group?: string       // 所属分组（用于侧边栏分组标题）
  groupLabel?: string  // 分组显示名
  children?: MenuPerm[] // 子菜单（分组节点）
}

// 完整菜单树（带权限声明）—— 与 router routes 一一对应。
// 分组参考主流 MaaS 控制台（阿里云百炼 / 火山方舟）：模型中心、训练与推理、数据与资产、开发工具、访问治理。
export const MENU: MenuPerm[] = [
  { key: 'dashboard', label: '工作台', icon: 'DashboardOutlined', permission: 'dashboard:view' },
  { key: 'quickstart', label: '快速上手', icon: 'RocketOutlined', permission: 'quickstart:view' },
  {
    key: 'model-center', label: '模型中心', icon: 'ExperimentOutlined', group: 'model-center',
    groupLabel: '模型中心',
    children: [
      { key: 'model-market', label: '模型广场', icon: 'AppstoreOutlined', permission: 'playground:view', group: 'model-center' },
      { key: 'playground', label: '体验中心', icon: 'ExperimentOutlined', permission: 'playground:view', group: 'model-center' },
      { key: 'evaluations', label: '模型评测', icon: 'AuditOutlined', permission: 'gateway:view', group: 'model-center' },
      { key: 'model-versions', label: '模型资产', icon: 'FolderOpenOutlined', permission: 'models:view', group: 'model-center' },
    ],
  },
  {
    key: 'compute', label: '训练与推理', icon: 'ThunderboltOutlined', group: 'compute',
    groupLabel: '训练与推理',
    children: [
      { key: 'inference', label: '推理服务', icon: 'ApiOutlined', permission: 'inference:view', group: 'compute' },
      { key: 'training', label: '训练作业', icon: 'LineChartOutlined', permission: 'training:view', group: 'compute' },
      { key: 'tasks', label: '通用任务', icon: 'CheckCircleOutlined', permission: 'tasks:view', group: 'compute' },
      { key: 'pipelines', label: '训练流水线', icon: 'ApartmentOutlined', permission: 'pipelines:view', group: 'compute' },
    ],
  },
  {
    key: 'ml', label: '数据与资产', icon: 'DatabaseOutlined', group: 'ml',
    groupLabel: '数据与资产',
    children: [
      { key: 'experiment-data', label: '实验数据', icon: 'DatabaseOutlined', permission: 'experiments:view', group: 'ml' },
      { key: 'datasets', label: '数据集', icon: 'TableOutlined', permission: 'datasets:view', group: 'ml' },
      { key: 'exports', label: '导出中心', icon: 'DownloadOutlined', permission: 'exports:view', group: 'ml' },
      { key: 'projects', label: '项目管理', icon: 'ProjectOutlined', permission: 'projects:view', group: 'ml' },
    ],
  },
  {
    key: 'ide', label: '开发工具', icon: 'CodeOutlined', group: 'ide',
    groupLabel: '开发工具',
    children: [
      { key: 'ide', label: '代码编辑', icon: 'EditOutlined', permission: 'ide:view', group: 'ide' },
      { key: 'workspaces', label: '工作空间', icon: 'FolderOutlined', permission: 'workspaces:view', group: 'ide' },
      { key: 'repos', label: '代码仓库', icon: 'GithubOutlined', permission: 'repos:view', group: 'ide' },
    ],
  },
  {
    key: 'governance', label: '访问治理', icon: 'SafetyOutlined', group: 'governance',
    groupLabel: '访问治理',
    children: [
      { key: 'api-keys', label: 'API Key', icon: 'LockOutlined', permission: 'apikeys:view', group: 'governance' },
      { key: 'gateway', label: '调用与用量', icon: 'DashboardOutlined', permission: 'gateway:view', group: 'governance' },
      { key: 'audit', label: '审计日志', icon: 'FileSearchOutlined', permission: 'audit:view', group: 'governance' },
    ],
  },
  {
    key: 'admin', label: '系统管理', icon: 'SettingOutlined', group: 'admin',
    groupLabel: '系统管理',
    children: [
      { key: 'users', label: '用户管理', icon: 'UserOutlined', permission: 'users:view', group: 'admin' },
      { key: 'nodes', label: '节点与算力', icon: 'CloudServerOutlined', permission: 'clusters:nodes:view', group: 'admin' },
      { key: 'roles', label: '角色权限', icon: 'SafetyCertificateOutlined', permission: 'roles:view', group: 'admin' },
    ],
  },
]

// 扁平化菜单（供 MainLayout 渲染 + 面包屑/首屏路由计算）
export interface FlatMenuItem {
  key: string
  label: string
  icon: string
  permission?: string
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
          permission: child.permission,
          group: item.group ?? item.key,
          groupLabel: item.groupLabel ?? item.label,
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