import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { apiGet, apiPost } from '@/api/endpoints'
import { clearToken, getToken, setToken, ApiError } from '@/api/client'

export interface UserInfo {
  username: string
  roles: string[]
}

// 认证状态：dev 模式（secret 为空）下后端直接返回 dev-mode-no-auth token
export const useAuthStore = defineStore('auth', () => {
  const token = ref(getToken())
  const isDevMode = ref(false)
  const user = ref<UserInfo | null>(null)
  const loaded = ref(false)

  // 角色集合（便于 hasRole 快速查找）
  const roles = computed(() => new Set(user.value?.roles ?? []))

  // hasRole：admin 拥有全部角色权限
  function hasRole(role: string): boolean {
    if (roles.value.has('admin')) return true
    return roles.value.has(role)
  }

  // hasAnyRole：满足任一角色即通过
  function hasAnyRole(...check: string[]): boolean {
    if (roles.value.has('admin')) return true
    return check.some((r) => roles.value.has(r))
  }

  async function login(username: string, password: string) {
    const data = await apiPost.login(username, password)
    setToken(data.token)
    token.value = data.token
    isDevMode.value = data.token === 'dev-mode-no-auth'
    // dev 模式无需 fetchMe（后端不签发真实 JWT）
    if (isDevMode.value) {
      user.value = { username, roles: ['admin'] }
      loaded.value = true
    } else {
      await fetchMe()
    }
  }

  // fetchMe：从 /auth/me 拉当前用户信息（登录后或页面刷新时调用）
  async function fetchMe() {
    try {
      const me = await apiGet.me()
      user.value = { username: me.username, roles: me.roles ?? [] }
    } catch {
      user.value = null
    } finally {
      loaded.value = true
    }
  }

  function logout() {
    clearToken()
    token.value = ''
    user.value = null
    loaded.value = false
  }

  function isAuthed() {
    return !!token.value
  }

  return { token, isDevMode, user, roles, loaded, login, fetchMe, logout, isAuthed, hasRole, hasAnyRole }
})

export { ApiError }
