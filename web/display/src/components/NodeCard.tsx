import { useEffect, useMemo, useRef, useState } from 'react'
import { formatBytesRate } from '../charts'
import { formatBootTime, formatBytes, formatOSLabel, formatUptimeFull, meterTone } from '../format'
import { DisplayIcon } from '../Icon'
import { OsIcon } from '../OsIcon'
import type { PublicNode } from '../types'
import { AnimatedNumber } from './AnimatedNumber'

function MiniSparkline({ values, tone = 'neutral' }: { values: number[]; tone?: string }) {
  const path = useMemo(() => {
    if (values.length < 2) return ''
    const w = 64
    const h = 16
    const max = Math.max(100, ...values)
    const min = 0
    const span = Math.max(1, max - min)
    return values
      .map((v, i) => {
        const x = (i / (values.length - 1)) * w
        const y = h - ((Math.max(min, Math.min(max, v)) - min) / span) * (h - 2) - 1
        return `${i === 0 ? 'M' : 'L'}${x.toFixed(1)},${y.toFixed(1)}`
      })
      .join(' ')
  }, [values])
  if (!path) return null
  return (
    <svg className="card-sparkline" data-tone={tone} viewBox="0 0 64 16" aria-hidden="true">
      <path d={path} fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  )
}

function MeterRow({
  label,
  percent,
  subline,
  sparkValues,
}: {
  label: string
  percent: number
  subline?: string
  sparkValues?: number[]
}) {
  const clamped = Math.max(0, Math.min(100, percent))
  const tone = meterTone(percent)
  return (
    <div className="meter-row">
      <div className="meter-head">
        <span>{label}</span>
        <span className="meter-head-right">
          {sparkValues && sparkValues.length >= 2 && <MiniSparkline values={sparkValues} tone={tone} />}
          <strong className="tabular">
            <AnimatedNumber value={percent} format={n => `${n.toFixed(1)}%`} />
          </strong>
        </span>
      </div>
      <div className="meter-track" aria-hidden="true">
        <span className="meter-fill" data-tone={tone} style={{ width: `${clamped}%` }} />
      </div>
      {subline && <span className="meter-sub tabular">{subline}</span>}
    </div>
  )
}

export function NodeCard({ node, onSelect }: { node: PublicNode; onSelect: (name: string) => void }) {
  const t = node.telemetry
  const h = t?.health
  const osLabel = formatOSLabel(node.os_name, node.os, node.arch)
  const hasNet = t && (t.net_tx_bytes_per_sec !== undefined || t.net_rx_bytes_per_sec !== undefined)
  const hasFoot = Boolean(hasNet || h || t?.host_uptime_sec !== undefined || t?.host_boot_time)

  const cpuSpark = useMemo(() => {
    const ticks = t?.recent_ticks
    if (!ticks || ticks.length < 2) return []
    return ticks
      .map(tk => tk.cpu)
      .filter((v): v is number => typeof v === 'number' && Number.isFinite(v))
      .slice(-20)
  }, [t?.recent_ticks])

  const [liveUptimeSec, setLiveUptimeSec] = useState<number | undefined>(t?.host_uptime_sec)
  const lastSyncRef = useRef(0)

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
    if (liveUptimeSec === undefined) return
    const timer = window.setInterval(() => {
      setLiveUptimeSec(prev => (prev === undefined ? undefined : prev + 1))
    }, 1000)
    return () => window.clearInterval(timer)
  }, [liveUptimeSec === undefined])

  return (
    <button type="button" className="node-card" onClick={() => onSelect(node.name)}>
      <div className="node-card-head">
        <div className="node-card-identity">
          <OsIcon osName={node.os_name} os={node.os} size={18} />
          <div className="node-card-titles">
            <span className="node-card-name">
              {node.name}
              {node.region && <small className="node-card-region">{node.region}</small>}
            </span>
            {osLabel && <span className="node-card-os">{osLabel}</span>}
          </div>
        </div>
        <span className="badge" data-tone={node.state_tone}>{node.state_label}</span>
      </div>

      {t && (t.cpu_percent !== undefined || t.mem_percent !== undefined || t.disk_percent !== undefined) && (
        <div className="node-meters">
          {t.cpu_percent !== undefined && (
            <MeterRow
              label="CPU"
              percent={t.cpu_percent}
              subline={t.cpu_cores ? `${t.cpu_cores} 核心` : undefined}
              sparkValues={cpuSpark}
            />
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

      {h && (
        <div className="node-quick-health">
          <div className="node-quick-head">
            <span className="kv-label"><DisplayIcon name="radar" size={13} />主机健康</span>
            {h.oversell_supported ? <span className="net-pair tabular">
              <span className="badge" data-tone={h.oversell_tone || 'neutral'}>{h.oversell_label || '—'}</span>
              <span className="quick-score">{h.oversell_score} 分</span>
            </span> : <span className="badge" data-tone="neutral">{h.virt_label}</span>}
          </div>
          <div className="node-quick-grid">
            {h.oversell_supported && (h.capabilities?.includes('steal') ?? node.os === 'linux') && <div className="node-quick-cell">
              <span>Steal</span>
              <strong className="tabular">{(h.cpu_steal_pct ?? 0).toFixed(1)}%</strong>
            </div>}
            <div className="node-quick-cell">
              <span>调度 P99</span>
              <strong className="tabular">{h.cpu_sched_p99_us ? `${(h.cpu_sched_p99_us / 1000).toFixed(2)}ms` : '—'}</strong>
            </div>
            <div className="node-quick-cell">
              <span>内存延迟</span>
              <strong className="tabular">{h.mem_lat_ns && h.mem_lat_ns > 0 ? `${Math.round(h.mem_lat_ns)}ns` : '—'}</strong>
            </div>
            <div className="node-quick-cell">
              <span>fsync</span>
              <strong className="tabular">{h.disk_fsync_ms && h.disk_fsync_ms > 0 ? `${h.disk_fsync_ms.toFixed(1)}ms` : '—'}</strong>
            </div>
          </div>
        </div>
      )}

      {hasFoot && (
        <div className="node-card-meta">
          {hasNet && (t.net_tx_total_bytes !== undefined || t.net_rx_total_bytes !== undefined) && (
            <div className="stat-kv">
              <span className="kv-label"><DisplayIcon name="swap_vert" size={13} />总流量</span>
              <span className="net-pair tabular">
                <span className="net-item"><DisplayIcon name="arrow_up" size={11} /><AnimatedNumber value={t.net_tx_total_bytes ?? 0} format={n => formatBytes(Math.max(0, Math.round(n)))} /></span>
                <span className="net-item"><DisplayIcon name="arrow_down" size={11} /><AnimatedNumber value={t.net_rx_total_bytes ?? 0} format={n => formatBytes(Math.max(0, Math.round(n)))} /></span>
              </span>
            </div>
          )}
          {hasNet && (
            <div className="stat-kv">
              <span className="kv-label"><DisplayIcon name="speed" size={13} />网络</span>
              <span className="net-pair tabular">
                <span className="net-item"><DisplayIcon name="arrow_up" size={11} /><AnimatedNumber value={t.net_tx_bytes_per_sec ?? 0} format={n => formatBytesRate(Math.max(0, n))} /></span>
                <span className="net-item"><DisplayIcon name="arrow_down" size={11} /><AnimatedNumber value={t.net_rx_bytes_per_sec ?? 0} format={n => formatBytesRate(Math.max(0, n))} /></span>
              </span>
            </div>
          )}
          {liveUptimeSec !== undefined && (
            <div className="stat-kv">
              <span className="kv-label"><DisplayIcon name="schedule" size={13} />运行时间</span>
              <span className="tabular">{formatUptimeFull(liveUptimeSec)}</span>
            </div>
          )}
          {t?.host_boot_time && (
            <div className="stat-kv">
              <span className="kv-label"><DisplayIcon name="power" size={13} />开机时间</span>
              <span className="tabular">{formatBootTime(t.host_boot_time, true)}</span>
            </div>
          )}
        </div>
      )}
    </button>
  )
}
