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

  const focusDateKey = useMemo(() => {
    if (pickStart) return pickStart
    return toLocalDateKey(new Date(Math.min(range.to - HOUR_SEC, Date.now() / 1000) * 1000))
  }, [pickStart, range.to])

  function applyPeakFocus(mode: PeakMode, dayKey = focusDateKey) {
    const base = localDayStartTS(dayKey)
    if (mode === 'morning') {
      const from = Math.max(minTS, base + 8 * HOUR_SEC)
      const to = Math.min(maxTS, base + 12 * HOUR_SEC)
      onChange({ from, to: Math.max(from + MIN_WINDOW_SEC, to) })
    } else if (mode === 'evening') {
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

  const calendarCells = useMemo(() => {
    const y = viewMonth.getFullYear()
    const m = viewMonth.getMonth()
    const firstDay = new Date(y, m, 1).getDay()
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
