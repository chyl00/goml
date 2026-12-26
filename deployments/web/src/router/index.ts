import { createRouter, createWebHistory } from 'vue-router'
import type { RouteRecordRaw } from 'vue-router'
import { useAuthStore } from '@/stores/auth'

// 路由级懒加载：每个页面独立 chunk，按需加载（配合 manualChunks 实现代码分割）
export interface MenuItem {
  key: string
  label: string
  icon: string
  children?: MenuItem[]
}

export const MENU: MenuItem[] = [
  { key: 'dashboard', label: '仪表盘', icon: 'DashboardOutlined' },
  { key: 'quickstart', label: '快速上手', icon: 'RocketOutlined' },
  {
    key: 'compute', label: '算力任务', icon: 'ThunderboltOutlined',
    children: [
      { key: 'tasks', label: '任务', icon: 'CheckCircleOutlined' },
      { key: 'training', label: '训练作业', icon: 'LineChartOutlined' },
      { key: 'pipelines', label: '流水线', icon: 'ApartmentOutlined' },
    ],
  },
  {
    key: 'inference', label: '推理服务', icon: 'ApiOutlined',
    children: [
      { key: 'inference', label: '服务管理', icon: 'ApiOutlined' },
      { key: 'gateway', label: '网关用量', icon: 'DashboardOutlined' },
      { key: 'playground', label: '在线试用', icon: 'ExperimentOutlined' },
    ],
  },
  {
    key: 'ml', label: '机器学习', icon: 'ExperimentOutlined',
    children: [
      { key: 'model-versions', label: '模型版本', icon: 'FolderOpenOutlined' },
      { key: 'experiment-data', label: '实验数据', icon: 'DatabaseOutlined' },
      { key: 'exports', label: '导出任务', icon: 'DownloadOutlined' },
    ],
  },
  {
    key: 'ide', label: '在线 IDE', icon: 'CodeOutlined',
    children: [
      { key: 'workspaces', label: '工作空间', icon: 'FolderOutlined' },
      { key: 'repos', label: '代码仓库', icon: 'GithubOutlined' },
      { key: 'ide', label: '代码编辑', icon: 'EditOutlined' },
      { key: 'ai-assist', label: 'AI 辅助', icon: 'RobotOutlined' },
    ],
  },
  {
    key: 'governance', label: '治理', icon: 'SafetyOutlined',
    children: [
      { key: 'projects', label: '项目', icon: 'ProjectOutlined' },
      { key: 'api-keys', label: 'API Key', icon: 'KeyOutlined' },
      { key: 'audit', label: '审计日志', icon: 'FileSearchOutlined' },
    ],
  },
]

const routes: RouteRecordRaw[] = [
  { path: '/', redirect: '/dashboard' },
  { path: '/dashboard', component: () => import('@/views/DashboardView.vue'), meta: { title: '仪表盘' } },
  { path: '/quickstart', component: () => import('@/views/QuickstartView.vue'), meta: { title: '快速上手' } },
  { path: '/tasks', component: () => import('@/views/TasksView.vue'), meta: { title: '任务' } },
  { path: '/training', component: () => import('@/views/TrainingView.vue'), meta: { title: '训练作业' } },
  { path: '/pipelines', component: () => import('@/views/PipelinesView.vue'), meta: { title: '流水线' } },
  { path: '/inference', component: () => import('@/views/InferenceView.vue'), meta: { title: '推理服务' } },
  { path: '/gateway', component: () => import('@/views/GatewayView.vue'), meta: { title: '网关用量' } },
  { path: '/playground', component: () => import('@/views/PlaygroundView.vue'), meta: { title: '在线试用' } },
  { path: '/model-versions', component: () => import('@/views/ModelVersionsView.vue'), meta: { title: '模型版本' } },
  { path: '/experiment-data', component: () => import('@/views/ExperimentDataView.vue'), meta: { title: '实验数据' } },
  { path: '/exports', component: () => import('@/views/ExportsView.vue'), meta: { title: '导出任务' } },
  { path: '/workspaces', component: () => import('@/views/WorkspacesView.vue'), meta: { title: '工作空间' } },
  { path: '/repos', component: () => import('@/views/ReposView.vue'), meta: { title: '代码仓库' } },
  { path: '/ide', component: () => import('@/views/IdeView.vue'), meta: { title: '代码编辑' } },
  { path: '/ai-assist', component: () => import('@/views/AiAssistView.vue'), meta: { title: 'AI 辅助' } },
  { path: '/projects', component: () => import('@/views/ProjectsView.vue'), meta: { title: '项目' } },
  { path: '/api-keys', component: () => import('@/views/ApiKeysView.vue'), meta: { title: 'API Key' } },
  { path: '/audit', component: () => import('@/views/AuditView.vue'), meta: { title: '审计日志' } },
]

export const router = createRouter({
  history: createWebHistory('/web/'),
  routes,
})

// 404 兜底
router.addRoute({
  path: '/:pathMatch(.*)*',
  redirect: '/dashboard',
})

// 鉴权守卫：未登录访问受保护路由时跳回仪表盘（MENU 与 routes 同源，避免手写第二份路径表）
router.beforeEach((to) => {
  const auth = useAuthStore()
  if (!auth.isAuthed() && to.path !== '/dashboard') {
    return '/dashboard'
  }
  return true
})
