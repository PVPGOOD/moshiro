export type Role = 'admin' | 'viewer'

export type SystemState = 'initializing' | 'healthy' | 'updating' | 'maintenance' | 'degraded'

export type SystemStatus = {
  state: SystemState
  admin_origin?: string
  display_origin?: string
  initialized_at?: string
}

export type Member = {
  id: number
  username: string
  email: string
  email_verified: boolean
  role: Role
  created_at: string
}

export type BuildInfo = {
  version: string
  commit: string
  build_time: string
}

export type RuntimeInfo = {
  mode: 'direct' | 'managed' | 'container'
  env: 'development' | 'production'
  os: string
  arch: string
  go: string
  engine?: string
}

export type UpdateState =
  | 'idle'
  | 'available'
  | 'pending'
  | 'downloading'
  | 'applying'
  | 'running'
  | 'succeeded'
  | 'failed'
  | 'healthy'
  | 'paused'
  | 'cancelled'
  | 'rolling_back'

export type UpdateSnapshot = {
  state: UpdateState
  current_version: string
  target_version?: string
  previous_version?: string
  release_url?: string
  asset_name?: string
  has_backup: boolean
  agents_paused: boolean
  progress: number
  downloaded_bytes?: number
  total_bytes?: number
  message?: string
  checked_at?: string
  updated_at?: string
}

export type Overview = { members: number; admins: number; events: number; system: SystemStatus }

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
  invalid_current_password: '当前密码有误。',
  invalid_credentials_format: '用户名需为 3–32 位字母、数字或下划线，密码至少 8 位且包含字母和数字。',
  invalid_email: '请输入有效的邮箱地址。',
  email_taken: '邮箱已被使用。',
  invalid_origin: '域名需为完整 http(s)://host[:port]，不能包含路径或通配符。',
  invalid_claim_code: '认领码无效，请核对后端运行日志。',
  already_initialized: '系统已完成初始化，请直接登录。',
  username_taken: '用户名已被使用。',
  last_administrator: '至少需要保留一名管理员。',
  cannot_delete_self: '不能删除当前登录账号。',
  container_update_manual: '容器运行请拉取新版本镜像并重建容器。',
  no_update_available: '当前已是最新版本。',
  no_backup_available: '没有可回滚的上一版本备份。',
  try_again: '请求过于频繁，请稍后重试。',
  cross_origin_request: '跨站请求被拒绝，请检查受信任域名配置。',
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

export type InitializePayload = Credentials & {
  claim_code: string
  email: string
  admin_origin: string
  display_origin: string
}

export async function currentMember(signal?: AbortSignal) {
  try {
    return await request<Member>('auth/me', { signal })
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) return null
    throw error
  }
}

export type CreateMemberPayload = Credentials & {
  email: string
  role: Role
}

export const api = {
  systemStatus: (signal?: AbortSignal) => request<{ state: SystemState }>('auth/status', { signal }),
  initialize: (body: InitializePayload) => request<Member>('auth/initialize', { method: 'POST', body }),
  login: (body: Credentials & { remember?: boolean }) => request<Member>('auth/login', { method: 'POST', body }),
  register: (body: Credentials) => request<Member>('auth/register', { method: 'POST', body }),
  logout: () => request<{ status: string }>('auth/logout', { method: 'POST' }),
  changePassword: (current_password: string, new_password: string) =>
    request<{ status: string }>('auth/password', { method: 'PATCH', body: { current_password, new_password } }),
  updateProfile: (username: string, email: string) =>
    request<Member>('auth/profile', { method: 'PATCH', body: { username, email } }),
  adminHealth: (signal?: AbortSignal) =>
    request<{ status: string; state: SystemState; build?: BuildInfo; runtime?: RuntimeInfo }>('admin/healthz', { signal }),
  updateStatus: (signal?: AbortSignal) => request<UpdateSnapshot>('admin/update', { signal }),
  checkUpdate: () => request<UpdateSnapshot>('admin/update/check', { method: 'POST' }),
  applyUpdate: () => request<UpdateSnapshot>('admin/update/apply', { method: 'POST' }),
  pauseUpdate: () => request<UpdateSnapshot>('admin/update/pause', { method: 'POST' }),
  resumeUpdate: () => request<UpdateSnapshot>('admin/update/resume', { method: 'POST' }),
  cancelUpdate: () => request<UpdateSnapshot>('admin/update/cancel', { method: 'POST' }),
  setAgentsPaused: (paused: boolean) =>
    request<UpdateSnapshot>('admin/update/agents-pause', { method: 'POST', body: { paused } }),
  rollbackUpdate: () => request<UpdateSnapshot>('admin/update/rollback', { method: 'POST' }),
  overview: (signal: AbortSignal) => request<Overview>('admin/overview', { signal }),
  audit: (signal?: AbortSignal, before?: number) =>
    request<AuditPage>(`admin/audit${before === undefined ? '' : `?before=${before}`}`, { signal }),
  members: (signal: AbortSignal) => request<Member[]>('admin/members', { signal }),
  createMember: (body: CreateMemberPayload) => request<Member>('admin/members', { method: 'POST', body }),
  changeRole: (id: number, role: Role) => request<Member>(`admin/members/${id}`, { method: 'PATCH', body: { role } }),
  deleteMember: (id: number) => request<{ status: string }>(`admin/members/${id}`, { method: 'DELETE' }),
}
