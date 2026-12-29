import { useEffect, useId, useMemo, useRef, useState, type PointerEvent } from 'react'
import { AnimatePresence, motion } from 'motion/react'
import { dialogMotion, tabIndicatorTransition } from '@shared/motion'
import { DisplayIcon } from '../Icon'
import {
  HOUR_SEC,
  MAX_WINDOW_SEC,
  formatAxisStamp,
  formatRangeReadout,
  formatStepLabel,
  formatWindowDuration,
  localDayStartTS,
  toLocalDateKey,
  type TimeSelection,
  type WindowTier,
} from './helpers'

const SPATIAL_SPRING = { type: 'spring' as const, stiffness: 480, damping: 38, mass: 0.7 }
const EFFECTS_SPRING = { type: 'spring' as const, stiffness: 520, damping: 42 }

const DAY_SLICES = [
  { id: 'all', label: '全天', startH: 0, endH: 24 },
  { id: 'night', label: '00–06', startH: 0, endH: 6 },
  { id: 'morning', label: '06–12', startH: 6, endH: 12 },
  { id: 'afternoon', label: '12–18', startH: 12, endH: 18 },
  { id: 'evening', label: '18–24', startH: 18, endH: 24 },
] as const

type RangeTrackTick = {
  value: number
  label: string
}

function RangeTrack({
  label,
  min,
  max,
  step = 1,
  value,
  displayText,
  ticks,
  disabled = false,
  onChange,
}: {
  label: string
  min: number
  max: number
  step?: number
  value: number
  displayText: string
  ticks: readonly RangeTrackTick[]
  disabled?: boolean
  onChange: (v: number) => void
}) {
  const trackRef = useRef<HTMLDivElement | null>(null)
  const [dragging, setDragging] = useState(false)
  const [hovering, setHovering] = useState(false)
  const [focused, setFocused] = useState(false)

  const clamped = Math.max(min, Math.min(max, value))
  const span = Math.max(1, max - min)
  const pct = ((clamped - min) / span) * 100
  const showIndicator = !disabled && (dragging || hovering || focused)

  function updateFromClientX(clientX: number) {
    if (disabled) return
    const el = trackRef.current
    if (!el) return
    const rect = el.getBoundingClientRect()
    if (rect.width <= 0) return
    const ratio = Math.max(0, Math.min(1, (clientX - rect.left) / rect.width))
    const raw = min + ratio * span
    const snapped = Math.max(min, Math.min(max, Math.round((raw - min) / step) * step + min))
    if (snapped !== value) onChange(snapped)
  }

  function handlePointerDown(e: PointerEvent<HTMLDivElement>) {
    if (disabled) return
    e.preventDefault()
    e.currentTarget.setPointerCapture(e.pointerId)
    setDragging(true)
    updateFromClientX(e.clientX)
  }

  function handlePointerMove(e: PointerEvent<HTMLDivElement>) {
    if (!dragging || disabled) return
    updateFromClientX(e.clientX)
  }

  function handlePointerUp() {
    setDragging(false)
  }

  return (
    <div
      className={disabled ? 'pslider-wrap is-disabled' : 'pslider-wrap'}
      onPointerEnter={() => setHovering(true)}
      onPointerLeave={() => setHovering(false)}
    >
      <div className="pslider-row">
        <button
          type="button"
          className="pslider-step-btn"
          disabled={disabled || clamped <= min}
          aria-label={`减少 ${label}`}
          onClick={() => onChange(Math.max(min, clamped - step))}
        >
          −
        </button>

        <div
          ref={trackRef}
          className={dragging ? 'pslider-track is-dragging' : 'pslider-track'}
          role="slider"
          tabIndex={disabled ? -1 : 0}
          aria-label={label}
          aria-valuemin={min}
          aria-valuemax={max}
          aria-valuenow={clamped}
          aria-valuetext={displayText}
          aria-disabled={disabled}
          onFocus={() => setFocused(true)}
          onBlur={() => setFocused(false)}
          onPointerDown={handlePointerDown}
          onPointerMove={handlePointerMove}
          onPointerUp={handlePointerUp}
          onPointerCancel={handlePointerUp}
          onKeyDown={e => {
            if (disabled) return
            if (e.key === 'ArrowLeft' || e.key === 'ArrowDown') {
              e.preventDefault()
              onChange(Math.max(min, clamped - step))
            } else if (e.key === 'ArrowRight' || e.key === 'ArrowUp') {
              e.preventDefault()
              onChange(Math.min(max, clamped + step))
            } else if (e.key === 'Home') {
              e.preventDefault()
              onChange(min)
            } else if (e.key === 'End') {
              e.preventDefault()
              onChange(max)
            }
          }}
        >
          <AnimatePresence>
            {showIndicator && (
              <motion.span
                className="pslider-bubble tabular"
                initial={{ opacity: 0, y: 5, scale: 0.92 }}
                animate={{ opacity: 1, y: 0, scale: 1, left: `${pct}%` }}
                exit={{ opacity: 0, y: 3, scale: 0.94 }}
                transition={EFFECTS_SPRING}
                aria-hidden="true"
              >
                {displayText}
              </motion.span>
            )}
          </AnimatePresence>

          <div className="pslider-rail" />
          <motion.div
            className="pslider-fill"
            animate={{ width: `${pct}%` }}
            transition={dragging ? { duration: 0.04 } : SPATIAL_SPRING}
          />

          {ticks.map(tk => {
            const left = ((tk.value - min) / span) * 100
            if (Math.abs(left - pct) < 3) return null
            const passed = tk.value < clamped
            return (
              <span
                key={tk.value}
                className={passed ? 'pslider-dot is-passed' : 'pslider-dot'}
                style={{ left: `${left}%` }}
                aria-hidden="true"
              />
            )
          })}

          <motion.span
            className="pslider-thumb"
            animate={{
              left: `${pct}%`,
              width: dragging ? 3 : hovering || focused ? 3.5 : 4,
              height: dragging ? 26 : hovering || focused ? 24 : 20,
            }}
            transition={dragging ? { duration: 0.04 } : SPATIAL_SPRING}
          />
        </div>

        <button
          type="button"
          className="pslider-step-btn"
          disabled={disabled || clamped >= max}
          aria-label={`增加 ${label}`}
          onClick={() => onChange(Math.min(max, clamped + step))}
        >
          +
        </button>
      </div>

      <div className="pslider-ticks">
        {ticks.map(tk => {
          const left = ((tk.value - min) / span) * 100
          const active = Math.abs(clamped - tk.value) < step
          return (
            <button
              key={tk.value}
              type="button"
              disabled={disabled}
              className={active ? 'pslider-tick is-active' : 'pslider-tick'}
              style={{ left: `${left}%` }}
              onClick={() => onChange(tk.value)}
            >
              {tk.label}
            </button>
          )
        })}
      </div>
    </div>
  )
}

function tierFromWindowSec(sec: number, allowSeconds: boolean): WindowTier {
  if (allowSeconds && sec < 60) return 'sec'
  if (sec < HOUR_SEC) return 'min'
  return 'hour'
}

export function TimeWindowControl({
  selection,
  onChange,
  activeDays = [],
  stepSec,
  showPeaks = false,
  isLive = false,
  allowSeconds = true,
  minMinute = 1,
  title = '时间窗口',
}: {
  selection: TimeSelection
  onChange: (next: TimeSelection) => void
  activeDays?: string[]
  stepSec?: number
  showPeaks?: boolean
  isLive?: boolean
  allowSeconds?: boolean
  minMinute?: number
  title?: string
}) {
  const uid = useId()
  const calWrapRef = useRef<HTMLDivElement | null>(null)
  const [calOpen, setCalOpen] = useState(false)
  const [viewMonth, setViewMonth] = useState(() => {
    const now = new Date()
    return new Date(now.getFullYear(), now.getMonth(), 1)
  })
  const [pickStart, setPickStart] = useState<string | null>(null)
  const [pickEnd, setPickEnd] = useState<string | null>(null)

  const todayKey = toLocalDateKey(new Date())
  const nowSec = Math.floor(Date.now() / 1000)
  const globalMinTS = nowSec - MAX_WINDOW_SEC

  const activeDaySet = useMemo(() => {
    const set = new Set<string>()
    for (const d of activeDays) {
      set.add(d)
      const parsed = new Date(`${d}T12:00:00Z`)
      if (!Number.isNaN(parsed.getTime())) set.add(toLocalDateKey(parsed))
    }
    return set
  }, [activeDays])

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

  const recentSec = selection.mode === 'recent' ? selection.windowSec : HOUR_SEC
  const activeTier: WindowTier = tierFromWindowSec(recentSec, allowSeconds)
  const curSecs = Math.max(5, Math.min(59, recentSec))
  const curMins = Math.max(minMinute, Math.min(59, Math.round(recentSec / 60)))
  const curHours = Math.max(1, Math.min(48, Math.floor(recentSec / HOUR_SEC)))
  const curHourRemMins = curHours >= 48 ? 0 : Math.max(0, Math.min(59, Math.floor((recentSec % HOUR_SEC) / 60)))

  const tiers: Array<{ id: WindowTier; label: string }> = allowSeconds
    ? [
        { id: 'sec', label: '秒级' },
        { id: 'min', label: '分钟' },
        { id: 'hour', label: '小时' },
      ]
    : [
        { id: 'min', label: '分钟' },
        { id: 'hour', label: '小时' },
      ]

  function switchTier(nextTier: WindowTier) {
    if (nextTier === 'sec') {
      onChange({ mode: 'recent', windowSec: 30 })
    } else if (nextTier === 'min') {
      onChange({ mode: 'recent', windowSec: Math.max(minMinute, 5) * 60 })
    } else {
      onChange({ mode: 'recent', windowSec: HOUR_SEC })
    }
  }

  function setHoursAndMinutes(hours: number, mins: number) {
    const h = Math.max(1, Math.min(48, Math.round(hours)))
    const m = h >= 48 ? 0 : Math.max(0, Math.min(59, Math.round(mins)))
    onChange({ mode: 'recent', windowSec: h * HOUR_SEC + m * 60 })
  }

  function selectRecent(sec: number) {
    setPickStart(null)
    setPickEnd(null)
    onChange({ mode: 'recent', windowSec: sec })
    setCalOpen(false)
  }

  function selectDayPreset(days: number) {
    const to = Math.floor(Date.now() / 1000)
    const from = Math.max(globalMinTS, to - days * 86400)
    setPickStart(null)
    setPickEnd(null)
    onChange({ mode: 'history', from, to, label: `近 ${days} 天` })
    setCalOpen(false)
  }

  function selectCalendarDay(key: string) {
    const curNow = Math.floor(Date.now() / 1000)
    if (!pickStart || (pickStart && pickEnd)) {
      setPickStart(key)
      setPickEnd(null)
      const base = localDayStartTS(key)
      const from = Math.max(globalMinTS, base)
      const to = Math.min(curNow, base + 86400)
      onChange({ mode: 'history', from, to: Math.max(from + 60, to), label: key === todayKey ? '今天全天' : key.slice(5), dayKey: key })
    } else {
      const [a, b] = key >= pickStart ? [pickStart, key] : [key, pickStart]
      setPickStart(a)
      setPickEnd(b)
      const from = Math.max(globalMinTS, localDayStartTS(a))
      const to = Math.min(curNow, localDayStartTS(b) + 86400)
      const same = a === b
      onChange({
        mode: 'history',
        from,
        to: Math.max(from + 60, to),
        label: same ? a.slice(5) : `${a.slice(5)} ~ ${b.slice(5)}`,
        dayKey: same ? a : undefined,
      })
      setCalOpen(false)
    }
  }

  function applyDaySlice(dayKey: string, startH: number, endH: number) {
    const curNow = Math.floor(Date.now() / 1000)
    const base = localDayStartTS(dayKey)
    const from = Math.max(globalMinTS, base + startH * HOUR_SEC)
    const to = Math.min(curNow, base + endH * HOUR_SEC)
    if (to <= from) return
    onChange({
      mode: 'history',
      from,
      to,
      label: dayKey === todayKey ? '今天' : dayKey.slice(5),
      dayKey,
    })
  }

  function applyPeakFocus(kind: 'morning' | 'evening') {
    const curNow = Math.floor(Date.now() / 1000)
    const targetDay = (selection.mode === 'history' && selection.dayKey) ? selection.dayKey : todayKey
    const base = localDayStartTS(targetDay)
    const from = Math.max(globalMinTS, base + (kind === 'morning' ? 8 : 18) * HOUR_SEC)
    const rawTo = base + (kind === 'morning' ? 12 : 26) * HOUR_SEC
    const to = Math.min(curNow, rawTo)
    if (to <= from) {
      const prevBase = base - 86400
      const pFrom = Math.max(globalMinTS, prevBase + (kind === 'morning' ? 8 : 18) * HOUR_SEC)
      const pTo = Math.min(curNow, prevBase + (kind === 'morning' ? 12 : 26) * HOUR_SEC)
      const prevKey = toLocalDateKey(new Date(prevBase * 1000))
      onChange({
        mode: 'history',
        from: pFrom,
        to: Math.max(pFrom + 60, pTo),
        label: `${prevKey.slice(5)} ${kind === 'morning' ? '早高峰' : '晚高峰'}`,
        dayKey: prevKey,
      })
    } else {
      onChange({
        mode: 'history',
        from,
        to,
        label: `${targetDay.slice(5)} ${kind === 'morning' ? '早高峰' : '晚高峰'}`,
        dayKey: targetDay,
      })
    }
    setCalOpen(false)
  }

  function stepHistoryDay(deltaDays: number) {
    if (selection.mode !== 'history') return
    const curNow = Math.floor(Date.now() / 1000)
    const span = Math.max(HOUR_SEC, selection.to - selection.from)
    if (selection.dayKey) {
      const base = localDayStartTS(selection.dayKey) + deltaDays * 86400
      const nextKey = toLocalDateKey(new Date(base * 1000))
      if (nextKey > todayKey || base < globalMinTS) return
      const from = Math.max(globalMinTS, base)
      const to = Math.min(curNow, base + 86400)
      onChange({
        mode: 'history',
        from,
        to: Math.max(from + 60, to),
        label: nextKey === todayKey ? '今天全天' : nextKey.slice(5),
        dayKey: nextKey,
      })
      return
    }
    let nextFrom = selection.from + deltaDays * 86400
    let nextTo = selection.to + deltaDays * 86400
    if (nextTo > curNow) {
      nextTo = curNow
      nextFrom = Math.max(globalMinTS, nextTo - span)
    }
    if (nextFrom < globalMinTS) {
      nextFrom = globalMinTS
      nextTo = Math.min(curNow, nextFrom + span)
    }
    onChange({
      mode: 'history',
      from: nextFrom,
      to: Math.max(nextFrom + 60, nextTo),
      label: `${formatAxisStamp(nextFrom).slice(0, 5)} ~ ${formatAxisStamp(nextTo).slice(0, 5)}`,
    })
  }

  const calendarCells = useMemo(() => {
    const y = viewMonth.getFullYear()
    const m = viewMonth.getMonth()
    const firstDay = new Date(y, m, 1).getDay()
    const daysInMonth = new Date(y, m + 1, 0).getDate()
    const minDayKey = toLocalDateKey(new Date(globalMinTS * 1000))
    const cells: Array<{ key: string; day: number; disabled: boolean; hasData: boolean; selected: boolean; inRange: boolean } | null> = []
    for (let i = 0; i < firstDay; i++) cells.push(null)
    for (let d = 1; d <= daysInMonth; d++) {
      const dt = new Date(y, m, d)
      const key = toLocalDateKey(dt)
      const hasData = activeDaySet.has(key)
      const outOfBounds = key < minDayKey || key > todayKey
      const disabled = outOfBounds || (hasAnyActiveDay && !hasData)
      const lo = pickStart && pickEnd ? (pickStart < pickEnd ? pickStart : pickEnd) : pickStart
      const hi = pickStart && pickEnd ? (pickStart < pickEnd ? pickEnd : pickStart) : pickStart
      const selected = key === lo || key === hi
      const inRange = Boolean(lo && hi && key >= lo && key <= hi)
      cells.push({ key, day: d, disabled, hasData, selected, inRange })
    }
    return cells
  }, [viewMonth, globalMinTS, todayKey, activeDaySet, hasAnyActiveDay, pickStart, pickEnd])

  const secTicks: RangeTrackTick[] = [
    { value: 5, label: '5秒' },
    { value: 15, label: '15秒' },
    { value: 30, label: '30秒' },
    { value: 45, label: '45秒' },
    { value: 59, label: '59秒' },
  ]

  const minTicks: RangeTrackTick[] = minMinute <= 1
    ? [
        { value: 1, label: '1分' },
        { value: 15, label: '15分' },
        { value: 30, label: '30分' },
        { value: 45, label: '45分' },
        { value: 59, label: '59分' },
      ]
    : [
        { value: minMinute, label: `${minMinute}分` },
        { value: 15, label: '15分' },
        { value: 30, label: '30分' },
        { value: 45, label: '45分' },
        { value: 59, label: '59分' },
      ]

  const hourTicks: RangeTrackTick[] = [
    { value: 1, label: '1时' },
    { value: 6, label: '6时' },
    { value: 12, label: '12时' },
    { value: 24, label: '24时' },
    { value: 36, label: '36时' },
    { value: 48, label: '48时' },
  ]

  const hourMinTicks: RangeTrackTick[] = [
    { value: 0, label: '+0分' },
    { value: 15, label: '+15分' },
    { value: 30, label: '+30分' },
    { value: 45, label: '+45分' },
    { value: 59, label: '+59分' },
  ]

  const stepLabel = formatStepLabel(stepSec)

  return (
    <div className="twc-root">
      <div className="twc-header">
        <div className="twc-header-left">
          <span className="twc-title">
            {isLive && selection.mode === 'recent' && <span className="twc-live-dot" aria-hidden="true" />}
            <span>{title}</span>
          </span>
          {selection.mode === 'recent' ? (
            <strong className="twc-readout tabular">过去 {formatWindowDuration(recentSec)}</strong>
          ) : (
            <strong className="twc-readout tabular">
              {formatRangeReadout(selection.from, selection.to)}
              {selection.customZoom ? ` (${formatWindowDuration(selection.to - selection.from)})` : ''}
            </strong>
          )}
          {stepLabel && <span className="twc-chip">{stepLabel}</span>}
        </div>

        <div className="twc-header-right">
          {selection.mode === 'recent' ? (
            <div className="twc-tier-group" role="tablist" aria-label="时间刻度级别">
              {tiers.map(tier => {
                const active = activeTier === tier.id
                return (
                  <button
                    key={tier.id}
                    type="button"
                    role="tab"
                    aria-selected={active}
                    className={active ? 'twc-tier-btn is-active' : 'twc-tier-btn'}
                    onClick={() => switchTier(tier.id)}
                  >
                    {active && (
                      <motion.span
                        layoutId={`twc-tier-pill-${uid}`}
                        className="twc-tier-bg"
                        transition={tabIndicatorTransition}
                      />
                    )}
                    <span className="twc-tier-text">{tier.label}</span>
                  </button>
                )
              })}
            </div>
          ) : (
            <button
              type="button"
              className="twc-pill-btn"
              onClick={() => selectRecent(allowSeconds ? 300 : 6 * HOUR_SEC)}
            >
              返回最近
            </button>
          )}

          <div className="cal-anchor" ref={calWrapRef}>
            <button
              type="button"
              className={calOpen || selection.mode === 'history' ? 'cal-trigger is-active' : 'cal-trigger'}
              aria-expanded={calOpen}
              onClick={() => setCalOpen(v => !v)}
            >
              <DisplayIcon name="calendar" size={14} />
              <span>{selection.mode === 'history' ? selection.label : '历史日期'}</span>
            </button>

            <AnimatePresence>
              {calOpen && (
                <motion.div className="cal-popover is-align-end" {...dialogMotion} role="dialog" aria-label="选择历史日期">
                  <div className="cal-presets" role="group" aria-label="历史跨度">
                    {[
                      { days: 7, label: '近 7 天' },
                      { days: 30, label: '近 30 天' },
                      { days: 90, label: '近 90 天' },
                    ].map(p => (
                      <button
                        key={p.days}
                        type="button"
                        className="filter-pill"
                        onClick={() => selectDayPreset(p.days)}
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
                          onClick={() => selectCalendarDay(cell.key)}
                        >
                          <span>{cell.day}</span>
                          {cell.hasData && <i className="cal-dot" aria-hidden="true" />}
                        </button>
                      ),
                    )}
                  </div>
                  <div className="cal-foot">
                    <span className="muted-note">绿点代表有采样数据，点选单日或起止日期</span>
                    {showPeaks && (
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
                    )}
                  </div>
                </motion.div>
              )}
            </AnimatePresence>
          </div>
        </div>
      </div>

      {selection.mode === 'recent' ? (
        <div className="pslider-surface">
          {activeTier === 'sec' && (
            <RangeTrack
              label="秒级窗口"
              min={5}
              max={59}
              step={1}
              value={curSecs}
              displayText={`${curSecs} 秒`}
              ticks={secTicks}
              onChange={v => onChange({ mode: 'recent', windowSec: v })}
            />
          )}

          {activeTier === 'min' && (
            <div className="pslider-stack">
              <RangeTrack
                label="分钟级窗口"
                min={minMinute}
                max={59}
                step={1}
                value={curMins}
                displayText={`${curMins} 分钟`}
                ticks={minTicks}
                onChange={v => onChange({ mode: 'recent', windowSec: v * 60 })}
              />
              <div className="pslider-quick-row">
                <span className="pslider-quick-hint">需要更长跨度？</span>
                <button
                  type="button"
                  className="pslider-promote-btn"
                  onClick={() => switchTier('hour')}
                >
                  展开小时级别（1–48 小时）
                </button>
              </div>
            </div>
          )}

          {activeTier === 'hour' && (
            <div className="pslider-stack">
              <RangeTrack
                label="小时级窗口"
                min={1}
                max={48}
                step={1}
                value={curHours}
                displayText={curHourRemMins > 0 ? `${curHours} 小时 ${curHourRemMins} 分` : `${curHours} 小时`}
                ticks={hourTicks}
                onChange={h => setHoursAndMinutes(h, curHourRemMins)}
              />

              <AnimatePresence initial={false}>
                <motion.div
                  key="hour-sub-minute"
                  className="pslider-subpanel"
                  initial={{ opacity: 0, y: -6 }}
                  animate={{ opacity: 1, y: 0 }}
                  exit={{ opacity: 0, y: -4 }}
                  transition={{ duration: 0.18, ease: [0.22, 1, 0.36, 1] }}
                >
                  <div className="pslider-subpanel-head">
                    <span className="pslider-subpanel-title">分钟叠加微调</span>
                    <span className="pslider-subpanel-val tabular">
                      {curHours >= 48 ? '已达 48 小时上限' : `+${curHourRemMins} 分钟`}
                    </span>
                  </div>
                  <RangeTrack
                    label="小时内分钟微调"
                    min={0}
                    max={59}
                    step={1}
                    value={curHourRemMins}
                    displayText={`${curHours} 小时 ${curHourRemMins} 分`}
                    ticks={hourMinTicks}
                    disabled={curHours >= 48}
                    onChange={m => setHoursAndMinutes(curHours, m)}
                  />
                </motion.div>
              </AnimatePresence>
            </div>
          )}
        </div>
      ) : (
        <div className="twc-history-bar">
          <div className="twc-history-nav">
            <button type="button" className="nudge-btn" title="前一天" aria-label="前一天" onClick={() => stepHistoryDay(-1)}>
              <DisplayIcon name="chevron_left" size={15} />
            </button>
            <span className="twc-history-label tabular">{selection.label}</span>
            <button
              type="button"
              className="nudge-btn"
              title="后一天"
              aria-label="后一天"
              disabled={selection.dayKey === todayKey || selection.to >= nowSec - 60}
              onClick={() => stepHistoryDay(1)}
            >
              <DisplayIcon name="chevron_right" size={15} />
            </button>
          </div>

          {selection.dayKey && (
            <div className="segmented" role="group" aria-label="当日时段">
              {DAY_SLICES.map(sl => {
                const base = localDayStartTS(selection.dayKey!)
                const slFrom = base + sl.startH * HOUR_SEC
                const slTo = Math.min(nowSec, base + sl.endH * HOUR_SEC)
                const active = Math.abs(selection.from - slFrom) < 60 && Math.abs(selection.to - slTo) < 120
                const disabled = slTo <= slFrom
                return (
                  <button
                    key={sl.id}
                    type="button"
                    disabled={disabled}
                    aria-pressed={active}
                    onClick={() => applyDaySlice(selection.dayKey!, sl.startH, sl.endH)}
                  >
                    {sl.label}
                  </button>
                )
              })}
            </div>
          )}

          {showPeaks && (
            <div className="twc-peak-pills">
              <button type="button" className="filter-pill" onClick={() => applyPeakFocus('morning')}>早高峰 08–12</button>
              <button type="button" className="filter-pill" onClick={() => applyPeakFocus('evening')}>晚高峰 18–02</button>
            </div>
          )}
        </div>
      )}
    </div>
  )
}
