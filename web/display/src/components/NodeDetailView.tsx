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
  timeSelection: TimeSelection
  onTimeSelectionChange: (s: TimeSelection) => void
  resolvedRange: TimeRange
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
}

export function NodeDetailView({
  node,
  history,
  loading,
  timeSelection,
  onTimeSelectionChange,
  resolvedRange,
  category,
  onCategoryChange,
  relatedTasks,
  relatedDiags,
  onBack,
  onOpenTask,
  onOpenDiag,
}: Props) {
  const [liveSamples, setLiveSamples] = useState<LiveSample[]>([])
  const t = node.telemetry
  const [liveUptimeSec, setLiveUptimeSec] = useState<number | undefined>(t?.host_uptime_sec)
  const lastSyncRef = useRef<number>(0)

  const categories = useMemo<CategoryEntry[]>(() => {
    const f = history?.fields ?? { cpu: true, memory: true, disk: true, network: true, process: false }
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
    return out
  }, [history?.fields, t])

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

  const { activeRange, activeStepSec, series } = useMemo(() => {
    const backendPts = history?.points ?? []
    const backendStep = history?.step_sec ?? 60

    const cpu: SeriesPoint[] = []
    const mem: SeriesPoint[] = []
    const disk: SeriesPoint[] = []
    const net: NetRatePoint[] = []
    const proc: SeriesPoint[] = []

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
    let step = backendStep

    if (isLiveTail && timeSelection.mode === 'recent') {
      const latestLiveTS = liveSamples.length > 0 ? liveSamples[liveSamples.length - 1].ts : 0
      const nowSec = Math.max(latestLiveTS, lastTS, Math.floor(Date.now() / 1000))
      const fromTS = nowSec - timeSelection.windowSec
      range = { from: fromTS, to: nowSec }
      if (timeSelection.windowSec <= 90) step = 1
      else if (timeSelection.windowSec <= 300) step = 3

      // Append live SSE samples strictly newer than persisted backend points (or use them when backend is warming up).
      for (const s of liveSamples) {
        if (s.ts < fromTS || s.ts <= lastTS) continue
        if (s.cpu !== undefined) cpu.push({ ts: s.ts, avg: s.cpu })
        if (s.mem !== undefined) mem.push({ ts: s.ts, avg: s.mem })
        if (s.disk !== undefined) disk.push({ ts: s.ts, avg: s.disk })
        net.push({ ts: s.ts, rxBps: s.rxBps, txBps: s.txBps })
        if (s.proc !== undefined) proc.push({ ts: s.ts, avg: s.proc })
      }
    }

    return {
      activeRange: range,
      activeStepSec: step,
      series: {
        cpu: cpu.filter(p => p.ts >= range.from - step && p.ts <= range.to + 5),
        mem: mem.filter(p => p.ts >= range.from - step && p.ts <= range.to + 5),
        disk: disk.filter(p => p.ts >= range.from - step && p.ts <= range.to + 5),
        net: net.filter(p => p.ts >= range.from - step && p.ts <= range.to + 5),
        proc: proc.filter(p => p.ts >= range.from - step && p.ts <= range.to + 5),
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
                <span><DisplayIcon name="power" size={13} />开机 <strong className="mono">{formatBootTime(t.host_boot_time)}</strong></span>
              )}
              {liveUptimeSec !== undefined && (
                <span><DisplayIcon name="schedule" size={13} />运行 <strong className="mono">{formatUptimeFull(liveUptimeSec)}</strong></span>
              )}
              {(t.net_tx_total_bytes !== undefined || t.net_rx_total_bytes !== undefined) && (
                <span>
                  <DisplayIcon name="swap_vert" size={13} />流量{' '}
                  <strong className="mono">↑ {formatBytes(t.net_tx_total_bytes)} / ↓ {formatBytes(t.net_rx_total_bytes)}</strong>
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
                {isLiveTail ? (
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
              {loading && !history && !isLiveTail ? (
                <p className="muted-note">加载历史指标…</p>
              ) : (
                <>
                  {effectiveCat === 'cpu' && (
                    <TelemetryChart title="CPU 使用率" icon="cpu" unit="%" points={series.cpu} range={activeRange} stepSec={activeStepSec} color="#262626" fixedMax={100} />
                  )}
                  {effectiveCat === 'memory' && (
                    <TelemetryChart title="内存 (RAM) 占用" icon="memory" unit="%" points={series.mem} range={activeRange} stepSec={activeStepSec} color="#2d55a6" fixedMax={100} />
                  )}
                  {effectiveCat === 'disk' && (
                    <TelemetryChart title="存储 (磁盘) 占用" icon="storage" unit="%" points={series.disk} range={activeRange} stepSec={activeStepSec} color="#226344" fixedMax={100} />
                  )}
                  {effectiveCat === 'network' && (
                    <NetTrafficChart points={series.net} range={activeRange} stepSec={activeStepSec} showPeakBands={timeSelection.mode === 'history' || timeSelection.windowSec >= 21600} />
                  )}
                  {effectiveCat === 'process' && (
                    <TelemetryChart title="系统进程数" icon="layers" unit="" points={series.proc} range={activeRange} stepSec={activeStepSec} color="#7a5311" />
                  )}
                </>
              )}
            </div>

            <div className="telemetry-scrubber-dock">
              <TimeWindowControl
                selection={timeSelection}
                onChange={onTimeSelectionChange}
                activeDays={history?.active_days}
                stepSec={activeStepSec}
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
                      <strong className="mono">{cat.value}</strong>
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
                    <span className="meter-sub mono">{cat.sub}</span>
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
