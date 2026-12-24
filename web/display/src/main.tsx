import { useCallback, useEffect, useMemo, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { AnimatePresence, motion, MotionConfig } from 'motion/react'
import { applyTheme, initTheme, THEME_OPTIONS, type ThemePalette } from '@shared/theme'
import { MOTION_CONFIG, sectionMotion, tabIndicatorTransition } from '@shared/motion'
import {
  formatBytesRate,
  makePresetRange,
  NetTrafficChart,
  ProbeCompareChart,
  TelemetryChart,
  TimeWindowScrubber,
  type ChartMode,
  type NetRatePoint,
  type ProbeMetricKind,
  type ProbeScatterPoint,
  type ProbeSeriesBucket,
  type SeriesPoint,
  type TimeRange,
} from './charts'
import { DisplayIcon, type DisplayIconName } from './Icon'
import { OsIcon } from './OsIcon'
import './style.css'

type StateOption = {
  code: string
  label: string
  tone?: string
}

type PublicTelemetry = {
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
}

type PublicNode = {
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

type PublicSummary = {
  total: number
  online: number
  degraded: number
  offline: number
  pending: number
}

type AgentsResponse = {
  summary: PublicSummary
  items: PublicNode[]
  state_options: StateOption[]
}

type PublicProtocolBrief = {
  protocol: string
  protocol_label: string
  success_rate: number
  rtt_p50_ms: number
  rtt_p99_ms: number
  tail_ratio: number
  throughput_mbps: number
}

type PublicTask = {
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
  bidirectional: boolean
  interval_sec: number
  status: string
  status_label: string
  status_tone: string
  last_run_at?: string
  latest_metrics?: PublicProtocolBrief[]
}

type TasksResponse = {
  summary: { mutual_total: number; standalone_total: number; active: number }
  items: PublicTask[]
}

type ProtocolComparison = {
  protocol: string
  protocol_label: string
  ip_family?: string
  direction: string
  runs: number
  success_runs: number
  success_rate: number
  avg_connect_ms: number
  avg_tls_ms: number
  avg_ttfb_ms: number
  rtt_min_ms: number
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

type PublicProbeRun = {
  id: number
  protocol: string
  protocol_label: string
  ip_family?: string
  alpn?: string
  direction: string
  success: boolean
  http_status?: number
  error_kind?: string
  connect_ms: number
  ttfb_ms?: number
  rtt_p50_ms?: number
  rtt_p99_ms?: number
  tail_ratio?: number
  throughput_mbps: number
  loss_rate?: number
  retransmits?: number
  created_at?: string
}

type TelemetryHistoryPoint = {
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

type NodeHistoryResponse = {
  name: string
  from: number
  to: number
  retention_days: number
  step_sec: number
  active_days?: string[]
  fields: { system: boolean; cpu: boolean; memory: boolean; disk: boolean; network: boolean; process: boolean; uptime: boolean }
  points: TelemetryHistoryPoint[]
}

type TaskHistoryResponse = {
  task: PublicTask
  from: number
  to: number
  retention_days: number
  step_sec: number
  active_days?: string[]
  series: ProbeSeriesBucket[]
  scatter: ProbeScatterPoint[]
  compare: {
    since_hours: number
    total_runs: number
    groups: ProtocolComparison[]
  }
  recent: PublicProbeRun[]
}

type NodeMetricCategory = 'cpu' | 'memory' | 'disk' | 'network' | 'process'

type OverviewTab = 'all' | 'mutual' | 'standalone'
type Selection = { kind: 'node'; name: string } | { kind: 'task'; id: number } | null

const initialPalette = initTheme()

function relativeTime(iso?: string): string {
  if (!iso) return '尚未上报'
  const diffSec = Math.max(0, Math.floor((Date.now() - new Date(iso).getTime()) / 1000))
  if (Number.isNaN(diffSec)) return '—'
  if (diffSec < 60) return `${diffSec} 秒前`
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`
  return `${Math.floor(diffSec / 86400)} 天前`
}

function shortTime(iso?: string): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const mm = String(d.getMonth() + 1).padStart(2, '0')
  const dd = String(d.getDate()).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  const mi = String(d.getMinutes()).padStart(2, '0')
  const ss = String(d.getSeconds()).padStart(2, '0')
  return `${mm}-${dd} ${hh}:${mi}:${ss}`
}

function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = bytes
  let idx = 0
  while (v >= 1024 && idx < units.length - 1) {
    v /= 1024
    idx++
  }
  return `${v >= 100 ? v.toFixed(1) : v.toFixed(2)} ${units[idx]}`
}

function formatUptimeFull(sec?: number): string {
  if (!sec || sec <= 0) return '—'
  const days = Math.floor(sec / 86400)
  const hours = Math.floor((sec % 86400) / 3600)
  const mins = Math.floor((sec % 3600) / 60)
  const secs = Math.floor(sec % 60)
  if (days > 0) return `${days} 天 ${hours} 时 ${mins} 分 ${secs} 秒`
  if (hours > 0) return `${hours} 时 ${mins} 分 ${secs} 秒`
  return `${mins} 分 ${secs} 秒`
}

function formatBootTime(iso?: string, compact = false): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const yyyy = d.getFullYear()
  const mo = String(d.getMonth() + 1).padStart(2, '0')
  const da = String(d.getDate()).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  const mi = String(d.getMinutes()).padStart(2, '0')
  if (compact) return `${mo}-${da} ${hh}:${mi}`
  return `${yyyy}-${mo}-${da} ${hh}:${mi}`
}

function formatOSLabel(osName?: string, os?: string, arch?: string): string {
  const base = osName || (os ? ({ linux: 'Linux', windows: 'Windows', darwin: 'macOS', freebsd: 'FreeBSD' }[os.toLowerCase()] ?? os) : '')
  if (!base) return ''
  return arch ? `${base} / ${arch}` : base
}

function formatRuntimeLabel(mode?: string): string {
  if (!mode) return ''
  if (mode === 'container') return '容器'
  if (mode === 'native') return '原生'
  return mode
}

function meterTone(pct: number): string {
  if (pct >= 85) return 'danger'
  if (pct >= 70) return 'warning'
  return 'normal'
}

function backendTone(state: string): string {
  if (state === 'healthy' || state === 'online') return 'success'
  if (state === 'initializing' || state === 'checking') return 'warning'
  return 'danger'
}

function directionLabel(dir: string, src: string, dst: string): string {
  if (dir === 'a_to_b') return `${src} → ${dst}`
  if (dir === 'b_to_a') return `${dst} → ${src}`
  return dir
}

function MeterRow({ label, percent, subline }: { label: string; percent: number; subline?: string }) {
  const clamped = Math.max(0, Math.min(100, percent))
  return (
    <div className="meter-row">
      <div className="meter-head">
        <span>{label}</span>
        <span className="meter-val">{clamped.toFixed(1)}%</span>
      </div>
      <div className="meter-track" role="progressbar" aria-valuenow={Math.round(clamped)} aria-valuemin={0} aria-valuemax={100} aria-label={label}>
        <span className="meter-fill" data-tone={meterTone(clamped)} style={{ inlineSize: `${clamped}%` }} />
      </div>
      {subline && <span className="meter-sub mono">{subline}</span>}
    </div>
  )
}

function App() {
  const [theme, setTheme] = useState<ThemePalette>(initialPalette)
  const [backendState, setBackendState] = useState('checking')
  const [backendLabel, setBackendLabel] = useState('检查中')
  const [agentsData, setAgentsData] = useState<AgentsResponse | null>(null)
  const [tasksData, setTasksData] = useState<TasksResponse | null>(null)
  const [overviewTab, setOverviewTab] = useState<OverviewTab>('all')
  const [selection, setSelection] = useState<Selection>(null)
  const [refreshing, setRefreshing] = useState(false)

  // Shared 30d default / 90d 1h scrubber state
  const [timeRange, setTimeRange] = useState<TimeRange>(() => makePresetRange(30))
  const [chartMode, setChartMode] = useState<ChartMode>('both')
  const [nodeCategory, setNodeCategory] = useState<NodeMetricCategory>('cpu')
  const [probeMetric, setProbeMetric] = useState<ProbeMetricKind>('rtt')
  const [probeDir, setProbeDir] = useState('')

  const [nodeHistory, setNodeHistory] = useState<NodeHistoryResponse | null>(null)
  const [taskHistory, setTaskHistory] = useState<TaskHistoryResponse | null>(null)
  const [historyLoading, setHistoryLoading] = useState(false)

  function pickTheme(next: ThemePalette) {
    setTheme(next)
    applyTheme(next)
  }

  const refresh = useCallback(async (signal?: AbortSignal) => {
    setRefreshing(true)
    try {
      const [hRes, aRes, tRes] = await Promise.all([
        fetch('/api/v1/display/healthz', { signal }),
        fetch('/api/v1/display/agents', { signal }),
        fetch('/api/v1/display/tasks', { signal }),
      ])
      if (hRes.ok) {
        const health = await hRes.json()
        if (health.status === 'ok') {
          setBackendState(typeof health.state === 'string' ? health.state : 'online')
          setBackendLabel(typeof health.state_label === 'string' ? health.state_label : '正常')
        } else {
          setBackendState('offline')
          setBackendLabel('异常')
        }
      } else {
        setBackendState('offline')
        setBackendLabel('离线')
      }
      if (aRes.ok) setAgentsData(await aRes.json() as AgentsResponse)
      if (tRes.ok) setTasksData(await tRes.json() as TasksResponse)
    } catch {
      if (!signal?.aborted) {
        setBackendState('offline')
        setBackendLabel('连接失败')
      }
    } finally {
      if (!signal?.aborted) setRefreshing(false)
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    void refresh(controller.signal)
    const timer = window.setInterval(() => void refresh(), 5000)
    return () => {
      controller.abort()
      window.clearInterval(timer)
    }
  }, [refresh])

  // Debounced history fetch when selection or time window changes
  useEffect(() => {
    if (!selection) {
      setNodeHistory(null)
      setTaskHistory(null)
      return
    }
    const controller = new AbortController()
    const timer = window.setTimeout(() => {
      setHistoryLoading(true)
      if (selection.kind === 'node') {
        const url = `/api/v1/display/agents/${encodeURIComponent(selection.name)}/history?from=${timeRange.from}&to=${timeRange.to}`
        fetch(url, { signal: controller.signal })
          .then(res => (res.ok ? res.json() : null))
          .then((payload: NodeHistoryResponse | null) => {
            if (!controller.signal.aborted) setNodeHistory(payload)
          })
          .catch(() => {})
          .finally(() => {
            if (!controller.signal.aborted) setHistoryLoading(false)
          })
      } else {
        const q = new URLSearchParams({ from: String(timeRange.from), to: String(timeRange.to) })
        if (probeDir) q.set('direction', probeDir)
        fetch(`/api/v1/display/tasks/${selection.id}/history?${q.toString()}`, { signal: controller.signal })
          .then(res => (res.ok ? res.json() : null))
          .then((payload: TaskHistoryResponse | null) => {
            if (!controller.signal.aborted) setTaskHistory(payload)
          })
          .catch(() => {})
          .finally(() => {
            if (!controller.signal.aborted) setHistoryLoading(false)
          })
      }
    }, 80)
    return () => {
      window.clearTimeout(timer)
      controller.abort()
    }
  }, [selection, timeRange, probeDir])

  const nodeSummary = agentsData?.summary ?? { total: 0, online: 0, degraded: 0, offline: 0, pending: 0 }
  const nodes = agentsData?.items ?? []
  const allTasks = tasksData?.items ?? []
  const mutualTasks = allTasks.filter(t => t.kind === 'mutual')
  const standaloneTasks = allTasks.filter(t => t.kind === 'standalone')

  // Aggregate live network summary across all visible online nodes
  const netOverview = useMemo(() => {
    let txTotal = 0
    let rxTotal = 0
    let txBps = 0
    let rxBps = 0
    let hasNet = false
    for (const n of nodes) {
      const t = n.telemetry
      if (!t) continue
      if (t.net_tx_total_bytes !== undefined || t.net_rx_total_bytes !== undefined || t.net_tx_bytes_per_sec !== undefined) {
        hasNet = true
        txTotal += t.net_tx_total_bytes ?? 0
        rxTotal += t.net_rx_total_bytes ?? 0
        txBps += t.net_tx_bytes_per_sec ?? 0
        rxBps += t.net_rx_bytes_per_sec ?? 0
      }
    }
    return { hasNet, txTotal, rxTotal, txBps, rxBps }
  }, [nodes])

  const selectedNode = selection?.kind === 'node' ? nodes.find(n => n.name === selection.name) ?? null : null
  const relatedNodeTasks = selectedNode
    ? allTasks.filter(t => t.source_name === selectedNode.name || t.target_name === selectedNode.name)
    : []

  // Available node metric categories respecting backend display_fields
  const availableNodeCategories = useMemo(() => {
    const f = nodeHistory?.fields ?? { cpu: true, memory: true, disk: true, network: true, process: false }
    const t = selectedNode?.telemetry
    const out: Array<{
      id: NodeMetricCategory
      label: string
      icon: DisplayIconName
      value: string
      sub: string
    }> = []
    if (f.cpu) {
      out.push({
        id: 'cpu',
        label: 'CPU',
        icon: 'cpu',
        value: t?.cpu_percent !== undefined ? `${t.cpu_percent.toFixed(1)}%` : '—',
        sub: t?.cpu_cores ? `${t.cpu_cores} 核心` : '使用率',
      })
    }
    if (f.memory) {
      out.push({
        id: 'memory',
        label: '内存',
        icon: 'memory',
        value: t?.mem_percent !== undefined ? `${t.mem_percent.toFixed(1)}%` : '—',
        sub: t?.mem_total_bytes ? `${formatBytes(t.mem_used_bytes)} / ${formatBytes(t.mem_total_bytes)}` : 'RAM 占用',
      })
    }
    if (f.disk) {
      out.push({
        id: 'disk',
        label: '磁盘',
        icon: 'storage',
        value: t?.disk_percent !== undefined ? `${t.disk_percent.toFixed(1)}%` : '—',
        sub: t?.disk_total_bytes ? `${formatBytes(t.disk_used_bytes)} / ${formatBytes(t.disk_total_bytes)}` : '存储占用',
      })
    }
    if (f.network) {
      out.push({
        id: 'network',
        label: '网络',
        icon: 'speed',
        value: t?.net_tx_bytes_per_sec !== undefined ? `↑ ${formatBytesRate(t.net_tx_bytes_per_sec)}` : '—',
        sub: t?.net_rx_bytes_per_sec !== undefined ? `↓ ${formatBytesRate(t.net_rx_bytes_per_sec)}` : '实时速率',
      })
    }
    if (f.process) {
      out.push({
        id: 'process',
        label: '进程',
        icon: 'layers',
        value: t?.process_count !== undefined ? `${t.process_count}` : '—',
        sub: t?.agent_rss_bytes ? `Agent ${formatBytes(t.agent_rss_bytes)}` : '系统进程数',
      })
    }
    return out
  }, [nodeHistory?.fields, selectedNode?.telemetry])

  const effectiveNodeCategory: NodeMetricCategory = availableNodeCategories.some(c => c.id === nodeCategory)
    ? nodeCategory
    : (availableNodeCategories[0]?.id ?? 'cpu')

  const nodeSeries = useMemo(() => {
    const pts = nodeHistory?.points ?? []
    const cpu: SeriesPoint[] = []
    const mem: SeriesPoint[] = []
    const disk: SeriesPoint[] = []
    const net: NetRatePoint[] = []
    const proc: SeriesPoint[] = []
    for (const p of pts) {
      if (p.cpu_avg !== undefined) cpu.push({ ts: p.ts, avg: p.cpu_avg, min: p.cpu_min, max: p.cpu_max })
      if (p.mem_avg !== undefined) mem.push({ ts: p.ts, avg: p.mem_avg, min: p.mem_min, max: p.mem_max })
      if (p.disk_avg !== undefined) disk.push({ ts: p.ts, avg: p.disk_avg, min: p.disk_min, max: p.disk_max })
      if (p.net_rx_avg_bps !== undefined || p.net_tx_avg_bps !== undefined) {
        net.push({ ts: p.ts, rxBps: p.net_rx_avg_bps ?? 0, txBps: p.net_tx_avg_bps ?? 0 })
      }
      if (p.process_avg !== undefined) proc.push({ ts: p.ts, avg: p.process_avg, max: p.process_max })
    }
    return { cpu, mem, disk, net, proc, timestamps: pts.map(p => p.ts) }
  }, [nodeHistory])

  const taskActivityTS = useMemo(() => {
    if (!taskHistory) return []
    return taskHistory.series.map(b => b.ts)
  }, [taskHistory])

  function openNode(name: string) {
    if (selection?.kind === 'node' && selection.name === name) {
      setSelection(null)
      return
    }
    setSelection({ kind: 'node', name })
  }

  function openTask(id: number) {
    setProbeDir('')
    setSelection({ kind: 'task', id })
  }

  const overviewTabs: readonly { id: OverviewTab; label: string; count?: number }[] = [
    { id: 'all', label: '全部' },
    { id: 'mutual', label: '节点互测', count: mutualTasks.length },
    { id: 'standalone', label: '单测任务', count: standaloneTasks.length },
  ]

  function renderMutualGrid() {
    if (mutualTasks.length === 0) {
      return (
        <div className="empty-card">
          <strong>暂无互测链路</strong>
          <span>管理员配置节点互测任务后，将在此展示 H1 / H2 / H3 双向长期质量。</span>
        </div>
      )
    }
    return (
      <div className="task-grid">
        {mutualTasks.map(task => (
          <button key={task.id} type="button" className="interactive-card task-card" onClick={() => openTask(task.id)}>
            <div className="card-head">
              <h2 className="card-title">{task.name}</h2>
              <span className="badge" data-tone={task.status_tone}>{task.status_label}</span>
            </div>
            <div className="pair-line">
              <span className="pair-node">
                {task.source_name}
                {task.source_region && <small>{task.source_region}</small>}
              </span>
              <span className="pair-arrow" aria-hidden="true">{task.bidirectional ? '↔' : '→'}</span>
              <span className="pair-node">
                {task.target_name}
                {task.target_region && <small>{task.target_region}</small>}
              </span>
            </div>
            {task.latest_metrics && task.latest_metrics.length > 0 ? (
              <div className="proto-strip">
                {task.latest_metrics.map(m => (
                  <div key={m.protocol} className="proto-chip">
                    <span className="proto-chip-name">{m.protocol.toUpperCase()}</span>
                    <span className="proto-chip-val">{m.rtt_p50_ms} ms</span>
                    <span className="proto-chip-sub" data-ok={m.success_rate >= 99}>{m.success_rate}%</span>
                  </div>
                ))}
              </div>
            ) : (
              <p className="card-empty-note">等待首次探测样本上报…</p>
            )}
            <div className="card-foot">
              <span>{task.protocol_label}</span>
              <span>·</span>
              <span>{task.last_run_at ? `更新于 ${relativeTime(task.last_run_at)}` : '待执行'}</span>
              <span className="card-cta">30天趋势 →</span>
            </div>
          </button>
        ))}
      </div>
    )
  }

  return (
    <div className="display-frame">
      <header className="display-topbar">
        <div className="topbar-left">
          <button type="button" className="brand-btn" onClick={() => setSelection(null)}>Moshiro</button>
          <span className="summary-divider" aria-hidden="true" />
          <dl className="topbar-stats">
            <div><dt><DisplayIcon name="dns" size={14} />当前在线</dt><dd>{nodeSummary.online} / {nodeSummary.total}</dd></div>
            {netOverview.hasNet && (
              <>
                <div><dt><DisplayIcon name="swap_vert" size={14} />流量概览</dt><dd className="mono">↑ {formatBytes(netOverview.txTotal)} / ↓ {formatBytes(netOverview.rxTotal)}</dd></div>
                <div><dt><DisplayIcon name="speed" size={14} />网络速率</dt><dd className="mono">↑ {formatBytesRate(netOverview.txBps)} / ↓ {formatBytesRate(netOverview.rxBps)}</dd></div>
              </>
            )}
            <div><dt><DisplayIcon name="hub" size={14} />互测</dt><dd>{mutualTasks.length}</dd></div>
          </dl>
        </div>
        <div className="display-actions">
          <span className="badge" data-tone={backendTone(backendState)} role="status">后端 {backendLabel}</span>
          <div className="theme-dots" role="group" aria-label="亮色白系主题">
            {THEME_OPTIONS.map(t => (
              <button
                key={t.code}
                type="button"
                className="theme-dot"
                title={t.label}
                aria-label={t.label}
                aria-pressed={theme === t.code}
                style={{ backgroundColor: t.dotColor }}
                onClick={() => pickTheme(t.code)}
              />
            ))}
          </div>
          <button type="button" className="icon-btn" aria-label="刷新状态" title="刷新" disabled={refreshing} onClick={() => void refresh()}>
            <DisplayIcon name="refresh" size={16} />
          </button>
        </div>
      </header>

      <div className="display-workspace">
        {/* Left-docked Node Status Rail */}
        <aside className="node-rail" aria-label="节点状态侧栏">
          <div className="rail-head">
            <h2 className="icon-heading"><DisplayIcon name="dns" size={15} /><span>节点状态</span></h2>
            <span className="muted-note">{nodeSummary.online} / {nodeSummary.total} 在线</span>
          </div>

          {nodes.length === 0 ? (
            <div className="empty-card is-compact">
              <strong>暂无节点</strong>
              <span>节点接入后将实时显示</span>
            </div>
          ) : (
            <div className="rail-list">
              {nodes.map(node => {
                const active = selection?.kind === 'node' && selection.name === node.name
                const t = node.telemetry
                const osLabel = formatOSLabel(node.os_name, node.os, node.arch)
                const hasNet = t && (t.net_tx_bytes_per_sec !== undefined || t.net_rx_bytes_per_sec !== undefined)
                return (
                  <button
                    key={node.name}
                    type="button"
                    className={active ? 'rail-node is-active' : 'rail-node'}
                    aria-pressed={active}
                    onClick={() => openNode(node.name)}
                  >
                    <div className="card-head">
                      <span className="rail-node-name">
                        {node.name}
                        {node.region && <small className="rail-region">{node.region}</small>}
                      </span>
                      <span className="badge" data-tone={node.state_tone}>{node.state_label}</span>
                    </div>

                    {osLabel && (
                      <div className="stat-kv">
                        <span className="kv-label"><OsIcon osName={node.os_name} os={node.os} size={14} />OS</span>
                        <span className="mono">{osLabel}</span>
                      </div>
                    )}

                    {t && (t.cpu_percent !== undefined || t.mem_percent !== undefined || t.disk_percent !== undefined) && (
                      <div className="node-meters">
                        {t.cpu_percent !== undefined && (
                          <MeterRow label="CPU" percent={t.cpu_percent} />
                        )}
                        {t.mem_percent !== undefined && (
                          <MeterRow
                            label="内存"
                            percent={t.mem_percent}
                            subline={t.mem_total_bytes ? `${formatBytes(t.mem_used_bytes)} / ${formatBytes(t.mem_total_bytes)}` : undefined}
                          />
                        )}
                        {t.disk_percent !== undefined && (
                          <MeterRow
                            label="磁盘"
                            percent={t.disk_percent}
                            subline={t.disk_total_bytes ? `${formatBytes(t.disk_used_bytes)} / ${formatBytes(t.disk_total_bytes)}` : undefined}
                          />
                        )}
                      </div>
                    )}

                    {(hasNet || t?.host_uptime_sec !== undefined || t?.host_boot_time) && (
                      <div className="rail-kv-block">
                        {hasNet && (t.net_tx_total_bytes !== undefined || t.net_rx_total_bytes !== undefined) && (
                          <div className="stat-kv">
                            <span className="kv-label"><DisplayIcon name="swap_vert" size={13} />总流量</span>
                            <span className="mono">↑ {formatBytes(t.net_tx_total_bytes)} ↓ {formatBytes(t.net_rx_total_bytes)}</span>
                          </div>
                        )}
                        {hasNet && (
                          <div className="stat-kv">
                            <span className="kv-label"><DisplayIcon name="speed" size={13} />网络</span>
                            <span className="mono">↑ {formatBytesRate(t.net_tx_bytes_per_sec ?? 0)} ↓ {formatBytesRate(t.net_rx_bytes_per_sec ?? 0)}</span>
                          </div>
                        )}
                        {t?.host_uptime_sec !== undefined && (
                          <div className="stat-kv">
                            <span className="kv-label"><DisplayIcon name="schedule" size={13} />运行时间</span>
                            <span className="mono">{formatUptimeFull(t.host_uptime_sec)}</span>
                          </div>
                        )}
                        {t?.host_boot_time && (
                          <div className="stat-kv">
                            <span className="kv-label"><DisplayIcon name="power" size={13} />开机时间</span>
                            <span className="mono">{formatBootTime(t.host_boot_time, true)}</span>
                          </div>
                        )}
                      </div>
                    )}
                  </button>
                )
              })}
            </div>
          )}
        </aside>

        {/* Right Main Content / 30d-90d Interactive Detail Canvas */}
        <main className="main-canvas">
          <AnimatePresence mode="wait">
            {selection === null && (
              <motion.div key="overview" {...sectionMotion} className="canvas-stack">
                <div className="filter-bar">
                  <div className="tab-bar" role="tablist" aria-label="任务视图">
                    {overviewTabs.map(item => {
                      const active = overviewTab === item.id
                      return (
                        <button
                          key={item.id}
                          type="button"
                          role="tab"
                          className="tab-btn"
                          aria-selected={active}
                          onClick={() => setOverviewTab(item.id)}
                        >
                          {active && <motion.span className="tab-pill" layoutId="display-tab" transition={tabIndicatorTransition} aria-hidden="true" />}
                          <span className="tab-label">{item.label}</span>
                          {item.count !== undefined && <span className="tab-count">{item.count}</span>}
                        </button>
                      )
                    })}
                  </div>
                  <p className="muted-note">点击左侧节点或任务卡片查看 30–90 天时序趋势</p>
                </div>

                {(overviewTab === 'all' || overviewTab === 'mutual') && (
                  <section className="view-section" aria-label="节点互测">
                    <div className="section-head">
                      <h1 className="section-title icon-heading"><DisplayIcon name="hub" size={15} /><span>节点互测</span></h1>
                      <span className="muted-note">{mutualTasks.length} 条链路</span>
                    </div>
                    {renderMutualGrid()}
                  </section>
                )}

                {(overviewTab === 'all' || overviewTab === 'standalone') && (
                  <section className="view-section" aria-label="单测任务">
                    <div className="section-head">
                      <h2 className="section-title icon-heading"><DisplayIcon name="radar" size={15} /><span>单测任务</span></h2>
                      <span className="muted-note">{standaloneTasks.length} 项</span>
                    </div>
                    {standaloneTasks.length === 0 ? (
                      <div className="empty-card">
                        <strong>暂无单测任务</strong>
                        <span>单节点外网诊断（HTTP / DNS / DoT / DoH / PMTU）配置后将在此展示。</span>
                      </div>
                    ) : (
                      <div className="task-grid">
                        {standaloneTasks.map(task => (
                          <button key={task.id} type="button" className="interactive-card task-card" onClick={() => openTask(task.id)}>
                            <div className="card-head">
                              <h2 className="card-title">{task.name}</h2>
                              <span className="badge" data-tone={task.status_tone}>{task.status_label}</span>
                            </div>
                            <div className="card-foot">
                              <span>{task.source_name} → {task.target_name}</span>
                              <span>·</span>
                              <span>{task.protocol_label}</span>
                            </div>
                          </button>
                        ))}
                      </div>
                    )}
                  </section>
                )}
              </motion.div>
            )}

            {selection?.kind === 'node' && selectedNode && (
              <motion.div key={`node-${selectedNode.name}`} {...sectionMotion} className="canvas-stack">
                <div className="detail-header">
                  <div className="detail-title-group">
                    <button type="button" className="tonal-btn" onClick={() => setSelection(null)}>
                      <DisplayIcon name="arrow_back" size={14} />
                      <span>返回总览</span>
                    </button>
                    <div className="detail-heading-row">
                      <h1>{selectedNode.name}</h1>
                      <span className="badge" data-tone={selectedNode.state_tone}>{selectedNode.state_label}</span>
                      <span className="badge" data-tone={selectedNode.work_state_tone}>{selectedNode.work_state_label}</span>
                    </div>
                    <p className="detail-meta-line">
                      {(selectedNode.os_name || selectedNode.os) && (
                        <span className="os-meta-chip">
                          <OsIcon osName={selectedNode.os_name} os={selectedNode.os} size={14} />
                          <span>{formatOSLabel(selectedNode.os_name, selectedNode.os, selectedNode.arch)}</span>
                        </span>
                      )}
                      <span>
                        {[
                          formatRuntimeLabel(selectedNode.runtime_mode),
                          selectedNode.region,
                          selectedNode.protocols.map(p => p.toUpperCase()).join(' / '),
                          `心跳 ${relativeTime(selectedNode.last_heartbeat_at)}`,
                        ].filter(Boolean).join(' · ')}
                      </span>
                    </p>
                  </div>

                  <div className="segmented" role="group" aria-label="图表形态">
                    {([['both', '折线+点'], ['line', '折线'], ['dots', '点状']] as const).map(([m, label]) => (
                      <button key={m} type="button" aria-pressed={chartMode === m} onClick={() => setChartMode(m)}>{label}</button>
                    ))}
                  </div>
                </div>

                {/* Compact runtime & boot strip */}
                {selectedNode.telemetry && (selectedNode.telemetry.host_boot_time || selectedNode.telemetry.host_uptime_sec !== undefined || selectedNode.telemetry.net_tx_total_bytes !== undefined) && (
                  <div className="runtime-strip">
                    {selectedNode.telemetry.host_boot_time && (
                      <span><DisplayIcon name="power" size={14} />开机 <strong className="mono">{formatBootTime(selectedNode.telemetry.host_boot_time)}</strong></span>
                    )}
                    {selectedNode.telemetry.host_uptime_sec !== undefined && (
                      <span><DisplayIcon name="schedule" size={14} />已运行 <strong className="mono">{formatUptimeFull(selectedNode.telemetry.host_uptime_sec)}</strong></span>
                    )}
                    {(selectedNode.telemetry.net_tx_total_bytes !== undefined || selectedNode.telemetry.net_rx_total_bytes !== undefined) && (
                      <span><DisplayIcon name="swap_vert" size={14} />总流量 <strong className="mono">↑ {formatBytes(selectedNode.telemetry.net_tx_total_bytes)} / ↓ {formatBytes(selectedNode.telemetry.net_rx_total_bytes)}</strong></span>
                    )}
                  </div>
                )}

                <TimeWindowScrubber
                  range={timeRange}
                  onChange={setTimeRange}
                  activityTimestamps={nodeSeries.timestamps}
                  activeDays={nodeHistory?.active_days}
                />

                {/* Clickable Metric Category Selector Cards (Focused Single-Category Preview) */}
                {availableNodeCategories.length > 0 && (
                  <div className="category-strip" role="tablist" aria-label="指标分类预览">
                    {availableNodeCategories.map(cat => {
                      const active = effectiveNodeCategory === cat.id
                      return (
                        <button
                          key={cat.id}
                          type="button"
                          role="tab"
                          aria-selected={active}
                          className={active ? 'category-card is-active' : 'category-card'}
                          onClick={() => setNodeCategory(cat.id)}
                        >
                          <span className="category-head">
                            <DisplayIcon name={cat.icon} size={14} />
                            <span>{cat.label}</span>
                          </span>
                          <strong className="category-val mono">{cat.value}</strong>
                          <span className="category-sub mono">{cat.sub}</span>
                        </button>
                      )
                    })}
                  </div>
                )}

                {historyLoading && !nodeHistory ? (
                  <p className="muted-note">加载历史曲线…</p>
                ) : (
                  <AnimatePresence mode="wait">
                    <motion.div key={effectiveNodeCategory} {...sectionMotion}>
                      {effectiveNodeCategory === 'cpu' && (
                        <TelemetryChart title="CPU 使用率" icon="cpu" unit="%" color="#262626" points={nodeSeries.cpu} range={timeRange} mode={chartMode} fixedMax={100} />
                      )}
                      {effectiveNodeCategory === 'memory' && (
                        <TelemetryChart title="内存 (RAM) 占用" icon="memory" unit="%" color="#2d55a6" points={nodeSeries.mem} range={timeRange} mode={chartMode} fixedMax={100} />
                      )}
                      {effectiveNodeCategory === 'disk' && (
                        <TelemetryChart title="存储 (磁盘) 占用" icon="storage" unit="%" color="#226344" points={nodeSeries.disk} range={timeRange} mode={chartMode} fixedMax={100} />
                      )}
                      {effectiveNodeCategory === 'network' && (
                        <NetTrafficChart points={nodeSeries.net} range={timeRange} mode={chartMode} />
                      )}
                      {effectiveNodeCategory === 'process' && (
                        <TelemetryChart title="系统进程数" icon="layers" unit="" color="#8f5f14" points={nodeSeries.proc} range={timeRange} mode={chartMode} />
                      )}
                    </motion.div>
                  </AnimatePresence>
                )}

                {relatedNodeTasks.length > 0 && (
                  <section className="view-section">
                    <h2 className="section-title icon-heading"><DisplayIcon name="hub" size={15} /><span>关联互测任务</span></h2>
                    <div className="related-list">
                      {relatedNodeTasks.map(t => (
                        <button key={t.id} type="button" className="related-item" onClick={() => openTask(t.id)}>
                          <span>
                            <strong>{t.name}</strong>
                            <small>{t.source_name} {t.bidirectional ? '↔' : '→'} {t.target_name}</small>
                          </span>
                          <span className="badge" data-tone={t.status_tone}>{t.protocol_label}</span>
                        </button>
                      ))}
                    </div>
                  </section>
                )}
              </motion.div>
            )}

            {selection?.kind === 'task' && (
              <motion.div key={`task-${selection.id}`} {...sectionMotion} className="canvas-stack">
                <div className="detail-header">
                  <div className="detail-title-group">
                    <button type="button" className="tonal-btn" onClick={() => setSelection(null)}>
                      <DisplayIcon name="arrow_back" size={14} />
                      <span>返回总览</span>
                    </button>
                    <div className="detail-heading-row">
                      <h1>{taskHistory?.task.name ?? '互测详情'}</h1>
                      {taskHistory && <span className="badge" data-tone={taskHistory.task.status_tone}>{taskHistory.task.status_label}</span>}
                    </div>
                    {taskHistory && (
                      <p className="muted-note">
                        {taskHistory.task.source_name} {taskHistory.task.bidirectional ? '↔' : '→'} {taskHistory.task.target_name} · {taskHistory.task.protocol_label}
                      </p>
                    )}
                  </div>
                </div>

                <TimeWindowScrubber
                  range={timeRange}
                  onChange={setTimeRange}
                  activityTimestamps={taskActivityTS}
                  activeDays={taskHistory?.active_days}
                />

                <div className="chart-toolbar">
                  <div className="segmented" role="group" aria-label="探测指标">
                    {([['rtt', '延迟 RTT'], ['throughput', '吞吐 Mbps'], ['success', '成功率 %']] as const).map(([k, label]) => (
                      <button key={k} type="button" aria-pressed={probeMetric === k} onClick={() => setProbeMetric(k)}>{label}</button>
                    ))}
                  </div>
                  {taskHistory?.task.bidirectional && (
                    <div className="segmented" role="group" aria-label="方向筛选">
                      <button type="button" aria-pressed={probeDir === ''} onClick={() => setProbeDir('')}>双向</button>
                      <button type="button" aria-pressed={probeDir === 'a_to_b'} onClick={() => setProbeDir('a_to_b')}>
                        {taskHistory.task.source_name} → {taskHistory.task.target_name}
                      </button>
                      <button type="button" aria-pressed={probeDir === 'b_to_a'} onClick={() => setProbeDir('b_to_a')}>
                        {taskHistory.task.target_name} → {taskHistory.task.source_name}
                      </button>
                    </div>
                  )}
                  <div className="segmented" role="group" aria-label="图表形态">
                    {([['both', '折线+长尾点'], ['line', '折线'], ['dots', '散点']] as const).map(([m, label]) => (
                      <button key={m} type="button" aria-pressed={chartMode === m} onClick={() => setChartMode(m)}>{label}</button>
                    ))}
                  </div>
                </div>

                {historyLoading && !taskHistory ? (
                  <p className="muted-note">加载互测历史趋势…</p>
                ) : taskHistory ? (
                  <>
                    <ProbeCompareChart
                      series={taskHistory.series}
                      scatter={taskHistory.scatter}
                      range={timeRange}
                      metric={probeMetric}
                      mode={chartMode}
                    />

                    {taskHistory.compare.groups.length > 0 && (
                      <section className="view-section">
                        <h2 className="section-title">窗口内协议对比（H1 / H2 / H3）</h2>
                        <div className="table-wrap">
                          <table className="detail-table">
                            <thead>
                              <tr>
                                <th>协议</th>
                                <th>方向 / 栈</th>
                                <th>成功率</th>
                                <th>建连 / TTFB</th>
                                <th>RTT P50 / P95 / P99</th>
                                <th>长尾比</th>
                                <th>吞吐</th>
                                <th>重传 / 丢包</th>
                              </tr>
                            </thead>
                            <tbody>
                              {taskHistory.compare.groups.map(g => (
                                <tr key={`${g.protocol}-${g.ip_family}-${g.direction}`}>
                                  <td><strong>{g.protocol_label}</strong></td>
                                  <td className="nowrap">
                                    {directionLabel(g.direction, taskHistory.task.source_name, taskHistory.task.target_name)}
                                    <small className="cell-sub"> {(g.ip_family || 'ipv4').toUpperCase()}</small>
                                  </td>
                                  <td className="nowrap">{g.success_rate}% ({g.success_runs}/{g.runs})</td>
                                  <td className="nowrap mono">{g.avg_connect_ms} / {g.avg_ttfb_ms} ms</td>
                                  <td className="nowrap mono">{g.rtt_p50_ms} / {g.rtt_p95_ms} / {g.rtt_p99_ms} ms</td>
                                  <td className="nowrap mono">{g.tail_ratio}x</td>
                                  <td className="nowrap mono">{g.avg_throughput_mbps} Mbps</td>
                                  <td className="nowrap mono">{g.total_retransmits} / {(g.avg_loss_rate * 100).toFixed(2)}%</td>
                                </tr>
                              ))}
                            </tbody>
                          </table>
                        </div>
                      </section>
                    )}

                    {taskHistory.recent.length > 0 && (
                      <section className="view-section">
                        <h2 className="section-title">最近探测明细</h2>
                        <div className="table-wrap">
                          <table className="detail-table">
                            <thead>
                              <tr>
                                <th>时间</th>
                                <th>协议</th>
                                <th>方向</th>
                                <th>状态</th>
                                <th>RTT P50 / P99</th>
                                <th>吞吐</th>
                              </tr>
                            </thead>
                            <tbody>
                              {taskHistory.recent.slice(0, 12).map(r => (
                                <tr key={r.id}>
                                  <td className="nowrap mono">{shortTime(r.created_at)}</td>
                                  <td className="nowrap"><strong>{r.protocol.toUpperCase()}</strong></td>
                                  <td className="nowrap">{directionLabel(r.direction, taskHistory.task.source_name, taskHistory.task.target_name)}</td>
                                  <td>
                                    <span className="badge" data-tone={r.success ? 'success' : 'danger'}>
                                      {r.success ? `${r.http_status || 200}` : (r.error_kind || '失败')}
                                    </span>
                                  </td>
                                  <td className="nowrap mono">{r.rtt_p50_ms ?? 0} / {r.rtt_p99_ms ?? 0} ms</td>
                                  <td className="nowrap mono">{r.throughput_mbps} Mbps</td>
                                </tr>
                              ))}
                            </tbody>
                          </table>
                        </div>
                      </section>
                    )}
                  </>
                ) : (
                  <div className="empty-card">
                    <strong>暂无该任务历史数据</strong>
                    <span>请稍后重试或返回总览。</span>
                  </div>
                )}
              </motion.div>
            )}
          </AnimatePresence>
        </main>
      </div>
    </div>
  )
}

createRoot(document.getElementById('root')!).render(
  <MotionConfig {...MOTION_CONFIG}>
    <App />
  </MotionConfig>,
)
