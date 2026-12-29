import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { apiGet, apiPost } from '@/shared/api/endpoints'
import { clearToken, getToken, setToken, ApiError } from '@/shared/api/client'

export interface UserInfo {
  username: string
  roles: string[]
  permissions: string[]
}

// 认证与授权状态：roles 来自 JWT / auth/me，permissions 为后端实时解析的有效权限码（admin 自动全量）。
// dev 模式（secret 为空）下后端直接返回 dev-mode-no-auth token，前端按 admin 占位。
export const useAuthStore = defineStore('auth', () => {
  const token = ref(getToken())
  const isDevMode = ref(false)
  const user = ref<UserInfo | null>(null)
  const loaded = ref(false)

  const roles = computed(() => new Set(user.value?.roles ?? []))
  const permissions = computed(() => new Set(user.value?.permissions ?? []))
  const isAdmin = computed(() => roles.value.has('admin'))

  function hasRole(role: string): boolean {
    if (isAdmin.value) return true
    return roles.value.has(role)
  }

  function hasAnyRole(...check: string[]): boolean {
    if (isAdmin.value) return true
    return check.some((r) => roles.value.has(r))
  }

  // hasPermission：动态 RBAC 权限判定；admin 角色始终拥有全部权限。
  function hasPermission(permission: string): boolean {
    if (!permission) return true
    if (isAdmin.value) return true
    return permissions.value.has(permission)
  }

  function hasAnyPermission(...check: string[]): boolean {
    if (isAdmin.value) return true
    return check.some((p) => permissions.value.has(p))
  }

  async function login(username: string, password: string) {
    const data = await apiPost.login(username, password)
    setToken(data.token)
    token.value = data.token
    isDevMode.value = data.token === 'dev-mode-no-auth'
    if (isDevMode.value) {
      user.value = { username, roles: ['admin'], permissions: [] }
      loaded.value = true
      return
    }
    try {
      await fetchMe()
    } catch (e) {
      // 登录成功但拉取用户权限失败：不保留半登录态，交由登录页展示错误并重试。
      logout()
      throw e
    }
  }

  // fetchMe：从 /auth/me 拉当前用户与有效权限码；失败向上抛出，由路由守卫/调用方处理（不再静默吞错）。
  async function fetchMe() {
    try {
      const me = await apiGet.me()
      user.value = {
        username: me.username,
        roles: me.roles ?? [],
        permissions: me.permissions ?? [],
      }
      loaded.value = true
    } catch (e) {
      user.value = null
      loaded.value = true
      throw e
    }
  }

  function logout() {
    // formOptions 缓存按 token 隔离，clearToken 后自动失效
    clearToken()
    token.value = ''
    isDevMode.value = false
    user.value = null
    loaded.value = false
  }

  function isAuthed() {
    return !!token.value
  }

  return {
    token, isDevMode, user, roles, permissions, isAdmin, loaded,
    login, fetchMe, logout, isAuthed, hasRole, hasAnyRole, hasPermission, hasAnyPermission,
  }
})

export { ApiError }