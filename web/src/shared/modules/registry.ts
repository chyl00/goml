// 功能模块注册表：路由、侧边菜单、面包屑与权限守卫的统一元数据来源。
//
// 收敛原则：
//   - core（核心流程）只保留主框架闭环：工作台/引导 → 数据集 → 训练作业 → 模型版本
//     → 推理服务 → API Key/调用与用量，以及必要的在线 IDE 和系统管理。
//   - extension（扩展模块）保留既有功能与接口，默认折叠在侧栏「扩展模块」中，
//     不删除路由、不删除后端 API、不打断主流程。
//   - 新模块默认按 extension 接入；验证有明确核心价值后再提升为 core。
export type ModuleTier = 'core' | 'extension'

export type ModuleGroupId = 'start' | 'workflow' | 'dev' | 'admin' | 'extensions'

export interface ModuleGroupDef {
  id: ModuleGroupId
  label: string
  icon: string
  tier: ModuleTier
  description: string
  /** 是否在侧栏默认折叠（扩展模块不打扰主流程） */
  collapsible?: boolean
  defaultOpen?: boolean
}

export interface ModuleDef {
  id: string
  /** 路由 path 与侧栏 key（与现有 URL 保持一一对应） */
  path: string
  /** 浏览器标题 / 面包屑当前页名称 */
  title: string
  /** 侧栏菜单显示名（可与 title 不同，如 tasks → 通用任务） */
  label: string
  /** Ant Design Vue 图标组件名 */
  icon: string
  /** 访问该页面所需权限码（后端 fail-closed 校验之外的前端体验层） */
  permission: string
  group: ModuleGroupId
  tier: ModuleTier
  order: number
  description: string
}

export const MODULE_GROUPS = [
  {
    id: 'start',
    label: '开始',
    icon: 'RocketOutlined',
    tier: 'core',
    description: '工作台与首次引导',
  },
  {
    id: 'workflow',
    label: '核心流程',
    icon: 'ThunderboltOutlined',
    tier: 'core',
    description: '数据集 → 训练作业 → 模型版本 → 推理服务 → API 调用',
  },
  {
    id: 'dev',
    label: '开发环境',
    icon: 'CodeOutlined',
    tier: 'core',
    description: '在线 IDE 与 AI 辅助编程',
  },
  {
    id: 'admin',
    label: '系统管理',
    icon: 'SettingOutlined',
    tier: 'core',
    description: '用户、算力节点、角色权限与审计',
  },
  {
    id: 'extensions',
    label: '扩展模块',
    icon: 'AppstoreOutlined',
    tier: 'extension',
    collapsible: true,
    defaultOpen: false,
    description: '按需启用的增强能力，保留接口与页面但不打断核心流程',
  },
] as const satisfies readonly ModuleGroupDef[]

export const MODULES = [
  // ---- 主入口（顶部独立展示）----
  {
    id: 'dashboard',
    path: 'dashboard',
    title: '工作台',
    label: '工作台',
    icon: 'DashboardOutlined',
    permission: 'dashboard:view',
    group: 'start',
    tier: 'core',
    order: 10,
    description: '核心流程状态与最近动态总览',
  },
  {
    id: 'quickstart',
    path: 'quickstart',
    title: '快速上手',
    label: '快速上手',
    icon: 'RocketOutlined',
    permission: 'quickstart:view',
    group: 'start',
    tier: 'core',
    order: 20,
    description: '5 步跑通上传数据集到 API 调用的主闭环',
  },

  // ---- 核心流程：与 Quick Start / 北极星路径一一对应 ----
  {
    id: 'datasets',
    path: 'datasets',
    title: '数据集',
    label: '数据集',
    icon: 'TableOutlined',
    permission: 'datasets:view',
    group: 'workflow',
    tier: 'core',
    order: 10,
    description: '上传 JSONL/CSV、版本快照、Schema 与坏行检查',
  },
  {
    id: 'training',
    path: 'training',
    title: '训练作业',
    label: '训练作业',
    icon: 'LineChartOutlined',
    permission: 'training:view',
    group: 'workflow',
    tier: 'core',
    order: 20,
    description: '选择数据集与镜像提交训练，查看进度、日志与续训',
  },
  {
    id: 'model-versions',
    path: 'model-versions',
    title: '模型版本',
    label: '模型版本',
    icon: 'FolderOpenOutlined',
    permission: 'models:view',
    group: 'workflow',
    tier: 'core',
    order: 30,
    description: '模型版本、指标、权重归档与实验对比',
  },
  {
    id: 'inference',
    path: 'inference',
    title: '推理服务',
    label: '推理服务',
    icon: 'ApiOutlined',
    permission: 'inference:view',
    group: 'workflow',
    tier: 'core',
    order: 40,
    description: '一键部署模型版本为在线推理服务',
  },
  {
    id: 'api-keys',
    path: 'api-keys',
    title: 'API Key',
    label: 'API Key',
    icon: 'LockOutlined',
    permission: 'apikeys:view',
    group: 'workflow',
    tier: 'core',
    order: 50,
    description: '创建与吊销调用推理网关所需的 API Key',
  },
  {
    id: 'gateway',
    path: 'gateway',
    title: '调用与用量',
    label: '调用与用量',
    icon: 'DashboardOutlined',
    permission: 'gateway:view',
    group: 'workflow',
    tier: 'core',
    order: 60,
    description: 'OpenAI 兼容调用、流量快照与用量流水',
  },

  // ---- 开发环境 ----
  {
    id: 'ide',
    path: 'ide',
    title: '代码编辑',
    label: '代码编辑',
    icon: 'EditOutlined',
    permission: 'ide:view',
    group: 'dev',
    tier: 'core',
    order: 10,
    description: '在线 IDE、代码仓库文件编辑、实验运行与 AI 助手',
  },

  // ---- 系统管理 ----
  {
    id: 'users',
    path: 'users',
    title: '用户管理',
    label: '用户管理',
    icon: 'UserOutlined',
    permission: 'users:view',
    group: 'admin',
    tier: 'core',
    order: 10,
    description: '用户账号、角色分配与软删除',
  },
  {
    id: 'nodes',
    path: 'nodes',
    title: '节点与算力',
    label: '节点与算力',
    icon: 'CloudServerOutlined',
    permission: 'clusters:nodes:view',
    group: 'admin',
    tier: 'core',
    order: 20,
    description: '宿主机 GPU 算力、显存占用与节点在线状态',
  },
  {
    id: 'roles',
    path: 'roles',
    title: '角色权限',
    label: '角色权限',
    icon: 'SafetyCertificateOutlined',
    permission: 'roles:view',
    group: 'admin',
    tier: 'core',
    order: 30,
    description: '角色、权限码分配与内置角色约束',
  },
  {
    id: 'audit',
    path: 'audit',
    title: '审计日志',
    label: '审计日志',
    icon: 'FileSearchOutlined',
    permission: 'audit:view',
    group: 'admin',
    tier: 'core',
    order: 40,
    description: '平台关键操作留痕与检索',
  },

  // ---- 扩展模块：保留既有功能，按需展开 ----
  {
    id: 'experiment-data',
    path: 'experiment-data',
    title: '实验数据',
    label: '实验数据',
    icon: 'DatabaseOutlined',
    permission: 'experiments:view',
    group: 'extensions',
    tier: 'extension',
    order: 10,
    description: '实验数据全链路元数据与血缘查询',
  },
  {
    id: 'evaluations',
    path: 'evaluations',
    title: '模型评测',
    label: '模型评测',
    icon: 'AuditOutlined',
    permission: 'gateway:view',
    group: 'extensions',
    tier: 'extension',
    order: 20,
    description: '推理服务质量评测与结果查看',
  },
  {
    id: 'playground',
    path: 'playground',
    title: '体验中心',
    label: '体验中心',
    icon: 'ExperimentOutlined',
    permission: 'playground:view',
    group: 'extensions',
    tier: 'extension',
    order: 30,
    description: '在线试模型、对比真实输出与延迟',
  },
  {
    id: 'model-market',
    path: 'model-market',
    title: '模型广场',
    label: '模型广场',
    icon: 'AppstoreOutlined',
    permission: 'playground:view',
    group: 'extensions',
    tier: 'extension',
    order: 40,
    description: '浏览网关已接入模型、路由与价格',
  },
  {
    id: 'pipelines',
    path: 'pipelines',
    title: '流水线',
    label: '训练流水线',
    icon: 'ApartmentOutlined',
    permission: 'pipelines:view',
    group: 'extensions',
    tier: 'extension',
    order: 50,
    description: '数据准备 → 训练 → 评估 → 注册的编排能力',
  },
  {
    id: 'tasks',
    path: 'tasks',
    title: '通用任务',
    label: '通用任务',
    icon: 'CheckCircleOutlined',
    permission: 'tasks:view',
    group: 'extensions',
    tier: 'extension',
    order: 60,
    description: '运行任意容器镜像的批处理与脚本任务，不绑定数据集或模型',
  },
  {
    id: 'exports',
    path: 'exports',
    title: '导出任务',
    label: '导出中心',
    icon: 'DownloadOutlined',
    permission: 'exports:view',
    group: 'extensions',
    tier: 'extension',
    order: 70,
    description: '模型权重、实验数据与元数据打包导出',
  },
  {
    id: 'projects',
    path: 'projects',
    title: '项目',
    label: '项目管理',
    icon: 'ProjectOutlined',
    permission: 'projects:view',
    group: 'extensions',
    tier: 'extension',
    order: 80,
    description: '项目与成员权限隔离',
  },
  {
    id: 'workspaces',
    path: 'workspaces',
    title: '工作空间',
    label: '工作空间',
    icon: 'FolderOutlined',
    permission: 'workspaces:view',
    group: 'extensions',
    tier: 'extension',
    order: 90,
    description: 'IDE 工作空间与运行环境配置',
  },
  {
    id: 'repos',
    path: 'repos',
    title: '代码仓库',
    label: '代码仓库',
    icon: 'GithubOutlined',
    permission: 'repos:view',
    group: 'extensions',
    tier: 'extension',
    order: 100,
    description: '代码仓库、版本提交与实验运行管理',
  },
] as const satisfies readonly ModuleDef[]

export type ModuleId = (typeof MODULES)[number]['id']

export function moduleById(id: string): ModuleDef | undefined {
  return MODULES.find((m) => m.id === id) as ModuleDef | undefined
}

const GROUP_ORDER = new Map<string, number>(MODULE_GROUPS.map((g, index) => [g.id, index]))

export function sortedModules(): ModuleDef[] {
  return [...MODULES].sort((a, b) => {
    const groupDiff = (GROUP_ORDER.get(a.group) ?? 0) - (GROUP_ORDER.get(b.group) ?? 0)
    return groupDiff !== 0 ? groupDiff : a.order - b.order
  }) as ModuleDef[]
}
