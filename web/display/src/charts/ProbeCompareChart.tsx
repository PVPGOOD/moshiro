import { useId, useMemo, useState, type MouseEvent } from 'react'
import { motion } from 'motion/react'
import {
  HOUR_SEC,
  computePeakBands,
  formatHourStamp,
  formatMinuteStamp,
  protoSeriesMeta,
  type ChartMode,
  type ProbeMetricKind,
  type ProbeScatterPoint,
  type ProbeSeriesBucket,
  type TimeRange,
} from './helpers'

function smoothLinePath(coords: Array<{ x: number; y: number }>, minY: number, maxY: number): string {
  if (coords.length === 0) return ''
  if (coords.length === 1) return `M${coords[0].x.toFixed(1)},${coords[0].y.toFixed(1)}`
  if (coords.length === 2) {
    return `M${coords[0].x.toFixed(1)},${coords[0].y.toFixed(1)} L${coords[1].x.toFixed(1)},${coords[1].y.toFixed(1)}`
  }
  const clampY = (y: number) => Math.max(minY, Math.min(maxY, y))
  let d = `M${coords[0].x.toFixed(1)},${coords[0].y.toFixed(1)}`
  for (let i = 0; i < coords.length - 1; i++) {
    const p0 = coords[i === 0 ? i : i - 1]
    const p1 = coords[i]
    const p2 = coords[i + 1]
    const p3 = coords[i + 2 < coords.length ? i + 2 : i + 1]
    const cp1x = p1.x + (p2.x - p0.x) / 6
    const cp1y = clampY(p1.y + (p2.y - p0.y) / 6)
    const cp2x = p2.x - (p3.x - p1.x) / 6
    const cp2y = clampY(p2.y - (p3.y - p1.y) / 6)
    d += ` C${cp1x.toFixed(1)},${cp1y.toFixed(1)} ${cp2x.toFixed(1)},${cp2y.toFixed(1)} ${p2.x.toFixed(1)},${p2.y.toFixed(1)}`
  }
  return d
}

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
  const gradPrefix = useId().replace(/:/g, '')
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
  const isShortWindow = span <= 6 * HOUR_SEC
  const peakBands = useMemo(() => computePeakBands(range), [range])

  const safeSeries = series ?? []
  const safeScatter = scatter ?? []

  const hasMultipleFamilies = useMemo(() => {
    const fams = new Set([
      ...safeSeries.map(b => b.ip_family || 'ipv4'),
      ...safeScatter.map(p => p.ip_family || 'ipv4'),
    ])
    return fams.size > 1
  }, [safeSeries, safeScatter])

  const byProto = useMemo(() => {
    const map = new Map<string, Map<number, { ts: number; sum: number; tailMax: number; n: number }>>()
    // When zoomed into a short window (<= 6h, e.g. default 1h), use per-sample scatter timestamps
    // so points spread smoothly across the timeline instead of collapsing onto a single hour tick.
    const inRangeScatter = isShortWindow
      ? safeScatter.filter(sc => sc.ts >= range.from && sc.ts <= range.to)
      : []

    if (inRangeScatter.length > 0) {
      for (const sc of inRangeScatter) {
        const fam = sc.ip_family || 'ipv4'
        const skey = hasMultipleFamilies ? `${sc.protocol}|${fam}` : sc.protocol
        let pm = map.get(skey)
        if (!pm) {
          pm = new Map()
          map.set(skey, pm)
        }
        const cur = pm.get(sc.ts) ?? { ts: sc.ts, sum: 0, tailMax: 0, n: 0 }
        const val =
          metric === 'rtt'
            ? sc.rtt_p50_ms
            : metric === 'throughput'
              ? sc.throughput_mbps
              : (sc.success ? 100 : 0)
        cur.sum += val
        if (sc.rtt_p99_ms > cur.tailMax) cur.tailMax = sc.rtt_p99_ms
        cur.n += 1
        pm.set(sc.ts, cur)
      }
    } else {
      for (const b of safeSeries) {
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
    }

    const out: Record<string, { ts: number; val: number; p99: number }[]> = {}
    for (const [proto, pm] of map.entries()) {
      out[proto] = [...pm.values()]
        .sort((a, b) => a.ts - b.ts)
        .map(x => ({ ts: x.ts, val: x.sum / x.n, p99: x.tailMax }))
    }
    return out
  }, [safeSeries, safeScatter, range.from, range.to, isShortWindow, metric, hasMultipleFamilies])

  const seriesKeys = useMemo(() => {
    const keys = Object.keys(byProto)
    if (keys.length === 0) return []
    const order = ['tcp', 'quic', 'h1', 'h2', 'h3']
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

  // In short windows with multiple samples, fit the X-axis to the actual data span so the curve
  // fills the canvas cleanly instead of bunching into one side.
  const [xMin, xMax] = useMemo(() => {
    if (isShortWindow && allTimestamps.length >= 2) {
      const first = allTimestamps[0]
      const last = allTimestamps[allTimestamps.length - 1]
      const pad = Math.max(30, Math.round((last - first) * 0.04))
      return [first - pad, last + pad]
    }
    return [range.from, range.to]
  }, [isShortWindow, allTimestamps, range.from, range.to])

  const xSpan = Math.max(60, xMax - xMin)

  const summaryStats = useMemo(() => {
    let min = Infinity
    let max = -Infinity
    let sum = 0
    let count = 0
    for (const list of Object.values(byProto)) {
      for (const p of list) {
        if (p.val < min) min = p.val
        if (p.val > max) max = p.val
        sum += p.val
        count += 1
      }
    }
    if (count === 0) return null
    return { min, max, avg: sum / count }
  }, [byProto])

  const maxVal = useMemo(() => {
    if (metric === 'success') return 100
    let hi = 0.5
    for (const list of Object.values(byProto)) {
      for (const p of list) {
        if (p.val > hi) hi = p.val
        if (metric === 'rtt' && mode === 'both' && p.p99 > hi) hi = p.p99
      }
    }
    if (mode !== 'line') {
      for (const sc of safeScatter) {
        if (sc.ts < range.from || sc.ts > range.to) continue
        const v = metric === 'rtt' ? sc.rtt_p99_ms : sc.throughput_mbps
        if (v > hi) hi = v
      }
    }
    return Math.max(0.5, hi * 1.2)
  }, [byProto, safeScatter, range.from, range.to, metric, mode])

  const unit = metric === 'rtt' ? 'ms' : metric === 'throughput' ? 'Mbps' : '%'
  const xOf = (ts: number) => padL + ((ts - xMin) / xSpan) * innerW
  const yOf = (v: number) => padT + innerH - (Math.max(0, Math.min(maxVal, v)) / maxVal) * innerH
  const formatTick = isShortWindow ? formatMinuteStamp : formatHourStamp

  const activeTS = hoverTS ?? (allTimestamps.length > 0 ? allTimestamps[allTimestamps.length - 1] : null)
  const animKey = `${metric}-${range.from}-${range.to}-${mode}-${seriesKeys.join(',')}`

  function handleMove(event: MouseEvent<SVGSVGElement>) {
    if (allTimestamps.length === 0) return
    const rect = event.currentTarget.getBoundingClientRect()
    const svgX = ((event.clientX - rect.left) / rect.width) * W
    const targetTS = xMin + ((svgX - padL) / innerW) * xSpan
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
        {activeTS !== null && <span className="chart-readout mono">{formatTick(activeTS)}</span>}
      </div>

      <svg
        className="chart-svg"
        viewBox={`0 0 ${W} ${H}`}
        role="img"
        aria-label="协议趋势与长尾散点图"
        onMouseMove={handleMove}
        onMouseLeave={() => setHoverTS(null)}
      >
        <defs>
          {seriesKeys.map(skey => {
            const color = protoSeriesMeta(skey).color
            const id = `${gradPrefix}-${skey.replace(/[^a-zA-Z0-9_-]/g, '_')}`
            return (
              <linearGradient key={id} id={id} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stopColor={color} stopOpacity="0.16" />
                <stop offset="100%" stopColor={color} stopOpacity="0.01" />
              </linearGradient>
            )
          })}
        </defs>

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

        {mode !== 'line' && safeScatter.map((sc, i) => {
          if (sc.ts < range.from || sc.ts > range.to) return null
          const skey = hasMultipleFamilies ? `${sc.protocol}|${sc.ip_family || 'ipv4'}` : sc.protocol
          const color = sc.success ? protoSeriesMeta(skey).color : 'var(--md-sys-color-error)'
          const yVal = metric === 'rtt' ? (sc.rtt_p99_ms || sc.rtt_p50_ms) : metric === 'throughput' ? sc.throughput_mbps : (sc.success ? 100 : 0)
          return (
            <circle
              key={`${sc.ts}-${skey}-${i}`}
              cx={xOf(sc.ts)}
              cy={yOf(yVal)}
              r={sc.success ? 2.6 : 3.8}
              fill={sc.success ? 'none' : color}
              stroke={color}
              strokeWidth={sc.success ? 1.25 : 0}
              opacity={sc.success ? 0.5 : 0.9}
            />
          )
        })}

        {mode !== 'dots' && seriesKeys.map(skey => {
          const pts = byProto[skey]
          if (!pts || pts.length === 0) return null
          const color = protoSeriesMeta(skey).color
          const gradId = `${gradPrefix}-${skey.replace(/[^a-zA-Z0-9_-]/g, '_')}`
          const coords = pts.map(p => ({ x: xOf(p.ts), y: yOf(p.val) }))
          const lineD = smoothLinePath(coords, padT, padT + innerH)
          const areaD =
            coords.length > 1
              ? `${lineD} L${coords[coords.length - 1].x.toFixed(1)},${(padT + innerH).toFixed(1)} L${coords[0].x.toFixed(1)},${(padT + innerH).toFixed(1)} Z`
              : ''
          const activePt = activeTS !== null ? pts.find(p => p.ts === activeTS) : undefined
          return (
            <g key={`${animKey}-${skey}`}>
              {areaD && seriesKeys.length === 1 && (
                <motion.path
                  d={areaD}
                  fill={`url(#${gradId})`}
                  initial={{ opacity: 0 }}
                  animate={{ opacity: 1 }}
                  transition={{ duration: 0.4, ease: 'easeOut' }}
                />
              )}
              {pts.length > 1 && (
                <motion.path
                  d={lineD}
                  fill="none"
                  stroke={color}
                  strokeWidth={2.2}
                  strokeLinejoin="round"
                  strokeLinecap="round"
                  initial={{ pathLength: 0, opacity: 0 }}
                  animate={{ pathLength: 1, opacity: 1 }}
                  transition={{ duration: 0.45, ease: [0.22, 1, 0.36, 1] }}
                />
              )}
              {(activePt || pts.length === 1) && (() => {
                const pt = activePt ?? pts[0]
                return (
                  <circle
                    cx={xOf(pt.ts)}
                    cy={yOf(pt.val)}
                    r={4.2}
                    fill={color}
                    stroke="#ffffff"
                    strokeWidth={1.8}
                  />
                )
              })()}
            </g>
          )
        })}

        {activeTS !== null && (
          <line x1={xOf(activeTS)} y1={padT} x2={xOf(activeTS)} y2={padT + innerH} className="chart-guide" />
        )}

        <text x={padL} y={H - 6} className="chart-axis-text">{formatTick(xMin)}</text>
        <text x={padL + innerW / 2} y={H - 6} textAnchor="middle" className="chart-axis-text">
          {formatTick(Math.round((xMin + xMax) / 2))}
        </text>
        <text x={W - padR} y={H - 6} textAnchor="end" className="chart-axis-text">{formatTick(xMax)}</text>
      </svg>

      <div className="chart-foot-row">
        <p className="chart-footnote">
          {summaryStats && (
            <>
              <span className="mono">范围 {summaryStats.min.toFixed(metric === 'rtt' ? 2 : 1)}–{summaryStats.max.toFixed(metric === 'rtt' ? 2 : 1)} {unit}</span>
              <span className="chart-sep">·</span>
              <span className="mono">平均 {summaryStats.avg.toFixed(metric === 'rtt' ? 2 : 1)} {unit}</span>
            </>
          )}
          {metric === 'rtt' && mode !== 'line' && (
            <>
              <span className="chart-sep">·</span>
              <span>实线为 P50，空心点为 P99 长尾，红点为失败</span>
            </>
          )}
        </p>
        {peakBands.length > 0 && (
          <p className="chart-footnote">
            <span className="peak-swatch is-morning" /> 早高峰 08–12
            <span className="peak-swatch is-evening" /> 晚高峰 18–02
          </p>
        )}
      </div>
    </div>
  )
}
