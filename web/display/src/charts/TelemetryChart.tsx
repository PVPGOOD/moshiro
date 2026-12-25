import { useMemo, useState, type MouseEvent } from 'react'
import { DisplayIcon, type DisplayIconName } from '../Icon'
import {
  HOUR_SEC,
  computePeakBands,
  formatAxisStamp,
  formatHourStamp,
  type ChartMode,
  type SeriesPoint,
  type TimeRange,
} from './helpers'

export function TelemetryChart({
  title,
  icon,
  unit,
  color,
  points,
  range,
  mode,
  fixedMax,
}: {
  title: string
  icon?: DisplayIconName
  unit: string
  color: string
  points: SeriesPoint[]
  range: TimeRange
  mode: ChartMode
  fixedMax?: number
}) {
  const [hoverIdx, setHoverIdx] = useState<number | null>(null)
  const W = 720
  const H = 220
  const padL = 44
  const padR = 16
  const padT = 16
  const padB = 28
  const innerW = W - padL - padR
  const innerH = H - padT - padB

  const span = Math.max(HOUR_SEC, range.to - range.from)
  const peakBands = useMemo(() => computePeakBands(range), [range])
  const maxVal = useMemo(() => {
    if (fixedMax !== undefined) return fixedMax
    let hi = 1
    for (const p of points) {
      const v = p.max ?? p.avg
      if (v > hi) hi = v
    }
    return Math.ceil(hi * 1.15)
  }, [points, fixedMax])

  const xOf = (ts: number) => padL + ((ts - range.from) / span) * innerW
  const yOf = (v: number) => padT + innerH - (Math.max(0, Math.min(maxVal, v)) / maxVal) * innerH

  const linePath = useMemo(() => {
    if (points.length === 0) return ''
    return points.map((p, i) => `${i === 0 ? 'M' : 'L'}${xOf(p.ts).toFixed(1)},${yOf(p.avg).toFixed(1)}`).join(' ')
  }, [points, range.from, span, maxVal])

  const bandPath = useMemo(() => {
    if (points.length < 2) return ''
    const upper = points.map((p, i) => `${i === 0 ? 'M' : 'L'}${xOf(p.ts).toFixed(1)},${yOf(p.max ?? p.avg).toFixed(1)}`).join(' ')
    const lower = [...points].reverse().map(p => `L${xOf(p.ts).toFixed(1)},${yOf(p.min ?? p.avg).toFixed(1)}`).join(' ')
    return `${upper} ${lower} Z`
  }, [points, range.from, span, maxVal])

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
          {icon && <DisplayIcon name={icon} size={15} className="chart-title-icon" />}
          <span>{title}</span>
        </strong>
        {hovered ? (
          <span className="chart-readout mono">
            {formatHourStamp(hovered.ts)} · 均值 {hovered.avg.toFixed(1)}{unit}
            {hovered.min !== undefined && hovered.max !== undefined && hovered.max !== hovered.min
              ? `（范围 ${hovered.min.toFixed(1)}–${hovered.max.toFixed(1)}${unit}）`
              : ''}
          </span>
        ) : (
          <span className="muted-note">所选窗口内暂无小时采样</span>
        )}
      </div>
      <svg
        className="chart-svg"
        viewBox={`0 0 ${W} ${H}`}
        role="img"
        aria-label={`${title} 趋势图`}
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
          const label = Math.round(maxVal * ratio)
          return (
            <g key={ratio}>
              <line x1={padL} y1={y} x2={W - padR} y2={y} className="chart-grid" />
              <text x={padL - 8} y={y + 3.5} textAnchor="end" className="chart-axis-text">
                {label}{unit}
              </text>
            </g>
          )
        })}

        {points.length === 1 && mode !== 'dots' && (() => {
          const p = points[0]
          const yAvg = yOf(p.avg)
          const hasSpread = p.min !== undefined && p.max !== undefined && p.max > p.min
          const yMin = hasSpread ? yOf(p.min!) : yAvg
          const yMax = hasSpread ? yOf(p.max!) : yAvg
          return (
            <g>
              {hasSpread && (
                <rect x={padL} y={yMax} width={innerW} height={Math.max(2, yMin - yMax)} fill={color} fillOpacity={0.08} />
              )}
              <line x1={padL} y1={yAvg} x2={W - padR} y2={yAvg} stroke={color} strokeWidth={1.5} strokeDasharray="4 4" strokeOpacity={0.55} />
              {hasSpread && (
                <line x1={xOf(p.ts)} y1={yMax} x2={xOf(p.ts)} y2={yMin} stroke={color} strokeWidth={2.2} strokeLinecap="round" strokeOpacity={0.7} />
              )}
            </g>
          )
        })()}
        {bandPath && mode !== 'dots' && <path d={bandPath} fill={color} fillOpacity={0.1} />}
        {linePath && mode !== 'dots' && (
          <path d={linePath} fill="none" stroke={color} strokeWidth={1.85} strokeLinejoin="round" strokeLinecap="round" />
        )}
        {mode !== 'line' && points.map((p, i) => (
          <circle
            key={p.ts}
            cx={xOf(p.ts)}
            cy={yOf(p.avg)}
            r={hoverIdx === i ? 4.4 : points.length > 90 ? 2.2 : 3.2}
            fill={color}
            fillOpacity={hoverIdx === i ? 1 : 0.8}
          />
        ))}
        {hovered && (
          <g>
            <line x1={xOf(hovered.ts)} y1={padT} x2={xOf(hovered.ts)} y2={padT + innerH} className="chart-guide" />
            <circle cx={xOf(hovered.ts)} cy={yOf(hovered.avg)} r={4.6} fill="var(--md-sys-color-surface)" stroke={color} strokeWidth={2} />
          </g>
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
