import { defineStore } from 'pinia'
import { ref } from 'vue'
import { apiPost } from '@/api/endpoints'
import { clearToken, getToken, setToken, ApiError } from '@/api/client'

// 认证状态：dev 模式（secret 为空）下后端直接返回 dev-mode-no-auth token
export const useAuthStore = defineStore('auth', () => {
  const token = ref(getToken())
  const isDevMode = ref(false)

  async function login(username: string, password: string) {
    const data = await apiPost.login(username, password)
    setToken(data.token)
    token.value = data.token
    isDevMode.value = data.token === 'dev-mode-no-auth'
  }

  function logout() {
    clearToken()
    token.value = ''
  }

  function isAuthed() {
    return !!token.value
  }

  return { token, isDevMode, login, logout, isAuthed }
})

export { ApiError }
