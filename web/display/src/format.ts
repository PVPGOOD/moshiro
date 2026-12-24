export function relativeTime(iso?: string): string {
  if (!iso) return '尚未上报'
  const diffSec = Math.max(0, Math.floor((Date.now() - new Date(iso).getTime()) / 1000))
  if (Number.isNaN(diffSec)) return '—'
  if (diffSec < 60) return `${diffSec} 秒前`
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`
  return `${Math.floor(diffSec / 86400)} 天前`
}

export function shortTime(iso?: string): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const mm = String(d.getMonth() + 1).padStart(2, '0')
  const dd = String(d.getDate()).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  const mi = String(d.getMinutes()).padStart(2, '0')
  const ss = String(d.getSeconds()).padStart(2, '0')
  return `${mm}-${dd} ${hh}:${mi}:${ss}`
}

export function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = bytes
  let idx = 0
  while (v >= 1024 && idx < units.length - 1) {
    v /= 1024
    idx++
  }
  return `${v >= 100 ? v.toFixed(1) : v.toFixed(2)} ${units[idx]}`
}

export function formatUptimeFull(sec?: number): string {
  if (!sec || sec <= 0) return '—'
  const days = Math.floor(sec / 86400)
  const hours = Math.floor((sec % 86400) / 3600)
  const mins = Math.floor((sec % 3600) / 60)
  const secs = Math.floor(sec % 60)
  if (days > 0) return `${days} 天 ${hours} 时 ${mins} 分 ${secs} 秒`
  if (hours > 0) return `${hours} 时 ${mins} 分 ${secs} 秒`
  return `${mins} 分 ${secs} 秒`
}

export function formatBootTime(iso?: string, compact = false): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const yyyy = d.getFullYear()
  const mo = String(d.getMonth() + 1).padStart(2, '0')
  const dd = String(d.getDate()).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  const mi = String(d.getMinutes()).padStart(2, '0')
  return compact ? `${mo}-${dd} ${hh}:${mi}` : `${yyyy}-${mo}-${dd} ${hh}:${mi}`
}

export function formatOSLabel(osName?: string, os?: string, arch?: string): string {
  const base = (osName || os || '').trim()
  if (!base) return ''
  const title = base.length <= 10 ? base.charAt(0).toUpperCase() + base.slice(1) : base
  return arch ? `${title} / ${arch}` : title
}

export function meterTone(pct: number): 'ok' | 'warn' | 'high' {
  if (pct >= 85) return 'high'
  if (pct >= 70) return 'warn'
  return 'ok'
}

export function backendTone(state: string): string {
  if (state === 'healthy' || state === 'online') return 'success'
  if (state === 'initializing' || state === 'checking') return 'warning'
  return 'danger'
}

export function directionLabel(dir: string, source: string, target: string): string {
  if (dir === 'b_to_a') return `${target} → ${source}`
  return `${source} → ${target}`
}
