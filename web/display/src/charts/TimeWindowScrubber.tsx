import { useEffect, useMemo, useRef, useState, type PointerEvent } from 'react'
import { AnimatePresence, motion } from 'motion/react'
import { dialogMotion } from '@shared/motion'
import { DisplayIcon } from '../Icon'
import {
  HOUR_SEC,
  MAX_WINDOW_SEC,
  MIN_WINDOW_SEC,
  currentHourCeiling,
  formatHourStamp,
  formatSpanLabel,
  localDayStartTS,
  toLocalDateKey,
  type TimeRange,
} from './helpers'

type DragMode = 'move' | 'left' | 'right'
type PeakMode = 'none' | 'morning' | 'evening'

const TRACK_HOURS = 48
const TRACK_SPAN_SEC = TRACK_HOURS * HOUR_SEC

function formatClockLabel(ts: number): string {
  const d = new Date(ts * 1000)
  const mm = String(d.getMonth() + 1).padStart(2, '0')
  const dd = String(d.getDate()).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  return `${mm}-${dd} ${hh}:00`
}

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

  const globalMaxTS = useMemo(() => Math.max(currentHourCeiling(), range.to), [range.to])
  const globalMinTS = globalMaxTS - MAX_WINDOW_SEC

  // The draggable slider always covers a 48-hour window anchored to the selected day (or latest 48h).
  const [trackStart, trackEnd] = useMemo(() => {
    const anchorDayKey = pickStart || toLocalDateKey(new Date(Math.min(range.from, globalMaxTS - HOUR_SEC) * 1000))
    const baseDayTS = localDayStartTS(anchorDayKey)
    let end = Math.min(globalMaxTS, baseDayTS + TRACK_SPAN_SEC)
    let start = Math.max(globalMinTS, end - TRACK_SPAN_SEC)
    // If current range is longer than 48h (e.g. user picked 7d/30d/90d in calendar), show latest 48h ending at range.to.
    if (range.to - range.from > TRACK_SPAN_SEC) {
      end = Math.min(globalMaxTS, range.to)
      start = Math.max(globalMinTS, end - TRACK_SPAN_SEC)
    } else if (range.from < start || range.to > end) {
      start = Math.max(globalMinTS, Math.min(globalMaxTS - TRACK_SPAN_SEC, range.from))
      end = start + TRACK_SPAN_SEC
    }
    return [start, end]
  }, [pickStart, range.from, range.to, globalMaxTS, globalMinTS])

  const totalSpan = Math.max(HOUR_SEC, trackEnd - trackStart)

  const clampedFrom = Math.max(trackStart, Math.min(trackEnd, range.from))
  const clampedTo = Math.max(clampedFrom, Math.min(trackEnd, range.to))
  const leftPct = ((clampedFrom - trackStart) / totalSpan) * 100
  const rightPct = ((clampedTo - trackStart) / totalSpan) * 100
  const widthPct = Math.max(2, rightPct - leftPct)

  const activeDaySet = useMemo(() => {
    const set = new Set<string>()
    for (const d of activeDays) {
      set.add(d)
      const parsed = new Date(`${d}T12:00:00Z`)
      if (!Number.isNaN(parsed.getTime())) set.add(toLocalDateKey(parsed))
    }
    for (const ts of activityTimestamps) {
      set.add(toLocalDateKey(new Date(ts * 1000)))
    }
    return set
  }, [activeDays, activityTimestamps])

  const hasAnyActiveDay = activeDaySet.size > 0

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
    dragRef.current = {
      mode,
      startX: event.clientX,
      origFrom: Math.max(trackStart, range.from),
      origTo: Math.min(trackEnd, range.to),
    }
    setDragging(true)
  }

  function onPointerMove(event: PointerEvent<HTMLElement>) {
    const drag = dragRef.current
    const track = trackRef.current
    if (!drag || !track) return
    const rect = track.getBoundingClientRect()
    if (rect.width <= 0) return
    const deltaSec = snapHour(((event.clientX - drag.startX) / rect.width) * totalSpan)
    const span = Math.max(MIN_WINDOW_SEC, drag.origTo - drag.origFrom)

    if (drag.mode === 'move') {
      let nextFrom = drag.origFrom + deltaSec
      let nextTo = drag.origTo + deltaSec
      if (nextFrom < trackStart) {
        nextFrom = trackStart
        nextTo = trackStart + span
      }
      if (nextTo > trackEnd) {
        nextTo = trackEnd
        nextFrom = trackEnd - span
      }
      if (nextFrom !== range.from || nextTo !== range.to) {
        onChange({ from: nextFrom, to: nextTo })
      }
    } else if (drag.mode === 'left') {
      let nextFrom = Math.max(trackStart, Math.min(drag.origTo - MIN_WINDOW_SEC, drag.origFrom + deltaSec))
      nextFrom = snapHour(nextFrom)
      if (nextFrom !== range.from) onChange({ from: nextFrom, to: drag.origTo })
    } else {
      let nextTo = Math.min(trackEnd, Math.max(drag.origFrom + MIN_WINDOW_SEC, drag.origTo + deltaSec))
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
    if (nextFrom < globalMinTS) {
      nextFrom = globalMinTS
      nextTo = globalMinTS + span
    }
    if (nextTo > globalMaxTS) {
      nextTo = globalMaxTS
      nextFrom = globalMaxTS - span
    }
    onChange({ from: nextFrom, to: nextTo })
  }

  function applyPreset(days: number) {
    const span = Math.round(days * 24) * HOUR_SEC
    const to = globalMaxTS
    setPickStart(null)
    setPickEnd(null)
    onChange({ from: Math.max(globalMinTS, to - span), to })
    setCalOpen(false)
  }

  const focusDateKey = useMemo(() => {
    if (pickStart) return pickStart
    return toLocalDateKey(new Date(Math.min(range.from, Date.now() / 1000) * 1000))
  }, [pickStart, range.from])

  function applyPeakFocus(mode: PeakMode, dayKey = focusDateKey) {
    const base = localDayStartTS(dayKey)
    if (mode === 'morning') {
      const from = Math.max(globalMinTS, base + 8 * HOUR_SEC)
      const to = Math.min(globalMaxTS, base + 12 * HOUR_SEC)
      onChange({ from, to: Math.max(from + MIN_WINDOW_SEC, to) })
    } else if (mode === 'evening') {
      const from = Math.max(globalMinTS, base + 18 * HOUR_SEC)
      const to = Math.min(globalMaxTS, base + 26 * HOUR_SEC)
      onChange({ from, to: Math.max(from + MIN_WINDOW_SEC, to) })
    } else {
      const from = Math.max(globalMinTS, base)
      const to = Math.min(globalMaxTS, base + 24 * HOUR_SEC)
      onChange({ from, to: Math.max(from + MIN_WINDOW_SEC, to) })
    }
    setCalOpen(false)
  }

  function clickCalendarDay(key: string) {
    if (!pickStart || (pickStart && pickEnd)) {
      setPickStart(key)
      setPickEnd(null)
      const base = localDayStartTS(key)
      onChange({ from: Math.max(globalMinTS, base), to: Math.min(globalMaxTS, base + 24 * HOUR_SEC) })
    } else {
      const [a, b] = key >= pickStart ? [pickStart, key] : [key, pickStart]
      setPickStart(a)
      setPickEnd(b)
      const from = Math.max(globalMinTS, localDayStartTS(a))
      const to = Math.min(globalMaxTS, localDayStartTS(b) + 24 * HOUR_SEC)
      onChange({ from, to: Math.max(from + MIN_WINDOW_SEC, to) })
    }
  }

  const calendarCells = useMemo(() => {
    const y = viewMonth.getFullYear()
    const m = viewMonth.getMonth()
    const firstDay = new Date(y, m, 1).getDay()
    const daysInMonth = new Date(y, m + 1, 0).getDate()
    const minDayKey = toLocalDateKey(new Date(globalMinTS * 1000))
    const maxDayKey = toLocalDateKey(new Date())
    const cells: Array<{ key: string; day: number; disabled: boolean; hasData: boolean; selected: boolean; inRange: boolean } | null> = []
    for (let i = 0; i < firstDay; i++) cells.push(null)
    for (let d = 1; d <= daysInMonth; d++) {
      const dt = new Date(y, m, d)
      const key = toLocalDateKey(dt)
      const hasData = activeDaySet.has(key)
      const outOfBounds = key < minDayKey || key > maxDayKey
      // Only days with data are selectable when active days exist.
      const disabled = outOfBounds || (hasAnyActiveDay && !hasData)
      const lo = pickStart && pickEnd ? (pickStart < pickEnd ? pickStart : pickEnd) : pickStart
      const hi = pickStart && pickEnd ? (pickStart < pickEnd ? pickEnd : pickStart) : pickStart
      const selected = key === lo || key === hi
      const inRange = Boolean(lo && hi && key >= lo && key <= hi)
      cells.push({ key, day: d, disabled, hasData, selected, inRange })
    }
    return cells
  }, [viewMonth, globalMinTS, activeDaySet, hasAnyActiveDay, pickStart, pickEnd])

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

  // Highlight evening peak bands (18:00 -> next day 02:00) on the 48-hour track.
  const eveningBands = useMemo(() => {
    const bands: Array<{ left: number; width: number }> = []
    const startDay = new Date(trackStart * 1000)
    const firstBase = new Date(startDay.getFullYear(), startDay.getMonth(), startDay.getDate()).getTime() / 1000 - 86400
    for (let offset = 0; offset <= 3; offset++) {
      const bStart = firstBase + offset * 86400 + 18 * HOUR_SEC
      const bEnd = bStart + 8 * HOUR_SEC
      if (bEnd <= trackStart || bStart >= trackEnd) continue
      const cStart = Math.max(trackStart, bStart)
      const cEnd = Math.min(trackEnd, bEnd)
      bands.push({
        left: ((cStart - trackStart) / totalSpan) * 100,
        width: ((cEnd - cStart) / totalSpan) * 100,
      })
    }
    return bands
  }, [trackStart, trackEnd, totalSpan])

  const activityHourSet = useMemo(() => {
    const set = new Set<number>()
    for (const ts of activityTimestamps) {
      if (ts < trackStart || ts > trackEnd) continue
      const h = Math.floor(ts / HOUR_SEC) * HOUR_SEC
      set.add(h)
    }
    return set
  }, [activityTimestamps, trackStart, trackEnd])

  // Build contiguous empty (no-data) segments on the 48-hour track so we can hatch them out.
  const emptySegments = useMemo(() => {
    if (activityHourSet.size === 0) return []
    const segs: Array<{ left: number; width: number }> = []
    let segStart: number | null = null
    for (let h = Math.floor(trackStart / HOUR_SEC) * HOUR_SEC; h < trackEnd; h += HOUR_SEC) {
      const hasData = activityHourSet.has(h)
      if (!hasData && segStart === null) {
        segStart = Math.max(trackStart, h)
      } else if (hasData && segStart !== null) {
        segs.push({
          left: ((segStart - trackStart) / totalSpan) * 100,
          width: ((h - segStart) / totalSpan) * 100,
        })
        segStart = null
      }
    }
    if (segStart !== null) {
      segs.push({
        left: ((segStart - trackStart) / totalSpan) * 100,
        width: ((trackEnd - segStart) / totalSpan) * 100,
      })
    }
    return segs
  }, [activityHourSet, trackStart, trackEnd, totalSpan])

  const axisTicks = useMemo(() => {
    return [0, 0.25, 0.5, 0.75, 1].map(ratio => formatClockLabel(trackStart + totalSpan * ratio))
  }, [trackStart, totalSpan])

  const isMultiDayOutsideTrack = range.to - range.from > TRACK_SPAN_SEC

  return (
    <div className="scrubber-card">
      <div className="scrubber-head">
        <div className="scrubber-left-controls">
          <div className="cal-anchor" ref={calWrapRef}>
            <button
              type="button"
              className={calOpen || pickStart ? 'cal-trigger is-active' : 'cal-trigger'}
              aria-expanded={calOpen}
              onClick={() => setCalOpen(v => !v)}
            >
              <DisplayIcon name="calendar" size={14} />
              <span>
                {pickStart
                  ? (pickEnd ? `${pickStart.slice(5)} ~ ${pickEnd.slice(5)}` : pickStart.slice(5))
                  : (isMultiDayOutsideTrack ? `最近 ${activeDaysSpan} 天` : '日历')}
              </span>
            </button>

            <AnimatePresence>
              {calOpen && (
                <motion.div className="cal-popover" {...dialogMotion} role="dialog" aria-label="选择有数据的日期">
                  <div className="cal-presets" role="group" aria-label="快速跨度">
                    {presets.map(p => (
                      <button
                        key={p.days}
                        type="button"
                        className="filter-pill"
                        aria-pressed={!pickStart && activePeak === 'none' && activeDaysSpan === p.days && range.to === globalMaxTS}
                        onClick={() => applyPreset(p.days)}
                      >
                        {p.label}
                      </button>
                    ))}
                  </div>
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
                          title={cell.hasData ? `${cell.key}（有采样数据）` : `${cell.key}（无数据）`}
                          onClick={() => clickCalendarDay(cell.key)}
                        >
                          <span>{cell.day}</span>
                          {cell.hasData && <i className="cal-dot" aria-hidden="true" />}
                        </button>
                      ),
                    )}
                  </div>
                  <div className="cal-foot">
                    <span className="muted-note">绿点为有数据日期，仅可选有数据日期</span>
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
            <button type="button" aria-pressed={activePeak === 'evening'} title="聚焦晚高峰 18:00–次日 02:00" onClick={() => applyPeakFocus('evening')}>
              晚高峰 18–02
            </button>
            <button type="button" aria-pressed={activePeak === 'morning'} title="聚焦早高峰 08:00–12:00" onClick={() => applyPeakFocus('morning')}>
              早高峰 08–12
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
        aria-label="48 小时 1 小时粒度时间轴（阴影为 18:00–02:00 晚高峰）"
      >
        {emptySegments.map((seg, i) => (
          <span
            key={`empty-${i}`}
            className="scrubber-empty-band"
            style={{ insetInlineStart: `${seg.left}%`, inlineSize: `${seg.width}%` }}
            title="该时段暂无采样数据"
            aria-hidden="true"
          />
        ))}
        {eveningBands.map((b, i) => (
          <span
            key={`peak-${i}`}
            className="scrubber-peak-band"
            style={{ insetInlineStart: `${b.left}%`, inlineSize: `${b.width}%` }}
            title="晚高峰 18:00–02:00"
            aria-hidden="true"
          />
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
        {axisTicks.map((label, i) => (
          <span key={i}>{label}</span>
        ))}
      </div>
    </div>
  )
}
