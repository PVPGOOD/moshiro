import { useEffect, useMemo, useRef, useState } from 'react'
import { motion } from 'motion/react'
import { sectionMotion, tabIndicatorTransition } from '@shared/motion'
import {
  formatBytesRate,
  NetTrafficChart,
  TelemetryChart,
  TimeWindowControl,
  type NetRatePoint,
  type SeriesPoint,
  type TimeRange,
  type TimeSelection,
} from '../charts'
import { formatBootTime, formatBytes, formatOSLabel, formatUptimeFull, meterTone, relativeTime } from '../format'
import { DisplayIcon, type DisplayIconName } from '../Icon'
import { OsIcon } from '../OsIcon'
import type { NodeHistoryResponse, NodeMetricCategory, PublicDiagTask, PublicNode, PublicTask } from '../types'

type Props = {
  node: PublicNode
  history: NodeHistoryResponse | null
  loading: boolean
  error?: string | null
  onRetry?: () => void
  timeSelection: TimeSelection
  onTimeSelectionChange: (s: TimeSelection) => void
  resolvedRange: TimeRange
  isZoomed?: boolean
  onZoomRange?: (range: TimeRange) => void
  onResetZoom?: () => void
  category: NodeMetricCategory
  onCategoryChange: (c: NodeMetricCategory) => void
  relatedTasks: PublicTask[]
  relatedDiags: PublicDiagTask[]
  onBack: () => void
  onOpenTask: (id: number) => void
  onOpenDiag: (id: number) => void
}

type CategoryEntry = {
  id: NodeMetricCategory
  label: string
  icon: DisplayIconName
  value: string
  sub: string
  percent?: number
}

type LiveSample = {
  ts: number
  cpu?: number
  mem?: number
  disk?: number
  proc?: number
  rxBps: number
  txBps: number
  cpuStealPct?: number
  cpuSchedP99Us?: number
  memLatNS?: number
  diskAwaitMS?: number
  diskUtilPct?: number
  diskFsyncMS?: number
  oversellScore?: number
}

type HealthSubTab = 'overview' | 'cpu' | 'memory' | 'disk'

const HEALTH_SUB_TABS: readonly { id: HealthSubTab; label: string }[] = [
  { id: 'overview', label: '总览' },
  { id: 'cpu', label: 'CPU 调度' },
  { id: 'memory', label: '内存延迟' },
  { id: 'disk', label: '磁盘 I/O' },
]

export function NodeDetailView({
  node,
  history,
  loading,
  error,
  onRetry,
  timeSelection,
  onTimeSelectionChange,
  resolvedRange,
  isZoomed = false,
  onZoomRange,
  onResetZoom,
  category,
  onCategoryChange,
  relatedTasks,
  relatedDiags,
  onBack,
  onOpenTask,
  onOpenDiag,
}: Props) {
  const [liveSamples, setLiveSamples] = useState<LiveSample[]>([])
  const [healthTab, setHealthTab] = useState<HealthSubTab>('overview')
  const t = node.telemetry
  const has = (code: string) => t?.health?.capabilities?.includes(code) ?? (node.os === 'linux' && code !== 'pagefile')
  const [liveUptimeSec, setLiveUptimeSec] = useState<number | undefined>(t?.host_uptime_sec)
  const lastSyncRef = useRef<number>(0)

  const categories = useMemo<CategoryEntry[]>(() => {
    const f = history?.fields ?? { cpu: true, memory: true, disk: true, network: true, process: false, health: true }
    const h = t?.health
    const out: CategoryEntry[] = []
    if (f.cpu) {
      out.push({
        id: 'cpu',
        label: 'CPU',
        icon: 'cpu',
        value: t?.cpu_percent !== undefined ? `${t.cpu_percent.toFixed(1)}%` : '—',
        sub: t?.cpu_cores ? `${t.cpu_cores} 核心` : '使用率',
        percent: t?.cpu_percent,
      })
    }
    if (f.memory) {
      out.push({
        id: 'memory',
        label: '内存',
        icon: 'memory',
        value: t?.mem_percent !== undefined ? `${t.mem_percent.toFixed(1)}%` : '—',
        sub: t?.mem_total_bytes ? `${formatBytes(t.mem_used_bytes)} / ${formatBytes(t.mem_total_bytes)}` : 'RAM 占用',
        percent: t?.mem_percent,
      })
    }
    if (f.disk) {
      out.push({
        id: 'disk',
        label: '磁盘',
        icon: 'storage',
        value: t?.disk_percent !== undefined ? `${t.disk_percent.toFixed(1)}%` : '—',
        sub: t?.disk_total_bytes ? `${formatBytes(t.disk_used_bytes)} / ${formatBytes(t.disk_total_bytes)}` : '存储占用',
        percent: t?.disk_percent,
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
    if (f.health !== false && (h || (history?.health && history.health.length > 0))) {
      out.push({
        id: 'health',
        label: '主机健康',
        icon: 'radar',
        value: h?.oversell_label || h?.virt_label || '—',
        sub: h?.oversell_supported ? `争抢评分 ${h.oversell_score}` : '调度与访问延迟',
      })
    }
    return out
  }, [history?.fields, history?.health, t])

  const effectiveCat: NodeMetricCategory = categories.some(c => c.id === category) ? category : (categories[0]?.id ?? 'cpu')

  useEffect(() => {
    setLiveSamples([])
    lastSyncRef.current = 0
  }, [node.name])

  useEffect(() => {
    if (!t) return
    const incoming: LiveSample[] = []
    if (t.recent_ticks && t.recent_ticks.length > 0) {
      for (const tk of t.recent_ticks) {
        if (!Number.isFinite(tk.ts) || tk.ts <= 0) continue
        incoming.push({
          ts: tk.ts,
          cpu: tk.cpu,
          mem: tk.mem,
          disk: tk.disk,
          proc: tk.proc,
          rxBps: tk.rx ?? 0,
          txBps: tk.tx ?? 0,
          cpuStealPct: tk.cpu_steal_pct,
          cpuSchedP99Us: tk.cpu_sched_p99_us,
          memLatNS: tk.mem_lat_ns,
          diskAwaitMS: tk.disk_await_ms,
          diskUtilPct: tk.disk_util_pct,
          diskFsyncMS: tk.disk_fsync_ms,
          oversellScore: tk.oversell_score,
        })
      }
    } else {
      const ts = t.collected_at ? Math.floor(new Date(t.collected_at).getTime() / 1000) : Math.floor(Date.now() / 1000)
      if (Number.isFinite(ts) && ts > 0) {
        incoming.push({
          ts,
          cpu: t.cpu_percent,
          mem: t.mem_percent,
          disk: t.disk_percent,
          proc: t.process_count,
          rxBps: t.net_rx_bytes_per_sec ?? 0,
          txBps: t.net_tx_bytes_per_sec ?? 0,
          cpuStealPct: t.health?.cpu_steal_pct,
          cpuSchedP99Us: t.health?.cpu_sched_p99_us,
          memLatNS: t.health?.mem_lat_ns,
          diskAwaitMS: t.health?.disk_await_ms,
          diskUtilPct: t.health?.disk_util_pct,
          diskFsyncMS: t.health?.disk_fsync_ms,
          oversellScore: t.health?.oversell_score,
        })
      }
    }
    if (incoming.length === 0) return
    setLiveSamples(prev => {
      const byTS = new Map<number, LiveSample>()
      for (const s of prev) byTS.set(s.ts, s)
      for (const s of incoming) byTS.set(s.ts, s)
      const merged = [...byTS.values()].sort((a, b) => a.ts - b.ts)
      return merged.length > 600 ? merged.slice(merged.length - 600) : merged
    })
  }, [node.name, t?.collected_at, t?.cpu_percent, t?.mem_percent, t?.disk_percent, t?.net_rx_bytes_per_sec, t?.net_tx_bytes_per_sec, t?.recent_ticks])

  useEffect(() => {
    if (t?.host_uptime_sec === undefined) {
      setLiveUptimeSec(undefined)
      return
    }
    const now = Date.now()
    if (lastSyncRef.current === 0 || now - lastSyncRef.current >= 30000) {
      setLiveUptimeSec(t.host_uptime_sec)
      lastSyncRef.current = now
    }
  }, [node.name, t?.host_boot_time, t?.host_uptime_sec])

  useEffect(() => {
    lastSyncRef.current = 0
  }, [node.name, t?.host_boot_time])

  useEffect(() => {
    if (liveUptimeSec === undefined) return
    const timer = window.setInterval(() => {
      setLiveUptimeSec(prev => (prev === undefined ? undefined : prev + 1))
    }, 1000)
    return () => window.clearInterval(timer)
  }, [liveUptimeSec === undefined])

  // Blend persisted backend history with newly arrived SSE samples for short live windows (<= 30m).
  const isLiveTail = timeSelection.mode === 'recent' && timeSelection.windowSec <= 1800

  const { activeRange, activeStepSec, activeHealthStepSec, series } = useMemo(() => {
    const backendPts = history?.points ?? []
    const backendStep = history?.step_sec ?? 60
    const backendHealthStep = history?.health_step_sec ?? Math.max(backendStep, 60)

    const cpu: SeriesPoint[] = []
    const mem: SeriesPoint[] = []
    const disk: SeriesPoint[] = []
    const net: NetRatePoint[] = []
    const proc: SeriesPoint[] = []
    const steal: SeriesPoint[] = []
    const sched: SeriesPoint[] = []
    const memLat: SeriesPoint[] = []
    const diskLat: SeriesPoint[] = []
    const diskAwait: SeriesPoint[] = []
    const diskUtil: SeriesPoint[] = []
    const oversell: SeriesPoint[] = []

    let lastHealthTS = 0
    for (const hp of history?.health ?? []) {
      if (hp.ts > lastHealthTS) lastHealthTS = hp.ts
      steal.push({ ts: hp.ts, avg: hp.cpu_steal_avg ?? 0, max: hp.cpu_steal_max })
      if (hp.cpu_sched_p99_us_avg !== undefined && hp.cpu_sched_p99_us_avg > 0) {
        sched.push({
          ts: hp.ts,
          avg: Number((hp.cpu_sched_p99_us_avg / 1000).toFixed(2)),
          max: hp.cpu_sched_p99_us_max !== undefined ? Number((hp.cpu_sched_p99_us_max / 1000).toFixed(2)) : undefined,
        })
      }
      if (hp.mem_lat_ns_avg !== undefined && hp.mem_lat_ns_avg > 0) memLat.push({ ts: hp.ts, avg: hp.mem_lat_ns_avg, max: hp.mem_lat_ns_max })
      if (hp.disk_fsync_ms_avg !== undefined || hp.disk_await_ms_avg !== undefined) {
        diskLat.push({ ts: hp.ts, avg: hp.disk_fsync_ms_avg ?? hp.disk_await_ms_avg ?? 0, max: hp.disk_fsync_ms_max ?? hp.disk_await_ms_max })
      }
      diskAwait.push({ ts: hp.ts, avg: hp.disk_await_ms_avg ?? 0, max: hp.disk_await_ms_max })
      diskUtil.push({ ts: hp.ts, avg: hp.disk_util_pct_avg ?? 0 })
      oversell.push({ ts: hp.ts, avg: hp.oversell_score_avg, max: hp.oversell_score_max })
    }

    let lastTS = 0
    for (const p of backendPts) {
      if (p.ts > lastTS) lastTS = p.ts
      if (p.cpu_avg !== undefined) cpu.push({ ts: p.ts, avg: p.cpu_avg, min: p.cpu_min, max: p.cpu_max })
      if (p.mem_avg !== undefined) mem.push({ ts: p.ts, avg: p.mem_avg, min: p.mem_min, max: p.mem_max })
      if (p.disk_avg !== undefined) disk.push({ ts: p.ts, avg: p.disk_avg, min: p.disk_min, max: p.disk_max })
      if (p.net_rx_avg_bps !== undefined || p.net_tx_avg_bps !== undefined) {
        net.push({
          ts: p.ts,
          rxBps: p.net_rx_avg_bps ?? 0,
          txBps: p.net_tx_avg_bps ?? 0,
          rxMaxBps: p.net_rx_max_bps,
          txMaxBps: p.net_tx_max_bps,
        })
      }
      if (p.process_avg !== undefined) proc.push({ ts: p.ts, avg: p.process_avg, max: p.process_max })
    }

    let range = resolvedRange
    // Trust actual backend granularity so 60s/10s points are never falsely sliced into "无数据" gaps.
    let step = backendStep
    let healthStep = backendHealthStep

    const shouldBlendLive =
      (isLiveTail && timeSelection.mode === 'recent') ||
      (timeSelection.mode === 'history' && Boolean(timeSelection.customZoom))

    if (shouldBlendLive) {
      let fromTS = range.from
      let toTS = range.to
      if (isLiveTail && timeSelection.mode === 'recent') {
        const latestLiveTS = liveSamples.length > 0 ? liveSamples[liveSamples.length - 1].ts : 0
        const nowSec = Math.max(latestLiveTS, lastTS, lastHealthTS, Math.floor(Date.now() / 1000))
        fromTS = nowSec - timeSelection.windowSec
        toTS = nowSec
        range = { from: fromTS, to: toTS }
        if (backendPts.length === 0 && liveSamples.length > 0) {
          step = timeSelection.windowSec <= 90 ? 1 : 3
        }
        if ((history?.health?.length ?? 0) === 0 && liveSamples.some(s => s.oversellScore !== undefined)) {
          healthStep = timeSelection.windowSec <= 90 ? 1 : 3
        }
      }

      // Append live SSE samples strictly newer than persisted backend points (or use them when backend is warming up).
      for (const s of liveSamples) {
        if (s.ts < fromTS || s.ts > toTS + 5) continue
        if (s.ts > lastTS) {
          if (s.cpu !== undefined) cpu.push({ ts: s.ts, avg: s.cpu })
          if (s.mem !== undefined) mem.push({ ts: s.ts, avg: s.mem })
          if (s.disk !== undefined) disk.push({ ts: s.ts, avg: s.disk })
          net.push({ ts: s.ts, rxBps: s.rxBps, txBps: s.txBps })
          if (s.proc !== undefined) proc.push({ ts: s.ts, avg: s.proc })
        }
        if (s.ts > lastHealthTS && (s.oversellScore !== undefined || s.cpuStealPct !== undefined || s.diskAwaitMS !== undefined)) {
          if (s.cpuStealPct !== undefined) steal.push({ ts: s.ts, avg: s.cpuStealPct })
          if (s.cpuSchedP99Us !== undefined && s.cpuSchedP99Us > 0) {
            sched.push({ ts: s.ts, avg: Number((s.cpuSchedP99Us / 1000).toFixed(2)) })
          }
          if (s.memLatNS !== undefined && s.memLatNS > 0) memLat.push({ ts: s.ts, avg: s.memLatNS })
          if (s.diskFsyncMS !== undefined || s.diskAwaitMS !== undefined) {
            diskLat.push({ ts: s.ts, avg: s.diskFsyncMS ?? s.diskAwaitMS ?? 0 })
          }
          if (s.diskAwaitMS !== undefined) diskAwait.push({ ts: s.ts, avg: s.diskAwaitMS })
          if (s.diskUtilPct !== undefined) diskUtil.push({ ts: s.ts, avg: s.diskUtilPct })
          if (s.oversellScore !== undefined) oversell.push({ ts: s.ts, avg: s.oversellScore })
        }
      }
    }

    return {
      activeRange: range,
      activeStepSec: step,
      activeHealthStepSec: healthStep,
      series: {
        cpu: cpu.filter(p => p.ts >= range.from - step && p.ts <= range.to + 5),
        mem: mem.filter(p => p.ts >= range.from - step && p.ts <= range.to + 5),
        disk: disk.filter(p => p.ts >= range.from - step && p.ts <= range.to + 5),
        net: net.filter(p => p.ts >= range.from - step && p.ts <= range.to + 5),
        proc: proc.filter(p => p.ts >= range.from - step && p.ts <= range.to + 5),
        steal: steal.filter(p => p.ts >= range.from - healthStep && p.ts <= range.to + 5),
        sched: sched.filter(p => p.ts >= range.from - healthStep && p.ts <= range.to + 5),
        memLat: memLat.filter(p => p.ts >= range.from - healthStep && p.ts <= range.to + 5),
        diskLat: diskLat.filter(p => p.ts >= range.from - healthStep && p.ts <= range.to + 5),
        diskAwait: diskAwait.filter(p => p.ts >= range.from - healthStep && p.ts <= range.to + 5),
        diskUtil: diskUtil.filter(p => p.ts >= range.from - healthStep && p.ts <= range.to + 5),
        oversell: oversell.filter(p => p.ts >= range.from - healthStep && p.ts <= range.to + 5),
      },
    }
  }, [history, liveSamples, isLiveTail, timeSelection, resolvedRange])

  return (
    <motion.div key={`node-${node.name}`} {...sectionMotion} className="canvas-stack">
      <header className="detail-hero-card">
        <div className="detail-hero-top">
          <div className="detail-hero-left">
            <button type="button" className="tonal-btn" onClick={onBack}>
              <DisplayIcon name="arrow_back" size={14} />
              <span>返回节点</span>
            </button>
            <div className="detail-heading-row">
              <OsIcon osName={node.os_name} os={node.os} size={20} />
              <h1>{node.name}</h1>
              {node.region && <span className="node-card-region">{node.region}</span>}
              <span className="badge" data-tone={node.state_tone}>{node.state_label}</span>
              <span className="badge" data-tone={node.work_state_tone}>{node.work_state_label}</span>
            </div>
          </div>
          <span className="muted-note">心跳 {relativeTime(node.last_heartbeat_at)}</span>
        </div>

        <div className="detail-hero-meta">
          <div className="detail-meta-group">
            <span className="os-meta-chip">{formatOSLabel(node.os_name, node.os, node.arch) || '未知系统'}</span>
            {node.runtime_mode && <span>· {node.runtime_mode === 'container' ? '容器' : '原生'}</span>}
            {node.protocols.length > 0 && <span>· {node.protocols.map(p => p.toUpperCase()).join(' / ')}</span>}
          </div>
          {t && (
            <div className="detail-meta-group">
              {t.host_boot_time && (
                <span><DisplayIcon name="power" size={13} />开机 <strong className="tabular">{formatBootTime(t.host_boot_time)}</strong></span>
              )}
              {liveUptimeSec !== undefined && (
                <span><DisplayIcon name="schedule" size={13} />运行 <strong className="tabular">{formatUptimeFull(liveUptimeSec)}</strong></span>
              )}
              {(t.net_tx_total_bytes !== undefined || t.net_rx_total_bytes !== undefined) && (
                <span>
                  <DisplayIcon name="swap_vert" size={13} />流量{' '}
                  <strong className="tabular">↑ {formatBytes(t.net_tx_total_bytes)} / ↓ {formatBytes(t.net_rx_total_bytes)}</strong>
                </span>
              )}
            </div>
          )}
        </div>
      </header>

      <div className="detail-workspace">
        <section className="detail-primary" aria-label="节点时序趋势">
          <div className="telemetry-panel">
            <div className="telemetry-panel-bar">
              <div className="metric-tab-strip" role="tablist" aria-label="监控指标类别">
                {categories.map(cat => {
                  const active = effectiveCat === cat.id
                  return (
                    <button
                      key={cat.id}
                      type="button"
                      role="tab"
                      aria-selected={active}
                      className={active ? 'metric-tab is-active' : 'metric-tab'}
                      onClick={() => onCategoryChange(cat.id)}
                    >
                      {active && (
                        <motion.span
                          layoutId="node-metric-tab-pill"
                          className="metric-tab-bg"
                          transition={tabIndicatorTransition}
                        />
                      )}
                      <span className="metric-tab-inner">
                        <DisplayIcon name={cat.icon} size={14} />
                        <span>{cat.label}</span>
                      </span>
                    </button>
                  )
                })}
              </div>

              <span className="panel-status-pill">
                {loading ? (
                  <>
                    <span className="chart-loading-dot" aria-hidden="true" />
                    <span>加载历史中…</span>
                  </>
                ) : isLiveTail ? (
                  <>
                    <span className="twc-live-dot" aria-hidden="true" />
                    <span>实时更新</span>
                  </>
                ) : (
                  <span>历史聚合</span>
                )}
              </span>
            </div>

            <div className="telemetry-chart-stage">
              {error && (
                <div className="chart-error-box" role="alert">
                  <span>{error}</span>
                  {onRetry && (
                    <button type="button" className="tonal-btn" onClick={onRetry}>重新加载</button>
                  )}
                </div>
              )}
              <>
                {effectiveCat === 'cpu' && (
                  <TelemetryChart title="CPU 使用率" icon="cpu" unit="%" points={series.cpu} range={activeRange} stepSec={activeStepSec} color="#262626" fixedMax={100} loading={loading} onZoomRange={onZoomRange} isZoomed={isZoomed} onResetZoom={onResetZoom} />
                )}
                {effectiveCat === 'memory' && (
                  <TelemetryChart title="内存 (RAM) 占用" icon="memory" unit="%" points={series.mem} range={activeRange} stepSec={activeStepSec} color="#2d55a6" fixedMax={100} loading={loading} onZoomRange={onZoomRange} isZoomed={isZoomed} onResetZoom={onResetZoom} />
                )}
                {effectiveCat === 'disk' && (
                  <div className="health-chart-stack">
                    <TelemetryChart title="存储 (磁盘) 占用" icon="storage" unit="%" points={series.disk} range={activeRange} stepSec={activeStepSec} color="#226344" fixedMax={100} loading={loading} onZoomRange={onZoomRange} isZoomed={isZoomed} onResetZoom={onResetZoom} />
                    {t?.health && (
                      <div className="health-summary-grid">
                        {has('disk_io') && (<>
                          <div className="health-kv-card">
                            <span className="kv-label">读写吞吐</span>
                            <strong className="tabular">R {formatBytesRate(t.health.disk_read_bps ?? 0)} / W {formatBytesRate(t.health.disk_write_bps ?? 0)}</strong>
                          </div>
                          <div className="health-kv-card">
                            <span className="kv-label">IOPS</span>
                            <strong className="tabular">R {(t.health.disk_read_iops ?? 0).toFixed(0)} / W {(t.health.disk_write_iops ?? 0).toFixed(0)}</strong>
                          </div>
                          {has('disk_latency') && <div className="health-kv-card">
                            <span className="kv-label">队列 await / 繁忙度</span>
                            <strong className="tabular">{(t.health.disk_await_ms ?? 0).toFixed(2)} ms · {(t.health.disk_util_pct ?? 0).toFixed(1)}%</strong>
                          </div>}
                        </>)}
                        {t.health.bench_at && <div className="health-kv-card">
                          <span className="kv-label">4KB 读 / 写 / fsync</span>
                          <strong className="tabular">{(t.health.disk_read_lat_ms ?? 0).toFixed(2)} / {(t.health.disk_write_lat_ms ?? 0).toFixed(2)} / {(t.health.disk_fsync_ms ?? 0).toFixed(2)} ms</strong>
                        </div>}
                      </div>
                    )}
                  </div>
                )}
                {effectiveCat === 'network' && (
                  <NetTrafficChart points={series.net} range={activeRange} stepSec={activeStepSec} showPeakBands={timeSelection.mode === 'history' || timeSelection.windowSec >= 21600} loading={loading} onZoomRange={onZoomRange} isZoomed={isZoomed} onResetZoom={onResetZoom} />
                )}
                {effectiveCat === 'process' && (
                  <TelemetryChart title="系统进程数" icon="layers" unit="" points={series.proc} range={activeRange} stepSec={activeStepSec} color="#7a5311" loading={loading} onZoomRange={onZoomRange} isZoomed={isZoomed} onResetZoom={onResetZoom} />
                )}
                {effectiveCat === 'health' && (
                  <div className="health-panel-body">
                    {t?.health && (
                      <div className="health-summary-grid">
                        {t.health.oversell_supported && (
                          <div className="health-kv-card is-highlight">
                            <span className="kv-label">虚拟机争抢评估</span>
                            <span className="health-kv-value">
                              <span className="badge" data-tone={t.health.oversell_tone || 'neutral'}>{t.health.oversell_label || '—'}</span>
                              <strong className="tabular">{t.health.oversell_score} / 100</strong>
                            </span>
                            <span className="meter-sub">
                              {t.health.oversell_reasons && t.health.oversell_reasons.length > 0
                                ? t.health.oversell_reasons.join(' · ')
                                : '当前未见明显宿主机争抢'}
                            </span>
                          </div>
                        )}
                        {[
                          ['CPU 频率', t.cpu_freq_mhz, ' MHz'],
                          ['CPU 温度', t.health.cpu_temp_c, ' °C'],
                          ['处理器队列', t.health.processor_queue, ''],
                          ['内存压力', t.health.memory_pressure_label, ''],
                          ['已提交内存占比', t.health.commit_pct, '%'],
                          ['已建立 TCP 连接', t.health.tcp_established, ''],
                        ].map(([title, value, unit]) => value != null && (
                          <div className="health-kv-card" key={title}>
                            <span className="kv-label">{title}</span>
                            <strong className="tabular">{value}{unit}</strong>
                          </div>
                        ))}
                        <div className="health-kv-card">
                          <span className="kv-label">CPU 调度与抢占</span>
                          {has('steal') && t.health.oversell_supported && (
                            <strong className="tabular">{(t.health.cpu_steal_pct ?? 0).toFixed(2)}% Steal</strong>
                          )}
                          <span className="meter-sub tabular">
                            P99 {t.health.cpu_sched_p99_us ? `${(t.health.cpu_sched_p99_us / 1000).toFixed(2)} ms` : '—'}{has('psi') && ` · PSI ${(t.health.psi_cpu_some10 ?? 0).toFixed(1)}%`}
                          </span>
                        </div>
                        <div className="health-kv-card">
                          <span className="kv-label">内存访问延迟</span>
                          <strong className="tabular">{t.health.mem_lat_ns && t.health.mem_lat_ns > 0 ? `${Math.round(t.health.mem_lat_ns)} ns` : '—'}</strong>
                          <span className="meter-sub tabular">
                            {t.health.mem_swap_total_bytes ? `${has('pagefile') ? '分页文件' : 'Swap'} ${(t.health.mem_swap_pct ?? 0).toFixed(1)}%` : ''}{has('psi') && ` PSI ${(t.health.psi_mem_some10 ?? 0).toFixed(1)}%`}
                          </span>
                        </div>
                        <div className="health-kv-card">
                          <span className="kv-label">磁盘 I/O 延迟</span>
                          <strong className="tabular">{t.health.disk_fsync_ms && t.health.disk_fsync_ms > 0 ? `${t.health.disk_fsync_ms.toFixed(2)} ms` : '—'} fsync</strong>
                          {has('disk_latency') && (
                            <span className="meter-sub tabular">
                              await {(t.health.disk_await_ms ?? 0).toFixed(2)} ms{has('psi') && ` · PSI ${(t.health.psi_io_some10 ?? 0).toFixed(1)}%`}
                            </span>
                          )}
                        </div>
                      </div>
                    )}

                    <div className="health-subbar">
                      <div className="health-subtabs" role="tablist" aria-label="健康维度">
                        {HEALTH_SUB_TABS.map(tab => {
                          const active = healthTab === tab.id
                          return (
                            <button
                              key={tab.id}
                              type="button"
                              role="tab"
                              aria-selected={active}
                              className={active ? 'health-subtab is-active' : 'health-subtab'}
                              onClick={() => setHealthTab(tab.id)}
                            >
                              {tab.label}
                            </button>
                          )
                        })}
                      </div>
                      {t?.health && (
                        <span className="health-env-meta tabular">
                          {t.health.virt_label}
                          {t.health.cpu_base_mhz ? ` · ${Math.round(t.health.cpu_base_mhz)} MHz` : ''}
                        </span>
                      )}
                    </div>

                    {healthTab === 'overview' && (
                      <div className="health-chart-grid">
                        {t?.health?.oversell_supported && (
                          <div className="health-chart-cell">
                            <TelemetryChart title="超售与争抢评分" icon="radar" unit="" points={series.oversell} range={activeRange} stepSec={activeHealthStepSec} color="#7a5311" fixedMax={100} compact loading={loading} onZoomRange={onZoomRange} isZoomed={isZoomed} onResetZoom={onResetZoom} />
                          </div>
                        )}
                        <div className="health-chart-cell">
                          <TelemetryChart title="CPU 调度唤醒 P99" icon="schedule" unit=" ms" points={series.sched} range={activeRange} stepSec={activeHealthStepSec} color="#262626" compact loading={loading} onZoomRange={onZoomRange} isZoomed={isZoomed} onResetZoom={onResetZoom} />
                        </div>
                        <div className="health-chart-cell">
                          <TelemetryChart title="内存随机访问延迟" icon="memory" unit=" ns" points={series.memLat} range={activeRange} stepSec={activeHealthStepSec} color="#2d55a6" compact loading={loading} onZoomRange={onZoomRange} isZoomed={isZoomed} onResetZoom={onResetZoom} />
                        </div>
                        <div className="health-chart-cell">
                          <TelemetryChart title="磁盘 fsync 延迟" icon="storage" unit=" ms" points={series.diskLat} range={activeRange} stepSec={activeHealthStepSec} color="#226344" compact loading={loading} onZoomRange={onZoomRange} isZoomed={isZoomed} onResetZoom={onResetZoom} />
                        </div>
                      </div>
                    )}

                    {healthTab === 'cpu' && (
                      <div className="health-chart-stack">
                        {has('steal') && t?.health?.oversell_supported && (
                          <TelemetryChart title="CPU Steal 比例" icon="cpu" unit="%" points={series.steal} range={activeRange} stepSec={activeHealthStepSec} color="#9e2a2b" loading={loading} onZoomRange={onZoomRange} isZoomed={isZoomed} onResetZoom={onResetZoom} />
                        )}
                        <TelemetryChart title="CPU 调度唤醒 P99 延迟" icon="schedule" unit=" ms" points={series.sched} range={activeRange} stepSec={activeHealthStepSec} color="#262626" loading={loading} onZoomRange={onZoomRange} isZoomed={isZoomed} onResetZoom={onResetZoom} />
                        {t?.health?.cpu_model && (
                          <div className="health-detail-note">处理器：{t.health.cpu_model}</div>
                        )}
                      </div>
                    )}

                    {healthTab === 'memory' && (
                      <div className="health-chart-stack">
                        <TelemetryChart title="内存随机访问延迟 (8 MiB 指针链)" icon="memory" unit=" ns" points={series.memLat} range={activeRange} stepSec={activeHealthStepSec} color="#2d55a6" loading={loading} onZoomRange={onZoomRange} isZoomed={isZoomed} onResetZoom={onResetZoom} />
                        {t?.health && (has('vmstat') || !!t.health.mem_swap_total_bytes) && (
                          <div className="health-summary-grid">
                            {!!t.health.mem_swap_total_bytes && <div className="health-kv-card">
                              <span className="kv-label">{has('pagefile') ? '分页文件' : 'Swap'} 占用</span>
                              <strong className="tabular">{(t.health.mem_swap_pct ?? 0).toFixed(1)}%</strong>
                              <span className="meter-sub tabular">{formatBytes(t.health.mem_swap_used_bytes)} / {formatBytes(t.health.mem_swap_total_bytes)}</span>
                            </div>}
                            {has('vmstat') && (<>
                              <div className="health-kv-card">
                                <span className="kv-label">换入 / 换出</span>
                                <strong className="tabular">{(t.health.mem_swap_in_ps ?? 0).toFixed(1)} / {(t.health.mem_swap_out_ps ?? 0).toFixed(1)} p/s</strong>
                              </div>
                              <div className="health-kv-card">
                                <span className="kv-label">主缺页率</span>
                                <strong className="tabular">{(t.health.mem_pgmajfault_ps ?? 0).toFixed(1)} /s</strong>
                              </div>
                              {has('psi') && <div className="health-kv-card">
                                <span className="kv-label">内存 PSI (some / full)</span>
                                <strong className="tabular">{(t.health.psi_mem_some10 ?? 0).toFixed(1)}% / {(t.health.psi_mem_full10 ?? 0).toFixed(1)}%</strong>
                              </div>}
                            </>)}
                          </div>
                        )}
                      </div>
                    )}

                    {healthTab === 'disk' && (
                      <div className="health-chart-stack">
                        <div className="health-chart-grid">
                          <div className="health-chart-cell">
                            <TelemetryChart title="磁盘 fsync 延迟" icon="storage" unit=" ms" points={series.diskLat} range={activeRange} stepSec={activeHealthStepSec} color="#226344" compact loading={loading} onZoomRange={onZoomRange} isZoomed={isZoomed} onResetZoom={onResetZoom} />
                          </div>
                          {has('disk_latency') && (
                            <div className="health-chart-cell">
                              <TelemetryChart title="队列平均等待 await" icon="schedule" unit=" ms" points={series.diskAwait} range={activeRange} stepSec={activeHealthStepSec} color="#7a5311" compact loading={loading} onZoomRange={onZoomRange} isZoomed={isZoomed} onResetZoom={onResetZoom} />
                            </div>
                          )}
                        </div>
                        {has('disk_latency') && (
                          <div className="health-chart-cell">
                            <TelemetryChart title="磁盘繁忙度 util" icon="speed" unit="%" points={series.diskUtil} range={activeRange} stepSec={activeHealthStepSec} color="#262626" fixedMax={100} loading={loading} onZoomRange={onZoomRange} isZoomed={isZoomed} onResetZoom={onResetZoom} />
                          </div>
                        )}
                        {t?.health && (
                          <div className="health-summary-grid">
                            {has('disk_io') && (<>
                              <div className="health-kv-card">
                                <span className="kv-label">读写吞吐</span>
                                <strong className="tabular">R {formatBytesRate(t.health.disk_read_bps ?? 0)} / W {formatBytesRate(t.health.disk_write_bps ?? 0)}</strong>
                              </div>
                              <div className="health-kv-card">
                                <span className="kv-label">IOPS</span>
                                <strong className="tabular">R {(t.health.disk_read_iops ?? 0).toFixed(0)} / W {(t.health.disk_write_iops ?? 0).toFixed(0)}</strong>
                              </div>
                              {has('disk_latency') && <div className="health-kv-card">
                                <span className="kv-label">队列 await / 繁忙度</span>
                                <strong className="tabular">{(t.health.disk_await_ms ?? 0).toFixed(2)} ms · {(t.health.disk_util_pct ?? 0).toFixed(1)}%</strong>
                              </div>}
                            </>)}
                            {t.health.bench_at && <div className="health-kv-card">
                              <span className="kv-label">4KB 读 / 写 / fsync</span>
                              <strong className="tabular">{(t.health.disk_read_lat_ms ?? 0).toFixed(2)} / {(t.health.disk_write_lat_ms ?? 0).toFixed(2)} / {(t.health.disk_fsync_ms ?? 0).toFixed(2)} ms</strong>
                            </div>}
                          </div>
                        )}
                        {has('disk_io') && (history?.health?.length ?? 0) > 0 && (
                          <div className="health-table-wrap">
                            <table className="health-data-table">
                              <thead>
                                <tr>
                                  <th>时间</th>
                                  <th>读 / 写</th>
                                  <th>IOPS</th>
                                  {has('disk_latency') && <><th>await</th><th>繁忙度</th></>}
                                  <th>4KB 读 / 写 / fsync</th>
                                </tr>
                              </thead>
                              <tbody>
                                {[...(history?.health ?? [])]
                                  .slice(-10)
                                  .reverse()
                                  .map(row => (
                                    <tr key={row.ts}>
                                      <td>{new Date(row.ts * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })}</td>
                                      <td>{formatBytesRate(row.disk_read_bps_avg ?? 0)} / {formatBytesRate(row.disk_write_bps_avg ?? 0)}</td>
                                      <td>{(row.disk_read_iops_avg ?? 0).toFixed(0)} / {(row.disk_write_iops_avg ?? 0).toFixed(0)}</td>
                                      {has('disk_latency') && <><td>{(row.disk_await_ms_avg ?? 0).toFixed(2)} ms</td>
                                      <td>{(row.disk_util_pct_avg ?? 0).toFixed(1)}%</td></>}
                                      <td>{(row.disk_read_lat_ms_avg ?? 0).toFixed(2)} / {(row.disk_write_lat_ms_avg ?? 0).toFixed(2)} / {(row.disk_fsync_ms_avg ?? 0).toFixed(2)} ms</td>
                                    </tr>
                                  ))}
                              </tbody>
                            </table>
                          </div>
                        )}
                      </div>
                    )}
                  </div>
                )}
              </>
            </div>

            <div className="telemetry-scrubber-dock">
              <TimeWindowControl
                selection={timeSelection}
                onChange={onTimeSelectionChange}
                activeDays={history?.active_days}
                stepSec={effectiveCat === 'health' ? activeHealthStepSec : activeStepSec}
                showPeaks={effectiveCat === 'network'}
                isLive={isLiveTail}
                allowSeconds
                minMinute={1}
                title="采样窗口"
              />
            </div>
          </div>
        </section>

        <aside className="detail-sidebar" aria-label="实时状态与关联探测">
          <section className="sidebar-card">
            <div className="sidebar-card-head">
              <h2 className="sidebar-card-title">实时快照</h2>
              <span className="muted-note">点击切换左侧图表</span>
            </div>

            <div className="live-metric-list">
              {categories.map(cat => {
                const active = effectiveCat === cat.id
                return (
                  <button
                    key={cat.id}
                    type="button"
                    className={active ? 'live-metric-btn is-active' : 'live-metric-btn'}
                    onClick={() => onCategoryChange(cat.id)}
                  >
                    <div className="live-metric-head">
                      <span><DisplayIcon name={cat.icon} size={13} />{cat.label}</span>
                      <strong className="tabular">{cat.value}</strong>
                    </div>
                    {cat.percent !== undefined && (
                      <div className="meter-track">
                        <span
                          className="meter-fill"
                          data-tone={meterTone(cat.percent)}
                          style={{ width: `${Math.min(100, Math.max(0, cat.percent))}%` }}
                        />
                      </div>
                    )}
                    <span className="meter-sub tabular">{cat.sub}</span>
                  </button>
                )
              })}
            </div>
          </section>

          {(relatedTasks.length > 0 || relatedDiags.length > 0) && (
            <section className="sidebar-card">
              <div className="sidebar-card-head">
                <h2 className="sidebar-card-title icon-heading">
                  <DisplayIcon name="hub" size={14} />
                  <span>关联探测</span>
                </h2>
                <span className="muted-note">{relatedTasks.length + relatedDiags.length} 项</span>
              </div>

              <div className="related-list">
                {relatedTasks.map(task => (
                  <button key={`t-${task.id}`} type="button" className="related-item" onClick={() => onOpenTask(task.id)}>
                    <div>
                      <strong>{task.name}</strong>
                      <small>{task.source_name} {task.bidirectional ? '↔' : '→'} {task.target_name}</small>
                    </div>
                    <span className="badge" data-tone={task.status_tone}>{task.protocol_label}</span>
                  </button>
                ))}
                {relatedDiags.map(dt => (
                  <button key={`d-${dt.id}`} type="button" className="related-item" onClick={() => onOpenDiag(dt.id)}>
                    <div>
                      <strong>{dt.name}</strong>
                      <small>{dt.target_agent_name || dt.target} · {dt.kind_label}</small>
                    </div>
                    <span className="badge" data-tone={dt.latest_success === undefined ? 'neutral' : dt.latest_success ? 'success' : 'danger'}>
                      {dt.avg_latency_ms} ms
                    </span>
                  </button>
                ))}
              </div>
            </section>
          )}
        </aside>
      </div>
    </motion.div>
  )
}
