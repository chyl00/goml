// API 客户端：统一 envelope（{code,msg,data}，兼容旧版 message 字段）解析、Bearer 认证、401 自动登出、请求超时保护。
// 与后端契约严格一致：code=0 成功；非 0 抛出 ApiError（code + message）。
export const TOKEN_KEY = 'mcp_token'
export const REQUEST_TIMEOUT_MS = 20_000
export const DOWNLOAD_TIMEOUT_MS = 60_000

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

const AUTH_PAGES = ['/web/login', '/web/register', '/web/forgot-password', '/web/reset-password']

function onAuthPage(pathname: string): boolean {
  return AUTH_PAGES.some((s) => pathname === s || pathname.startsWith(`${s}/`))
}

// 当前页面转成 router 内部路径（去掉 /web 部署前缀），用于登录后回跳。
export function currentRouteRedirect(): string {
  const rawPath = window.location.pathname || '/'
  const routePath = rawPath.startsWith('/web/')
    ? rawPath.slice(4)
    : rawPath === '/web' ? '/' : rawPath
  return `${routePath}${window.location.search || ''}${window.location.hash || ''}`
}

// 401 统一处理：清 token，并在非认证页跳转登录页（携带 redirect 回跳当前路径）。
// 已导出给 SSE 等非 request() 调用方复用，避免 401 被当作普通网络错误反复重连。
export function handleAuthExpired() {
  clearToken()
  const p = window.location.pathname
  if (!onAuthPage(p)) {
    const redirect = encodeURIComponent(currentRouteRedirect())
    window.location.href = `/web/login?redirect=${redirect}`
  }
}

function throwUnauthorized(): never {
  handleAuthExpired()
  throw new ApiError(401, '登录已过期，请重新登录')
}

function isAbortError(e: unknown): boolean {
  return !!e && typeof e === 'object' && (e as { name?: unknown }).name === 'AbortError'
}

// fetchWithTimeout 统一请求超时：默认 20s，上传/下载 60s；超时抛出 ApiError(-2)。
async function fetchWithTimeout(
  input: string,
  init: RequestInit = {},
  timeoutMs: number = REQUEST_TIMEOUT_MS,
): Promise<Response> {
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), timeoutMs)
  try {
    return await fetch(input, { ...init, signal: controller.signal })
  } catch (e) {
    if (isAbortError(e)) throw new ApiError(-2, '请求超时，请稍后重试')
    throw e
  } finally {
    clearTimeout(timer)
  }
}

// parseDispositionFilename 从 Content-Disposition 头解析下载文件名（支持 RFC 5987 filename*）。
export function parseDispositionFilename(disposition: string): string {
  if (!disposition) return ''
  const star = /filename\*\s*=\s*UTF-8''([^;]+)/i.exec(disposition)
  if (star?.[1]) {
    try {
      return decodeURIComponent(star[1].trim().replace(/^"|"$/g, ''))
    } catch {
      return star[1].trim().replace(/^"|"$/g, '')
    }
  }
  const plain = /filename\s*=\s*"?([^";]+)"?/i.exec(disposition)
  return plain?.[1]?.trim() ?? ''
}

// downloadFile 携带 Bearer token 下载二进制文件（导出归档等），自动触发浏览器保存。
export async function downloadFile(path: string, fallbackName = 'download'): Promise<string> {
  const headers: Record<string, string> = {}
  const token = getToken()
  if (token) headers.Authorization = `Bearer ${token}`
  let res: Response
  try {
    res = await fetchWithTimeout(`/api/v1${path}`, { method: 'GET', headers }, DOWNLOAD_TIMEOUT_MS)
  } catch (e) {
    if (e instanceof ApiError) throw e
    throw new ApiError(-1, '网络异常，请检查服务是否可用')
  }
  if (res.status === 401) throwUnauthorized()
  if (!res.ok) {
    let code = res.status
    let msg = `下载失败（HTTP ${res.status}）`
    try {
      const json = await res.json() as { code?: number; msg?: string; message?: string }
      if (typeof json.code === 'number') code = json.code
      const message = json.msg ?? json.message
      if (message) msg = message
    } catch {
      // 非 JSON 错误响应沿用 HTTP 状态描述
    }
    throw new ApiError(code, msg)
  }
  const filename = parseDispositionFilename(res.headers?.get?.('Content-Disposition') ?? '') || fallbackName
  const blob = await res.blob()
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(url)
  return filename
}

export async function request<T = unknown>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json' }
  const token = getToken()
  if (token) headers.Authorization = `Bearer ${token}`

  let res: Response
  try {
    res = await fetchWithTimeout(`/api/v1${path}`, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch (e) {
    if (e instanceof ApiError) throw e
    throw new ApiError(-1, '网络异常，请检查服务是否可用')
  }

  if (res.status === 401) throwUnauthorized()

  let json: { code: number; msg?: string; message?: string; data?: T }
  try {
    json = await res.json()
  } catch {
    throw new ApiError(res.status, `响应解析失败（HTTP ${res.status}）`)
  }

  if (json.code !== 0) {
    const rawMsg = json.msg ?? json.message ?? ''
    const msg = json.code === 403 && /insufficient|forbidden/i.test(rawMsg)
      ? '无权限执行该操作'
      : (rawMsg || '请求失败')
    throw new ApiError(json.code, msg)
  }
  return json.data as T
}

export const api = {
  get: <T = unknown>(p: string) => request<T>('GET', p),
  post: <T = unknown>(p: string, b?: unknown) => request<T>('POST', p, b ?? {}),
  put: <T = unknown>(p: string, b?: unknown) => request<T>('PUT', p, b ?? {}),
  del: <T = unknown>(p: string) => request<T>('DELETE', p),
}

// uploadFile multipart 上传（数据集版本文件等）：FormData 不手动设置 Content-Type（由浏览器自动带 boundary）。
export async function uploadFile<T = unknown>(
  path: string,
  file: File,
  fields: Record<string, string> = {},
  timeoutMs = DOWNLOAD_TIMEOUT_MS,
): Promise<T> {
  const form = new FormData()
  form.append('file', file)
  for (const [k, v] of Object.entries(fields)) form.append(k, v)
  const headers: Record<string, string> = {}
  const token = getToken()
  if (token) headers.Authorization = `Bearer ${token}`
  let res: Response
  try {
    res = await fetchWithTimeout(`/api/v1${path}`, { method: 'POST', headers, body: form }, timeoutMs)
  } catch (e) {
    if (e instanceof ApiError) throw e
    throw new ApiError(-1, '网络异常，请检查服务是否可用')
  }
  if (res.status === 401) throwUnauthorized()
  const json = (await res.json()) as { code: number; msg?: string; message?: string; data?: T }
  if (json.code !== 0) {
    const rawMsg = json.msg ?? json.message ?? ''
    const msg = json.code === 403 && /insufficient|forbidden/i.test(rawMsg)
      ? '无权限执行该操作'
      : (rawMsg || '上传失败')
    throw new ApiError(json.code, msg)
  }
  return json.data as T
}