import { useEffect, useRef, useState } from 'react'
import { formatBytesRate } from '../charts'
import { formatBootTime, formatBytes, formatOSLabel, formatUptimeFull, meterTone } from '../format'
import { DisplayIcon } from '../Icon'
import { OsIcon } from '../OsIcon'
import type { PublicNode } from '../types'
import { AnimatedNumber } from './AnimatedNumber'

function MeterRow({ label, percent, subline }: { label: string; percent: number; subline?: string }) {
  const clamped = Math.max(0, Math.min(100, percent))
  return (
    <div className="meter-row">
      <div className="meter-head">
        <span>{label}</span>
        <strong className="mono">
          <AnimatedNumber value={percent} format={n => `${n.toFixed(1)}%`} />
        </strong>
      </div>
      <div className="meter-track" aria-hidden="true">
        <span className="meter-fill" data-tone={meterTone(percent)} style={{ width: `${clamped}%` }} />
      </div>
      {subline && <span className="meter-sub mono">{subline}</span>}
    </div>
  )
}

export function NodeCard({ node, onSelect }: { node: PublicNode; onSelect: (name: string) => void }) {
  const t = node.telemetry
  const osLabel = formatOSLabel(node.os_name, node.os, node.arch)
  const hasNet = t && (t.net_tx_bytes_per_sec !== undefined || t.net_rx_bytes_per_sec !== undefined)
  const hasFoot = Boolean(hasNet || t?.host_uptime_sec !== undefined || t?.host_boot_time)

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
            {osLabel && <span className="node-card-os mono">{osLabel}</span>}
          </div>
        </div>
        <span className="badge" data-tone={node.state_tone}>{node.state_label}</span>
      </div>

      {t && (t.cpu_percent !== undefined || t.mem_percent !== undefined || t.disk_percent !== undefined) && (
        <div className="node-meters">
          {t.cpu_percent !== undefined && (
            <MeterRow label="CPU" percent={t.cpu_percent} subline={t.cpu_cores ? `${t.cpu_cores} 核心` : undefined} />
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

      {hasFoot && (
        <div className="node-card-meta">
          {hasNet && (t.net_tx_total_bytes !== undefined || t.net_rx_total_bytes !== undefined) && (
            <div className="stat-kv">
              <span className="kv-label"><DisplayIcon name="swap_vert" size={13} />总流量</span>
              <span className="net-pair mono">
                <span className="net-item"><DisplayIcon name="arrow_up" size={11} /><AnimatedNumber value={t.net_tx_total_bytes ?? 0} format={n => formatBytes(Math.max(0, Math.round(n)))} /></span>
                <span className="net-item"><DisplayIcon name="arrow_down" size={11} /><AnimatedNumber value={t.net_rx_total_bytes ?? 0} format={n => formatBytes(Math.max(0, Math.round(n)))} /></span>
              </span>
            </div>
          )}
          {hasNet && (
            <div className="stat-kv">
              <span className="kv-label"><DisplayIcon name="speed" size={13} />网络</span>
              <span className="net-pair mono">
                <span className="net-item"><DisplayIcon name="arrow_up" size={11} /><AnimatedNumber value={t.net_tx_bytes_per_sec ?? 0} format={n => formatBytesRate(Math.max(0, n))} /></span>
                <span className="net-item"><DisplayIcon name="arrow_down" size={11} /><AnimatedNumber value={t.net_rx_bytes_per_sec ?? 0} format={n => formatBytesRate(Math.max(0, n))} /></span>
              </span>
            </div>
          )}
          {liveUptimeSec !== undefined && (
            <div className="stat-kv">
              <span className="kv-label"><DisplayIcon name="schedule" size={13} />运行时间</span>
              <span className="mono">{formatUptimeFull(liveUptimeSec)}</span>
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
}
