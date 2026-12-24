import { useMemo, useState, type MouseEvent } from 'react'
import {
  HOUR_SEC,
  computePeakBands,
  formatHourStamp,
  protoSeriesMeta,
  type ChartMode,
  type ProbeMetricKind,
  type ProbeScatterPoint,
  type ProbeSeriesBucket,
  type TimeRange,
} from './helpers'

export function ProbeCompareChart({
  series,
  scatter,
  range,
  metric,
  mode,
}: {
  series: ProbeSeriesBucket[]
  scatter: ProbeScatterPoint[]
  range: TimeRange
  metric: ProbeMetricKind
  mode: ChartMode
}) {
  const [hoverTS, setHoverTS] = useState<number | null>(null)
  const W = 720
  const H = 225
  const padL = 48
  const padR = 16
  const padT = 16
  const padB = 28
  const innerW = W - padL - padR
  const innerH = H - padT - padB
  const span = Math.max(HOUR_SEC, range.to - range.from)
  const peakBands = useMemo(() => computePeakBands(range), [range])

  const hasMultipleFamilies = useMemo(() => {
    const fams = new Set(series.map(b => b.ip_family || 'ipv4'))
    return fams.size > 1
  }, [series])

  const byProto = useMemo(() => {
    const map = new Map<string, Map<number, { ts: number; sum: number; tailMax: number; n: number }>>()
    for (const b of series) {
      const fam = b.ip_family || 'ipv4'
      const skey = hasMultipleFamilies ? `${b.protocol}|${fam}` : b.protocol
      let pm = map.get(skey)
      if (!pm) {
        pm = new Map()
        map.set(skey, pm)
      }
      const cur = pm.get(b.ts) ?? { ts: b.ts, sum: 0, tailMax: 0, n: 0 }
      const val = metric === 'rtt' ? b.rtt_p50_ms : metric === 'throughput' ? b.throughput_mbps : b.success_rate
      cur.sum += val
      if (b.rtt_p99_ms > cur.tailMax) cur.tailMax = b.rtt_p99_ms
      cur.n += 1
      pm.set(b.ts, cur)
    }
    const out: Record<string, { ts: number; val: number; p99: number }[]> = {}
    for (const [proto, pm] of map.entries()) {
      out[proto] = [...pm.values()]
        .sort((a, b) => a.ts - b.ts)
        .map(x => ({ ts: x.ts, val: x.sum / x.n, p99: x.tailMax }))
    }
    return out
  }, [series, metric, hasMultipleFamilies])

  const seriesKeys = useMemo(() => {
    const keys = Object.keys(byProto)
    if (keys.length === 0) return ['h1', 'h2', 'h3']
    const order = ['h1', 'h2', 'h3', 'tcp', 'quic']
    return keys.sort((a, b) => {
      const [pa, fa = ''] = a.split('|')
      const [pb, fb = ''] = b.split('|')
      if (fa !== fb) return fa.localeCompare(fb)
      const ia = order.indexOf(pa)
      const ib = order.indexOf(pb)
      return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib)
    })
  }, [byProto])

  const allTimestamps = useMemo(() => {
    const s = new Set<number>()
    for (const list of Object.values(byProto)) {
      for (const pt of list) s.add(pt.ts)
    }
    return [...s].sort((a, b) => a - b)
  }, [byProto])

  const maxVal = useMemo(() => {
    if (metric === 'success') return 100
    let hi = 1
    for (const list of Object.values(byProto)) {
      for (const p of list) {
        if (p.val > hi) hi = p.val
        if (metric === 'rtt' && mode !== 'line' && p.p99 > hi) hi = p.p99
      }
    }
    if (mode !== 'line') {
      for (const sc of scatter) {
        const v = metric === 'rtt' ? sc.rtt_p99_ms : sc.throughput_mbps
        if (v > hi) hi = v
      }
    }
    return Math.max(1, hi * 1.12)
  }, [byProto, scatter, metric, mode])

  const unit = metric === 'rtt' ? 'ms' : metric === 'throughput' ? 'Mbps' : '%'
  const xOf = (ts: number) => padL + ((ts - range.from) / span) * innerW
  const yOf = (v: number) => padT + innerH - (Math.max(0, Math.min(maxVal, v)) / maxVal) * innerH

  const activeTS = hoverTS ?? (allTimestamps.length > 0 ? allTimestamps[allTimestamps.length - 1] : null)

  function handleMove(event: MouseEvent<SVGSVGElement>) {
    if (allTimestamps.length === 0) return
    const rect = event.currentTarget.getBoundingClientRect()
    const svgX = ((event.clientX - rect.left) / rect.width) * W
    const targetTS = range.from + ((svgX - padL) / innerW) * span
    let best = allTimestamps[0]
    let bestDist = Infinity
    for (const ts of allTimestamps) {
      const d = Math.abs(ts - targetTS)
      if (d < bestDist) {
        bestDist = d
        best = ts
      }
    }
    setHoverTS(best)
  }

  return (
    <div className="chart-card">
      <div className="chart-head">
        <div className="chart-legend">
          {seriesKeys.map(skey => {
            const meta = protoSeriesMeta(skey)
            const pts = byProto[skey] ?? []
            const activePt = activeTS !== null ? pts.find(p => p.ts === activeTS) : undefined
            return (
              <span key={skey} className="legend-item">
                <span className="legend-dot" style={{ backgroundColor: meta.color }} />
                <span>{meta.label}</span>
                {activePt && (
                  <strong className="mono">
                    {activePt.val.toFixed(metric === 'rtt' ? 2 : 1)} {unit}
                    {metric === 'rtt' && activePt.p99 > 0 ? ` (P99 ${activePt.p99.toFixed(1)})` : ''}
                  </strong>
                )}
              </span>
            )
          })}
        </div>
        {activeTS !== null && <span className="chart-readout mono">{formatHourStamp(activeTS)}</span>}
      </div>

      <svg
        className="chart-svg"
        viewBox={`0 0 ${W} ${H}`}
        role="img"
        aria-label="H1 H2 H3 趋势与长尾散点图"
        onMouseMove={handleMove}
        onMouseLeave={() => setHoverTS(null)}
      >
        {peakBands.map((b, i) => {
          const x1 = xOf(b.from)
          const x2 = xOf(b.to)
          return (
            <rect
              key={i}
              x={x1}
              y={padT}
              width={Math.max(1, x2 - x1)}
              height={innerH}
              className={b.kind === 'evening' ? 'peak-band is-evening' : 'peak-band is-morning'}
            />
          )
        })}

        {[0, 0.5, 1].map(ratio => {
          const y = padT + innerH * (1 - ratio)
          const raw = maxVal * ratio
          const label = raw >= 10 ? Math.round(raw) : Math.round(raw * 10) / 10
          return (
            <g key={ratio}>
              <line x1={padL} y1={y} x2={W - padR} y2={y} className="chart-grid" />
              <text x={padL - 8} y={y + 3.5} textAnchor="end" className="chart-axis-text">
                {label}{unit === '%' ? '%' : ''}
              </text>
            </g>
          )
        })}

        {mode !== 'line' && scatter.map((sc, i) => {
          if (sc.ts < range.from || sc.ts > range.to) return null
          const skey = hasMultipleFamilies ? `${sc.protocol}|${sc.ip_family || 'ipv4'}` : sc.protocol
          const color = sc.success ? protoSeriesMeta(skey).color : 'var(--md-sys-color-error)'
          const yVal = metric === 'rtt' ? (sc.rtt_p99_ms || sc.rtt_p50_ms) : metric === 'throughput' ? sc.throughput_mbps : (sc.success ? 100 : 0)
          return (
            <circle
              key={`${sc.ts}-${skey}-${i}`}
              cx={xOf(sc.ts)}
              cy={yOf(yVal)}
              r={sc.success ? 2.8 : 3.8}
              fill={sc.success ? 'none' : color}
              stroke={color}
              strokeWidth={sc.success ? 1.3 : 0}
              opacity={sc.success ? 0.55 : 0.9}
            />
          )
        })}

        {mode !== 'dots' && seriesKeys.map(skey => {
          const pts = byProto[skey]
          if (!pts || pts.length === 0) return null
          const color = protoSeriesMeta(skey).color
          const d = pts.map((p, i) => `${i === 0 ? 'M' : 'L'}${xOf(p.ts).toFixed(1)},${yOf(p.val).toFixed(1)}`).join(' ')
          return (
            <g key={skey}>
              {pts.length > 1 && (
                <path d={d} fill="none" stroke={color} strokeWidth={1.85} strokeLinejoin="round" strokeLinecap="round" />
              )}
              {pts.map(p => (
                <circle key={p.ts} cx={xOf(p.ts)} cy={yOf(p.val)} r={pts.length === 1 ? 4.2 : 2.6} fill={color} />
              ))}
            </g>
          )
        })}

        {activeTS !== null && (
          <line x1={xOf(activeTS)} y1={padT} x2={xOf(activeTS)} y2={padT + innerH} className="chart-guide" />
        )}

        <text x={padL} y={H - 6} className="chart-axis-text">{formatHourStamp(range.from)}</text>
        <text x={padL + innerW / 2} y={H - 6} textAnchor="middle" className="chart-axis-text">
          {formatHourStamp(Math.round((range.from + range.to) / 2))}
        </text>
        <text x={W - padR} y={H - 6} textAnchor="end" className="chart-axis-text">{formatHourStamp(range.to)}</text>
      </svg>

      <p className="chart-footnote">
        {metric === 'rtt' && mode !== 'line' && '实线为小时级 P50 延迟，空心点为 P99 长尾，红点为失败。'}
        {peakBands.length > 0 && (
          <>
            <span className="peak-swatch is-morning" /> 早高峰 08:00–12:00
            <span className="peak-swatch is-evening" /> 晚高峰 18:00–次日 02:00
          </>
        )}
      </p>
    </div>
  )
}
