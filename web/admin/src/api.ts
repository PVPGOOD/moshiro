export type Role = 'admin' | 'viewer'

export type SystemState = 'initializing' | 'healthy' | 'updating' | 'maintenance' | 'degraded'

export type SystemStatus = {
  state: SystemState
  state_label?: string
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
  role_label?: string
  created_at: string
}

export type BuildInfo = {
  version: string
  commit: string
  build_time: string
}

export type RuntimeInfo = {
  mode: 'direct' | 'managed' | 'container'
  mode_label?: string
  env: 'development' | 'production'
  env_label?: string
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

export type ChangelogCategory = {
  code: string
  label: string
  tone: 'success' | 'info' | 'warning' | 'danger'
}

export type PolicyOption = {
  code: string
  label: string
}

export type UpdateSnapshot = {
  automatic_update_label?: string
  state: UpdateState
  state_label?: string
  current_version: string
  web_version?: string
  target_version?: string
  previous_version?: string
  update_scope?: 'full' | 'web'
  update_scope_label?: string
  release_url?: string
  release_notes?: string
  previous_release_notes?: string
  changelog_categories?: ChangelogCategory[]
  asset_name?: string
  has_backup: boolean
  agents_paused: boolean
  progress: number
  downloaded_bytes?: number
  total_bytes?: number
  message?: string
  trigger_mode?: 'native' | 'container'
  container_pull_policy?: string
  container_pull_policy_label?: string
  container_pull_policy_options?: PolicyOption[]
  container_mirror?: string
  github_mirror?: string
  agent_github_mirror?: string
  deadline_at?: string
  has_logs?: boolean
  checked_at?: string
  updated_at?: string
}

export type UpdateLogsResponse = {
  lines: string[]
  updated_at?: string
}

export type TrafficOption = { code: string; label: string }
export type TrafficRangeOption = { code: string; label: string; seconds: number }
export type TrafficStatusBucket = { code: string; label: string; tone: 'success' | 'info' | 'warning' | 'danger'; count: number }
export type TrafficTrendPoint = { ts: number; count: number; errors: number }

export type TrafficAlert = {
  ip: string
  country?: string
  method: string
  path: string
  sensitive_label: string
  tone: 'success' | 'info' | 'warning' | 'danger'
  count: number
  errors: number
  last_seen: string
}

export type TrafficSummary = {
  range: string
  day?: string
  ranges: TrafficRangeOption[]
  kinds: TrafficOption[]
  methods?: TrafficOption[]
  total_requests: number
  rpm: number
  error_count: number
  error_rate: number
  avg_latency_ms: number
  p95_latency_ms: number
  unique_ips: number
  sensitive_count: number
  sensitive_hint?: string
  total_bytes: number
  statuses: TrafficStatusBucket[]
  trend: TrafficTrendPoint[]
  alerts: TrafficAlert[]
}

export type TrafficPathStat = {
  method: string
  path: string
  kind: string
  kind_label: string
  sensitive?: boolean
  sensitive_label?: string
  sensitive_tone?: 'success' | 'info' | 'warning' | 'danger'
  count: number
  errors: number
  error_rate: number
  avg_ms: number
  p95_ms: number
  share: number
}

export type TrafficIPStat = {
  ip: string
  country?: string
  count: number
  errors: number
  last_seen: string
}

export type TrafficUAStat = {
  ua: string
  count: number
  share: number
}

export type TrafficPathsResponse = {
  total: number
  group_total: number
  page: number
  per_page: number
  has_prev: boolean
  has_next: boolean
  items: TrafficPathStat[]
}

export type TrafficClients = {
  ips: TrafficIPStat[]
  ip_total: number
  uas: TrafficUAStat[]
  ua_total: number
  page: number
  per_page: number
  has_prev: boolean
  has_next: boolean
}

export type TrafficFilterParams = {
  range?: string
  kind?: string
  day?: string
  method?: string
  path?: string
  path_exact?: boolean
  ip?: string
  ip_exact?: boolean
  ua?: string
  request_id?: string
  status?: string
  sensitive?: boolean
  q?: string
  sort?: string
  order?: 'asc' | 'desc'
  page?: number
  per_page?: number
  limit?: number
}

export type TrafficDeleteRequest = {
  ids?: number[]
  range?: string
  day?: string
  kind?: string
  method?: string
  path?: string
  path_exact?: boolean
  ip?: string
  ip_exact?: boolean
  ua?: string
  request_id?: string
  status?: string
  sensitive?: boolean
  include_rollup?: boolean
  dry_run?: boolean
}

export type TrafficDeleteResponse = {
  events_deleted: number
  rollup_deleted: number
  dry_run: boolean
  rollup_applicable: boolean
}

export type TrafficBanPolicy = {
  enabled: boolean
  max_404: number
  window_sec: number
  ban_minutes: number
  include_static: boolean
  auth_ban_enabled: boolean
  max_auth_fail: number
  auth_window_sec: number
  scan_ban_enabled: boolean
  scan_max_hits: number
  scan_patterns: string[]
  whitelist: string[]
  updated_at?: string
}

export type TrafficIPBan = {
  ip: string
  reason: string
  source: string
  source_label: string
  source_tone: 'success' | 'info' | 'warning' | 'danger'
  trigger_count: number
  blocked_count: number
  active: boolean
  created_at: string
  expires_at?: string
}

export type TrafficBansResponse = {
  policy: TrafficBanPolicy
  items: TrafficIPBan[]
  total: number
}

export type TrafficEventLog = {
  id: number
  time: string
  method: string
  path: string
  kind: string
  kind_label: string
  sensitive?: boolean
  sensitive_label?: string
  sensitive_tone?: 'success' | 'info' | 'warning' | 'danger'
  status: number
  status_tone: 'success' | 'info' | 'warning' | 'danger'
  latency_ms: number
  bytes: number
  ip: string
  country?: string
  ua?: string
  request_id?: string
}

export type TrafficLogsResponse = {
  items: TrafficEventLog[]
  total: number
  page: number
  per_page: number
  has_prev: boolean
  has_next: boolean
}

export type TrafficDayStat = {
  day: string
  total: number
  errors: number
  unique_ips: number
  total_bytes: number
}

export type StorageCategoryEntry = {
  code: string
  label: string
  bytes: number
  percent: number
}

export type StorageFileEntry = {
  path: string
  category: string
  category_label: string
  managed_state: 'managed' | 'legacy' | 'unmanaged'
  managed_label: string
  source_code?: string
  deletable: boolean
  bytes: number
  modified_at?: string
}

export type ASNSourceMeta = {
  code: string
  file: string
  label: string
  exists: boolean
  bytes: number
  updated_at?: string
}

export type StorageTableStat = {
  name: string
  rows: number
  bytes: number
  estimated?: boolean
}

export type StorageDBReport = {
  label: string
  path: string
  db_bytes: number
  wal_bytes: number
  shm_bytes: number
  total_bytes: number
  page_size: number
  page_count: number
  freelist_count: number
  reclaimable_bytes: number
  auto_vacuum: number
  journal_mode: string
  tables: StorageTableStat[]
}

export type StoragePolicy = {
  raw_retention_min: number
  minutely_hot_hours: number
  metrics_retention_days: number
  proc_retention_days: number
  probe_detail_days: number
  rtt_samples_days: number
  traffic_retention_days: number
  codec: string
  journal_size_limit_mb: number
  disk_warn_percent: number
  max_data_dir_mb: number
  updated_at?: string
}

export type StorageOverview = {
  data_dir: string
  total_bytes: number
  disk_total_bytes: number
  disk_free_bytes: number
  categories: StorageCategoryEntry[]
  largest_files: StorageFileEntry[]
  legacy_count: number
  legacy_bytes: number
  asn_sources: ASNSourceMeta[]
  databases: StorageDBReport[]
  policy: StoragePolicy
}

export type MigrateStepResult = {
  id: string
  target: string
  description: string
  needs_vacuum?: boolean
  status: string
  detail?: string
}

export type MigrateInspectReport = {
  dry_run: boolean
  before_bytes: number
  after_bytes: number
  reclaimed_bytes: number
  steps: MigrateStepResult[]
}

export type MetricDaySummary = {
  day: string
  telemetry_count: number
  probe_count: number
  diag_count: number
  total: number
}

export type MetricDeleteDayResponse = MetricDaySummary

export type TrafficDeleteDayResponse = {
  day: string
  deleted: number
  rollup_deleted?: number
}

export type NotifyOption = { code: string; label: string; group?: string; group_label?: string }

export type NotifyPendingEntry = {
  event: string
  ip?: string
  target?: string
  suppressed: number
  total_5m: number
  last_sent: string
}

export type NotifyConfigView = {
  enabled: boolean
  provider: string
  url: string
  has_secret: boolean
  events: string[]
  updated_at?: string
  providers: NotifyOption[]
  event_options: NotifyOption[]
  pending_count: number
  pending: NotifyPendingEntry[]
}

export type APIKeyScopeOption = {
  code: string
  label: string
  group: string
  group_label: string
  read_only: boolean
}

export type APIKeyPresetOption = {
  code: string
  label: string
  scopes: string[]
}

export type APIKey = {
  id: number
  name: string
  prefix: string
  scopes: string[]
  status: 'active' | 'expired' | 'revoked'
  status_label: string
  status_tone: 'success' | 'info' | 'warning' | 'danger'
  expires_at?: string
  last_used_at?: string
  created_by: string
  created_at: string
  revoked_at?: string
}

export type APIKeyListView = {
  items: APIKey[]
  scopes: APIKeyScopeOption[]
  presets: APIKeyPresetOption[]
}

export type CreatedAPIKey = {
  key: APIKey
  secret_key: string
}

export type MCPToolInfo = {
  name: string
  description: string
  scope: string
  group: string
  group_label: string
}

export type MCPInfo = {
  enabled: boolean
  endpoint: string
  protocol: string
  tools: MCPToolInfo[]
}

export type AgentOption = {
  code: string
  label: string
  tone?: 'success' | 'info' | 'warning' | 'danger' | 'neutral'
}

export type AgentTelemetry = {
  health?: { capabilities?: string[] }
  cpu_cores: number
  cpu_percent: number
  load1?: number
  mem_total_bytes: number
  mem_used_bytes: number
  mem_percent: number
  disk_total_bytes: number
  disk_used_bytes: number
  disk_percent: number
  disk_path?: string
  process_count: number
  host_uptime_sec: number
  host_boot_time?: string
  os_name?: string
  net_rx_bytes_per_sec?: number
  net_tx_bytes_per_sec?: number
  net_rx_total_bytes?: number
  net_tx_total_bytes?: number
  agent_pid?: number
  agent_rss_bytes?: number
  agent_goroutines?: number
  agent_uptime_sec?: number
  has_ipv4?: boolean
  has_ipv6?: boolean
  public_ipv4?: string
  public_ipv6?: string
  collected_at?: string
}

export type QUICHealthSummary = {
  runs: number
  success_rate: number
  avg_handshake_ms?: number
  avg_rtt_ms?: number
  avg_loss_rate?: number
  pmtu_1200_ok?: boolean
  last_error_kind?: string
  last_probe_at?: string
}

export type DisplayTelemetryFields = {
  system: boolean
  cpu: boolean
  memory: boolean
  disk: boolean
  network: boolean
  process: boolean
  uptime: boolean
  health: boolean
}

export type ProcessSnapshot = {
  ts: number
  total: number
  entries: { pid: number; ppid?: number; comm: string; cmdline?: string; cpu_percent: number; rss_bytes: number; threads?: number; io_read_bps?: number; io_write_bps?: number }[]
}

export type ProcessPolicy = { proc_live: boolean; proc_cmd: boolean; proc_history: boolean; proc_sample_sec: number; proc_top_k: number }

export type AgentNode = ProcessPolicy & {
  id: number
  name: string
  region: string
  probe_host: string
  probe_host_v4?: string
  probe_host_v6?: string
  probe_port: number
  protocols: string[]
  heartbeat_sec: number
  telemetry_sample_sec: number
  telemetry_report_sec: number
  light_report_sec: number
  max_bandwidth_mb: number
  max_concurrency: number
  auto_update: boolean
  update_check_interval_min: number
  update_channel: 'stable' | 'pinned' | string
  update_pinned_version?: string
  update_download_base?: string
  github_mirror?: string
  paused: boolean
  disabled: boolean
  enrolled: boolean
  probe_ready: boolean
  tcp_ready: boolean
  quic_ready: boolean
  quic_alpn?: string
  quic_error?: string
  quic_status: string
  quic_status_label: string
  quic_status_tone: 'success' | 'info' | 'warning' | 'danger' | 'neutral'
  quic_summary?: QUICHealthSummary
  public_ipv4?: string
  public_ipv6?: string
  config_version: number
  config_applied_version: number
  config_synced_at?: string
  config_sync_error?: string
  config_sync_state: string
  config_sync_label: string
  config_sync_tone: 'success' | 'info' | 'warning' | 'danger' | 'neutral'
  state: string
  state_label: string
  state_tone: 'success' | 'info' | 'warning' | 'danger' | 'neutral'
  work_state: string
  work_state_label: string
  work_state_tone: 'success' | 'info' | 'warning' | 'danger' | 'neutral'
  update_state: string
  update_state_label: string
  update_state_tone: 'success' | 'info' | 'warning' | 'danger' | 'neutral'
  update_progress: number
  update_target_version?: string
  update_message?: string
  token_prefix?: string
  token_expires_at?: string
  version?: string
  commit?: string
  os?: string
  arch?: string
  telemetry?: AgentTelemetry
  display_fields?: DisplayTelemetryFields
  last_heartbeat_at?: string
  last_error?: string
  created_at: string
  updated_at: string
}

export type AgentNodeListView = {
  items: AgentNode[]
  state_options: AgentOption[]
  work_state_options: AgentOption[]
  protocol_options: AgentOption[]
  update_channel_options?: AgentOption[]
  display_defaults: DisplayTelemetryFields
}

export type AdminAgentOverviewItem = {
  id: number
  name: string
  region: string
  os?: string
  arch?: string
  state: string
  state_label: string
  state_tone: 'success' | 'info' | 'warning' | 'danger' | 'neutral'
  work_state: string
  work_state_label: string
  work_state_tone: 'success' | 'info' | 'warning' | 'danger' | 'neutral'
  version?: string
  commit?: string
  update_available: boolean
  update_message?: string
  update_target_version?: string
  auto_update: boolean
  update_channel: string
  update_state: string
  update_state_label: string
  update_state_tone: 'success' | 'info' | 'warning' | 'danger' | 'neutral'
  public_ipv4?: string
  public_ipv6?: string
  probe_port: number
  tcp_ready: boolean
  quic_ready: boolean
  quic_alpn?: string
  quic_error?: string
  quic_status: string
  quic_status_label: string
  quic_status_tone: 'success' | 'info' | 'warning' | 'danger' | 'neutral'
  quic_summary?: QUICHealthSummary
  config_version: number
  config_applied_version: number
  config_sync_state: string
  config_sync_label: string
  config_sync_tone: 'success' | 'info' | 'warning' | 'danger' | 'neutral'
  config_sync_error?: string
  last_heartbeat_at?: string
  last_error?: string
}

export type AdminAgentOverview = {
  total: number
  online: number
  degraded: number
  offline: number
  pending: number
  quic_ready_count: number
  dual_stack_count: number
  latest_release_tag?: string
  nodes: AdminAgentOverviewItem[]
}

export type AgentProbeReport = {
  id: number
  attempt_id: string
  task_id: number
  agent_id: number
  protocol: string
  ip_family?: string
  remote_ip?: string
  alpn?: string
  direction: string
  success: boolean
  http_status?: number
  error_kind?: string
  error?: string
  connect_ms: number
  tls_ms?: number
  ttfb_ms?: number
  total_ms?: number
  rtt_ms?: number
  min_rtt_ms?: number
  rtt_p50_ms?: number
  rtt_p95_ms?: number
  rtt_p99_ms?: number
  rtt_max_ms?: number
  rtt_jitter_ms?: number
  tail_ratio?: number
  throughput_mbps: number
  upload_mbps?: number
  bytes_received: number
  cwnd_bytes?: number
  pmtu_bytes?: number
  congestion_algo?: string
  tls_version?: string
  final_state?: string
  tcp_state?: string
  ca_state?: string
  loss_rate?: number
  retransmits?: number
  created_at?: string
}

export type ProtocolComparison = {
  protocol: string
  protocol_label: string
  ip_family?: string
  direction: string
  runs: number
  success_runs: number
  success_rate: number
  avg_connect_ms: number
  p95_connect_ms: number
  avg_tls_ms: number
  avg_ttfb_ms: number
  p95_ttfb_ms: number
  rtt_min_ms: number
  rtt_avg_ms: number
  rtt_p50_ms: number
  rtt_p95_ms: number
  rtt_p99_ms: number
  rtt_max_ms: number
  tail_ratio: number
  avg_jitter_ms: number
  avg_throughput_mbps: number
  avg_loss_rate: number
  total_retransmits: number
  rtt_sample_count: number
}

export type ProbeCompareSummary = {
  task_id?: number
  since_hours: number
  direction?: string
  total_runs: number
  groups: ProtocolComparison[]
}

export type AgentInstallCommands = {
  token: string
  expires_at: string
  shell_cmd: string
  powershell_cmd: string
}

export type CreatedAgentNode = {
  node: AgentNode
  install: AgentInstallCommands
}

export type AgentTask = {
  id: number
  name: string
  source_agent_id: number
  source_agent_name: string
  target_agent_id: number
  target_agent_name: string
  protocol: string
  protocol_label: string
  ip_family?: string
  bidirectional: boolean
  light_enabled: boolean
  light_interval_sec: number
  light_payload_bytes: number
  bulk_enabled: boolean
  interval_sec: number
  duration_sec: number
  max_bytes_mb: number
  enabled: boolean
  status: string
  status_label: string
  status_tone: 'success' | 'info' | 'warning' | 'danger' | 'neutral'
  last_run_at?: string
  created_at: string
  updated_at: string
}

export type AgentTaskListView = {
  items: AgentTask[]
  protocol_options: AgentOption[]
  ip_family_options?: AgentOption[]
}

export type DiagParams = {
  ip_family?: string
  protocol?: string
  port?: number
  record_type?: string
  server?: string
  sni?: string
  count?: number
  max_hops?: number
  queries?: number
  timeout_sec?: number
}

export type DiagRunRequest = DiagParams & {
  agent_id: number
  target_agent_id?: number
  bidirectional?: boolean
  kind: string
  target: string
}

export type BidirectionalDiagResult = {
  kind: string
  ip_family?: string
  forward?: DiagResult
  reverse?: DiagResult
  forward_error?: string
  reverse_error?: string
}

export type DiagResult = {
  id?: number
  request_id?: string
  task_id?: number
  agent_id?: number
  agent_name?: string
  kind: string
  kind_label?: string
  target: string
  target_ip?: string
  ip_family?: string
  success: boolean
  error_kind?: string
  error?: string
  latency_ms?: number
  total_ms?: number
  http?: Record<string, unknown>
  dns?: Record<string, unknown>
  pmtu?: Record<string, unknown>
  ping?: Record<string, unknown>
  trace?: Record<string, unknown>
  collected_at?: string
  created_at?: string
}

export type DiagTask = {
  id: number
  name: string
  agent_id: number
  agent_name: string
  target_agent_id?: number
  target_agent_name?: string
  kind: string
  kind_label: string
  target: string
  params: DiagParams
  interval_sec: number
  enabled: boolean
  status: string
  status_label: string
  status_tone: 'success' | 'info' | 'warning' | 'danger' | 'neutral'
  last_run_at?: string
  latest?: DiagResult
  created_at: string
  updated_at: string
}

export type DiagTaskListView = {
  items: DiagTask[]
  kind_options: AgentOption[]
  ip_family_options: AgentOption[]
}

export type Overview = {
  members: number
  admins: number
  events: number
  system: SystemStatus
  agents: AdminAgentOverview
}

export type AuditEvent = {
  id: number
  action: string
  action_label?: string
  action_tone?: 'success' | 'info' | 'warning' | 'danger'
  actor: string
  target: string
  detail: string
  ip?: string
  ua?: string
  created_at: string
  request_id?: string
}

type AuditPage = { events: AuditEvent[]; next_before?: number }

class ApiError extends Error {
  constructor(readonly status: number, message?: string) {
    super(message || '请求失败，请重试。')
  }
}

export function errorMessage(error: unknown) {
  if (error instanceof ApiError) return error.message
  if (error instanceof DOMException && (error.name === 'TimeoutError' || error.name === 'AbortError')) {
    return '请求超时，请稍后重试。'
  }
  return '连接失败，请重试。'
}

async function request<T>(path: string, options: { method?: string; body?: unknown; signal?: AbortSignal; timeoutMs?: number } = {}) {
  const timeout = AbortSignal.timeout(options.timeoutMs ?? 8000)
  const response = await fetch(`/api/v1/${path}`, {
    method: options.method,
    headers: options.body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: options.body === undefined ? undefined : JSON.stringify(options.body),
    signal: options.signal ? AbortSignal.any([timeout, options.signal]) : timeout,
  })
  const data = await response.json().catch(() => null)
  if (!response.ok || data === null) throw new ApiError(response.status, data?.message)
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

export type DiagStreamPingSample = {
  seq: number
  ok: boolean
  rtt_ms?: number
  ttl?: number
  mode?: string
}

export type DiagStreamEvent =
  | { event: 'start'; data: { kind?: string; target_ip?: string; ip_family?: string; message?: string } }
  | { event: 'hop'; data: { target_ip?: string; ip_family?: string; hop: Record<string, unknown> } }
  | { event: 'ping'; data: { target_ip?: string; ip_family?: string; ping: DiagStreamPingSample } }
  | { event: 'result'; data: DiagResult }
  | { event: 'error'; data: { message: string } }

async function streamAgentDiag(body: DiagRunRequest, options: { signal?: AbortSignal; onEvent: (ev: DiagStreamEvent) => void }): Promise<DiagResult | null> {
  const timeout = AbortSignal.timeout(65000)
  const signal = options.signal ? AbortSignal.any([timeout, options.signal]) : timeout
  const response = await fetch('/api/v1/admin/agent-diag/stream', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' },
    credentials: 'same-origin',
    body: JSON.stringify(body),
    signal,
  })
  if (!response.ok || !response.body) {
    const data = await response.json().catch(() => null)
    throw new ApiError(response.status, data?.message)
  }
  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  let buf = ''
  let finalResult: DiagResult | null = null
  const dispatch = (block: string) => {
    let eventName = 'message'
    const dataLines: string[] = []
    for (const line of block.split(/\r?\n/)) {
      if (line.startsWith('event:')) eventName = line.slice(6).trim()
      else if (line.startsWith('data:')) dataLines.push(line.slice(5).trim())
    }
    if (dataLines.length === 0) return
    let parsed: unknown
    try {
      parsed = JSON.parse(dataLines.join('\n'))
    } catch {
      return
    }
    if (eventName === 'start' || eventName === 'hop' || eventName === 'ping' || eventName === 'result' || eventName === 'error') {
      options.onEvent({ event: eventName, data: parsed } as DiagStreamEvent)
      if (eventName === 'result') finalResult = parsed as DiagResult
    }
  }
  while (true) {
    const { value, done } = await reader.read()
    if (done) break
    buf += decoder.decode(value, { stream: true })
    let idx = buf.indexOf('\n\n')
    while (idx >= 0) {
      const block = buf.slice(0, idx)
      buf = buf.slice(idx + 2)
      dispatch(block)
      idx = buf.indexOf('\n\n')
    }
  }
  if (buf.trim()) dispatch(buf)
  return finalResult
}

function buildTrafficQuery(params: TrafficFilterParams): string {
  const q = new URLSearchParams()
  if (params.range) q.set('range', params.range)
  if (params.kind) q.set('kind', params.kind)
  if (params.day) q.set('day', params.day)
  if (params.method) q.set('method', params.method)
  if (params.path) q.set('path', params.path)
  if (params.path_exact) q.set('path_exact', '1')
  if (params.ip) q.set('ip', params.ip)
  if (params.ip_exact) q.set('ip_exact', '1')
  if (params.ua) q.set('ua', params.ua)
  if (params.request_id) q.set('request_id', params.request_id)
  if (params.status) q.set('status', params.status)
  if (params.sensitive) q.set('sensitive', '1')
  if (params.q) q.set('q', params.q)
  if (params.sort) q.set('sort', params.sort)
  if (params.order) q.set('order', params.order)
  if (params.page && params.page > 0) q.set('page', String(params.page))
  if (params.per_page && params.per_page > 0) q.set('per_page', String(params.per_page))
  if (params.limit && params.limit > 0) q.set('limit', String(params.limit))
  return q.toString()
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
    request<{ status: string; state: SystemState; state_label?: string; build?: BuildInfo; web_version?: string; runtime?: RuntimeInfo }>('admin/healthz', { signal }),
  updateStatus: (signal?: AbortSignal) => request<UpdateSnapshot>('admin/update', { signal }),
  updateLogs: (limit = 200, signal?: AbortSignal) =>
    request<UpdateLogsResponse>(`admin/update/logs?limit=${limit}`, { signal }),
  checkUpdate: () => request<UpdateSnapshot>('admin/update/check', { method: 'POST', timeoutMs: 35000 }),
  downloadUpdate: () => request<UpdateSnapshot>('admin/update/download', { method: 'POST' }),
  applyUpdate: () => request<UpdateSnapshot>('admin/update/apply', { method: 'POST' }),
  pauseUpdate: () => request<UpdateSnapshot>('admin/update/pause', { method: 'POST' }),
  resumeUpdate: () => request<UpdateSnapshot>('admin/update/resume', { method: 'POST' }),
  cancelUpdate: () => request<UpdateSnapshot>('admin/update/cancel', { method: 'POST' }),
  setAgentsPaused: (paused: boolean) =>
    request<UpdateSnapshot>('admin/update/agents-pause', { method: 'POST', body: { paused } }),
  setContainerPolicy: (body: { policy: string; mirror?: string; github_mirror?: string; agent_github_mirror?: string }) =>
    request<UpdateSnapshot>('admin/update/container-policy', { method: 'POST', body }),
  rollbackUpdate: () => request<UpdateSnapshot>('admin/update/rollback', { method: 'POST' }),
  trafficSummary: (params: TrafficFilterParams, signal?: AbortSignal) =>
    request<TrafficSummary>(`admin/traffic/summary?${buildTrafficQuery(params)}`, { signal }),
  trafficPaths: (params: TrafficFilterParams, signal?: AbortSignal) =>
    request<TrafficPathsResponse>(`admin/traffic/paths?${buildTrafficQuery(params)}`, { signal }),
  trafficClients: (params: TrafficFilterParams, signal?: AbortSignal) =>
    request<TrafficClients>(`admin/traffic/clients?${buildTrafficQuery(params)}`, { signal }),
  trafficLogs: (params: TrafficFilterParams, signal?: AbortSignal) =>
    request<TrafficLogsResponse>(`admin/traffic/logs?${buildTrafficQuery(params)}`, { signal }),
  trafficDays: (params: TrafficFilterParams, signal?: AbortSignal) =>
    request<{ items: TrafficDayStat[] }>(`admin/traffic/days?${buildTrafficQuery(params)}`, { signal }),
  trafficDeleteDay: (day: string) =>
    request<TrafficDeleteDayResponse>(`admin/traffic/days/${encodeURIComponent(day)}`, { method: 'DELETE' }),
  trafficDelete: (body: TrafficDeleteRequest) =>
    request<TrafficDeleteResponse>('admin/traffic/delete', { method: 'POST', body }),
  trafficBansList: (params: { q?: string; active_only?: boolean } = {}, signal?: AbortSignal) => {
    const q = new URLSearchParams()
    if (params.q) q.set('q', params.q)
    if (params.active_only) q.set('active_only', '1')
    const qs = q.toString()
    return request<TrafficBansResponse>(`admin/traffic/bans${qs ? `?${qs}` : ''}`, { signal })
  },
  trafficBanAdd: (body: { ip: string; reason?: string; ban_minutes: number }) =>
    request<TrafficIPBan>('admin/traffic/bans', { method: 'POST', body }),
  trafficBanRemove: (ip: string) =>
    request<{ ip: string; removed: boolean }>(`admin/traffic/bans?ip=${encodeURIComponent(ip)}`, { method: 'DELETE' }),
  trafficBanSetPolicy: (body: Omit<TrafficBanPolicy, 'updated_at'>) =>
    request<TrafficBanPolicy>('admin/traffic/bans/policy', { method: 'PUT', body }),
  metricDays: (signal?: AbortSignal) =>
    request<{ items: MetricDaySummary[] }>('admin/metrics/days', { signal }),
  metricDeleteDay: (day: string) =>
    request<MetricDeleteDayResponse>(`admin/metrics/days/${encodeURIComponent(day)}`, { method: 'DELETE' }),
  storageOverview: (signal?: AbortSignal) =>
    request<StorageOverview>('admin/storage/overview', { signal }),
  storageMigrateInspect: (signal?: AbortSignal) =>
    request<MigrateInspectReport>('admin/storage/migrate/inspect', { signal }),
  storagePrune: (dry_run: boolean) =>
    request<{ dry_run: boolean; traffic_rows: number; proc_hot_rows: number; proc_chunks: number; moshiro: Record<string, number> }>('admin/storage/prune', { method: 'POST', body: { dry_run } }),
  storageCompact: (full_vacuum = false) =>
    request<{ full_vacuum: boolean; metrics?: Record<string, unknown> }>('admin/storage/compact', { method: 'POST', body: { full_vacuum } }),
  storageRefreshASN: (source = 'all') =>
    request<{ source: string; results: Record<string, string>; error?: string }>('admin/storage/asn/refresh', { method: 'POST', body: { source }, timeoutMs: 180000 }),
  storageDeleteFile: (path: string, dry_run = false) =>
    request<{ dry_run: boolean; file: StorageFileEntry }>('admin/storage/file', { method: 'DELETE', body: { path, dry_run } }),
  storageCleanLegacy: (dry_run = false) =>
    request<{ dry_run: boolean; count: number; total_bytes: number; files: StorageFileEntry[] }>('admin/storage/legacy/clean', { method: 'POST', body: { dry_run } }),
  notifyGet: (signal?: AbortSignal) => request<NotifyConfigView>('admin/notify', { signal }),
  notifySave: (body: { enabled: boolean; provider: string; url: string; secret?: string; clear_secret?: boolean; events: string[] }) =>
    request<NotifyConfigView>('admin/notify', { method: 'PATCH', body }),
  notifyTest: () => request<{ ok: boolean; status: number; message: string }>('admin/notify/test', { method: 'POST' }),
  notifyClearPending: () => request<NotifyConfigView>('admin/notify/clear', { method: 'POST' }),
  apiKeys: (signal?: AbortSignal) => request<APIKeyListView>('admin/apikeys', { signal }),
  createAPIKey: (body: { name: string; scopes: string[]; expires_days: number }) =>
    request<CreatedAPIKey>('admin/apikeys', { method: 'POST', body }),
  updateAPIKey: (id: number, body: { name: string; scopes: string[] }) =>
    request<APIKey>(`admin/apikeys/${id}`, { method: 'PATCH', body }),
  revokeAPIKey: (id: number) => request<APIKey>(`admin/apikeys/${id}`, { method: 'DELETE' }),
  mcpInfo: (signal?: AbortSignal) => request<MCPInfo>('admin/mcp/info', { signal }),
  setMCPConfig: (enabled: boolean) =>
    request<MCPInfo>('admin/mcp/config', { method: 'PATCH', body: { enabled } }),
  agents: (signal?: AbortSignal) => request<AgentNodeListView>('admin/agents', { signal }),
  saveAgentDisplayConfig: (body: DisplayTelemetryFields) =>
    request<DisplayTelemetryFields>('admin/agents/display-config', { method: 'PATCH', body }),
  createAgent: (body: { name: string; region: string; probe_host: string; probe_host_v4?: string; probe_host_v6?: string; probe_port: number; protocols: string[]; heartbeat_sec: number; telemetry_sample_sec?: number; telemetry_report_sec?: number; light_report_sec?: number; max_bandwidth_mb: number; max_concurrency: number; auto_update?: boolean; update_check_interval_min?: number; update_channel?: string; update_pinned_version?: string; update_download_base?: string; github_mirror?: string }) =>
    request<CreatedAgentNode>('admin/agents', { method: 'POST', body }),
  processes: (id: number, signal: AbortSignal) => request<ProcessSnapshot>(`admin/agents/${id}/processes`, { signal, timeoutMs: 10000 }),
  updateAgent: (id: number, body: Partial<ProcessPolicy & { name: string; region: string; probe_host: string; probe_host_v4: string; probe_host_v6: string; probe_port: number; protocols: string[]; heartbeat_sec: number; telemetry_sample_sec: number; telemetry_report_sec: number; light_report_sec: number; max_bandwidth_mb: number; max_concurrency: number; auto_update: boolean; update_check_interval_min: number; update_channel: string; update_pinned_version: string; update_download_base: string; github_mirror: string; paused: boolean; disabled: boolean; display_fields: DisplayTelemetryFields; reset_display_fields: boolean }>) =>
    request<AgentNode>(`admin/agents/${id}`, { method: 'PATCH', body }),
  rotateAgentToken: (id: number) => request<CreatedAgentNode>(`admin/agents/${id}/token`, { method: 'POST' }),
  triggerAgentUpdate: (id: number, body: { force?: boolean; target_version?: string } = {}) =>
    request<{ status: string; node_id: number }>(`admin/agents/${id}/update`, { method: 'POST', body }),
  triggerAllAgentUpdates: (body: { force?: boolean; target_version?: string } = {}) =>
    request<{ dispatched: string[]; skipped?: string[] }>('admin/agents/update-all', { method: 'POST', body }),
  uninstallAgent: (id: number) => request<{ status: string; dispatched: boolean }>(`admin/agents/${id}/uninstall`, { method: 'POST' }),
  deleteAgent: (id: number) => request<{ status: string }>(`admin/agents/${id}`, { method: 'DELETE' }),
  agentTasks: (signal?: AbortSignal) => request<AgentTaskListView>('admin/agent-tasks', { signal }),
  createAgentTask: (body: { name: string; source_agent_id: number; target_agent_id: number; protocol: string; ip_family?: string; bidirectional: boolean; light_enabled: boolean; light_interval_sec: number; light_payload_bytes: number; bulk_enabled: boolean; interval_sec: number; duration_sec: number; max_bytes_mb: number }) =>
    request<AgentTask>('admin/agent-tasks', { method: 'POST', body }),
  updateAgentTask: (id: number, body: Partial<{ name: string; protocol: string; ip_family: string; bidirectional: boolean; light_enabled: boolean; light_interval_sec: number; light_payload_bytes: number; bulk_enabled: boolean; interval_sec: number; duration_sec: number; max_bytes_mb: number; enabled: boolean }>) =>
    request<AgentTask>(`admin/agent-tasks/${id}`, { method: 'PATCH', body }),
  runAgentTask: (id: number) =>
    request<{ task_id: number; dispatched: number; protocols: string[]; directions: string[]; skipped?: string[] }>(`admin/agent-tasks/${id}/run`, { method: 'POST' }),
  deleteAgentTask: (id: number) => request<{ status: string }>(`admin/agent-tasks/${id}`, { method: 'DELETE' }),
  runAgentDiag: (body: DiagRunRequest) => request<DiagResult>('admin/agent-diag/run', { method: 'POST', body, timeoutMs: 65000 }),
  streamAgentDiag,
  runAgentDiagBidirectional: (body: DiagRunRequest) => request<BidirectionalDiagResult>('admin/agent-diag/run', { method: 'POST', body: { ...body, bidirectional: true }, timeoutMs: 65000 }),
  agentDiagTasks: (signal?: AbortSignal) => request<DiagTaskListView>('admin/agent-diag-tasks', { signal }),
  createAgentDiagTask: (body: { name: string; agent_id: number; target_agent_id?: number; kind: string; target: string; params?: DiagParams; interval_sec: number }) =>
    request<DiagTask>('admin/agent-diag-tasks', { method: 'POST', body }),
  updateAgentDiagTask: (id: number, body: Partial<{ name: string; target: string; params: DiagParams; interval_sec: number; enabled: boolean }>) =>
    request<DiagTask>(`admin/agent-diag-tasks/${id}`, { method: 'PATCH', body }),
  runAgentDiagTask: (id: number) => request<DiagResult>(`admin/agent-diag-tasks/${id}/run`, { method: 'POST', timeoutMs: 65000 }),
  deleteAgentDiagTask: (id: number) => request<{ status: string }>(`admin/agent-diag-tasks/${id}`, { method: 'DELETE' }),
  agentDiagResults: (params: { task_id?: number; agent_id?: number; kind?: string; limit?: number } = {}, signal?: AbortSignal) => {
    const q = new URLSearchParams()
    if (params.task_id) q.set('task_id', String(params.task_id))
    if (params.agent_id) q.set('agent_id', String(params.agent_id))
    if (params.kind) q.set('kind', params.kind)
    if (params.limit) q.set('limit', String(params.limit))
    return request<{ items: DiagResult[] }>(`admin/agent-diag-results?${q.toString()}`, { signal })
  },
  agentResults: (taskId?: number, limit = 30, signal?: AbortSignal) => {
    const q = new URLSearchParams({ limit: String(limit) })
    if (taskId) q.set('task_id', String(taskId))
    return request<{ items: AgentProbeReport[] }>(`admin/agent-results?${q.toString()}`, { signal })
  },
  agentResultsCompare: (taskId?: number, sinceHours = 24, signal?: AbortSignal) => {
    const q = new URLSearchParams({ since_hours: String(sinceHours) })
    if (taskId) q.set('task_id', String(taskId))
    return request<ProbeCompareSummary>(`admin/agent-results/compare?${q.toString()}`, { signal })
  },
  overview: (signal: AbortSignal) => request<Overview>('admin/overview', { signal }),
  audit: (signal?: AbortSignal, before?: number) =>
    request<AuditPage>(`admin/audit${before === undefined ? '' : `?before=${before}`}`, { signal }),
  members: (signal: AbortSignal) => request<Member[]>('admin/members', { signal }),
  createMember: (body: CreateMemberPayload) => request<Member>('admin/members', { method: 'POST', body }),
  changeRole: (id: number, role: Role) => request<Member>(`admin/members/${id}`, { method: 'PATCH', body: { role } }),
  deleteMember: (id: number) => request<{ status: string }>(`admin/members/${id}`, { method: 'DELETE' }),
}
