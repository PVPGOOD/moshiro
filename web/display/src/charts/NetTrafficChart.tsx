import { useMemo, useState, type MouseEvent } from 'react'
import { DisplayIcon } from '../Icon'
import {
  HOUR_SEC,
  computePeakBands,
  formatAxisStamp,
  formatBytesRate,
  formatHourStamp,
  type ChartMode,
  type NetRatePoint,
  type TimeRange,
} from './helpers'

export function NetTrafficChart({
  points,
  range,
  mode,
}: {
  points: NetRatePoint[]
  range: TimeRange
  mode: ChartMode
}) {
  const [hoverIdx, setHoverIdx] = useState<number | null>(null)
  const W = 720
  const H = 220
  const padL = 54
  const padR = 16
  const padT = 16
  const padB = 28
  const innerW = W - padL - padR
  const innerH = H - padT - padB
  const span = Math.max(HOUR_SEC, range.to - range.from)
  const peakBands = useMemo(() => computePeakBands(range), [range])

  const maxVal = useMemo(() => {
    let hi = 1024
    for (const p of points) {
      if (p.rxBps > hi) hi = p.rxBps
      if (p.txBps > hi) hi = p.txBps
    }
    return hi * 1.15
  }, [points])

  const xOf = (ts: number) => padL + ((ts - range.from) / span) * innerW
  const yOf = (v: number) => padT + innerH - (Math.max(0, Math.min(maxVal, v)) / maxVal) * innerH

  const txPath = useMemo(() => (
    points.map((p, i) => `${i === 0 ? 'M' : 'L'}${xOf(p.ts).toFixed(1)},${yOf(p.txBps).toFixed(1)}`).join(' ')
  ), [points, range.from, span, maxVal])

  const rxPath = useMemo(() => (
    points.map((p, i) => `${i === 0 ? 'M' : 'L'}${xOf(p.ts).toFixed(1)},${yOf(p.rxBps).toFixed(1)}`).join(' ')
  ), [points, range.from, span, maxVal])

  const hovered = hoverIdx !== null && hoverIdx < points.length ? points[hoverIdx] : points[points.length - 1] ?? null

  function handleMove(event: MouseEvent<SVGSVGElement>) {
    if (points.length === 0) return
    const rect = event.currentTarget.getBoundingClientRect()
    const svgX = ((event.clientX - rect.left) / rect.width) * W
    const targetTS = range.from + ((svgX - padL) / innerW) * span
    let best = 0
    let bestDist = Infinity
    for (let i = 0; i < points.length; i++) {
      const d = Math.abs(points[i].ts - targetTS)
      if (d < bestDist) {
        bestDist = d
        best = i
      }
    }
    setHoverIdx(best)
  }

  return (
    <div className="chart-card">
      <div className="chart-head">
        <strong className="chart-title">
          <DisplayIcon name="speed" size={15} className="chart-title-icon" />
          <span>主机网络速率</span>
        </strong>
        {hovered ? (
          <span className="chart-readout mono">{formatHourStamp(hovered.ts)}</span>
        ) : (
          <span className="muted-note">所选窗口内暂无小时采样</span>
        )}
      </div>
      <div className="chart-sublegend">
        <span className="legend-item">
          <span className="legend-dot" style={{ backgroundColor: '#2d55a6' }} />
          <span>↑ 出站</span>
          {hovered && <strong className="mono">{formatBytesRate(hovered.txBps)}</strong>}
        </span>
        <span className="legend-item">
          <span className="legend-dot" style={{ backgroundColor: '#226344' }} />
          <span>↓ 入站</span>
          {hovered && <strong className="mono">{formatBytesRate(hovered.rxBps)}</strong>}
        </span>
      </div>

      <svg
        className="chart-svg"
        viewBox={`0 0 ${W} ${H}`}
        role="img"
        aria-label="主机网络上下行速率趋势图"
        onMouseMove={handleMove}
        onMouseLeave={() => setHoverIdx(null)}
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
          return (
            <g key={ratio}>
              <line x1={padL} y1={y} x2={W - padR} y2={y} className="chart-grid" />
              <text x={padL - 8} y={y + 3.5} textAnchor="end" className="chart-axis-text">
                {formatBytesRate(maxVal * ratio).replace('/s', '')}
              </text>
            </g>
          )
        })}

        {points.length === 1 && mode !== 'dots' && (
          <g>
            <line x1={padL} y1={yOf(points[0].txBps)} x2={W - padR} y2={yOf(points[0].txBps)} stroke="#2d55a6" strokeWidth={1.5} strokeDasharray="4 4" strokeOpacity={0.55} />
            <line x1={padL} y1={yOf(points[0].rxBps)} x2={W - padR} y2={yOf(points[0].rxBps)} stroke="#226344" strokeWidth={1.5} strokeDasharray="4 4" strokeOpacity={0.55} />
          </g>
        )}
        {mode !== 'dots' && txPath && (
          <path d={txPath} fill="none" stroke="#2d55a6" strokeWidth={1.8} strokeLinejoin="round" strokeLinecap="round" />
        )}
        {mode !== 'dots' && rxPath && (
          <path d={rxPath} fill="none" stroke="#226344" strokeWidth={1.8} strokeLinejoin="round" strokeLinecap="round" />
        )}
        {mode !== 'line' && points.map((p, i) => (
          <g key={p.ts}>
            <circle cx={xOf(p.ts)} cy={yOf(p.txBps)} r={hoverIdx === i ? 4.2 : 2.8} fill="#2d55a6" fillOpacity={0.85} />
            <circle cx={xOf(p.ts)} cy={yOf(p.rxBps)} r={hoverIdx === i ? 4.2 : 2.8} fill="#226344" fillOpacity={0.85} />
          </g>
        ))}

        {hovered && (
          <line x1={xOf(hovered.ts)} y1={padT} x2={xOf(hovered.ts)} y2={padT + innerH} className="chart-guide" />
        )}

        <text x={padL} y={H - 6} className="chart-axis-text">{formatAxisStamp(range.from)}</text>
        <text x={padL + innerW / 2} y={H - 6} textAnchor="middle" className="chart-axis-text">
          {formatAxisStamp(Math.round((range.from + range.to) / 2))}
        </text>
        <text x={W - padR} y={H - 6} textAnchor="end" className="chart-axis-text">{formatAxisStamp(range.to)}</text>
      </svg>
      {peakBands.length > 0 && (
        <p className="chart-footnote">
          <span className="peak-swatch is-morning" /> 早高峰 08:00–12:00
          <span className="peak-swatch is-evening" /> 晚高峰 18:00–次日 02:00
        </p>
      )}
    </div>
  )
}
