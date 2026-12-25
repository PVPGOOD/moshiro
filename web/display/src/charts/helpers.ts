export const HOUR_SEC = 3600
export const RETENTION_DAYS = 90
export const MAX_WINDOW_SEC = RETENTION_DAYS * 86400
export const MIN_WINDOW_SEC = HOUR_SEC

export type TimeRange = {
  from: number
  to: number
}

export type ChartMode = 'both' | 'line' | 'dots'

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
  rtt_p99_ms: number
  throughput_mbps: number
}

export type ProbeMetricKind = 'rtt' | 'throughput' | 'success'

export type NetRatePoint = {
  ts: number
  rxBps: number
  txBps: number
}

export type PeakBand = {
  from: number
  to: number
  kind: 'morning' | 'evening'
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

export function formatMinuteStamp(ts: number): string {
  const d = new Date(ts * 1000)
  if (Number.isNaN(d.getTime())) return '—'
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  return `${hh}:${mm}`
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

export function formatSpanLabel(sec: number): string {
  const hours = Math.max(1, Math.round(sec / HOUR_SEC))
  if (hours < 48) return `${hours} 小时`
  const days = Math.round((hours / 24) * 10) / 10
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

// Compute Morning Peak (08:00–12:00) and Evening Peak (18:00–next day 02:00) local bands when range <= 7 days.
export function computePeakBands(range: TimeRange): PeakBand[] {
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
  h1: { label: 'HTTP/1.1', color: '#262626' },
  h2: { label: 'HTTP/2', color: '#2d55a6' },
  h3: { label: 'HTTP/3', color: '#226344' },
  tcp: { label: 'Raw TCP', color: '#8a5a14' },
  quic: { label: 'Raw QUIC', color: '#6b3fa0' },
}

function shiftV6Color(proto: string, fallback: string): string {
  switch (proto) {
    case 'h1': return '#64748b'
    case 'h2': return '#0ea5e9'
    case 'h3': return '#10b981'
    case 'tcp': return '#d97706'
    case 'quic': return '#a855f7'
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
