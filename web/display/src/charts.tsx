import { useEffect, useMemo, useRef, useState, type PointerEvent } from 'react'
import { AnimatePresence, motion } from 'motion/react'
import { dialogMotion } from '@shared/motion'
import { DisplayIcon, type DisplayIconName } from './Icon'

export const HOUR_SEC = 3600
export const RETENTION_DAYS = 90
export const MAX_WINDOW_SEC = RETENTION_DAYS * 86400
const MIN_WINDOW_SEC = 4 * HOUR_SEC

export type TimeRange = {
  from: number
  to: number
}

export function currentHourCeiling(): number {
  const now = Math.floor(Date.now() / 1000)
  return now - (now % HOUR_SEC) + HOUR_SEC
}

export function makePresetRange(days: number): TimeRange {
  const to = currentHourCeiling()
  const clamped = Math.max(1 / 24, Math.min(RETENTION_DAYS, days))
  const span = Math.round(clamped * 24) * HOUR_SEC
  return { from: to - span, to }
}

export function formatHourStamp(ts: number): string {
  const d = new Date(ts * 1000)
  if (Number.isNaN(d.getTime())) return '—'
  const mo = String(d.getMonth() + 1).padStart(2, '0')
  const da = String(d.getDate()).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  return `${mo}-${da} ${hh}:00`
}

export function formatSpanLabel(sec: number): string {
  const hours = Math.max(1, Math.round(sec / HOUR_SEC))
  if (hours < 48) return `${hours} 小时`
  const days = Math.round((hours / 24) * 10) / 10
  return `${days} 天`
}

function toLocalDateKey(d: Date): string {
  const y = d.getFullYear()
  const m = String(d.getMonth() + 1).padStart(2, '0')
  const day = String(d.getDate()).padStart(2, '0')
  return `${y}-${m}-${day}`
}

function localDayStartTS(dateKey: string): number {
  const [y, m, d] = dateKey.split('-').map(Number)
  return Math.floor(new Date(y, m - 1, d, 0, 0, 0).getTime() / 1000)
}

type PeakBand = { from: number; to: number; kind: 'morning' | 'evening' }

// Compute Morning Peak (08:00–12:00) and Evening Peak (18:00–next day 02:00) local bands when range <= 7 days.
function computePeakBands(range: TimeRange): PeakBand[] {
  if (range.to - range.from > 7 * 86400) return []
  const bands: PeakBand[] = []
  const startDate = new Date((range.from - 86400) * 1000)
  startDate.setHours(0, 0, 0, 0)
  const endTS = range.to + 86400
  const cur = new Date(startDate.getTime())
  while (cur.getTime() / 1000 <= endTS) {
    const base = Math.floor(cur.getTime() / 1000)
    const mFrom = base + 8 * HOUR_SEC
    const mTo = base + 12 * HOUR_SEC
    if (mTo > range.from && mFrom < range.to) {
      bands.push({ from: Math.max(range.from, mFrom), to: Math.min(range.to, mTo), kind: 'morning' })
    }
    // Evening peak: 18:00 -> next day 02:00 (8 hours)
    const eFrom = base + 18 * HOUR_SEC
    const eTo = base + 26 * HOUR_SEC
    if (eTo > range.from && eFrom < range.to) {
      bands.push({ from: Math.max(range.from, eFrom), to: Math.min(range.to, eTo), kind: 'evening' })
    }
    cur.setDate(cur.getDate() + 1)
  }
  return bands
}

type DragMode = 'move' | 'left' | 'right'
type PeakMode = 'none' | 'morning' | 'evening'

export function TimeWindowScrubber({
  range,
  onChange,
  activityTimestamps = [],
  activeDays = [],
}: {
  range: TimeRange
  onChange: (next: TimeRange) => void
  activityTimestamps?: number[]
  activeDays?: string[]
}) {
  const trackRef = useRef<HTMLDivElement | null>(null)
  const calWrapRef = useRef<HTMLDivElement | null>(null)
  const dragRef = useRef<{ mode: DragMode; startX: number; origFrom: number; origTo: number } | null>(null)
  const [dragging, setDragging] = useState(false)
  const [calOpen, setCalOpen] = useState(false)
  const [viewMonth, setViewMonth] = useState(() => {
    const now = new Date()
    return new Date(now.getFullYear(), now.getMonth(), 1)
  })
  const [pickStart, setPickStart] = useState<string | null>(null)
  const [pickEnd, setPickEnd] = useState<string | null>(null)

  const maxTS = useMemo(() => Math.max(currentHourCeiling(), range.to), [range.to])
  const minTS = maxTS - MAX_WINDOW_SEC
  const totalSpan = MAX_WINDOW_SEC

  const leftPct = Math.max(0, Math.min(100, ((range.from - minTS) / totalSpan) * 100))
  const rightPct = Math.max(leftPct, Math.min(100, ((range.to - minTS) / totalSpan) * 100))
  const widthPct = Math.max(1.2, rightPct - leftPct)

  // Combine UTC active_days + local dates derived from activityTimestamps so today always highlights accurately.
  const activeDaySet = useMemo(() => {
    const set = new Set<string>()
    for (const d of activeDays) {
      set.add(d)
      // Also convert UTC date noon into local date in case TZ offset shifts date boundary.
      const parsed = new Date(`${d}T12:00:00Z`)
      if (!Number.isNaN(parsed.getTime())) set.add(toLocalDateKey(parsed))
    }
    for (const ts of activityTimestamps) {
      set.add(toLocalDateKey(new Date(ts * 1000)))
    }
    return set
  }, [activeDays, activityTimestamps])

  // Close calendar popover on outside click / Escape
  useEffect(() => {
    if (!calOpen) return
    function onDocDown(e: MouseEvent) {
      if (calWrapRef.current && !calWrapRef.current.contains(e.target as Node)) {
        setCalOpen(false)
      }
    }
    function onKey(e: KeyboardEvent) {
      if (e.key === 'Escape') setCalOpen(false)
    }
    document.addEventListener('mousedown', onDocDown)
    window.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDocDown)
      window.removeEventListener('keydown', onKey)
    }
  }, [calOpen])

  function snapHour(ts: number): number {
    return Math.round(ts / HOUR_SEC) * HOUR_SEC
  }

  function startDrag(mode: DragMode, event: PointerEvent<HTMLElement>) {
    event.preventDefault()
    event.stopPropagation()
    event.currentTarget.setPointerCapture(event.pointerId)
    dragRef.current = { mode, startX: event.clientX, origFrom: range.from, origTo: range.to }
    setDragging(true)
  }

  function onPointerMove(event: PointerEvent<HTMLElement>) {
    const drag = dragRef.current
    const track = trackRef.current
    if (!drag || !track) return
    const rect = track.getBoundingClientRect()
    if (rect.width <= 0) return
    const deltaSec = snapHour(((event.clientX - drag.startX) / rect.width) * totalSpan)
    const span = drag.origTo - drag.origFrom

    if (drag.mode === 'move') {
      let nextFrom = drag.origFrom + deltaSec
      let nextTo = drag.origTo + deltaSec
      if (nextFrom < minTS) {
        nextFrom = minTS
        nextTo = minTS + span
      }
      if (nextTo > maxTS) {
        nextTo = maxTS
        nextFrom = maxTS - span
      }
      if (nextFrom !== range.from || nextTo !== range.to) {
        onChange({ from: nextFrom, to: nextTo })
      }
    } else if (drag.mode === 'left') {
      let nextFrom = Math.max(minTS, Math.min(drag.origTo - MIN_WINDOW_SEC, drag.origFrom + deltaSec))
      nextFrom = snapHour(nextFrom)
      if (nextFrom !== range.from) onChange({ from: nextFrom, to: drag.origTo })
    } else {
      let nextTo = Math.min(maxTS, Math.max(drag.origFrom + MIN_WINDOW_SEC, drag.origTo + deltaSec))
      nextTo = snapHour(nextTo)
      if (nextTo !== range.to) onChange({ from: drag.origFrom, to: nextTo })
    }
  }

  function endDrag() {
    dragRef.current = null
    setDragging(false)
  }

  function nudge(hours: number) {
    const delta = hours * HOUR_SEC
    const span = range.to - range.from
    let nextFrom = range.from + delta
    let nextTo = range.to + delta
    if (nextFrom < minTS) {
      nextFrom = minTS
      nextTo = minTS + span
    }
    if (nextTo > maxTS) {
      nextTo = maxTS
      nextFrom = maxTS - span
    }
    onChange({ from: nextFrom, to: nextTo })
  }

  function applyPreset(days: number) {
    const span = Math.round(days * 24) * HOUR_SEC
    const to = maxTS
    setPickStart(null)
    setPickEnd(null)
    onChange({ from: Math.max(minTS, to - span), to })
  }

  // Determine the anchor day for Morning / Evening peak quick focus
  const focusDateKey = useMemo(() => {
    if (pickStart) return pickStart
    // Default to the end date of the current range (usually today)
    return toLocalDateKey(new Date(Math.min(range.to - HOUR_SEC, Date.now() / 1000) * 1000))
  }, [pickStart, range.to])

  function applyPeakFocus(mode: PeakMode, dayKey = focusDateKey) {
    const base = localDayStartTS(dayKey)
    if (mode === 'morning') {
      const from = Math.max(minTS, base + 8 * HOUR_SEC)
      const to = Math.min(maxTS, base + 12 * HOUR_SEC)
      onChange({ from, to: Math.max(from + MIN_WINDOW_SEC, to) })
    } else if (mode === 'evening') {
      // 18:00 -> next day 02:00 (8 hours)
      const from = Math.max(minTS, base + 18 * HOUR_SEC)
      const to = Math.min(maxTS, base + 26 * HOUR_SEC)
      onChange({ from, to: Math.max(from + MIN_WINDOW_SEC, to) })
    } else {
      const from = Math.max(minTS, base)
      const to = Math.min(maxTS, base + 24 * HOUR_SEC)
      onChange({ from, to: Math.max(from + MIN_WINDOW_SEC, to) })
    }
    setCalOpen(false)
  }

  function clickCalendarDay(key: string) {
    if (!pickStart || (pickStart && pickEnd)) {
      setPickStart(key)
      setPickEnd(null)
      const base = localDayStartTS(key)
      onChange({ from: Math.max(minTS, base), to: Math.min(maxTS, base + 24 * HOUR_SEC) })
    } else {
      const [a, b] = key >= pickStart ? [pickStart, key] : [key, pickStart]
      setPickStart(a)
      setPickEnd(b)
      const from = Math.max(minTS, localDayStartTS(a))
      const to = Math.min(maxTS, localDayStartTS(b) + 24 * HOUR_SEC)
      onChange({ from, to: Math.max(from + MIN_WINDOW_SEC, to) })
    }
  }

  // Calendar grid for viewMonth
  const calendarCells = useMemo(() => {
    const y = viewMonth.getFullYear()
    const m = viewMonth.getMonth()
    const firstDay = new Date(y, m, 1).getDay() // 0=Sun
    const daysInMonth = new Date(y, m + 1, 0).getDate()
    const minDayKey = toLocalDateKey(new Date(minTS * 1000))
    const maxDayKey = toLocalDateKey(new Date())
    const cells: Array<{ key: string; day: number; disabled: boolean; hasData: boolean; selected: boolean; inRange: boolean } | null> = []
    for (let i = 0; i < firstDay; i++) cells.push(null)
    for (let d = 1; d <= daysInMonth; d++) {
      const dt = new Date(y, m, d)
      const key = toLocalDateKey(dt)
      const disabled = key < minDayKey || key > maxDayKey
      const lo = pickStart && pickEnd ? (pickStart < pickEnd ? pickStart : pickEnd) : pickStart
      const hi = pickStart && pickEnd ? (pickStart < pickEnd ? pickEnd : pickStart) : pickStart
      const selected = key === lo || key === hi
      const inRange = Boolean(lo && hi && key >= lo && key <= hi)
      cells.push({ key, day: d, disabled, hasData: activeDaySet.has(key), selected, inRange })
    }
    return cells
  }, [viewMonth, minTS, activeDaySet, pickStart, pickEnd])

  // Detect active peak pill highlight
  const activePeak: PeakMode = useMemo(() => {
    const spanH = Math.round((range.to - range.from) / HOUR_SEC)
    const startH = new Date(range.from * 1000).getHours()
    if (spanH === 4 && startH === 8) return 'morning'
    if (spanH >= 4 && spanH <= 8 && startH === 18) return 'evening'
    return 'none'
  }, [range])

  const activeDaysSpan = Math.round((range.to - range.from) / 86400)
  const presets = [
    { days: 1, label: '24h' },
    { days: 7, label: '7天' },
    { days: 30, label: '30天' },
    { days: 90, label: '90天' },
  ]

  const activityMarks = useMemo(() => {
    const seen = new Set<number>()
    const out: number[] = []
    for (const ts of activityTimestamps) {
      if (ts < minTS || ts > maxTS) continue
      const pct = Math.round(((ts - minTS) / totalSpan) * 180) / 1.8
      if (!seen.has(pct)) {
        seen.add(pct)
        out.push(pct)
      }
    }
    return out
  }, [activityTimestamps, minTS, maxTS, totalSpan])

  return (
    <div className="scrubber-card">
      <div className="scrubber-head">
        <div className="scrubber-left-controls">
          <div className="segmented" role="group" aria-label="时间跨度预设">
            {presets.map(p => (
              <button
                key={p.days}
                type="button"
                aria-pressed={activePeak === 'none' && !pickStart && activeDaysSpan === p.days && range.to === maxTS}
                onClick={() => applyPreset(p.days)}
              >
                {p.label}
              </button>
            ))}
          </div>

          <div className="cal-anchor" ref={calWrapRef}>
            <button
              type="button"
              className={calOpen || pickStart ? 'cal-trigger is-active' : 'cal-trigger'}
              aria-expanded={calOpen}
              onClick={() => setCalOpen(v => !v)}
            >
              <DisplayIcon name="calendar" size={14} />
              <span>{pickStart ? (pickEnd ? `${pickStart.slice(5)} ~ ${pickEnd.slice(5)}` : pickStart.slice(5)) : '日历'}</span>
            </button>

            <AnimatePresence>
              {calOpen && (
                <motion.div className="cal-popover" {...dialogMotion} role="dialog" aria-label="选择日期范围">
                  <div className="cal-head">
                    <button
                      type="button"
                      className="nudge-btn"
                      aria-label="上个月"
                      onClick={() => setViewMonth(prev => new Date(prev.getFullYear(), prev.getMonth() - 1, 1))}
                    >
                      <DisplayIcon name="chevron_left" size={15} />
                    </button>
                    <strong>{viewMonth.getFullYear()} 年 {viewMonth.getMonth() + 1} 月</strong>
                    <button
                      type="button"
                      className="nudge-btn"
                      aria-label="下个月"
                      onClick={() => setViewMonth(prev => new Date(prev.getFullYear(), prev.getMonth() + 1, 1))}
                    >
                      <DisplayIcon name="chevron_right" size={15} />
                    </button>
                  </div>
                  <div className="cal-weekdays" aria-hidden="true">
                    {['日', '一', '二', '三', '四', '五', '六'].map(w => <span key={w}>{w}</span>)}
                  </div>
                  <div className="cal-grid">
                    {calendarCells.map((cell, idx) =>
                      cell === null ? (
                        <span key={`empty-${idx}`} />
                      ) : (
                        <button
                          key={cell.key}
                          type="button"
                          disabled={cell.disabled}
                          className={[
                            'cal-day',
                            cell.hasData ? 'has-data' : '',
                            cell.inRange ? 'in-range' : '',
                            cell.selected ? 'is-selected' : '',
                          ].filter(Boolean).join(' ')}
                          title={cell.hasData ? `${cell.key}（有采样数据）` : cell.key}
                          onClick={() => clickCalendarDay(cell.key)}
                        >
                          <span>{cell.day}</span>
                          {cell.hasData && <i className="cal-dot" aria-hidden="true" />}
                        </button>
                      ),
                    )}
                  </div>
                  <div className="cal-foot">
                    <span className="muted-note">绿点表示该日有数据；点选单日或两日区间</span>
                    <div className="cal-peak-actions">
                      <button type="button" className="tonal-btn" onClick={() => applyPeakFocus('morning')}>
                        <DisplayIcon name="wb_sunny" size={13} />
                        <span>早高峰 08–12</span>
                      </button>
                      <button type="button" className="tonal-btn" onClick={() => applyPeakFocus('evening')}>
                        <DisplayIcon name="dark_mode" size={13} />
                        <span>晚高峰 18–02</span>
                      </button>
                    </div>
                  </div>
                </motion.div>
              )}
            </AnimatePresence>
          </div>

          <div className="segmented" role="group" aria-label="高峰时段聚焦">
            <button type="button" aria-pressed={activePeak === 'morning'} title="聚焦早高峰 08:00–12:00" onClick={() => applyPeakFocus('morning')}>
              早高峰
            </button>
            <button type="button" aria-pressed={activePeak === 'evening'} title="聚焦晚高峰 18:00–次日 02:00" onClick={() => applyPeakFocus('evening')}>
              晚高峰 18–02
            </button>
          </div>
        </div>

        <div className="scrubber-readout">
          <button type="button" className="nudge-btn" title="前移 1 小时" aria-label="前移 1 小时" onClick={() => nudge(-1)}>
            <DisplayIcon name="chevron_left" size={16} />
          </button>
          <span className="mono">{formatHourStamp(range.from)} — {formatHourStamp(range.to)}</span>
          <span className="scrubber-span">{formatSpanLabel(range.to - range.from)} · 1h</span>
          <button type="button" className="nudge-btn" title="后移 1 小时" aria-label="后移 1 小时" onClick={() => nudge(1)}>
            <DisplayIcon name="chevron_right" size={16} />
          </button>
        </div>
      </div>

      <div
        ref={trackRef}
        className={dragging ? 'scrubber-track is-dragging' : 'scrubber-track'}
        aria-label="90 天 1 小时粒度时间轴"
      >
        {activityMarks.map((pct, i) => (
          <span key={i} className="scrubber-dot" style={{ insetInlineStart: `${pct}%` }} aria-hidden="true" />
        ))}
        <div
          className="scrubber-window"
          style={{ insetInlineStart: `${leftPct}%`, inlineSize: `${widthPct}%` }}
          onPointerDown={e => startDrag('move', e)}
          onPointerMove={onPointerMove}
          onPointerUp={endDrag}
          onPointerCancel={endDrag}
        >
          <span
            className="scrubber-handle is-left"
            onPointerDown={e => startDrag('left', e)}
            onPointerMove={onPointerMove}
            onPointerUp={endDrag}
            onPointerCancel={endDrag}
          />
          <span
            className="scrubber-handle is-right"
            onPointerDown={e => startDrag('right', e)}
            onPointerMove={onPointerMove}
            onPointerUp={endDrag}
            onPointerCancel={endDrag}
          />
        </div>
      </div>

      <div className="scrubber-axis" aria-hidden="true">
        <span>90 天前 ({formatHourStamp(minTS).slice(0, 5)})</span>
        <span>60 天前</span>
        <span>30 天前</span>
        <span>现在</span>
      </div>
    </div>
  )
}

export type ChartMode = 'both' | 'line' | 'dots'

export type SeriesPoint = {
  ts: number
  avg: number
  min?: number
  max?: number
}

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

  function handleMove(event: React.MouseEvent<SVGSVGElement>) {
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
        {/* Peak hour shading (Morning 08-12 / Evening 18-02) */}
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

        <text x={padL} y={H - 6} className="chart-axis-text">{formatHourStamp(range.from)}</text>
        <text x={padL + innerW / 2} y={H - 6} textAnchor="middle" className="chart-axis-text">
          {formatHourStamp(Math.round((range.from + range.to) / 2))}
        </text>
        <text x={W - padR} y={H - 6} textAnchor="end" className="chart-axis-text">{formatHourStamp(range.to)}</text>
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

export type ProbeSeriesBucket = {
  ts: number
  protocol: string
  direction: string
  runs: number
  success_runs: number
  success_rate: number
  connect_ms: number
  ttfb_ms: number
  rtt_p50_ms: number
  rtt_p95_ms: number
  rtt_p99_ms: number
  rtt_max_ms: number
  throughput_mbps: number
  loss_rate: number
  retransmits: number
}

export type ProbeScatterPoint = {
  ts: number
  protocol: string
  direction: string
  success: boolean
  error_kind?: string
  rtt_p50_ms: number
  rtt_p99_ms: number
  throughput_mbps: number
}

export type ProbeMetricKind = 'rtt' | 'throughput' | 'success'

const PROTO_COLORS: Record<string, { label: string; color: string }> = {
  h1: { label: 'HTTP/1.1', color: '#262626' },
  h2: { label: 'HTTP/2', color: '#2d55a6' },
  h3: { label: 'HTTP/3', color: '#226344' },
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

  const byProto = useMemo(() => {
    const map = new Map<string, Map<number, { ts: number; sum: number; tailMax: number; n: number }>>()
    for (const b of series) {
      let pm = map.get(b.protocol)
      if (!pm) {
        pm = new Map()
        map.set(b.protocol, pm)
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
  }, [series, metric])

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

  function handleMove(event: React.MouseEvent<SVGSVGElement>) {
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
          {(['h1', 'h2', 'h3'] as const).map(proto => {
            const meta = PROTO_COLORS[proto]
            const pts = byProto[proto] ?? []
            const activePt = activeTS !== null ? pts.find(p => p.ts === activeTS) : undefined
            return (
              <span key={proto} className="legend-item">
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
          const color = sc.success ? (PROTO_COLORS[sc.protocol]?.color ?? '#525252') : 'var(--md-sys-color-error)'
          const yVal = metric === 'rtt' ? (sc.rtt_p99_ms || sc.rtt_p50_ms) : metric === 'throughput' ? sc.throughput_mbps : (sc.success ? 100 : 0)
          return (
            <circle
              key={`${sc.ts}-${sc.protocol}-${i}`}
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

        {mode !== 'dots' && (['h1', 'h2', 'h3'] as const).map(proto => {
          const pts = byProto[proto]
          if (!pts || pts.length === 0) return null
          const color = PROTO_COLORS[proto].color
          const d = pts.map((p, i) => `${i === 0 ? 'M' : 'L'}${xOf(p.ts).toFixed(1)},${yOf(p.val).toFixed(1)}`).join(' ')
          return (
            <g key={proto}>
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

export type NetRatePoint = {
  ts: number
  rxBps: number
  txBps: number
}

export function formatBytesRate(bps: number): string {
  if (!bps || bps <= 0) return '0 B/s'
  const units = ['B/s', 'KB/s', 'MB/s', 'GB/s']
  let v = bps
  let idx = 0
  while (v >= 1024 && idx < units.length - 1) {
    v /= 1024
    idx++
  }
  return `${v >= 100 ? v.toFixed(0) : v >= 10 ? v.toFixed(1) : v.toFixed(2)} ${units[idx]}`
}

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

  function handleMove(event: React.MouseEvent<SVGSVGElement>) {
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

        <text x={padL} y={H - 6} className="chart-axis-text">{formatHourStamp(range.from)}</text>
        <text x={padL + innerW / 2} y={H - 6} textAnchor="middle" className="chart-axis-text">
          {formatHourStamp(Math.round((range.from + range.to) / 2))}
        </text>
        <text x={W - padR} y={H - 6} textAnchor="end" className="chart-axis-text">{formatHourStamp(range.to)}</text>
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
