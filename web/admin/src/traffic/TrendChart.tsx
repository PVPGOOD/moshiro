import { type TrafficTrendPoint } from '../api'

function formatTick(ts: number, range: string) {
  const d = new Date(ts * 1000)
  if (range === '1h' || range === '24h') {
    return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
  }
  return `${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

export function TrendChart({ points, range }: { points: TrafficTrendPoint[]; range: string }) {
  if (!points.length) {
    return <p className="traffic-empty">当前时间窗口暂无请求趋势数据。</p>
  }
  const w = 680
  const h = 190
  const padL = 36
  const padR = 12
  const padT = 12
  const padB = 26
  const plotW = w - padL - padR
  const plotH = h - padT - padB
  const maxVal = Math.max(1, ...points.map(p => p.count))
  const stepX = points.length > 1 ? plotW / (points.length - 1) : plotW / 2

  const lineCoords = points.map((p, i) => {
    const x = padL + (points.length > 1 ? i * stepX : plotW / 2)
    const y = padT + plotH - (p.count / maxVal) * plotH
    return `${x.toFixed(1)},${y.toFixed(1)}`
  })
  const areaCoords = [
    `${(padL + (points.length > 1 ? 0 : plotW / 2)).toFixed(1)},${(padT + plotH).toFixed(1)}`,
    ...lineCoords,
    `${(padL + (points.length > 1 ? (points.length - 1) * stepX : plotW / 2)).toFixed(1)},${(padT + plotH).toFixed(1)}`,
  ].join(' ')

  const tickIndexes = points.length <= 5
    ? points.map((_, i) => i)
    : [0, Math.floor((points.length - 1) / 3), Math.floor(((points.length - 1) * 2) / 3), points.length - 1]

  return (
    <svg className="traffic-chart" viewBox={`0 0 ${w} ${h}`} role="img" aria-label="请求趋势图">
      {[0, 0.5, 1].map(ratio => {
        const y = padT + plotH - ratio * plotH
        const val = Math.round(maxVal * ratio)
        return (
          <g key={ratio}>
            <line x1={padL} y1={y} x2={w - padR} y2={y} className="chart-grid" />
            <text x={padL - 8} y={y + 4} textAnchor="end" className="chart-label">{val}</text>
          </g>
        )
      })}
      <polygon points={areaCoords} className="chart-area" />
      <polyline points={lineCoords.join(' ')} className="chart-line" />
      {points.map((p, i) => {
        if (p.errors <= 0) return null
        const x = padL + (points.length > 1 ? i * stepX : plotW / 2)
        const bh = Math.max(2, (p.errors / maxVal) * plotH)
        return (
          <rect
            key={p.ts}
            x={x - 3}
            y={padT + plotH - bh}
            width={6}
            height={bh}
            rx={2}
            className="chart-error-bar"
          />
        )
      })}
      {tickIndexes.map(idx => {
        const pt = points[idx]
        const x = padL + (points.length > 1 ? idx * stepX : plotW / 2)
        return (
          <text key={`${pt.ts}-${idx}`} x={x} y={h - 6} textAnchor="middle" className="chart-label">
            {formatTick(pt.ts, range)}
          </text>
        )
      })}
    </svg>
  )
}
