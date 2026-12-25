import { useId, useMemo, useState, type MouseEvent, type ReactNode } from 'react'
import { mean } from 'd3-array'
import { DisplayIcon, type DisplayIconName } from '../Icon'
import { computePeakBands, formatHoverStamp, type TimeRange } from './helpers'
import {
  bisectNearestIndex,
  bisectNearestTS,
  buildLinearAreaPath,
  buildLinearLinePath,
  computeNoDataGaps,
  computeTimeTicks,
  createLinearScale,
  createTimeScale,
  decimateForDisplay,
} from './math'

export type ChartSeriesPoint = {
  ts: number
  value: number
  min?: number
  max?: number
  overlay?: number
  extra?: string
}

export type ChartSeries = {
  id: string
  label: string
  color: string
  points: ChartSeriesPoint[]
}

function findNearestInSeries(pts: ChartSeriesPoint[], targetTS: number, toleranceSec: number): ChartSeriesPoint | undefined {
  if (pts.length === 0) return undefined
  const idx = bisectNearestIndex(pts, targetTS)
  if (idx < 0) return undefined
  const pt = pts[idx]
  return Math.abs(pt.ts - targetTS) <= toleranceSec ? pt : undefined
}

export function TimeSeriesChart({
  title,
  icon,
  ariaLabel,
  series,
  range,
  stepSec = 60,
  gapSec,
  fixedMax,
  minCeiling = 0.2,
  padLeft = 56,
  height = 232,
  showPeakBands = false,
  showLegend = false,
  allowFocus = false,
  showOverlay = false,
  failureTimestamps = [],
  headerAction,
  footnoteHint,
  emptyLabel = '所选窗口内暂无采样数据',
  formatValue,
  formatAxisValue,
}: {
  title?: string
  icon?: DisplayIconName
  ariaLabel: string
  series: ChartSeries[]
  range: TimeRange
  stepSec?: number
  gapSec: number
  fixedMax?: number
  minCeiling?: number
  padLeft?: number
  height?: number
  showPeakBands?: boolean
  showLegend?: boolean
  allowFocus?: boolean
  showOverlay?: boolean
  failureTimestamps?: number[]
  headerAction?: ReactNode
  footnoteHint?: string
  emptyLabel?: string
  formatValue: (v: number) => string
  formatAxisValue?: (v: number) => string
}) {
  const uid = useId().replace(/:/g, '')
  const [hoverTS, setHoverTS] = useState<number | null>(null)
  const [focusedId, setFocusedId] = useState<string | null>(null)

  const W = 720
  const H = height + 10
  const padL = padLeft
  const padR = 16
  const padT = 16
  const padB = 38
  const innerW = W - padL - padR
  const innerH = H - padT - padB
  const clipId = `tsc-clip-${uid}`
  const hatchId = `tsc-hatch-${uid}`

  const normalizedSeries = useMemo(
    () =>
      series.map(s => ({
        ...s,
        points: s.points
          .filter(p => p.ts >= range.from - stepSec && p.ts <= range.to + 5)
          .sort((a, b) => a.ts - b.ts),
      })),
    [series, range.from, range.to, stepSec],
  )

  const effectiveFocused = allowFocus && focusedId && normalizedSeries.some(s => s.id === focusedId) ? focusedId : null
  const visibleSeries = effectiveFocused ? normalizedSeries.filter(s => s.id === effectiveFocused) : normalizedSeries

  const allTimestamps = useMemo(() => {
    const set = new Set<number>()
    for (const s of visibleSeries) {
      for (const p of s.points) set.add(p.ts)
    }
    return [...set].sort((a, b) => a - b)
  }, [visibleSeries])

  const { summary, maxPt, minPt, rawMax } = useMemo(() => {
    const values: number[] = []
    let maxRef: { ts: number; val: number } | null = null
    let minRef: { ts: number; val: number } | null = null
    let ceiling = minCeiling

    for (const s of visibleSeries) {
      for (const p of s.points) {
        const hi = p.max ?? p.value
        const lo = p.min ?? p.value
        values.push(p.value)
        if (!maxRef || hi >= maxRef.val) maxRef = { ts: p.ts, val: hi }
        if (!minRef || lo <= minRef.val) minRef = { ts: p.ts, val: lo }
        if (hi > ceiling) ceiling = hi
        if (showOverlay && p.overlay !== undefined && p.overlay > ceiling) ceiling = p.overlay
      }
    }
    if (values.length === 0 || !maxRef || !minRef) {
      return { summary: null, maxPt: null, minPt: null, rawMax: fixedMax ?? ceiling }
    }
    return {
      summary: { min: minRef.val, max: maxRef.val, avg: mean(values) ?? 0, count: values.length },
      maxPt: maxRef,
      minPt: minRef,
      rawMax: fixedMax !== undefined ? fixedMax : ceiling * 1.15,
    }
  }, [visibleSeries, minCeiling, fixedMax, showOverlay])

  const xScale = useMemo(() => createTimeScale(range, padL, innerW), [range.from, range.to, padL, innerW])
  const yScale = useMemo(() => createLinearScale(rawMax, padT, innerH, fixedMax), [rawMax, padT, innerH, fixedMax])
  const axisTicks = useMemo(() => computeTimeTicks(xScale, range, padL, innerW, 6), [xScale, range, padL, innerW])
  const yTicks = useMemo(() => (fixedMax !== undefined ? [0, fixedMax / 2, fixedMax] : yScale.ticks(3)), [yScale, fixedMax])
  const peakBands = useMemo(() => (showPeakBands ? computePeakBands(range) : []), [showPeakBands, range])
  const noDataGaps = useMemo(
    () => computeNoDataGaps(allTimestamps.map(ts => ({ ts })), range, gapSec),
    [allTimestamps, range, gapSec],
  )

  const snapTolerance = Math.max(stepSec, 20)
  const activeTS = hoverTS ?? (allTimestamps.length > 0 ? allTimestamps[allTimestamps.length - 1] : null)

  function handleMove(event: MouseEvent<SVGSVGElement>) {
    if (allTimestamps.length === 0) return
    const rect = event.currentTarget.getBoundingClientRect()
    const svgX = ((event.clientX - rect.left) / rect.width) * W
    const targetTS = xScale.invert(svgX).getTime() / 1000
    const best = bisectNearestTS(allTimestamps, targetTS)
    if (best === null || Math.abs(best - targetTS) > gapSec) {
      setHoverTS(null)
      return
    }
    setHoverTS(best)
  }

  const tooltipState = useMemo(() => {
    if (hoverTS === null) return null
    const items = visibleSeries
      .map(s => {
        const pt = findNearestInSeries(s.points, hoverTS, snapTolerance)
        if (!pt) return null
        return { id: s.id, label: s.label, color: s.color, pt }
      })
      .filter((x): x is { id: string; label: string; color: string; pt: ChartSeriesPoint } => x !== null)
    if (items.length === 0) return null
    const xPct = Math.max(0, Math.min(100, (xScale(new Date(hoverTS * 1000)) / W) * 100))
    const topVal = Math.max(...items.map(i => i.pt.value))
    const yPct = items.length === 1 ? Math.max(10, Math.min(70, (yScale(topVal) / H) * 100)) : 12
    return { ts: hoverTS, items, xPct, yPct, flipLeft: xPct > 62 }
  }, [hoverTS, visibleSeries, snapTolerance, xScale, yScale, H])

  const showExtrema = Boolean(maxPt && minPt && maxPt.val > minPt.val)
  const maxY = showExtrema && maxPt ? yScale(maxPt.val) : 0
  const minY = showExtrema && minPt ? yScale(minPt.val) : 0
  const showMinTag = showExtrema && Math.abs(minY - maxY) >= 16
  const fmtAxis = formatAxisValue ?? formatValue

  const singleSeriesActivePt =
    !showLegend && visibleSeries.length === 1 && activeTS !== null
      ? findNearestInSeries(visibleSeries[0].points, activeTS, snapTolerance)
      : undefined

  return (
    <div className="chart-card">
      <div className="chart-head">
        {title ? (
          <strong className="chart-title">
            {icon && <DisplayIcon name={icon} size={15} className="chart-title-icon" />}
            <span>{title}</span>
          </strong>
        ) : showLegend ? (
          <div className="chart-legend" role="group" aria-label="序列图例">
            {normalizedSeries.map(s => {
              const pt = activeTS !== null ? findNearestInSeries(s.points, activeTS, snapTolerance) : undefined
              const dimmed = effectiveFocused !== null && effectiveFocused !== s.id
              const cls = dimmed ? 'legend-pill is-dimmed' : effectiveFocused === s.id ? 'legend-pill is-selected' : 'legend-pill'
              return allowFocus ? (
                <button
                  key={s.id}
                  type="button"
                  className={cls}
                  onClick={() => setFocusedId(prev => (prev === s.id ? null : s.id))}
                  title={effectiveFocused === s.id ? '点击恢复全部序列' : `点击单独查看 ${s.label}`}
                >
                  <span className="legend-dot" style={{ backgroundColor: s.color }} />
                  <span>{s.label}</span>
                  {pt && <strong className="mono">{formatValue(pt.value)}</strong>}
                </button>
              ) : (
                <span key={s.id} className="legend-pill">
                  <span className="legend-dot" style={{ backgroundColor: s.color }} />
                  <span>{s.label}</span>
                  {pt && <strong className="mono">{formatValue(pt.value)}</strong>}
                </span>
              )
            })}
          </div>
        ) : <span />}

        <div className="chart-head-right">
          {headerAction}
          {activeTS !== null ? (
            <span className="chart-readout mono">
              {formatHoverStamp(activeTS, stepSec)}
              {singleSeriesActivePt && (
                <>
                  <span className="chart-sep">·</span>
                  <strong>{formatValue(singleSeriesActivePt.value)}</strong>
                  {singleSeriesActivePt.min !== undefined &&
                  singleSeriesActivePt.max !== undefined &&
                  singleSeriesActivePt.max > singleSeriesActivePt.min
                    ? ` (${formatValue(singleSeriesActivePt.min)}–${formatValue(singleSeriesActivePt.max)})`
                    : ''}
                </>
              )}
            </span>
          ) : (
            <span className="muted-note">{emptyLabel}</span>
          )}
        </div>
      </div>

      {title && showLegend && (
        <div className="chart-sublegend">
          {normalizedSeries.map(s => {
            const pt = activeTS !== null ? findNearestInSeries(s.points, activeTS, snapTolerance) : undefined
            return (
              <span key={s.id} className="legend-pill">
                <span className="legend-dot" style={{ backgroundColor: s.color }} />
                <span>{s.label}</span>
                {pt && <strong className="mono">{formatValue(pt.value)}</strong>}
              </span>
            )
          })}
        </div>
      )}

      <div className="chart-canvas-wrap">
        <svg
          className="chart-svg"
          viewBox={`0 0 ${W} ${H}`}
          role="img"
          aria-label={ariaLabel}
          onMouseMove={handleMove}
          onMouseLeave={() => setHoverTS(null)}
        >
          <defs>
            <clipPath id={clipId}>
              <rect x={padL} y={padT} width={innerW} height={innerH} />
            </clipPath>
            <pattern id={hatchId} width="8" height="8" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
              <line x1="0" y1="0" x2="0" y2="8" stroke="var(--md-sys-color-on-surface)" strokeWidth="1" strokeOpacity="0.065" />
            </pattern>
            {visibleSeries.length === 1 && (
              <linearGradient id={`tsc-grad-${uid}`} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stopColor={visibleSeries[0].color} stopOpacity="0.11" />
                <stop offset="100%" stopColor={visibleSeries[0].color} stopOpacity="0.008" />
              </linearGradient>
            )}
          </defs>

          {yTicks.map(val => {
            const y = yScale(val)
            const hiddenByTag =
              (showExtrema && Math.abs(y - maxY) < 12) ||
              (showMinTag && Math.abs(y - minY) < 12)
            return (
              <g key={val}>
                <line x1={padL} y1={y} x2={W - padR} y2={y} className="chart-grid" />
                {!hiddenByTag && (
                  <text x={padL - 8} y={y + 3.5} textAnchor="end" className="chart-axis-text">
                    {fmtAxis(val)}
                  </text>
                )}
              </g>
            )
          })}

          <g clipPath={`url(#${clipId})`}>
            {noDataGaps.map((g, i) => {
              const x1 = xScale(new Date(g.from * 1000))
              const x2 = xScale(new Date(g.to * 1000))
              const w = Math.max(1, x2 - x1)
              return (
                <g key={`gap-${i}`} pointerEvents="none">
                  <rect x={x1} y={padT} width={w} height={innerH} className="chart-nodata-fill" />
                  <rect x={x1} y={padT} width={w} height={innerH} fill={`url(#${hatchId})`} />
                  {w >= 72 && (
                    <text x={x1 + w / 2} y={padT + innerH / 2 + 3.5} textAnchor="middle" className="chart-nodata-label">
                      无数据
                    </text>
                  )}
                </g>
              )
            })}

            {peakBands.map((b, i) => {
              const x1 = xScale(new Date(b.from * 1000))
              const x2 = xScale(new Date(b.to * 1000))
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

            {visibleSeries.map(s => {
              const pts = s.points
              if (pts.length === 0) return null
              const gapped = decimateForDisplay(pts, range, innerW, gapSec, d => d.value, 3.2)
              const hasSpread = visibleSeries.length === 1 && pts.some(p => p.min !== undefined && p.max !== undefined && p.max > p.min)
              const lineD = pts.length >= 2 ? buildLinearLinePath(gapped, xScale, yScale, d => d.value) : ''
              const areaD =
                pts.length >= 2 && visibleSeries.length === 1 && !hasSpread
                  ? buildLinearAreaPath(gapped, xScale, yScale, () => 0, d => d.value)
                  : ''
              const bandD =
                pts.length >= 2 && hasSpread
                  ? buildLinearAreaPath(gapped, xScale, yScale, d => d.min ?? d.value, d => d.max ?? d.value)
                  : ''
              const overlayD =
                showOverlay && pts.length >= 2
                  ? buildLinearLinePath(gapped, xScale, yScale, d => d.overlay ?? d.value)
                  : ''
              const dotR = pts.length <= 36 ? 1.6 : 0
              const activePt = hoverTS !== null ? findNearestInSeries(pts, hoverTS, snapTolerance) : undefined

              return (
                <g key={s.id}>
                  {bandD && <path d={bandD} fill={s.color} fillOpacity={0.09} />}
                  {areaD && <path d={areaD} fill={`url(#tsc-grad-${uid})`} />}
                  {overlayD && (
                    <path d={overlayD} fill="none" stroke={s.color} strokeWidth={1.3} strokeDasharray="4 3" strokeOpacity={0.55} />
                  )}
                  {pts.length === 1 && (() => {
                    const cx = Math.max(padL + 4, Math.min(padL + innerW - 4, xScale(new Date(pts[0].ts * 1000))))
                    const cy = yScale(pts[0].value)
                    return (
                      <g>
                        {visibleSeries.length === 1 && (
                          <line x1={padL} y1={cy} x2={cx} y2={cy} className="chart-extrema-line is-max" />
                        )}
                        <circle cx={cx} cy={cy} r={4.2} fill="var(--md-sys-color-surface)" stroke={s.color} strokeWidth={2.1} />
                      </g>
                    )
                  })()}
                  {lineD && (
                    <path d={lineD} fill="none" stroke={s.color} strokeWidth={1.55} strokeLinejoin="round" strokeLinecap="round" />
                  )}
                  {dotR > 0 && pts.length >= 2 && pts.map((p, i) => (
                    <circle
                      key={`${p.ts}-${i}`}
                      cx={xScale(new Date(p.ts * 1000))}
                      cy={yScale(p.value)}
                      r={dotR}
                      fill={s.color}
                      fillOpacity={0.28}
                    />
                  ))}
                  {activePt && (
                    <g>
                      {visibleSeries.length === 1 && (
                        <circle cx={xScale(new Date(activePt.ts * 1000))} cy={yScale(activePt.value)} r={5.5} fill={s.color} fillOpacity={0.14} />
                      )}
                      <circle cx={xScale(new Date(activePt.ts * 1000))} cy={yScale(activePt.value)} r={3.6} fill="var(--md-sys-color-surface)" stroke={s.color} strokeWidth={1.9} />
                    </g>
                  )}
                </g>
              )
            })}

            {showExtrema && maxPt && minPt && (
              <g pointerEvents="none">
                <line x1={padL} y1={maxY} x2={xScale(new Date(maxPt.ts * 1000))} y2={maxY} className="chart-extrema-line is-max" />
                <circle cx={xScale(new Date(maxPt.ts * 1000))} cy={maxY} r={3} fill="var(--md-sys-color-surface)" stroke="var(--md-sys-color-error)" strokeWidth={1.6} />
                <line x1={padL} y1={minY} x2={xScale(new Date(minPt.ts * 1000))} y2={minY} className="chart-extrema-line is-min" />
                <circle cx={xScale(new Date(minPt.ts * 1000))} cy={minY} r={3} fill="var(--md-sys-color-surface)" stroke="var(--md-sys-color-success)" strokeWidth={1.6} />
              </g>
            )}

            {failureTimestamps.map((ts, i) => (
              <circle
                key={`fail-${ts}-${i}`}
                cx={xScale(new Date(ts * 1000))}
                cy={yScale(0)}
                r={3}
                fill="var(--md-sys-color-error)"
                opacity={0.85}
              />
            ))}

            {hoverTS !== null && (
              <line x1={xScale(new Date(hoverTS * 1000))} y1={padT} x2={xScale(new Date(hoverTS * 1000))} y2={padT + innerH} className="chart-guide" />
            )}
          </g>

          {showExtrema && maxPt && (
            <g pointerEvents="none">
              <rect x={2} y={maxY - 8} width={padL - 8} height={16} rx={4} className="chart-extrema-tag is-max" />
              <text x={padL - 9} y={maxY + 3.2} textAnchor="end" className="chart-extrema-text is-max">
                {fmtAxis(maxPt.val)}
              </text>
            </g>
          )}
          {showMinTag && minPt && (
            <g pointerEvents="none">
              <rect x={2} y={minY - 8} width={padL - 8} height={16} rx={4} className="chart-extrema-tag is-min" />
              <text x={padL - 9} y={minY + 3.2} textAnchor="end" className="chart-extrema-text is-min">
                {fmtAxis(minPt.val)}
              </text>
            </g>
          )}

          {axisTicks.map((tk, i) => (
            <text
              key={`${tk.ts}-${i}`}
              x={tk.x}
              y={padT + innerH + 15}
              textAnchor={tk.anchor}
              className={tk.isEdge ? 'chart-axis-text is-edge' : 'chart-axis-text'}
            >
              <tspan x={tk.x} dy="0">{tk.label}</tspan>
              {tk.subLabel && (
                <tspan x={tk.x} dy="13" className="chart-axis-sub">
                  {tk.subLabel}
                </tspan>
              )}
            </text>
          ))}
        </svg>

        {tooltipState && (
          <div
            className={tooltipState.flipLeft ? 'chart-tooltip is-left' : 'chart-tooltip'}
            style={{ left: `${tooltipState.xPct}%`, top: `${tooltipState.yPct}%` }}
            aria-hidden="true"
          >
            <div className="chart-tooltip-time mono">{formatHoverStamp(tooltipState.ts, stepSec)}</div>
            {tooltipState.items.map(item => (
              <div key={item.id} className="chart-tooltip-row">
                <span className="legend-dot" style={{ backgroundColor: item.color }} />
                <span>{item.label}</span>
                <strong className="mono">
                  {formatValue(item.pt.value)}
                  {item.pt.extra ? ` · ${item.pt.extra}` : ''}
                </strong>
              </div>
            ))}
            {tooltipState.items.length === 1 &&
              tooltipState.items[0].pt.min !== undefined &&
              tooltipState.items[0].pt.max !== undefined &&
              tooltipState.items[0].pt.max > tooltipState.items[0].pt.min && (
                <div className="chart-tooltip-sub mono">
                  最低 {formatValue(tooltipState.items[0].pt.min)} · 最高 {formatValue(tooltipState.items[0].pt.max)}
                </div>
              )}
          </div>
        )}
      </div>

      <div className="chart-foot-row">
        <p className="chart-footnote">
          {summary ? (
            <>
              <span className="mono">范围 {formatValue(summary.min)}–{formatValue(summary.max)}</span>
              <span className="chart-sep">·</span>
              <span className="mono">平均 {formatValue(summary.avg)}</span>
              {footnoteHint && (
                <>
                  <span className="chart-sep">·</span>
                  <span>{footnoteHint}</span>
                </>
              )}
            </>
          ) : (
            <span>{emptyLabel}</span>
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
