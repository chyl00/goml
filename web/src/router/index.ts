import { createRouter, createWebHistory } from 'vue-router'
import type { RouteRecordRaw } from 'vue-router'
import type { Component } from 'vue'
import { useAuthStore } from '@/stores/auth'
import { MENU, firstAccessiblePath } from '@/shared/auth/permission'
import { sortedModules, type ModuleId } from '@/shared/modules/registry'

// 路由 meta：title 页面标题 / permission 所需权限码（动态 RBAC，admin 全量通过） / public 公开页
declare module 'vue-router' {
  interface RouteMeta {
    title?: string
    permission?: string
    public?: boolean
  }
}

type ModuleViewLoader = () => Promise<{ default: Component }>

// 模块视图映射：Registry 约束每个 ModuleId 必须有对应页面组件，
// 新增模块时在 registry.ts 声明元数据并在此登记懒加载组件即可（路由与菜单自动生成）。
const MODULE_VIEW_LOADERS: Record<ModuleId, ModuleViewLoader> = {
  dashboard: () => import('@/views/DashboardView.vue'),
  quickstart: () => import('@/views/QuickstartView.vue'),
  datasets: () => import('@/views/DatasetView.vue'),
  training: () => import('@/views/TrainingView.vue'),
  'model-versions': () => import('@/views/ModelVersionsView.vue'),
  inference: () => import('@/views/InferenceView.vue'),
  'api-keys': () => import('@/views/ApiKeysView.vue'),
  gateway: () => import('@/views/GatewayView.vue'),
  ide: () => import('@/views/IdeView.vue'),
  users: () => import('@/views/admin/UsersView.vue'),
  nodes: () => import('@/views/admin/NodesView.vue'),
  roles: () => import('@/views/admin/RolesView.vue'),
  audit: () => import('@/views/AuditView.vue'),
  'experiment-data': () => import('@/views/ExperimentDataView.vue'),
  evaluations: () => import('@/views/EvaluationsView.vue'),
  playground: () => import('@/views/PlaygroundView.vue'),
  'model-market': () => import('@/views/ModelMarketView.vue'),
  pipelines: () => import('@/views/PipelinesView.vue'),
  tasks: () => import('@/views/TasksView.vue'),
  exports: () => import('@/views/ExportsView.vue'),
  projects: () => import('@/views/ProjectsView.vue'),
  workspaces: () => import('@/views/WorkspacesView.vue'),
  repos: () => import('@/views/ReposView.vue'),
}

// 业务路由由模块注册表生成，meta.permission 与菜单项 permission 使用同一权限码。
function buildModuleRoutes(): RouteRecordRaw[] {
  return sortedModules().map((m) => ({
    path: m.path,
    name: m.id,
    component: MODULE_VIEW_LOADERS[m.id as ModuleId],
    meta: { title: m.title, permission: m.permission },
  }))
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
        ...buildModuleRoutes(),
        // 详情页不是独立菜单模块，保留在注册表之外并沿用模型广场权限
        { path: 'model-market/:id', component: () => import('@/views/ModelDetailView.vue'), meta: { title: '模型详情', permission: 'playground:view' } },
        { path: 'ai-assist', redirect: '/ide' },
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