import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

const apiMocks = vi.hoisted(() => ({
  login: vi.fn(),
  me: vi.fn(),
}))

vi.mock('@/shared/api/endpoints', () => ({
  apiPost: { login: apiMocks.login },
  apiGet: { me: apiMocks.me },
}))

const store = new Map<string, string>()
const TOKEN_KEY = 'mcp_token'

vi.mock('@/shared/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/shared/api/client')>()
  return {
    ...actual,
    getToken: () => store.get(TOKEN_KEY) ?? '',
    setToken: (t: string) => { store.set(TOKEN_KEY, t) },
    clearToken: () => { store.delete(TOKEN_KEY) },
  }
})

import { useAuthStore } from './auth'

describe('useAuthStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    store.clear()
    apiMocks.login.mockReset()
    apiMocks.me.mockReset()
  })
  afterEach(() => {
    store.clear()
  })

  it('普通登录保存 token 并拉取 /auth/me，权限与角色判定生效', async () => {
    apiMocks.login.mockResolvedValue({ token: 'jwt-token' })
    apiMocks.me.mockResolvedValue({ username: 'alice', roles: ['submit'], permissions: ['tasks:view', 'training:view'] })
    const auth = useAuthStore()

    await auth.login('alice', 'secret')
    expect(store.get(TOKEN_KEY)).toBe('jwt-token')
    expect(auth.isAuthed()).toBe(true)
    expect(auth.loaded).toBe(true)
    expect(auth.user?.username).toBe('alice')
    expect(auth.hasRole('submit')).toBe(true)
    expect(auth.hasRole('admin')).toBe(false)
    expect(auth.hasAnyRole('viewer', 'submit')).toBe(true)
    expect(auth.hasPermission('tasks:view')).toBe(true)
    expect(auth.hasPermission('users:view')).toBe(false)
    expect(auth.hasAnyPermission('users:view', 'training:view')).toBe(true)
    expect(auth.hasPermission('')).toBe(true)
  })

  it('dev 模式 token 直接映射 admin 占位身份，不请求 /auth/me', async () => {
    apiMocks.login.mockResolvedValue({ token: 'dev-mode-no-auth' })
    const auth = useAuthStore()
    await auth.login('dev', 'x')
    expect(auth.isDevMode).toBe(true)
    expect(auth.isAdmin).toBe(true)
    expect(auth.hasPermission('anything:view')).toBe(true)
    expect(auth.hasRole('viewer')).toBe(true)
    expect(apiMocks.me).not.toHaveBeenCalled()
  })

  it('登录成功但 fetchMe 失败时回滚半登录态并抛出错误', async () => {
    apiMocks.login.mockResolvedValue({ token: 'jwt-token' })
    apiMocks.me.mockRejectedValue(new Error('me failed'))
    const auth = useAuthStore()
    await expect(auth.login('alice', 'secret')).rejects.toThrow('me failed')
    expect(store.has(TOKEN_KEY)).toBe(false)
    expect(auth.isAuthed()).toBe(false)
    expect(auth.user).toBeNull()
    expect(auth.loaded).toBe(false)
  })

  it('fetchMe 失败时清空用户并标记 loaded，向调用方抛出', async () => {
    store.set(TOKEN_KEY, 'existing')
    apiMocks.me.mockRejectedValue(new Error('401'))
    const auth = useAuthStore()
    await expect(auth.fetchMe()).rejects.toThrow('401')
    expect(auth.user).toBeNull()
    expect(auth.loaded).toBe(true)
  })

  it('logout 清理 token、用户与加载态', async () => {
    apiMocks.login.mockResolvedValue({ token: 'jwt-token' })
    apiMocks.me.mockResolvedValue({ username: 'alice', roles: ['admin'], permissions: [] })
    const auth = useAuthStore()
    await auth.login('alice', 'secret')
    auth.logout()
    expect(store.has(TOKEN_KEY)).toBe(false)
    expect(auth.token).toBe('')
    expect(auth.user).toBeNull()
    expect(auth.loaded).toBe(false)
    expect(auth.isAdmin).toBe(false)
  })

  it('admin 角色拥有全部权限（即使 permissions 为空）', async () => {
    store.set(TOKEN_KEY, 't')
    apiMocks.me.mockResolvedValue({ username: 'root', roles: ['admin'], permissions: [] })
    const auth = useAuthStore()
    await auth.fetchMe()
    expect(auth.isAdmin).toBe(true)
    expect(auth.hasPermission('roles:manage')).toBe(true)
    expect(auth.hasAnyPermission('a:b', 'c:d')).toBe(true)
  })
})