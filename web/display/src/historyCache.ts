import { HOUR_SEC, localDayStartTS, type TimeRange, type TimeSelection } from './charts/helpers'
import type { DiagHistoryResponse, NodeHistoryResponse, TaskHistoryResponse } from './types'

const FIFTEEN_MIN = 15 * 60
// Stay strictly inside backend RawRetentionSec (7200s) so 120ms debounce + network jitter never triggers minute fallback.
const RAW_SAFE_TWO_HOURS = 2 * HOUR_SEC - 120
const DAY_SEC = 86400
const SEVEN_DAYS = 7 * DAY_SEC
const THIRTY_DAYS = 30 * DAY_SEC
const NINETY_DAYS = 90 * DAY_SEC

// Cache TTL before silently refreshing a live recent tail from the backend (SSE already streams 1s ticks).
const LIVE_CACHE_TTL_MS = 30_000
const HISTORY_CACHE_TTL_MS = 5 * 60_000

export type CachedHistory<T> = {
  from: number
  to: number
  fetchedAt: number
  isLive: boolean
  payload: T
}

/**
 * Computes a coarse prefetch envelope covering the user's current selection so
 * dragging the time-window slider or switching day slices stays instant client-side.
 */
export function computeFetchRange(sel: TimeSelection, resolved: TimeRange): { from: number; to: number; isLive: boolean } {
  if (sel.mode === 'history') {
    if (sel.dayKey) {
      const dayStart = localDayStartTS(sel.dayKey)
      return {
        from: Math.min(dayStart, resolved.from),
        to: Math.max(dayStart + DAY_SEC - 1, resolved.to),
        isLive: false,
      }
    }
    return { from: resolved.from, to: resolved.to, isLive: false }
  }
  const w = sel.windowSec
  let span = NINETY_DAYS
  if (w <= FIFTEEN_MIN) span = FIFTEEN_MIN
  else if (w <= RAW_SAFE_TWO_HOURS) span = RAW_SAFE_TWO_HOURS
  else if (w <= DAY_SEC) span = DAY_SEC
  else if (w <= SEVEN_DAYS) span = SEVEN_DAYS
  else if (w <= THIRTY_DAYS) span = THIRTY_DAYS
  const to = resolved.to
  return {
    from: Math.min(resolved.from, to - span),
    to,
    isLive: true,
  }
}

export function isCacheValid<T extends { step_sec?: number }>(
  entry: CachedHistory<T> | undefined,
  needed: TimeRange,
  forceRefresh: boolean,
): boolean {
  if (!entry || forceRefresh) return false
  // Allow small clock drift (5s) on the live right edge so SSE tails don't trigger constant refetches.
  const covers = entry.from <= needed.from + 5 && entry.to >= needed.to - 5
  if (!covers) return false
  // When zooming into a short window inside raw retention (2h), upgrade coarse minute data to second-level granularity.
  const span = Math.max(1, needed.to - needed.from)
  const nowSec = Math.floor(Date.now() / 1000)
  if (span <= 1800 && (entry.payload.step_sec ?? 60) > 10 && needed.from >= nowSec - RAW_SAFE_TWO_HOURS) {
    return false
  }
  const ttl = entry.isLive ? LIVE_CACHE_TTL_MS : HISTORY_CACHE_TTL_MS
  return Date.now() - entry.fetchedAt < ttl
}

export function sliceNodeHistory(payload: NodeHistoryResponse | null, range: TimeRange): NodeHistoryResponse | null {
  if (!payload) return null
  const pad = Math.max(payload.step_sec || 60, payload.health_step_sec || 60, 10)
  const from = range.from - pad
  const to = range.to + pad
  return {
    ...payload,
    from: range.from,
    to: range.to,
    points: (payload.points ?? []).filter(p => p.ts >= from && p.ts <= to),
    health: payload.health ? payload.health.filter(p => p.ts >= from && p.ts <= to) : payload.health,
  }
}

export function sliceTaskHistory(payload: TaskHistoryResponse | null, range: TimeRange): TaskHistoryResponse | null {
  if (!payload) return null
  const pad = Math.max(payload.step_sec || 60, 10)
  const from = range.from - pad
  const to = range.to + pad
  return {
    ...payload,
    from: range.from,
    to: range.to,
    series: (payload.series ?? []).filter(p => p.ts >= from && p.ts <= to),
    bulk_series: (payload.bulk_series ?? []).filter(p => p.ts >= from && p.ts <= to),
    scatter: (payload.scatter ?? []).filter(p => p.ts >= from && p.ts <= to),
  }
}

export function sliceDiagHistory(payload: DiagHistoryResponse | null, range: TimeRange): DiagHistoryResponse | null {
  if (!payload) return null
  const pad = Math.max(payload.step_sec || 60, 10)
  const from = range.from - pad
  const to = range.to + pad
  return {
    ...payload,
    from: range.from,
    to: range.to,
    series: (payload.series ?? []).filter(p => p.ts >= from && p.ts <= to),
  }
}
