export const HOUR_SEC = 3600
export const RETENTION_DAYS = 90
export const MAX_WINDOW_SEC = RETENTION_DAYS * 86400
export const MIN_WINDOW_SEC = 5
export const MAX_RECENT_SEC = 48 * HOUR_SEC

export type TimeRange = {
  from: number
  to: number
}

export type WindowTier = 'sec' | 'min' | 'hour'

export type TimeSelection =
  | { mode: 'recent'; windowSec: number }
  | { mode: 'history'; from: number; to: number; label: string; dayKey?: string; customZoom?: boolean }

export type SeriesPoint = {
  ts: number
  avg: number
  min?: number
  max?: number
}

export type ProbeSeriesBucket = {
  ts: number
  protocol: string
  ip_family?: string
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
  rtt_jitter_ms?: number
  tail_ratio?: number
  throughput_mbps: number
  loss_rate: number
  retransmits: number
}

export type ProbeScatterPoint = {
  ts: number
  protocol: string
  ip_family?: string
  direction: string
  success: boolean
  error_kind?: string
  rtt_p50_ms: number
  rtt_p95_ms?: number
  rtt_p99_ms: number
  rtt_max_ms?: number
  rtt_jitter_ms?: number
  tail_ratio?: number
  throughput_mbps: number
}

export type ProbeMetricKind = 'rtt' | 'jitter' | 'throughput' | 'success'

export type NetRatePoint = {
  ts: number
  rxBps: number
  txBps: number
  rxMaxBps?: number
  txMaxBps?: number
}

export type PeakBand = {
  from: number
  to: number
  kind: 'morning' | 'evening'
}

export function makeRecentRange(windowSec: number, nowSec = Math.floor(Date.now() / 1000)): TimeRange {
  const sec = Math.max(MIN_WINDOW_SEC, Math.min(MAX_RECENT_SEC, Math.round(windowSec)))
  return { from: nowSec - sec, to: nowSec }
}

export function resolveTimeRange(sel: TimeSelection, nowSec = Math.floor(Date.now() / 1000)): TimeRange {
  if (sel.mode === 'recent') {
    return makeRecentRange(sel.windowSec, nowSec)
  }
  const to = Math.min(nowSec, sel.to)
  const from = Math.min(sel.from, Math.max(0, to - MIN_WINDOW_SEC))
  return { from, to }
}

export function formatWindowDuration(sec: number): string {
  const s = Math.max(1, Math.round(sec))
  if (s < 60) return `${s} 秒`
  if (s < 3600) {
    const mins = Math.floor(s / 60)
    const rem = s % 60
    return rem > 0 ? `${mins} 分 ${rem} 秒` : `${mins} 分钟`
  }
  const hours = Math.floor(s / 3600)
  const mins = Math.floor((s % 3600) / 60)
  return mins > 0 ? `${hours} 小时 ${mins} 分钟` : `${hours} 小时`
}

export function formatHourStamp(ts: number): string {
  const d = new Date(ts * 1000)
  if (Number.isNaN(d.getTime())) return '—'
  const mo = String(d.getMonth() + 1).padStart(2, '0')
  const da = String(d.getDate()).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  return `${mo}-${da} ${hh}:00`
}

export function formatMinuteStamp(ts: number): string {
  const d = new Date(ts * 1000)
  if (Number.isNaN(d.getTime())) return '—'
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  return `${hh}:${mm}`
}

export function formatSecondStamp(ts: number): string {
  const d = new Date(ts * 1000)
  if (Number.isNaN(d.getTime())) return '—'
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  const ss = String(d.getSeconds()).padStart(2, '0')
  return `${hh}:${mm}:${ss}`
}

export function formatAxisStamp(ts: number): string {
  const d = new Date(ts * 1000)
  if (Number.isNaN(d.getTime())) return '—'
  const mo = String(d.getMonth() + 1).padStart(2, '0')
  const da = String(d.getDate()).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  return `${mo}-${da} ${hh}:${mm}`
}

export function formatRangeReadout(from: number, to: number): string {
  const span = Math.max(1, to - from)
  const sameDay = toLocalDateKey(new Date(from * 1000)) === toLocalDateKey(new Date(to * 1000))
  if (sameDay && span <= 3600) {
    return `${formatSecondStamp(from)} — ${formatSecondStamp(to)}`
  }
  if (sameDay) {
    return `${formatAxisStamp(from)} — ${formatMinuteStamp(to)}`
  }
  return `${formatAxisStamp(from)} — ${formatAxisStamp(to)}`
}

const SMOOTH_STORAGE_KEY = 'moshiro:chart-smooth'
const SMOOTH_EVENT = 'moshiro:chart-smooth-change'

export function readSmoothPreference(): boolean {
  try {
    return window.localStorage.getItem(SMOOTH_STORAGE_KEY) === '1'
  } catch {
    return false
  }
}

export function writeSmoothPreference(enabled: boolean): void {
  try {
    window.localStorage.setItem(SMOOTH_STORAGE_KEY, enabled ? '1' : '0')
  } catch {
    // ignore storage restrictions
  }
  window.dispatchEvent(new CustomEvent<boolean>(SMOOTH_EVENT, { detail: enabled }))
}

export function subscribeSmoothPreference(cb: (enabled: boolean) => void): () => void {
  const handler = (evt: Event) => {
    const ce = evt as CustomEvent<boolean>
    cb(Boolean(ce.detail))
  }
  window.addEventListener(SMOOTH_EVENT, handler)
  return () => window.removeEventListener(SMOOTH_EVENT, handler)
}

export function formatAdaptiveTick(ts: number, range: TimeRange): string {
  const span = Math.max(1, range.to - range.from)
  if (span <= 180) return formatSecondStamp(ts)
  const sameDay = toLocalDateKey(new Date(range.from * 1000)) === toLocalDateKey(new Date(range.to * 1000))
  if (span <= 24 * HOUR_SEC && sameDay) return formatMinuteStamp(ts)
  if (span <= 72 * HOUR_SEC) return formatAxisStamp(ts)
  return formatAxisStamp(ts).slice(0, 5)
}

export function formatRelativeAgo(diffSec: number): string {
  const s = Math.max(0, Math.round(diffSec))
  if (s <= 2) return '现在'
  if (s < 60) return `${s}秒前`
  if (s < 3600) return `${Math.round(s / 60)}分钟前`
  const h = Math.floor(s / 3600)
  const m = Math.round((s % 3600) / 60)
  if (m > 0 && m < 60 && h < 24) return `${h}时${m}分前`
  return `${Math.round(s / 3600)}小时前`
}

export function formatHoverStamp(ts: number, stepSec?: number): string {
  const d = new Date(ts * 1000)
  if (Number.isNaN(d.getTime())) return '—'
  const mo = String(d.getMonth() + 1).padStart(2, '0')
  const da = String(d.getDate()).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  const ss = String(d.getSeconds()).padStart(2, '0')
  if (stepSec !== undefined && stepSec < 60) {
    return `${mo}-${da} ${hh}:${mm}:${ss}`
  }
  return `${mo}-${da} ${hh}:${mm}`
}

export function formatStepLabel(stepSec?: number): string {
  if (!stepSec || stepSec <= 0) return ''
  if (stepSec < 60) return `${stepSec} 秒粒度`
  if (stepSec < 3600) return `${Math.round(stepSec / 60)} 分钟粒度`
  return `${Math.round(stepSec / 3600)} 小时粒度`
}

export function formatSpanLabel(sec: number): string {
  if (sec < 60) return `${Math.max(1, Math.round(sec))} 秒`
  if (sec < 3600) return `${Math.round(sec / 60)} 分钟`
  const hours = Math.round(sec / HOUR_SEC)
  if (hours <= 48) return `${hours} 小时`
  const days = Math.round((sec / 86400) * 10) / 10
  return `${days} 天`
}

export function toLocalDateKey(d: Date): string {
  const y = d.getFullYear()
  const m = String(d.getMonth() + 1).padStart(2, '0')
  const day = String(d.getDate()).padStart(2, '0')
  return `${y}-${m}-${day}`
}

export function localDayStartTS(dateKey: string): number {
  const [y, m, d] = dateKey.split('-').map(Number)
  return Math.floor(new Date(y, m - 1, d, 0, 0, 0).getTime() / 1000)
}

// Compute Morning Peak (08:00–12:00) and Evening Peak (18:00–next day 02:00) when 6h <= span <= 7d.
export function computePeakBands(range: TimeRange): PeakBand[] {
  const span = range.to - range.from
  if (span < 6 * HOUR_SEC || span > 7 * 86400) return []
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
    const eFrom = base + 18 * HOUR_SEC
    const eTo = base + 26 * HOUR_SEC
    if (eTo > range.from && eFrom < range.to) {
      bands.push({ from: Math.max(range.from, eFrom), to: Math.min(range.to, eTo), kind: 'evening' })
    }
    cur.setDate(cur.getDate() + 1)
  }
  return bands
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

const PROTO_COLORS: Record<string, { label: string; color: string }> = {
  tcp: { label: 'TCP', color: '#8a5a14' },
  quic: { label: 'QUIC', color: '#6b3fa0' },
  tls: { label: 'TLS', color: '#2d55a6' },
}

function shiftV6Color(proto: string, fallback: string): string {
  switch (proto) {
    case 'tcp': return '#d97706'
    case 'quic': return '#a855f7'
    case 'tls': return '#0ea5e9'
    default: return fallback
  }
}

export function protoSeriesMeta(key: string): { label: string; color: string } {
  const [proto, fam] = key.split('|')
  const base = PROTO_COLORS[proto] ?? { label: proto.toUpperCase(), color: '#525252' }
  if (!fam) return base
  return {
    label: `${base.label} (${fam.toUpperCase()})`,
    color: fam === 'ipv6' ? shiftV6Color(proto, base.color) : base.color,
  }
}
