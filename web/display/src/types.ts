import type { ProbeScatterPoint, ProbeSeriesBucket } from './charts'

export type StateOption = {
  code: string
  label: string
  tone?: string
}

export type PublicTelemetryTick = {
  ts: number
  cpu?: number
  mem?: number
  disk?: number
  proc?: number
  rx?: number
  tx?: number
  cpu_steal_pct?: number
  cpu_sched_p99_us?: number
  mem_lat_ns?: number
  disk_await_ms?: number
  disk_util_pct?: number
  disk_fsync_ms?: number
  oversell_score?: number
}

export type PublicHostHealth = {
  capabilities?: string[]
  processor_queue?: number
  commit_pct?: number
  cpu_temp_c?: number
  memory_pressure_label?: string
  tcp_established?: number
  virt_type?: string
  virt_label?: string
  oversell_supported?: boolean
  cpu_model?: string
  cpu_base_mhz?: number
  cpu_steal_pct?: number
  cpu_iowait_pct?: number
  cpu_sched_jitter_us?: number
  cpu_sched_p99_us?: number
  psi_cpu_some10?: number
  psi_mem_some10?: number
  psi_mem_full10?: number
  psi_io_some10?: number
  psi_io_full10?: number
  mem_lat_ns?: number
  mem_swap_total_bytes?: number
  mem_swap_used_bytes?: number
  mem_swap_pct?: number
  mem_pgmajfault_ps?: number
  mem_swap_in_ps?: number
  mem_swap_out_ps?: number
  disk_read_bps?: number
  disk_write_bps?: number
  disk_read_iops?: number
  disk_write_iops?: number
  disk_await_ms?: number
  disk_util_pct?: number
  disk_read_lat_ms?: number
  disk_write_lat_ms?: number
  disk_fsync_ms?: number
  bench_at?: string
  oversell_score: number
  oversell_level?: string
  oversell_label?: string
  oversell_tone?: string
  oversell_reasons?: string[]
}

export type HealthHistoryPoint = {
  ts: number
  samples: number
  cpu_steal_avg?: number
  cpu_steal_max?: number
  cpu_iowait_avg?: number
  cpu_sched_p99_us_avg?: number
  cpu_sched_p99_us_max?: number
  psi_cpu_some10_avg?: number
  psi_mem_some10_avg?: number
  psi_io_some10_avg?: number
  mem_lat_ns_avg?: number
  mem_lat_ns_max?: number
  disk_read_bps_avg?: number
  disk_write_bps_avg?: number
  disk_read_iops_avg?: number
  disk_write_iops_avg?: number
  disk_await_ms_avg?: number
  disk_await_ms_max?: number
  disk_util_pct_avg?: number
  disk_read_lat_ms_avg?: number
  disk_write_lat_ms_avg?: number
  disk_fsync_ms_avg?: number
  disk_fsync_ms_max?: number
  oversell_score_avg: number
  oversell_score_max: number
}

export type PublicTelemetry = {
  cpu_cores?: number
  cpu_percent?: number
  load1?: number
  mem_total_bytes?: number
  mem_used_bytes?: number
  mem_percent?: number
  disk_total_bytes?: number
  disk_used_bytes?: number
  disk_percent?: number
  net_rx_bytes_per_sec?: number
  net_tx_bytes_per_sec?: number
  net_rx_total_bytes?: number
  net_tx_total_bytes?: number
  process_count?: number
  agent_rss_bytes?: number
  agent_goroutines?: number
  host_uptime_sec?: number
  host_boot_time?: string
  agent_uptime_sec?: number
  collected_at?: string
  recent_ticks?: PublicTelemetryTick[]
  cpu_freq_mhz?: number
  health?: PublicHostHealth
}

export type PublicNode = {
  name: string
  region: string
  os?: string
  os_name?: string
  arch?: string
  runtime_mode?: string
  state: string
  state_label: string
  state_tone: string
  work_state: string
  work_state_label: string
  work_state_tone: string
  protocols: string[]
  telemetry?: PublicTelemetry
  last_heartbeat_at?: string
}

export type PublicSummary = {
  total: number
  online: number
  degraded: number
  offline: number
  pending: number
}

export type AgentsResponse = {
  summary: PublicSummary
  items: PublicNode[]
  state_options: StateOption[]
}

export type PublicProtocolBrief = {
  protocol: string
  protocol_label: string
  ip_family?: string
  success_rate: number
  rtt_p50_ms: number
  rtt_p99_ms: number
  tail_ratio: number
  throughput_mbps: number
}

export type PublicTask = {
  id: number
  name: string
  kind: 'mutual' | 'standalone'
  kind_label: string
  source_name: string
  source_region?: string
  target_name: string
  target_region?: string
  protocol: string
  protocol_label: string
  protocols?: string[]
  bidirectional: boolean
  light_enabled?: boolean
  light_interval_sec?: number
  light_payload_bytes?: number
  bulk_enabled?: boolean
  interval_sec: number
  status: string
  status_label: string
  status_tone: string
  last_run_at?: string
  latest_metrics?: PublicProtocolBrief[]
}

export type TasksResponse = {
  summary: { mutual_total: number; standalone_total: number; active: number }
  items: PublicTask[]
}

export type PublicDiagTask = {
  id: number
  name: string
  agent_name: string
  target_agent_name?: string
  kind: string
  kind_label: string
  target: string
  interval_sec: number
  last_run_at?: string
  runs_24h: number
  success_rate_24h: number
  avg_latency_ms: number
  latest_success?: boolean
  latest_error_kind?: string
  latest_summary?: Record<string, unknown>
}

export type DiagTasksResponse = {
  items: PublicDiagTask[]
}

export type DiagBucket = {
  ts: number
  runs: number
  success_runs: number
  success_rate: number
  latency_ms: number
  total_ms: number
  pmtu_bytes?: number
  loss_rate?: number
  hops?: number
}

export type DiagDetailResult = {
  kind: string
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
  created_at?: string
}

export type DiagHistoryResponse = {
  task: PublicDiagTask
  from: number
  to: number
  step_sec: number
  health_step_sec?: number
  active_days?: string[]
  series: DiagBucket[]
  latest?: DiagDetailResult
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
  p95_connect_ms?: number
  avg_tls_ms: number
  avg_ttfb_ms: number
  p95_ttfb_ms?: number
  rtt_min_ms: number
  rtt_avg_ms?: number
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
  error_breakdown?: Record<string, number>
}

export type PublicProbeRun = {
  id: number
  protocol: string
  protocol_label: string
  ip_family?: string
  alpn?: string
  tls_version?: string
  direction: string
  success: boolean
  http_status?: number
  error_kind?: string
  connect_ms: number
  tls_ms?: number
  ttfb_ms?: number
  rtt_min_ms?: number
  rtt_p50_ms?: number
  rtt_p95_ms?: number
  rtt_p99_ms?: number
  rtt_max_ms?: number
  rtt_jitter_ms?: number
  rtt_var_ms?: number
  tail_ratio?: number
  throughput_mbps: number
  cwnd_bytes?: number
  max_cwnd_bytes?: number
  pmtu_bytes?: number
  congestion_algo?: string
  delivery_rate_mbps?: number
  pacing_rate_mbps?: number
  loss_rate?: number
  retransmits?: number
  created_at?: string
}

export type TelemetryHistoryPoint = {
  ts: number
  samples: number
  cpu_avg?: number
  cpu_min?: number
  cpu_max?: number
  mem_avg?: number
  mem_min?: number
  mem_max?: number
  disk_avg?: number
  disk_min?: number
  disk_max?: number
  net_rx_avg_bps?: number
  net_rx_max_bps?: number
  net_tx_avg_bps?: number
  net_tx_max_bps?: number
  process_avg?: number
  process_max?: number
}

export type NodeHistoryResponse = {
  name: string
  from: number
  to: number
  retention_days: number
  step_sec: number
  health_step_sec?: number
  active_days?: string[]
  fields: { system: boolean; cpu: boolean; memory: boolean; disk: boolean; network: boolean; process: boolean; uptime: boolean; health?: boolean }
  points: TelemetryHistoryPoint[]
  health?: HealthHistoryPoint[]
}

export type PublicProbeLightTick = {
  task_id: number
  direction: string
  protocol: string
  ip_family: string
  ts: number
  ok: boolean
  rtt_ms: number
  connect_ms?: number
  retrans?: number
}

export type TaskHistoryResponse = {
  task: PublicTask
  from: number
  to: number
  retention_days: number
  step_sec: number
  health_step_sec?: number
  active_days?: string[]
  series: ProbeSeriesBucket[]
  bulk_series?: ProbeSeriesBucket[]
  scatter: ProbeScatterPoint[]
  compare: {
    since_hours: number
    total_runs: number
    groups: ProtocolComparison[]
  }
  recent: PublicProbeRun[]
}

export type NodeMetricCategory = 'cpu' | 'memory' | 'disk' | 'network' | 'process' | 'health'
export type Selection = { kind: 'node'; name: string } | { kind: 'task'; id: number } | { kind: 'diag'; id: number } | null
