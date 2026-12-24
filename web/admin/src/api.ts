export type Role = 'admin' | 'viewer'

export type Member = {
  id: number
  username: string
  role: Role
  created_at: string
}

export type Overview = { members: number; admins: number; events: number }

export type AuditEvent = {
  id: number
  action: string
  actor: string
  target: string
  detail: string
  created_at: string
  request_id?: string
}

type AuditPage = { events: AuditEvent[]; next_before?: number }

const messages: Record<string, string> = {
  authentication_required: '会话已结束，请重新登录。',
  administrator_required: '此账号没有管理权限。',
  invalid_credentials: '用户名或密码有误。',
  invalid_credentials_format: '用户名需为 3–32 位字母、数字或下划线，密码至少 15 个字符。',
  username_taken: '用户名已被使用。',
  last_administrator: '至少需要保留一名管理员。',
  try_again: '请求过于频繁，请稍后重试。',
}

class ApiError extends Error {
  constructor(readonly status: number, code: string) {
    super(messages[code] ?? '请求失败，请重试。')
  }
}

export function errorMessage(error: unknown) {
  return error instanceof ApiError ? error.message : '连接失败，请重试。'
}

async function request<T>(path: string, options: { method?: string; body?: unknown; signal?: AbortSignal } = {}) {
  const timeout = AbortSignal.timeout(8000)
  const response = await fetch(`/api/v1/${path}`, {
    method: options.method,
    headers: options.body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: options.body === undefined ? undefined : JSON.stringify(options.body),
    signal: options.signal ? AbortSignal.any([timeout, options.signal]) : timeout,
  })
  const data = await response.json().catch(() => null)
  if (!response.ok || data === null) throw new ApiError(response.status, data?.status ?? '')
  return data as T
}

type Credentials = { username: string; password: string }

export async function currentMember(signal?: AbortSignal) {
  try {
    return await request<Member>('auth/me', { signal })
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) return null
    throw error
  }
}

export const api = {
  login: (body: Credentials) => request<Member>('auth/login', { method: 'POST', body }),
  register: (body: Credentials) => request<Member>('auth/register', { method: 'POST', body }),
  logout: () => request<{ status: string }>('auth/logout', { method: 'POST' }),
  overview: (signal: AbortSignal) => request<Overview>('admin/overview', { signal }),
  audit: (signal?: AbortSignal, before?: number) =>
    request<AuditPage>(`admin/audit${before === undefined ? '' : `?before=${before}`}`, { signal }),
  members: (signal: AbortSignal) => request<Member[]>('admin/members', { signal }),
  changeRole: (id: number, role: Role) => request<Member>(`admin/members/${id}`, { method: 'PATCH', body: { role } }),
}
