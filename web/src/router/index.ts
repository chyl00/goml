import { createRouter, createWebHistory } from 'vue-router'
import type { RouteRecordRaw } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { MENU } from '@/utils/permission'

// 路由 meta：title 页面标题 / roles 所需角色（admin 全量通过）
declare module 'vue-router' {
  interface RouteMeta {
    title?: string
    roles?: string[]
    public?: boolean
  }
}

// 从 MENU 生成路由（meta.roles 与菜单权限同源，避免两份配置）
function buildRoutes(): RouteRecordRaw[] {
  const routes: RouteRecordRaw[] = [
    // ---- 认证页（免登录，使用 AuthLayout）----
    {
      path: '/login',
      component: () => import('@/layouts/AuthLayout.vue'),
      children: [
        { path: '', name: 'login', component: () => import('@/views/auth/LoginView.vue'), meta: { public: true } },
      ],
    },
    {
      path: '/register',
      component: () => import('@/layouts/AuthLayout.vue'),
      children: [
        { path: '', name: 'register', component: () => import('@/views/auth/RegisterView.vue'), meta: { public: true } },
      ],
    },
    {
      path: '/forgot-password',
      component: () => import('@/layouts/AuthLayout.vue'),
      children: [
        { path: '', name: 'forgot-password', component: () => import('@/views/auth/ForgotPasswordView.vue'), meta: { public: true } },
      ],
    },
    {
      path: '/reset-password',
      component: () => import('@/layouts/AuthLayout.vue'),
      children: [
        { path: '', name: 'reset-password', component: () => import('@/views/auth/ResetPasswordView.vue'), meta: { public: true } },
      ],
    },
    // ---- 主应用（MainLayout 包裹）----
    {
      path: '/',
      component: () => import('@/layouts/MainLayout.vue'),
      children: [
        { path: 'dashboard', component: () => import('@/views/DashboardView.vue'), meta: { title: '仪表盘', roles: ['viewer'] } },
        { path: 'quickstart', component: () => import('@/views/QuickstartView.vue'), meta: { title: '快速上手', roles: ['viewer'] } },
        { path: 'tasks', component: () => import('@/views/TasksView.vue'), meta: { title: '任务', roles: ['viewer'] } },
        { path: 'training', component: () => import('@/views/TrainingView.vue'), meta: { title: '训练作业', roles: ['viewer'] } },
        { path: 'pipelines', component: () => import('@/views/PipelinesView.vue'), meta: { title: '流水线', roles: ['viewer'] } },
        { path: 'inference', component: () => import('@/views/InferenceView.vue'), meta: { title: '推理服务', roles: ['viewer'] } },
        { path: 'gateway', component: () => import('@/views/GatewayView.vue'), meta: { title: '网关用量', roles: ['viewer'] } },
        { path: 'playground', component: () => import('@/views/PlaygroundView.vue'), meta: { title: '在线试用', roles: ['viewer'] } },
        { path: 'model-versions', component: () => import('@/views/ModelVersionsView.vue'), meta: { title: '模型版本', roles: ['viewer'] } },
        { path: 'experiment-data', component: () => import('@/views/ExperimentDataView.vue'), meta: { title: '实验数据', roles: ['viewer'] } },
        { path: 'exports', component: () => import('@/views/ExportsView.vue'), meta: { title: '导出任务', roles: ['viewer'] } },
        { path: 'workspaces', component: () => import('@/views/WorkspacesView.vue'), meta: { title: '工作空间', roles: ['viewer'] } },
        { path: 'repos', component: () => import('@/views/ReposView.vue'), meta: { title: '代码仓库', roles: ['viewer'] } },
        { path: 'ide', component: () => import('@/views/IdeView.vue'), meta: { title: '代码编辑', roles: ['viewer'] } },
        { path: 'ai-assist', component: () => import('@/views/AiAssistView.vue'), meta: { title: 'AI 辅助', roles: ['viewer'] } },
        { path: 'projects', component: () => import('@/views/ProjectsView.vue'), meta: { title: '项目', roles: ['viewer'] } },
        { path: 'api-keys', component: () => import('@/views/ApiKeysView.vue'), meta: { title: 'API Key', roles: ['viewer'] } },
        { path: 'audit', component: () => import('@/views/AuditView.vue'), meta: { title: '审计日志', roles: ['admin'] } },
        { path: 'users', component: () => import('@/views/admin/UsersView.vue'), meta: { title: '用户管理', roles: ['admin'] } },
        { path: 'roles', component: () => import('@/views/admin/RolesView.vue'), meta: { title: '角色权限', roles: ['admin'] } },
      ],
    },
    // ---- 错误页 ----
    { path: '/403', component: () => import('@/views/auth/ForbiddenView.vue'), meta: { public: true } },
    { path: '/:pathMatch(.*)*', component: () => import('@/views/auth/NotFoundView.vue'), meta: { public: true } },
  ]
  return routes
}

export const router = createRouter({
  history: createWebHistory('/web/'),
  routes: buildRoutes(),
})

// 全局前置守卫：认证 + RBAC
router.beforeEach(async (to) => {
  const auth = useAuthStore()

  // 公开页（登录/注册/找回/403/404）直接放行
  if (to.meta.public) return true

  // 未登录 → 跳登录页（带 redirect 回跳）
  if (!auth.isAuthed()) {
    return { path: '/login', query: { redirect: to.fullPath } }
  }

  // 已登录但用户信息未加载（刷新场景）：拉取 /auth/me
  if (!auth.loaded) {
    await auth.fetchMe()
  }

  // RBAC：角色不满足 → 403
  const required = to.meta.roles
  if (required && required.length > 0 && !auth.hasAnyRole(...required)) {
    return '/403'
  }

  return true
})

export { MENU }
