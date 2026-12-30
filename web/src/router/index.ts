import { createRouter, createWebHistory } from 'vue-router'
import type { RouteRecordRaw } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { MENU, firstAccessiblePath } from '@/shared/auth/permission'

// 路由 meta：title 页面标题 / permission 所需权限码（动态 RBAC，admin 全量通过） / public 公开页
declare module 'vue-router' {
  interface RouteMeta {
    title?: string
    permission?: string
    public?: boolean
  }
}

// 业务路由与 MENU 一一对应：meta.permission 与菜单项 permission 使用同一权限码。
function buildRoutes(): RouteRecordRaw[] {
  return [
    // ---- 认证页（免登录，使用 AuthLayout）----
    {
      path: '/login',
      component: () => import('@/layouts/AuthLayout.vue'),
      children: [
        { path: '', name: 'login', component: () => import('@/views/auth/LoginView.vue'), meta: { public: true, title: '登录' } },
      ],
    },
    {
      path: '/register',
      component: () => import('@/layouts/AuthLayout.vue'),
      children: [
        { path: '', name: 'register', component: () => import('@/views/auth/RegisterView.vue'), meta: { public: true, title: '注册' } },
      ],
    },
    {
      path: '/forgot-password',
      component: () => import('@/layouts/AuthLayout.vue'),
      children: [
        { path: '', name: 'forgot-password', component: () => import('@/views/auth/ForgotPasswordView.vue'), meta: { public: true, title: '找回密码' } },
      ],
    },
    {
      path: '/reset-password',
      component: () => import('@/layouts/AuthLayout.vue'),
      children: [
        { path: '', name: 'reset-password', component: () => import('@/views/auth/ResetPasswordView.vue'), meta: { public: true, title: '重置密码' } },
      ],
    },
    // ---- 主应用（MainLayout 包裹）----
    {
      path: '/',
      component: () => import('@/layouts/MainLayout.vue'),
      children: [
        { path: '', redirect: '/dashboard' },
        { path: 'dashboard', component: () => import('@/views/DashboardView.vue'), meta: { title: '工作台', permission: 'dashboard:view' } },
        { path: 'quickstart', component: () => import('@/views/QuickstartView.vue'), meta: { title: '快速上手', permission: 'quickstart:view' } },
        { path: 'model-market', component: () => import('@/views/ModelMarketView.vue'), meta: { title: '模型广场', permission: 'playground:view' } },
        { path: 'model-market/:id', component: () => import('@/views/ModelDetailView.vue'), meta: { title: '模型详情', permission: 'playground:view' } },
        { path: 'evaluations', component: () => import('@/views/EvaluationsView.vue'), meta: { title: '模型评测', permission: 'gateway:view' } },
        { path: 'tasks', component: () => import('@/views/TasksView.vue'), meta: { title: '任务', permission: 'tasks:view' } },
        { path: 'training', component: () => import('@/views/TrainingView.vue'), meta: { title: '训练作业', permission: 'training:view' } },
        { path: 'pipelines', component: () => import('@/views/PipelinesView.vue'), meta: { title: '流水线', permission: 'pipelines:view' } },
        { path: 'inference', component: () => import('@/views/InferenceView.vue'), meta: { title: '推理服务', permission: 'inference:view' } },
        { path: 'gateway', component: () => import('@/views/GatewayView.vue'), meta: { title: '调用与用量', permission: 'gateway:view' } },
        { path: 'playground', component: () => import('@/views/PlaygroundView.vue'), meta: { title: '体验中心', permission: 'playground:view' } },
        { path: 'model-versions', component: () => import('@/views/ModelVersionsView.vue'), meta: { title: '模型版本', permission: 'models:view' } },
        { path: 'experiment-data', component: () => import('@/views/ExperimentDataView.vue'), meta: { title: '实验数据', permission: 'experiments:view' } },
        { path: 'datasets', component: () => import('@/views/DatasetView.vue'), meta: { title: '数据集', permission: 'datasets:view' } },
        { path: 'exports', component: () => import('@/views/ExportsView.vue'), meta: { title: '导出任务', permission: 'exports:view' } },
        { path: 'workspaces', component: () => import('@/views/WorkspacesView.vue'), meta: { title: '工作空间', permission: 'workspaces:view' } },
        { path: 'repos', component: () => import('@/views/ReposView.vue'), meta: { title: '代码仓库', permission: 'repos:view' } },
        { path: 'ide', component: () => import('@/views/IdeView.vue'), meta: { title: '代码编辑', permission: 'ide:view' } },
        { path: 'ai-assist', redirect: '/ide' },
        { path: 'projects', component: () => import('@/views/ProjectsView.vue'), meta: { title: '项目', permission: 'projects:view' } },
        { path: 'api-keys', component: () => import('@/views/ApiKeysView.vue'), meta: { title: 'API Key', permission: 'apikeys:view' } },
        { path: 'audit', component: () => import('@/views/AuditView.vue'), meta: { title: '审计日志', permission: 'audit:view' } },
        { path: 'users', component: () => import('@/views/admin/UsersView.vue'), meta: { title: '用户管理', permission: 'users:view' } },
        { path: 'nodes', component: () => import('@/views/admin/NodesView.vue'), meta: { title: '节点与算力', permission: 'clusters:nodes:view' } },
        { path: 'roles', component: () => import('@/views/admin/RolesView.vue'), meta: { title: '角色权限', permission: 'roles:view' } },
      ],
    },
    // ---- 错误页 ----
    { path: '/403', component: () => import('@/views/auth/ForbiddenView.vue'), meta: { public: true, title: '无权访问' } },
    { path: '/:pathMatch(.*)*', component: () => import('@/views/auth/NotFoundView.vue'), meta: { public: true, title: '页面不存在' } },
  ]
}

export const router = createRouter({
  history: createWebHistory('/web/'),
  routes: buildRoutes(),
  scrollBehavior(_to, _from, savedPosition) {
    return savedPosition ?? { top: 0 }
  },
})

// 导航完成：同步浏览器标题（SEO / 屏幕阅读器页面识别）
router.afterEach((to) => {
  const title = to.meta.title ? `${to.meta.title} · ` : ''
  document.title = `${title}Mini ML Platform`
})

// 全局前置守卫：认证 + 动态 RBAC 权限拦截
router.beforeEach(async (to) => {
  const auth = useAuthStore()

  // 公开页（登录/注册/找回/403/404）直接放行
  if (to.meta.public) return true

  // 未登录 → 跳登录页（带 redirect 回跳）
  if (!auth.isAuthed()) {
    return { path: '/login', query: { redirect: to.fullPath } }
  }

  // 已登录但用户/权限信息未加载（刷新场景）：拉取 /auth/me
  if (!auth.loaded) {
    try {
      await auth.fetchMe()
    } catch {
      auth.logout()
      return { path: '/login', query: { redirect: to.fullPath } }
    }
  }

  // 动态 RBAC：权限不满足 → 优先回到当前用户可访问的首个页面；无可用页面则 403
  const required = to.meta.permission
  if (required && !auth.hasPermission(required)) {
    if (to.path === '/dashboard') {
      const first = firstAccessiblePath(MENU, auth.hasPermission)
      if (first && first !== '/dashboard') return first
    }
    return '/403'
  }

  return true
})

export { MENU }