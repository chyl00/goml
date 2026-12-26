// API 客户端：统一 envelope（{code,message,data}）解析、Bearer 认证、401 自动登出。
// 与后端契约严格一致：code=0 成功；非 0 抛出 ApiError（code + message）。
export const TOKEN_KEY = 'mcp_token'

export class ApiError extends Error {
  code: number
  constructor(code: number, message: string) {
    super(message)
    this.code = code
  }
}

export function getToken(): string {
  return localStorage.getItem(TOKEN_KEY) ?? ''
}

export function setToken(t: string) {
  localStorage.setItem(TOKEN_KEY, t)
}

export function clearToken() {
  localStorage.removeItem(TOKEN_KEY)
}

export async function request<T = unknown>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json' }
  const token = getToken()
  if (token) headers.Authorization = `Bearer ${token}`

  let res: Response
  try {
    res = await fetch(`/api/v1${path}`, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new ApiError(-1, '网络异常，请检查服务是否可用')
  }

  if (res.status === 401) {
    clearToken()
    // 仅在认证页之外才整页跳转登录页：已在登录/注册等公开页时静默失败，
    // 否则"任意请求 401 → reload → 再次 401"会形成无限刷新循环。
    const p = window.location.pathname
    const onAuthPage = ['/web/login', '/web/register', '/web/forgot-password', '/web/reset-password'].some((s) =>
      p === s || p.startsWith(s + '?'))
    if (!onAuthPage) {
      window.location.href = '/web/login'
    }
    throw new ApiError(401, '登录已过期，请重新登录')
  }

  let json: { code: number; message?: string; data?: T }
  try {
    json = await res.json()
  } catch {
    throw new ApiError(res.status, `响应解析失败（HTTP ${res.status}）`)
  }

  if (json.code !== 0) throw new ApiError(json.code, json.message ?? '请求失败')
  return json.data as T
}

export const api = {
  get: <T = unknown>(p: string) => request<T>('GET', p),
  post: <T = unknown>(p: string, b?: unknown) => request<T>('POST', p, b ?? {}),
  put: <T = unknown>(p: string, b?: unknown) => request<T>('PUT', p, b ?? {}),
  del: <T = unknown>(p: string) => request<T>('DELETE', p),
}
